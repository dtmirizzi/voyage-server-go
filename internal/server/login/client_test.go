package login

import (
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const answerWait = 5 * time.Second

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

// receive returns the next packet in hex.
func (c *testClient) receive() string {
	c.t.Helper()
	n, ok := c.ciphers.Recv.ParseHeader([4]byte(c.read(4)))
	if !ok {
		c.t.Fatal("bad header from the server")
	}
	return hex.EncodeToString(c.ciphers.Recv.Decrypt(c.read(n)))
}

func (c *testClient) expect(want string) {
	c.t.Helper()
	if got := c.receive(); got != want {
		c.t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func (c *testClient) expectClosed() {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(answerWait))
	n, err := c.conn.Read(make([]byte, 1))
	var timeout net.Error
	if n != 0 || err == nil || errors.As(err, &timeout) && timeout.Timeout() {
		c.t.Fatalf("the connection is still open (read %d bytes, err %v)", n, err)
	}
}

func (c *testClient) expectSilence() {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	n, err := c.conn.Read(make([]byte, 1))
	var timeout net.Error
	if n != 0 || !errors.As(err, &timeout) || !timeout.Timeout() {
		c.t.Fatalf("expected silence, read %d bytes, err %v", n, err)
	}
}

// Client packets, as the handlers in net/server/handlers/login read them.

func request(op opcodes.RecvOpcode) *packet.Writer {
	w := packet.NewWriter()
	w.WriteShort(int(op))
	return w
}

func requestBytes(op opcodes.RecvOpcode, bytes ...int) *packet.Writer {
	w := request(op)
	for _, b := range bytes {
		w.WriteByteInt(b)
	}
	return w
}

func passwordRequest(name, password string) *packet.Writer {
	w := request(opcodes.Recv_LOGIN_PASSWORD)
	w.WriteMapleString(name)
	w.WriteMapleString(password)
	w.WriteZeroBytes(6)
	w.WriteBytes([]byte{0xAB, 0xCD, 0xEF, 0x12})
	return w
}

func afterLoginRequest(c2, c3 int, pin string) *packet.Writer {
	w := requestBytes(opcodes.Recv_AFTER_LOGIN, c2, c3)
	w.WriteMapleString(pin)
	return w
}

func registerPINRequest(pin string) *packet.Writer {
	w := requestBytes(opcodes.Recv_REGISTER_PIN, 1)
	w.WriteMapleString(pin)
	return w
}

func serverStatusRequest(world int) *packet.Writer {
	w := request(opcodes.Recv_SERVERSTATUS_REQUEST)
	w.WriteShort(world)
	return w
}

const (
	testMACs = "00-11-22-33-44-55, 66-77-88-99-AA-BB"
	testHost = "001122334455_ABCDEF12"
)

func writeMachine(w *packet.Writer, host string) {
	w.WriteMapleString(testMACs)
	w.WriteMapleString(host)
}

func charSelectRequest(id int32, host string) *packet.Writer {
	w := request(opcodes.Recv_CHAR_SELECT)
	w.WriteInt(id)
	writeMachine(w, host)
	return w
}

func charSelectWithPICRequest(pic string, id int32) *packet.Writer {
	w := request(opcodes.Recv_CHAR_SELECT_WITH_PIC)
	w.WriteMapleString(pic)
	w.WriteInt(id)
	writeMachine(w, testHost)
	return w
}

func registerPICRequest(id int32, pic string) *packet.Writer {
	w := requestBytes(opcodes.Recv_REGISTER_PIC, 1)
	w.WriteInt(id)
	writeMachine(w, testHost)
	w.WriteMapleString(pic)
	return w
}

// step sends one packet and takes a number of answers; -1 stands for the server closing
// the connection. A step without a packet opens a new connection instead.
type step struct {
	name    string
	request *packet.Writer
	answers int
}

const closes = -1

func connect(name string) step { return step{name: name} }

// play runs steps and returns every answer as "step name: hex". Too many answers to a
// step show up as wrong answers to the next one, or as noise at the end.
func play(t *testing.T, addr string, steps []step) []string {
	t.Helper()
	var c *testClient
	var got []string
	hangUp := func() {
		if c != nil {
			c.expectSilence()
			_ = c.conn.Close()
			// the server ends the session in its own time, and the next one may use the account
			time.Sleep(200 * time.Millisecond)
		}
	}
	for _, s := range steps {
		if s.request == nil {
			hangUp()
			conn, err := net.Dial("tcp", addr)
			if err != nil {
				t.Fatal(err)
			}
			c = handshake(t, conn)
			continue
		}
		c.send(s.request)
		if s.answers == closes {
			c.expectClosed()
			got = append(got, s.name+": closed")
			c = nil
			continue
		}
		if s.answers == 0 {
			c.expectSilence()
			got = append(got, s.name+": nothing")
		}
		for range s.answers {
			got = append(got, s.name+": "+c.receive())
		}
	}
	hangUp()
	return got
}

func compareLines(t *testing.T, got, want []string) {
	t.Helper()
	for i := range max(len(got), len(want)) {
		g, w := "(none)", "(none)"
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("answer %d\n  got %s\n want %s", i, g, w)
		}
	}
}

func lines(s string) []string {
	return strings.Split(strings.TrimSpace(s), "\n")
}
