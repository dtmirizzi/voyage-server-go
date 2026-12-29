// Package testclient implements a synthetic Voyage/MapleStory v83 protocol
// client, scripted login flows, and golden session capture.
//
// Each Client owns a single TCP connection with independent send/recv locks,
// context-aware deadlines, and optional packet observation hooks so it can
// serve both parity capture and load-generation workloads.
package testclient

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	// ClientKeyMagic is the ASCII preamble sent ahead of game traffic when
	// AUTHENTICATED_CLIENT is enabled on the server.
	// Matches net/netty/ClientKeyHandler.java:MAGIC and Voyage-Client/server.js.
	ClientKeyMagic = "VOYAGEKEY"

	// DefaultDialTimeout bounds TCP dialing when the caller's context has no shorter deadline.
	DefaultDialTimeout = 5 * time.Second
	// DefaultHandshakeTimeout bounds the client-key + server-hello exchange.
	DefaultHandshakeTimeout = 5 * time.Second
	// DefaultReadTimeout bounds individual Recv calls when no context deadline is shorter.
	DefaultReadTimeout = 10 * time.Second
	// DefaultWriteTimeout bounds individual Send calls when no context deadline is shorter.
	DefaultWriteTimeout = 10 * time.Second

	// MaxPacketPayload is the largest payload (excluding the 2-byte opcode) that fits
	// inside the MapleStory v83 16-bit packet length header.
	MaxPacketPayload = 0xFFFF - 2

	minHelloBodyLen = 2 + 2 + 4 + 4 + 1
	maxHelloBodyLen = 1024
)

var (
	// ErrClosed is returned when sending or receiving on a closed Client.
	ErrClosed = errors.New("testclient: connection closed")
	// ErrPayloadTooLarge is returned when opcode + payload exceeds 65535 bytes.
	ErrPayloadTooLarge = errors.New("testclient: packet payload exceeds 65533 bytes")
	// ErrShortPacket is returned when a decrypted server packet has fewer than 2 bytes.
	ErrShortPacket = errors.New("testclient: server packet shorter than 2-byte opcode")
	// ErrInvalidHello is returned when the server hello frame is malformed.
	ErrInvalidHello = errors.New("testclient: invalid server hello packet")
)

// Direction identifies which way a packet traveled on the wire.
type Direction string

const (
	// DirClientToServer marks packets sent from client to server.
	DirClientToServer Direction = "C->S"
	// DirServerToClient marks packets received by the client from the server.
	DirServerToClient Direction = "S->C"
)

// Hello holds the parsed unencrypted handshake packet sent by the server.
// Port of tools/PacketCreator.java:getHello and Voyage-Client/src/net/connection.js.
type Hello struct {
	Version      uint16
	Patch        string
	ServerRecvIV [4]byte // First IV on the wire; used as the client's Send IV.
	ServerSendIV [4]byte // Second IV on the wire; used as the client's Recv IV.
	Locale       uint8
}

// PacketEvent describes a single sent or received decrypted packet for observers.
type PacketEvent struct {
	Direction  Direction
	Opcode     uint16
	OpcodeName string
	Payload    []byte
	Timestamp  time.Time
	Duration   time.Duration
}

// Observer receives a PacketEvent after each successful Send or Recv.
type Observer func(PacketEvent)

type options struct {
	clientKey        string
	forceClientKey   bool
	dialTimeout      time.Duration
	handshakeTimeout time.Duration
	readTimeout      time.Duration
	writeTimeout     time.Duration
	autoPong         bool
	observer         Observer
	dialContext      func(ctx context.Context, network, addr string) (net.Conn, error)
}

func defaultOptions() options {
	return options{
		dialTimeout:      DefaultDialTimeout,
		handshakeTimeout: DefaultHandshakeTimeout,
		readTimeout:      DefaultReadTimeout,
		writeTimeout:     DefaultWriteTimeout,
		autoPong:         true,
	}
}

// Option configures a Client created by Dial or Attach.
type Option func(*options)

// WithClientKey configures the Voyage client key sent before reading the server hello.
// When key is empty, no key preamble is sent (matching Voyage-Client/server.js).
func WithClientKey(key string) Option {
	return func(o *options) {
		o.clientKey = key
	}
}

