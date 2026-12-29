package testclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// fakeServer speaks the exact Voyage/MapleStory v83 wire protocol over an in-memory
// net.Conn or TCP listener for deterministic unit tests.
type fakeServer struct {
	requireKey string
	sendIV     [4]byte
	recvIV     [4]byte
	version    uint16
}

func newFakeServer(requireKey string) *fakeServer {
	return &fakeServer{
		requireKey: requireKey,
		sendIV:     [4]byte{82, 48, 120, 0x33},
		recvIV:     [4]byte{70, 114, 122, 0x77},
		version:    crypto.DefaultVersion,
	}
}

func (f *fakeServer) handshake(conn net.Conn) (*bufio.Reader, *crypto.ClientCiphers, error) {
	r := bufio.NewReader(conn)
	if f.requireKey != "" {
		key, found, err := readTestClientKey(r)
		if err != nil {
			return nil, nil, err
		}
		if !found || string(key) != f.requireKey {
			return nil, nil, errors.New("bad client key")
		}
	}

	hello := buildHelloPacket(f.version, f.sendIV, f.recvIV)
	if err := writeAll(conn, hello); err != nil {
		return nil, nil, err
	}
	if f.requireKey == "" {
		// Mirror Java ClientKeyHandler(required=false): strip an optional key ahead of packets.
		ciphers := crypto.NewClientCiphers(f.sendIV, f.recvIV, f.version)
		return r, ciphers, nil
	}
	return r, crypto.NewClientCiphers(f.sendIV, f.recvIV, f.version), nil
}

func readTestClientKey(r *bufio.Reader) ([]byte, bool, error) {
	for i := range len(ClientKeyMagic) {
		b, err := r.Peek(i + 1)
		if err != nil {
			return nil, false, err
		}
		if b[i] != ClientKeyMagic[i] {
			return nil, false, nil
		}
	}
	head := make([]byte, len(ClientKeyMagic)+2)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, false, err
	}
	key := make([]byte, binary.LittleEndian.Uint16(head[len(ClientKeyMagic):]))
	if _, err := io.ReadFull(r, key); err != nil {
		return nil, false, err
	}
	return key, true, nil
}

func buildHelloPacket(version uint16, sendIV, recvIV [4]byte) []byte {
	w := packet.NewWriter()
	w.WriteShort(0x0E)
	w.WriteShort(int(version))
	w.WriteShort(1)
	w.WriteByteInt('1')
	w.WriteBytes(recvIV[:])
	w.WriteBytes(sendIV[:])
	w.WriteByteInt(8)
	return w.Bytes()
}

