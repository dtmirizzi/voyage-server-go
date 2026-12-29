package channel

import (
	"encoding/hex"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	answerWait  = 5 * time.Second
	quietPeriod = 150 * time.Millisecond
)

// testClient speaks the game client's side of the protocol.
type testClient struct {
	t       *testing.T
	conn    net.Conn
	ciphers *crypto.ClientCiphers
}

// handshake reads the server's hello and sets the ciphers up from its IVs.
func handshake(t *testing.T, conn net.Conn) *testClient {
	t.Helper()
	t.Cleanup(func() { _ = conn.Close() })
	c := &testClient{t: t, conn: conn}
	b := c.read(16)
	if got := hex.EncodeToString(b[:7]); got != "0e005300010031" || b[15] != 8 {
		t.Fatalf("hello = %x", b)
	}
	c.ciphers = crypto.NewPeerCiphers([4]byte(b[11:15]), [4]byte(b[7:11]), crypto.DefaultVersion)
	return c
}

func dial(t *testing.T, addr string) *testClient {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return handshake(t, conn)
}

func (c *testClient) read(n int) []byte {
	c.t.Helper()
	b := make([]byte, n)
	_ = c.conn.SetReadDeadline(time.Now().Add(answerWait))
	if _, err := io.ReadFull(c.conn, b); err != nil {
		c.t.Fatalf("read: %v", err)
	}
	return b
}

func (c *testClient) send(w *packet.Writer) {
	c.t.Helper()
	if _, err := c.conn.Write(c.ciphers.Send.EncodePacket(w.Bytes())); err != nil {
		c.t.Fatalf("send: %v", err)
	}
}

// receive returns the next packet.
func (c *testClient) receive() []byte {
	c.t.Helper()
	n, ok := c.ciphers.Recv.ParseHeader([4]byte(c.read(4)))
	if !ok {
		c.t.Fatal("bad header from the server")
	}
	return c.ciphers.Recv.Decrypt(c.read(n))
}

func (c *testClient) expect(want string) {
	c.t.Helper()
	if got := hex.EncodeToString(c.receive()); got != want {
		c.t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

// receiveAll returns the packets that come until the server goes quiet, and whether it
// closed the connection.
func (c *testClient) receiveAll(quiet time.Duration) (packets [][]byte, closed bool) {
	c.t.Helper()
	for {
		first := make([]byte, 1)
		_ = c.conn.SetReadDeadline(time.Now().Add(quiet))
		if _, err := io.ReadFull(c.conn, first); err != nil {
			var timeout net.Error
			return packets, !errors.As(err, &timeout) || !timeout.Timeout()
		}
		header := append(first, c.read(3)...)
		n, ok := c.ciphers.Recv.ParseHeader([4]byte(header))
		if !ok {
			c.t.Fatal("bad header from the server")
		}
		packets = append(packets, c.ciphers.Recv.Decrypt(c.read(n)))
	}
}

func (c *testClient) expectSilence() {
	c.t.Helper()
	if packets, closed := c.receiveAll(quietPeriod); len(packets) > 0 || closed {
		c.t.Fatalf("expected silence, got %x (closed: %v)", packets, closed)
	}
}

func request(op opcodes.RecvOpcode) *packet.Writer {
	w := packet.NewWriter()
	w.WriteShort(int(op))
	return w
}

// loggedInRequest is the migration packet: the character that was chosen at login.
func loggedInRequest(characterID int32) *packet.Writer {
	w := request(opcodes.Recv_PLAYER_LOGGEDIN)
	w.WriteInt(characterID)
	return w
}

const (
	testMACs = "00-11-22-33-44-55"
	testHWID = "ABCDEF12"
	testHost = "001122334455_" + testHWID
)

func passwordRequest(name, password string) *packet.Writer {
	w := request(opcodes.Recv_LOGIN_PASSWORD)
	w.WriteMapleString(name)
	w.WriteMapleString(password)
	w.WriteZeroBytes(6)
	w.WriteBytes([]byte{0xAB, 0xCD, 0xEF, 0x12})
	return w
}

func charListRequest() *packet.Writer {
	w := request(opcodes.Recv_CHARLIST_REQUEST)
	w.WriteBytes([]byte{2, 0, 0})
	return w
}

func charSelectRequest(id int32) *packet.Writer {
	w := request(opcodes.Recv_CHAR_SELECT)
	w.WriteInt(id)
	w.WriteMapleString(testMACs)
	w.WriteMapleString(testHost)
	return w
}

// logInAndChoose takes an account through a login server up to the character's
// SERVER_IP packet, which it returns, and hangs up as the client does.
func logInAndChoose(t *testing.T, addr, name, password string, characterID int32) []byte {
	t.Helper()
	c := dial(t, addr)
	c.send(passwordRequest(name, password))
	if p := c.receive(); p[0] != byte(opcodes.Send_LOGIN_STATUS) || p[2] != 0 {
		t.Fatalf("login of %s: %x", name, p)
	}
	c.send(charListRequest())
	c.receive()
	c.send(charSelectRequest(characterID))
	p := c.receive()
	if p[0] != byte(opcodes.Send_SERVER_IP) {
		t.Fatalf("choosing character %d: %x", characterID, p)
	}
	_ = c.conn.Close()
	return p
}