// WithForceClientKey sends a Voyage client key preamble even if key is empty.
func WithForceClientKey(key string) Option {
	return func(o *options) {
		o.clientKey = key
		o.forceClientKey = true
	}
}

// WithDialTimeout sets the TCP dial timeout. Zero disables the default dial timeout.
func WithDialTimeout(d time.Duration) Option {
	return func(o *options) {
		o.dialTimeout = d
	}
}

// WithHandshakeTimeout sets the timeout for the client-key + hello handshake.
func WithHandshakeTimeout(d time.Duration) Option {
	return func(o *options) {
		o.handshakeTimeout = d
	}
}

// WithReadTimeout sets the default read timeout for Recv calls. Zero disables it.
func WithReadTimeout(d time.Duration) Option {
	return func(o *options) {
		o.readTimeout = d
	}
}

// WithWriteTimeout sets the default write timeout for Send calls. Zero disables it.
func WithWriteTimeout(d time.Duration) Option {
	return func(o *options) {
		o.writeTimeout = d
	}
}

// WithTimeout sets dial, handshake, read, and write timeouts together.
func WithTimeout(d time.Duration) Option {
	return func(o *options) {
		o.dialTimeout = d
		o.handshakeTimeout = d
		o.readTimeout = d
		o.writeTimeout = d
	}
}

// WithAutoPong controls whether Expect automatically responds to Send_PING with Recv_PONG.
// Enabled by default.
func WithAutoPong(enabled bool) Option {
	return func(o *options) {
		o.autoPong = enabled
	}
}

// WithObserver registers a callback invoked after every Send and Recv.
func WithObserver(fn Observer) Option {
	return func(o *options) {
		o.observer = fn
	}
}

// WithDialContext overrides the underlying network dialer used by Dial.
func WithDialContext(fn func(ctx context.Context, network, addr string) (net.Conn, error)) Option {
	return func(o *options) {
		o.dialContext = fn
	}
}

// EncodeClientKey encodes the Voyage client key preamble:
// "VOYAGEKEY" + uint16LE(len(key)) + UTF-8 key bytes.
func EncodeClientKey(key string) ([]byte, error) {
	if len(key) > 0xFFFF {
		return nil, fmt.Errorf("testclient: client key length %d exceeds 65535", len(key))
	}
	out := make([]byte, len(ClientKeyMagic)+2+len(key))
	copy(out, ClientKeyMagic)
	binary.LittleEndian.PutUint16(out[len(ClientKeyMagic):], uint16(len(key)))
	copy(out[len(ClientKeyMagic)+2:], key)
	return out, nil
}

// Client represents one encrypted MapleStory v83 / Voyage protocol connection.
type Client struct {
	conn    net.Conn
	r       *bufio.Reader
	ciphers *crypto.ClientCiphers
	hello   Hello
	opts    options

	sendMu    sync.Mutex
	recvMu    sync.Mutex
	closeOnce sync.Once
	closeErr  error
	closed    atomic.Bool
}