func fakeServerRecv(r *bufio.Reader, ciphers *crypto.ClientCiphers, stripOptionalKey bool) (opcodes.RecvOpcode, []byte, error) {
	if stripOptionalKey {
		if _, _, err := readTestClientKey(r); err != nil {
			return 0, nil, err
		}
	}
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	length, ok := ciphers.Recv.ParseHeader(hdr)
	if !ok {
		return 0, nil, crypto.ErrInvalidHeader
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	plain := ciphers.Recv.Decrypt(body)
	if len(plain) < 2 {
		return 0, nil, errors.New("short client packet")
	}
	return opcodes.RecvOpcode(binary.LittleEndian.Uint16(plain[:2])), plain[2:], nil
}

func fakeServerSend(conn net.Conn, ciphers *crypto.ClientCiphers, w *packet.Writer) error {
	return writeAll(conn, ciphers.Send.EncodePacket(w.Bytes()))
}

func TestHandshakeAndFramingWithClientKey(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	defer func() { _ = serverConn.Close() }()

	srv := newFakeServer("secret-test-key-123")
	srvErr := make(chan error, 1)

	go func() {
		defer close(srvErr)
		r, ciphers, err := srv.handshake(serverConn)
		if err != nil {
			srvErr <- err
			return
		}
		for i := range 3 {
			op, payload, err := fakeServerRecv(r, ciphers, false)
			if err != nil {
				srvErr <- err
				return
			}
			if op != opcodes.Recv_GENERAL_CHAT {
				srvErr <- errors.New("unexpected opcode")
				return
			}
			reply := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
			reply.WriteByteInt(i)
			reply.WriteBytes(payload)
			if err := fakeServerSend(serverConn, ciphers, reply); err != nil {
				srvErr <- err
				return
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	client, err := Attach(ctx, clientConn, WithClientKey("secret-test-key-123"), WithTimeout(2*time.Second))
	if err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	h := client.Hello()
	if h.Version != crypto.DefaultVersion || h.Patch != "1" || h.Locale != 8 {
		t.Fatalf("unexpected hello: %+v", h)
	}
	if h.ServerRecvIV != srv.recvIV || h.ServerSendIV != srv.sendIV {
		t.Fatalf("hello IV mismatch: got recv=%x send=%x, want recv=%x send=%x",
			h.ServerRecvIV, h.ServerSendIV, srv.recvIV, srv.sendIV)
	}

	// Send multiple packets (including one larger than the 0x5B0 MapleAES chunk boundary)
	// to confirm IV morphing and multi-chunk encryption/decryption stay in lockstep.
	payloads := [][]byte{
		[]byte("hello world"),
		bytes.Repeat([]byte{0xAB}, 1600),
		{},
	}
	for i, want := range payloads {
		if err := client.Send(opcodes.Recv_GENERAL_CHAT, want); err != nil {
			t.Fatalf("Send[%d] failed: %v", i, err)
		}
		op, got, err := client.Recv()
		if err != nil {
			t.Fatalf("Recv[%d] failed: %v", i, err)
		}
		if op != opcodes.Send_SERVERMESSAGE {
			t.Fatalf("Recv[%d] opcode = %v, want SERVERMESSAGE", i, op)
		}
		if len(got) != 1+len(want) || got[0] != byte(i) || !bytes.Equal(got[1:], want) {
			t.Fatalf("Recv[%d] payload mismatch (len %d vs %d)", i, len(got), 1+len(want))
		}
	}

	if err := <-srvErr; err != nil {
		t.Fatalf("fake server error: %v", err)
	}
}

func TestAutoPongDuringExpect(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	defer func() { _ = serverConn.Close() }()

	srv := newFakeServer("")
	srvErr := make(chan error, 1)

	go func() {
		defer close(srvErr)
		r, ciphers, err := srv.handshake(serverConn)
		if err != nil {
			srvErr <- err
			return
		}
		// Send a PING before answering with SERVERSTATUS.
		if err := fakeServerSend(serverConn, ciphers, packet.NewOpcodeWriter(opcodes.Send_PING)); err != nil {
			srvErr <- err
			return
		}
		op, _, err := fakeServerRecv(r, ciphers, true)
		if err != nil {
			srvErr <- err
			return
		}
		if op != opcodes.Recv_PONG {
			srvErr <- errors.New("expected Recv_PONG")
			return
		}
		status := packet.NewOpcodeWriter(opcodes.Send_SERVERSTATUS)
		status.WriteShort(0)
		if err := fakeServerSend(serverConn, ciphers, status); err != nil {
			srvErr <- err
			return
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	client, err := Attach(ctx, clientConn)
	if err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	op, body, err := client.Expect(ctx, opcodes.Send_SERVERSTATUS)
	if err != nil {
		t.Fatalf("Expect failed: %v", err)
	}
	if op != opcodes.Send_SERVERSTATUS {
		t.Fatalf("got opcode %v, want SERVERSTATUS", op)
	}
	st, err := ParseServerStatus(body)
	if err != nil || st != 0 {
		t.Fatalf("ParseServerStatus = (%d, %v), want (0, nil)", st, err)
	}
	if err := <-srvErr; err != nil {
		t.Fatalf("fake server error: %v", err)
	}
}

func TestScriptedLoginFlowAndCaptureRedaction(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	defer func() { _ = serverConn.Close() }()

	srv := newFakeServer("my-relay-key")
	srvErr := make(chan error, 1)

	go func() {
		defer close(srvErr)
		conn := serverConn
		defer func() { _ = conn.Close() }()

		r, ciphers, err := srv.handshake(conn)
		if err != nil {
			srvErr <- err
			return
		}

		// 1. Expect LOGIN_PASSWORD
		op, payload, err := fakeServerRecv(r, ciphers, false)
		if err != nil {
			srvErr <- err
			return
		}
		if op != opcodes.Recv_LOGIN_PASSWORD {
			srvErr <- errors.New("expected LOGIN_PASSWORD")
			return
		}
		pr := packet.NewReader(payload)
		user := pr.ReadLengthPrefixedString()
		pass := pr.ReadLengthPrefixedString()
		pr.Skip(6)
		hwid := pr.ReadBytes(4)
		if user != "tester" || pass != "super-secret-pw" || !bytes.Equal(hwid, []byte{0xAA, 0xBB, 0xCC, 0xDD}) {
			srvErr <- errors.New("unexpected login credentials or hwid")
			return
		}

		// Reply with authSuccess
		auth := packet.NewOpcodeWriter(opcodes.Send_LOGIN_STATUS)
		auth.WriteInt(0)
		auth.WriteShort(0)
		auth.WriteInt(42)
		auth.WriteByteInt(0)
		auth.WriteBool(true)
		auth.WriteByteInt(0x80)
		auth.WriteByteInt(0)
		auth.WriteMapleString("tester")
		auth.WriteByteInt(0)
		auth.WriteByteInt(0)
		auth.WriteLong(0)
		auth.WriteLong(133700000000000000)
		auth.WriteInt(1)
		auth.WriteByteInt(1) // pin off
		auth.WriteByteInt(2) // pic off
		if err := fakeServerSend(conn, ciphers, auth); err != nil {
			srvErr <- err
			return
		}

		// 2. Expect SERVERLIST_REQUEST
		op, _, err = fakeServerRecv(r, ciphers, false)
		if err != nil || op != opcodes.Recv_SERVERLIST_REQUEST {
			srvErr <- errors.New("expected SERVERLIST_REQUEST")
			return
		}

		w0 := packet.NewOpcodeWriter(opcodes.Send_SERVERLIST)
		w0.WriteByteInt(0)
		w0.WriteMapleString("Scania")
		w0.WriteByteInt(2)
		w0.WriteMapleString("Scania!")
		w0.WriteByteInt(100)
		w0.WriteByteInt(0)
		w0.WriteByteInt(100)
		w0.WriteByteInt(0)
		w0.WriteByteInt(0)
		w0.WriteByteInt(2)
		for ch := 1; ch <= 2; ch++ {
			w0.WriteMapleString("Scania-" + string(rune('0'+ch)))
			w0.WriteInt(int32(ch * 10))
			w0.WriteByteInt(1)
			w0.WriteByteInt(ch - 1)
			w0.WriteBool(false)
		}
		w0.WriteShort(0)
		if err := fakeServerSend(conn, ciphers, w0); err != nil {
			srvErr <- err
			return
		}

		end := packet.NewOpcodeWriter(opcodes.Send_SERVERLIST)
		end.WriteByteInt(0xFF)
		if err := fakeServerSend(conn, ciphers, end); err != nil {
			srvErr <- err
			return
		}

		last := packet.NewOpcodeWriter(opcodes.Send_LAST_CONNECTED_WORLD)
		last.WriteInt(0)
		if err := fakeServerSend(conn, ciphers, last); err != nil {
			srvErr <- err
			return
		}

		rec := packet.NewOpcodeWriter(opcodes.Send_RECOMMENDED_WORLD_MESSAGE)
		rec.WriteByteInt(1)
		rec.WriteInt(0)
		rec.WriteMapleString("Welcome to Scania!")
		if err := fakeServerSend(conn, ciphers, rec); err != nil {
			srvErr <- err
			return
		}

		// 3. Expect SERVERSTATUS_REQUEST
		op, statusPayload, err := fakeServerRecv(r, ciphers, false)
		if err != nil || op != opcodes.Recv_SERVERSTATUS_REQUEST {
			srvErr <- errors.New("expected SERVERSTATUS_REQUEST")
			return
		}
		if packet.NewReader(statusPayload).ReadShort() != 0 {
			srvErr <- errors.New("unexpected world in SERVERSTATUS_REQUEST")
			return
		}
		st := packet.NewOpcodeWriter(opcodes.Send_SERVERSTATUS)
		st.WriteShort(0)
		if err := fakeServerSend(conn, ciphers, st); err != nil {
			srvErr <- err
			return
		}

		// 4. Expect CHARLIST_REQUEST
		op, clPayload, err := fakeServerRecv(r, ciphers, false)
		if err != nil || op != opcodes.Recv_CHARLIST_REQUEST {
			srvErr <- errors.New("expected CHARLIST_REQUEST")
			return
		}
		cr := packet.NewReader(clPayload)
		_ = cr.ReadUnsignedByte()
		world := cr.ReadUnsignedByte()
		ch := cr.ReadUnsignedByte()
		if world != 0 || ch != 0 {
			srvErr <- errors.New("unexpected world/channel in CHARLIST_REQUEST")
			return
		}

		cl := packet.NewOpcodeWriter(opcodes.Send_CHARLIST)
		cl.WriteByteInt(0) // status ok
		cl.WriteByteInt(1) // 1 char
		// CharStats
		cl.WriteInt(1001)
		cl.WriteASCIIString("Hero")
		cl.WriteZeroBytes(13 - len("Hero"))
		cl.WriteByteInt(0) // gender
		cl.WriteByteInt(1) // skin
		cl.WriteInt(20000) // face
		cl.WriteInt(30000) // hair
		for range 3 {
			cl.WriteLong(0)
		}
		cl.WriteByteInt(70)    // level
		cl.WriteShort(111)     // Crusader
		cl.WriteShort(100)     // str
		cl.WriteShort(40)      // dex
		cl.WriteShort(4)       // int
		cl.WriteShort(4)       // luk
		cl.WriteShort(3000)    // hp
		cl.WriteShort(3000)    // maxhp
		cl.WriteShort(400)     // mp
		cl.WriteShort(400)     // maxmp
		cl.WriteShort(5)       // ap
		cl.WriteShort(3)       // sp
		cl.WriteInt(123456)    // exp
		cl.WriteShort(12)      // fame
		cl.WriteInt(0)         // gacha exp
		cl.WriteInt(100000000) // Henesys
		cl.WriteByteInt(0)     // spawn
		cl.WriteInt(0)         // trailing 0
		// CharLook
		cl.WriteByteInt(0)
		cl.WriteByteInt(1)
		cl.WriteInt(20000)
		cl.WriteBool(true)
		cl.WriteInt(30000)
		cl.WriteByteInt(5)
		cl.WriteInt(1040002)
		cl.WriteByteInt(0xFF)
		cl.WriteByteInt(0xFF)
		cl.WriteInt(0)
		for range 3 {
			cl.WriteInt(0)
		}
		// Family + Rank
		cl.WriteBool(false)
		cl.WriteByteInt(1)
		cl.WriteInt(1)
		cl.WriteInt(0)
		cl.WriteInt(1)
		cl.WriteInt(0)
		// Trailing picMode + slots
		cl.WriteByteInt(2)
		cl.WriteInt(3)
		if err := fakeServerSend(conn, ciphers, cl); err != nil {
			srvErr <- err
			return
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cap, res, err := CaptureLoginSession(ctx, CaptureConfig{
		Scenario:  "unit_login_flow",
		Addr:      "in-memory:8484",
		Username:  "tester",
		Password:  "super-secret-pw",
		ClientKey: "my-relay-key",
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return clientConn, nil
		},
		Flow: LoginFlowOptions{
			HWID:    [4]byte{0xAA, 0xBB, 0xCC, 0xDD},
			HasHWID: true,
			World:   0,
			Channel: 0,
		},
	})
	if err != nil {
		t.Fatalf("CaptureLoginSession failed: %v", err)
	}
	if err := <-srvErr; err != nil {
		t.Fatalf("fake server error: %v", err)
	}

	if res.Login == nil || !res.Login.OK || res.Login.Auth.AccountID != 42 || res.Login.Auth.AccountName != "tester" {
		t.Fatalf("unexpected login result: %+v", res.Login)
	}
	if len(res.ServerList.Worlds) != 1 || res.ServerList.Worlds[0].Name != "Scania" || len(res.ServerList.Worlds[0].Channels) != 2 {
		t.Fatalf("unexpected server list: %+v", res.ServerList)
	}
	if res.ServerStatus == nil || *res.ServerStatus != 0 {
		t.Fatalf("unexpected server status: %v", res.ServerStatus)
	}
	if res.CharList == nil || len(res.CharList.Characters) != 1 {
		t.Fatalf("unexpected char list: %+v", res.CharList)
	}
	chr := res.CharList.Characters[0]
	if chr.Stats.Name != "Hero" || chr.Stats.Level != 70 || chr.Stats.MapID != 100000000 || chr.Look.Equips[5] != 1040002 {
		t.Fatalf("unexpected char entry: %+v", chr)
	}

	// Verify capture contains every exchange in exact wire order and redacted the password.
	wantOrder := []struct {
		dir  Direction
		name string
	}{
		{DirClientToServer, "LOGIN_PASSWORD"},
		{DirServerToClient, "LOGIN_STATUS"},
		{DirClientToServer, "SERVERLIST_REQUEST"},
		{DirServerToClient, "SERVERLIST"},
		{DirServerToClient, "SERVERLIST"},
		{DirServerToClient, "LAST_CONNECTED_WORLD"},
		{DirServerToClient, "RECOMMENDED_WORLD_MESSAGE"},
		{DirClientToServer, "SERVERSTATUS_REQUEST"},
		{DirServerToClient, "SERVERSTATUS"},
		{DirClientToServer, "CHARLIST_REQUEST"},
		{DirServerToClient, "CHARLIST"},
	}
	if len(cap.Exchanges) != len(wantOrder) {
		t.Fatalf("expected %d exchanges, got %d", len(wantOrder), len(cap.Exchanges))
	}
	for i, w := range wantOrder {
		ex := cap.Exchanges[i]
		if ex.Seq != i || ex.Direction != w.dir || ex.OpcodeName != w.name {
			t.Fatalf("exchange[%d] = {%d %s %s}, want {%d %s %s}", i, ex.Seq, ex.Direction, ex.OpcodeName, i, w.dir, w.name)
		}
	}
	first := cap.Exchanges[0]
	if !first.Redacted {
		t.Fatalf("expected first exchange LOGIN_PASSWORD to be redacted")
	}
	rawFirst, err := hex.DecodeString(first.PayloadHex)
	if err != nil {
		t.Fatalf("decode first payload: %v", err)
	}
	if strings.Contains(string(rawFirst), "super-secret-pw") {
		t.Fatalf("password leaked into capture!")
	}
	if !strings.Contains(string(rawFirst), "REDACTED") {
		t.Fatalf("expected REDACTED marker in LOGIN_PASSWORD payload")
	}

	// Round-trip capture JSON to disk.
	outPath := filepath.Join(t.TempDir(), "capture.json")
	if err := WriteCapture(outPath, cap); err != nil {
		t.Fatalf("WriteCapture: %v", err)
	}
	loaded, err := ReadCapture(outPath)
	if err != nil {
		t.Fatalf("ReadCapture: %v", err)
	}
	if len(loaded.Exchanges) != len(cap.Exchanges) || loaded.Hello.Version != 83 {
		t.Fatalf("loaded capture mismatch: %+v", loaded)
	}
}

func TestRecvContextCancellation(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	defer func() { _ = serverConn.Close() }()

	srv := newFakeServer("")
	go func() {
		_, _, _ = srv.handshake(serverConn)
		// Intentionally never send another packet.
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	client, err := Attach(ctx, clientConn)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer func() { _ = client.Close() }()

	recvCtx, recvCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer recvCancel()

	_, _, err = client.RecvContext(recvCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RecvContext err = %v, want context.DeadlineExceeded", err)
	}
}

func TestInvalidHeaderAndClosedClient(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer func() { _ = clientConn.Close() }()
	defer func() { _ = serverConn.Close() }()

	srv := newFakeServer("")
	go func() {
		_, _, err := srv.handshake(serverConn)
		if err != nil {
			return
		}
		// Write a garbage 4-byte header that does not match serverSendIV + version.
		_, _ = serverConn.Write([]byte{0xDE, 0xAD, 0xBE, 0xEF})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	client, err := Attach(ctx, clientConn)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}

	_, _, err = client.Recv()
	if !errors.Is(err, crypto.ErrInvalidHeader) {
		t.Fatalf("Recv err = %v, want crypto.ErrInvalidHeader", err)
	}

	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := client.Send(opcodes.Recv_PONG, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Send after Close = %v, want ErrClosed", err)
	}
	if _, _, err := client.Recv(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Recv after Close = %v, want ErrClosed", err)
	}
}

func TestParseLoginFailures(t *testing.T) {
	// Wrong password (reason 4)
	w := packet.NewWriter()
	w.WriteByteInt(4)
	w.WriteByteInt(0)
	w.WriteInt(0)
	st, err := ParseLoginStatus(w.Bytes())
	if err != nil || st.OK || st.Reason != 4 {
		t.Fatalf("wrong password parse = (%+v, %v)", st, err)
	}

	// Banned (reason 2)
	wb := packet.NewWriter()
	wb.WriteByteInt(2)
	wb.WriteByteInt(0)
	wb.WriteInt(0)
	wb.WriteByteInt(1)
	wb.WriteLong(150842304000000000)
	stb, err := ParseLoginStatus(wb.Bytes())
	if err != nil || stb.OK || stb.Reason != 2 || stb.BanReason != 1 || stb.BanUntil != 150842304000000000 {
		t.Fatalf("ban parse = (%+v, %v)", stb, err)
	}
}

func TestCommittedGoldenCapturesParse(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("captures", "*.json"))
	if err != nil {
		t.Fatalf("glob captures: %v", err)
	}
	if len(matches) == 0 {
		t.Skip("no committed golden captures found yet")
	}
	for _, path := range matches {
		t.Run(filepath.Base(path), func(t *testing.T) {
			cap, err := ReadCapture(path)
			if err != nil {
				t.Fatalf("ReadCapture: %v", err)
			}
			if cap.Hello.Version != crypto.DefaultVersion {
				t.Fatalf("hello version = %d, want %d", cap.Hello.Version, crypto.DefaultVersion)
			}
			if len(cap.Exchanges) == 0 {
				t.Fatalf("capture has no exchanges")
			}
			for _, ex := range cap.Exchanges {
				raw, err := hex.DecodeString(ex.PayloadHex)
				if err != nil {
					t.Fatalf("seq %d invalid hex: %v", ex.Seq, err)
				}
				if len(raw) != ex.PayloadLen {
					t.Fatalf("seq %d payload_len=%d != decoded len %d", ex.Seq, ex.PayloadLen, len(raw))
				}
				if ex.Direction == DirClientToServer && opcodes.RecvOpcode(ex.Opcode) == opcodes.Recv_LOGIN_PASSWORD {
					if !ex.Redacted {
						t.Fatalf("seq %d LOGIN_PASSWORD must be redacted", ex.Seq)
					}
					continue
				}
				if ex.Direction != DirServerToClient {
					continue
				}
				switch opcodes.SendOpcode(ex.Opcode) {
				case opcodes.Send_LOGIN_STATUS:
					st, err := ParseLoginStatus(raw)
					if err != nil || !st.OK {
						t.Fatalf("seq %d ParseLoginStatus = (%+v, %v)", ex.Seq, st, err)
					}
				case opcodes.Send_SERVERLIST:
					if _, _, err := ParseServerListEntry(raw); err != nil {
						t.Fatalf("seq %d ParseServerListEntry: %v", ex.Seq, err)
					}
				case opcodes.Send_LAST_CONNECTED_WORLD:
					if _, err := ParseLastConnectedWorld(raw); err != nil {
						t.Fatalf("seq %d ParseLastConnectedWorld: %v", ex.Seq, err)
					}
				case opcodes.Send_RECOMMENDED_WORLD_MESSAGE:
					if _, err := ParseRecommendedWorlds(raw); err != nil {
						t.Fatalf("seq %d ParseRecommendedWorlds: %v", ex.Seq, err)
					}
				case opcodes.Send_SERVERSTATUS:
					if _, err := ParseServerStatus(raw); err != nil {
						t.Fatalf("seq %d ParseServerStatus: %v", ex.Seq, err)
					}
				case opcodes.Send_CHARLIST:
					if _, err := ParseCharList(raw); err != nil {
						t.Fatalf("seq %d ParseCharList: %v", ex.Seq, err)
					}
				}
			}
		})
	}
}

// TestLiveJavaCapture runs a full scripted login -> serverlist -> serverstatus -> charlist
// session against the live Java server and validates the exchange.
//
// Gated on VOYAGE_ADMIN_PASSWORD. Set VOYAGE_WRITE_CAPTURE=<path> to write/refresh
// the golden capture JSON file on disk.
func TestLiveJavaCapture(t *testing.T) {
	password := os.Getenv(EnvAdminPassword)
	if password == "" {
		t.Skipf("skipping live Java capture: %s is unset", EnvAdminPassword)
	}

	addr := os.Getenv(EnvLoginAddr)
	if addr == "" {
		addr = DefaultLoginAddr
	}
	clientKey := os.Getenv(EnvClientKey)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cap, res, err := CaptureLoginSession(ctx, CaptureConfig{
		Scenario:    "admin_login_to_charlist",
		Addr:        addr,
		Username:    DefaultAdminAccount,
		Password:    password,
		ClientKey:   clientKey,
		DialTimeout: 5 * time.Second,
		IOTimeout:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("CaptureLoginSession against %s failed: %v", addr, err)
	}

	if res.Hello.Version != crypto.DefaultVersion {
		t.Errorf("hello version = %d, want %d", res.Hello.Version, crypto.DefaultVersion)
	}
	if res.Login == nil || !res.Login.OK || res.Login.Auth == nil {
		t.Fatalf("login did not succeed: %+v", res.Login)
	}
	if res.Login.Auth.AccountName != DefaultAdminAccount {
		t.Errorf("account name = %q, want %q", res.Login.Auth.AccountName, DefaultAdminAccount)
	}
	if res.ServerList == nil || len(res.ServerList.Worlds) == 0 {
		t.Fatalf("expected at least 1 world in server list, got %+v", res.ServerList)
	}
	if res.CharList == nil || res.CharList.Full {
		t.Fatalf("expected char list response, got %+v", res.CharList)
	}

	// Ensure no exchange leaks the password.
	for _, ex := range cap.Exchanges {
		raw, err := hex.DecodeString(ex.PayloadHex)
		if err != nil {
			t.Fatalf("invalid hex in exchange %d: %v", ex.Seq, err)
		}
		if strings.Contains(string(raw), password) {
			t.Fatalf("exchange %d (%s) leaked password!", ex.Seq, ex.OpcodeName)
		}
	}

	if outPath := os.Getenv("VOYAGE_WRITE_CAPTURE"); outPath != "" {
		if err := WriteCapture(outPath, cap); err != nil {
			t.Fatalf("WriteCapture(%s): %v", outPath, err)
		}
		t.Logf("wrote golden capture (%d exchanges) to %s", len(cap.Exchanges), outPath)
	}

	t.Logf("live capture OK: hello=v%d patch=%q worlds=%d chars=%d exchanges=%d total=%.1fms",
		res.Hello.Version, res.Hello.Patch, len(res.ServerList.Worlds), len(res.CharList.Characters),
		len(cap.Exchanges), cap.TotalDurationMs)
}
