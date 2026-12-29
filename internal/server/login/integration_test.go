package login

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// TestBinaryLogin runs "voyaged -login" on the live database and logs the real admin in.
//
// The binary's MySQL sessions are read-only, so MySQL refuses to store the login and the
// running Java server never sees it. The login goes on regardless, as it does in Java.
func TestBinaryLogin(t *testing.T) {
	password := os.Getenv("VOYAGE_ADMIN_PASSWORD")
	if password == "" {
		t.Skip("VOYAGE_ADMIN_PASSWORD is not set")
	}
	cfg, err := mysql.ParseDSN(database.DSNFromEnv())
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Apply(mysql.AddParam("transaction_read_only", "1")); err != nil {
		t.Fatal(err)
	}
	dsn := cfg.FormatDSN()
	db, err := database.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	admin, err := db.AccountByName(t.Context(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	var refused *mysql.MySQLError
	if err := db.ClearLoginState(t.Context(), -1); !errors.As(err, &refused) || refused.Number != 1792 {
		t.Fatalf("the database sessions are not read-only: a write gave %v", err)
	}

	binary := filepath.Join(t.TempDir(), "voyaged")
	if out, err := exec.Command("go", "build", "-o", binary, "../../../cmd/voyaged").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	addr := freeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command(binary, "-login")
	cmd.Env = append(os.Environ(), "VOYAGE_DB="+dsn, "VOYAGE_LOGIN_PORT="+port, "VOYAGE_CLIENT_KEY=")
	cmd.Stderr = testWriter{t}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	c, auth := adminLogin(t, addr, password)
	auth.ReadShort()
	if id := auth.ReadInt(); id != admin.ID {
		t.Errorf("logged in as account %d, want %d", id, admin.ID)
	}

	c.send(request(opcodes.Recv_SERVERLIST_REQUEST))
	for i, want := range serverListAnswers(t) {
		if got := "server list: " + c.receive(); got != want {
			t.Errorf("server list packet %d\n got %s\nwant %s", i, got, want)
		}
	}
	c.send(serverStatusRequest(0))
	c.expect("03000000")

	chars, err := db.Characters(t.Context(), admin.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.send(requestBytes(opcodes.Recv_CHARLIST_REQUEST, 2, 0, 0))
	list := answer(t, c, opcodes.Send_CHARLIST)
	if status, n := list.ReadSignedByte(), int(list.ReadSignedByte()); status != 0 || n != len(chars) {
		t.Fatalf("character list: status %d with %d characters, want %d", status, n, len(chars))
	}
	if len(chars) > 0 {
		if id := list.ReadInt(); id != chars[0].ID {
			t.Errorf("first character is %d, want %d", id, chars[0].ID)
		}
		if name := strings.TrimRight(string(list.ReadBytes(13)), "\x00"); name != chars[0].Name {
			t.Errorf("first character is %q, want %q", name, chars[0].Name)
		}
		c.send(charSelectRequest(chars[0].ID, testHost))
		ip := answer(t, c, opcodes.Send_SERVER_IP)
		ip.ReadShort()
		if host := net.IP(ip.ReadBytes(4)).String(); host != "127.0.0.1" {
			t.Errorf("channel host %s", host)
		}
		if port := ip.ReadShort(); port != basePort {
			t.Errorf("channel port %d", port)
		}
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("the server did not stop cleanly: %v", err)
	}
}

// adminLogin logs in and returns the answer after its result code. While admin is online
// on the Java server, as when another package's tests use it, it tries again for a bit.
func adminLogin(t *testing.T, addr, password string) (*testClient, *packet.Reader) {
	t.Helper()
	for range 10 {
		c := handshake(t, dialRetry(t, addr))
		c.send(passwordRequest("admin", password))
		auth := answer(t, c, opcodes.Send_LOGIN_STATUS)
		switch code := auth.ReadInt(); code {
		case loginOK:
			return c, auth
		case loginAlreadyIn:
			_ = c.conn.Close()
			time.Sleep(500 * time.Millisecond)
		default:
			t.Fatalf("login refused with %d", code)
		}
	}
	t.Skip("admin is playing on the live server")
	return nil, nil
}

// answer receives a packet and checks its opcode.
func answer(t *testing.T, c *testClient, want opcodes.SendOpcode) *packet.Reader {
	t.Helper()
	n, ok := c.ciphers.Recv.ParseHeader([4]byte(c.read(4)))
	if !ok {
		t.Fatal("bad header from the server")
	}
	p := packet.NewReader(c.ciphers.Recv.Decrypt(c.read(n)))
	if got := opcodes.SendOpcode(p.ReadShort()); got != want {
		t.Fatalf("got a %s packet, want %s", got, want)
	}
	return p
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
}

func dialRetry(t *testing.T, addr string) net.Conn {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

// serverListAnswers returns the Java server's four answers to a server list request.
func serverListAnswers(t *testing.T) []string {
	t.Helper()
	var answers []string
	for _, line := range readGolden(t, "plain") {
		if strings.HasPrefix(line, "server list: ") {
			answers = append(answers, line)
		}
	}
	if len(answers) != 4 {
		t.Fatalf("%d server list answers in the golden file, want 4", len(answers))
	}
	return answers
}