// Dial connects to addr over TCP and completes the Voyage handshake.
func Dial(ctx context.Context, addr string, opts ...Option) (*Client, error) {
	cfg := defaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	dialFn := cfg.dialContext
	if dialFn == nil {
		dialer := &net.Dialer{Timeout: cfg.dialTimeout}
		dialFn = dialer.DialContext
	}
	conn, err := dialFn(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("testclient: dial %s: %w", addr, err)
	}
	c, err := attachWithOptions(ctx, conn, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// Attach performs the Voyage handshake over an existing net.Conn (e.g. net.Pipe in tests).
// On error, Attach does not close conn; the caller retains ownership.
func Attach(ctx context.Context, conn net.Conn, opts ...Option) (*Client, error) {
	cfg := defaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return attachWithOptions(ctx, conn, cfg)
}

func attachWithOptions(ctx context.Context, conn net.Conn, cfg options) (*Client, error) {
	c := &Client{
		conn: conn,
		r:    bufio.NewReader(conn),
		opts: cfg,
	}
	if err := c.handshake(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) handshake(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	cleanup, ctxErr := armDeadline(ctx, c.opts.handshakeTimeout, c.conn.SetDeadline)
	defer cleanup()

	if c.opts.clientKey != "" || c.opts.forceClientKey {
		preamble, err := EncodeClientKey(c.opts.clientKey)
		if err != nil {
			return err
		}
		if err := writeAll(c.conn, preamble); err != nil {
			if cerr := ctxErr(err); cerr != nil {
				return cerr
			}
			return fmt.Errorf("testclient: write client key: %w", err)
		}
	}

	var lenBuf [2]byte
	if _, err := io.ReadFull(c.r, lenBuf[:]); err != nil {
		if cerr := ctxErr(err); cerr != nil {
			return cerr
		}
		return fmt.Errorf("testclient: read hello length: %w", err)
	}
	bodyLen := int(binary.LittleEndian.Uint16(lenBuf[:]))
	if bodyLen < minHelloBodyLen || bodyLen > maxHelloBodyLen {
		return fmt.Errorf("%w: unexpected length %d", ErrInvalidHello, bodyLen)
	}

	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(c.r, body); err != nil {
		if cerr := ctxErr(err); cerr != nil {
			return cerr
		}
		return fmt.Errorf("testclient: read hello body: %w", err)
	}

	hello, err := parseHello(body)
	if err != nil {
		return err
	}
	c.hello = hello
	c.ciphers = crypto.NewPeerCiphers(hello.ServerSendIV, hello.ServerRecvIV, hello.Version)
	return nil
}

func parseHello(body []byte) (h Hello, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(body)
	h.Version = uint16(r.ReadShort())
	h.Patch = r.ReadLengthPrefixedString()
	copy(h.ServerRecvIV[:], r.ReadBytes(4))
	copy(h.ServerSendIV[:], r.ReadBytes(4))
	h.Locale = r.ReadUnsignedByte()
	return h, nil
}

// Hello returns the handshake metadata received from the server.
func (c *Client) Hello() Hello {
	return c.hello
}

// RemoteAddr returns the remote network address of the underlying connection.
func (c *Client) RemoteAddr() net.Addr {
	return c.conn.RemoteAddr()
}

// LocalAddr returns the local network address of the underlying connection.
func (c *Client) LocalAddr() net.Addr {
	return c.conn.LocalAddr()
}

// Send frames, encrypts, and writes a client-to-server packet using the
// client's configured write timeout.
func (c *Client) Send(opcode opcodes.RecvOpcode, payload []byte) error {
	return c.SendContext(context.Background(), opcode, payload)
}

// SendContext frames, encrypts, and writes a client-to-server packet,
// honoring ctx cancellation and deadlines.
func (c *Client) SendContext(ctx context.Context, opcode opcodes.RecvOpcode, payload []byte) error {
	if c.closed.Load() {
		return ErrClosed
	}
	if len(payload) > MaxPacketPayload {
		return ErrPayloadTooLarge
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	plain := make([]byte, 2+len(payload))
	binary.LittleEndian.PutUint16(plain[:2], uint16(opcode))
	copy(plain[2:], payload)

	start := time.Now()

	c.sendMu.Lock()
	if c.closed.Load() {
		c.sendMu.Unlock()
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		c.sendMu.Unlock()
		return err
	}

	cleanup, ctxErr := armDeadline(ctx, c.opts.writeTimeout, c.conn.SetWriteDeadline)
	frame := c.ciphers.Send.EncodePacket(plain)
	err := writeAll(c.conn, frame)
	cleanup()
	c.sendMu.Unlock()

	if err != nil {
		if cerr := ctxErr(err); cerr != nil {
			return cerr
		}
		if c.closed.Load() {
			return ErrClosed
		}
		return fmt.Errorf("testclient: send %s: %w", opcode, err)
	}

	if c.opts.observer != nil {
		c.opts.observer(PacketEvent{
			Direction:  DirClientToServer,
			Opcode:     uint16(opcode),
			OpcodeName: opcode.String(),
			Payload:    slices.Clone(payload),
			Timestamp:  start,
			Duration:   time.Since(start),
		})
	}
	return nil
}

// Recv reads, validates, and decrypts the next server-to-client packet using
// the client's configured read timeout.
func (c *Client) Recv() (opcodes.SendOpcode, []byte, error) {
	return c.RecvContext(context.Background())
}

// RecvContext reads, validates, and decrypts the next server-to-client packet,
// honoring ctx cancellation and deadlines.
func (c *Client) RecvContext(ctx context.Context) (opcodes.SendOpcode, []byte, error) {
	if c.closed.Load() {
		return 0, nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}

	start := time.Now()

	c.recvMu.Lock()
	if c.closed.Load() {
		c.recvMu.Unlock()
		return 0, nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		c.recvMu.Unlock()
		return 0, nil, err
	}

	cleanup, ctxErr := armDeadline(ctx, c.opts.readTimeout, c.conn.SetReadDeadline)

	var hdr [4]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		cleanup()
		c.recvMu.Unlock()
		if cerr := ctxErr(err); cerr != nil {
			return 0, nil, cerr
		}
		if c.closed.Load() {
			return 0, nil, ErrClosed
		}
		return 0, nil, fmt.Errorf("testclient: read header: %w", err)
	}

	length, ok := c.ciphers.Recv.ParseHeader(hdr)
	if !ok {
		cleanup()
		c.recvMu.Unlock()
		return 0, nil, crypto.ErrInvalidHeader
	}

	body := make([]byte, length)
	if _, err := io.ReadFull(c.r, body); err != nil {
		cleanup()
		c.recvMu.Unlock()
		if cerr := ctxErr(err); cerr != nil {
			return 0, nil, cerr
		}
		if c.closed.Load() {
			return 0, nil, ErrClosed
		}
		return 0, nil, fmt.Errorf("testclient: read body (%d bytes): %w", length, err)
	}

	plain := c.ciphers.Recv.Decrypt(body)
	cleanup()
	c.recvMu.Unlock()

	if len(plain) < 2 {
		return 0, nil, fmt.Errorf("%w: got %d bytes", ErrShortPacket, len(plain))
	}
	op := opcodes.SendOpcode(binary.LittleEndian.Uint16(plain[:2]))
	payload := slices.Clone(plain[2:])

	if c.opts.observer != nil {
		c.opts.observer(PacketEvent{
			Direction:  DirServerToClient,
			Opcode:     uint16(op),
			OpcodeName: op.String(),
			Payload:    slices.Clone(payload),
			Timestamp:  start,
			Duration:   time.Since(start),
		})
	}
	return op, payload, nil
}

// Expect waits for the next server packet whose opcode is in want.
// If AutoPong is enabled and Send_PING arrives (while not requested in want),
// Expect automatically replies with Recv_PONG and keeps waiting.
// Any other unexpected opcode returns an error.
func (c *Client) Expect(ctx context.Context, want ...opcodes.SendOpcode) (opcodes.SendOpcode, []byte, error) {
	for {
		op, payload, err := c.RecvContext(ctx)
		if err != nil {
			return 0, nil, err
		}
		if slices.Contains(want, op) {
			return op, payload, nil
		}
		if op == opcodes.Send_PING && c.opts.autoPong {
			if err := c.SendContext(ctx, opcodes.Recv_PONG, nil); err != nil {
				return 0, nil, fmt.Errorf("testclient: auto-pong: %w", err)
			}
			continue
		}
		return op, payload, fmt.Errorf("testclient: unexpected opcode %s (0x%04X), wanted %v", op, uint16(op), want)
	}
}

// Close cleanly closes the underlying TCP connection. Safe to call multiple times.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		c.closeErr = c.conn.Close()
	})
	return c.closeErr
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func armDeadline(ctx context.Context, timeout time.Duration, set func(time.Time) error) (cleanup func(), ctxErr func(error) error) {
	var deadline time.Time
	ctxWinsDeadline := false
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	if d, ok := ctx.Deadline(); ok && (deadline.IsZero() || d.Before(deadline)) {
		deadline = d
		ctxWinsDeadline = true
	}
	_ = set(deadline)

	var fired atomic.Bool
	var done chan struct{}
	var stop func() bool
	if ctx.Done() != nil {
		done = make(chan struct{})
		stop = context.AfterFunc(ctx, func() {
			fired.Store(true)
			_ = set(time.Unix(1, 0))
			close(done)
		})
	}
	cleanup = func() {
		if stop != nil && !stop() {
			<-done
		}
		_ = set(time.Time{})
	}
	ctxErr = func(ioErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if fired.Load() {
			if err := ctx.Err(); err != nil {
				return err
			}
			return context.Canceled
		}
		if ctxWinsDeadline {
			var ne net.Error
			if errors.As(ioErr, &ne) && ne.Timeout() {
				return context.DeadlineExceeded
			}
		}
		return nil
	}
	return cleanup, ctxErr
}
