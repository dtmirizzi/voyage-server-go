package testclient

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

const (
	// DefaultLoginAddr is the live Java login server address on localhost.
	DefaultLoginAddr = "127.0.0.1:8484"
	// DefaultAdminAccount is the built-in admin account name on Voyage-Server.
	DefaultAdminAccount = "admin"
	// EnvAdminPassword is the environment variable supplying the admin password.
	EnvAdminPassword = "VOYAGE_ADMIN_PASSWORD"
	// EnvLoginAddr optionally overrides the login server address for live captures.
	EnvLoginAddr = "VOYAGE_LOGIN_ADDR"
	// EnvClientKey optionally supplies the Voyage client key for live captures.
	EnvClientKey = "VOYAGE_CLIENT_KEY"
)

// CaptureHello records the unencrypted server hello packet in a golden capture.
type CaptureHello struct {
	Version         uint16 `json:"version"`
	Patch           string `json:"patch"`
	Locale          uint8  `json:"locale"`
	ServerRecvIVHex string `json:"server_recv_iv_hex"`
	ServerSendIVHex string `json:"server_send_iv_hex"`
}

// CaptureExchange records one decrypted packet exchanged during a session.
type CaptureExchange struct {
	Seq        int       `json:"seq"`
	Direction  Direction `json:"direction"`
	Opcode     uint16    `json:"opcode"`
	OpcodeHex  string    `json:"opcode_hex"`
	OpcodeName string    `json:"opcode_name"`
	PayloadHex string    `json:"payload_hex"`
	PayloadLen int       `json:"payload_len"`
	ElapsedMs  float64   `json:"elapsed_ms"`
	DurationMs float64   `json:"duration_ms"`
	Redacted   bool      `json:"redacted,omitempty"`
}

// SessionCapture is the JSON schema written to testclient/captures/*.json.
type SessionCapture struct {
	Scenario        string            `json:"scenario"`
	CapturedAt      time.Time         `json:"captured_at"`
	ServerAddr      string            `json:"server_addr"`
	Account         string            `json:"account"`
	Hello           CaptureHello      `json:"hello"`
	Exchanges       []CaptureExchange `json:"exchanges"`
	TotalDurationMs float64           `json:"total_duration_ms"`
}

// Recorder captures every PacketEvent emitted by a Client in order.
type Recorder struct {
	mu            sync.Mutex
	startedAt     time.Time
	redactSecrets bool
	exchanges     []CaptureExchange
}

// NewRecorder creates a Recorder that redacts credentials (such as passwords in
// Recv_LOGIN_PASSWORD) before storing payloads.
func NewRecorder() *Recorder {
	return &Recorder{
		startedAt:     time.Now().UTC(),
		redactSecrets: true,
	}
}

// Observer returns a Client Observer callback that appends events to this Recorder.
func (r *Recorder) Observer() Observer {
	return func(ev PacketEvent) {
		payload := ev.Payload
		redacted := false
		if r.redactSecrets && ev.Direction == DirClientToServer && opcodes.RecvOpcode(ev.Opcode) == opcodes.Recv_LOGIN_PASSWORD {
			payload = redactLoginPasswordPayload(payload)
			redacted = true
		}

		r.mu.Lock()
		defer r.mu.Unlock()
		seq := len(r.exchanges)
		elapsed := ev.Timestamp.Sub(r.startedAt)
		if elapsed < 0 {
			elapsed = 0
		}
		r.exchanges = append(r.exchanges, CaptureExchange{
			Seq:        seq,
			Direction:  ev.Direction,
			Opcode:     ev.Opcode,
			OpcodeHex:  fmt.Sprintf("0x%04X", ev.Opcode),
			OpcodeName: ev.OpcodeName,
			PayloadHex: hex.EncodeToString(payload),
			PayloadLen: len(payload),
			ElapsedMs:  roundMs(elapsed),
			DurationMs: roundMs(ev.Duration),
			Redacted:   redacted,
		})
	}
}

// Snapshot builds a SessionCapture from the exchanges recorded so far.
func (r *Recorder) Snapshot(scenario, serverAddr, account string, hello Hello) *SessionCapture {
	r.mu.Lock()
	exchanges := make([]CaptureExchange, len(r.exchanges))
	copy(exchanges, r.exchanges)
	started := r.startedAt
	r.mu.Unlock()

	return &SessionCapture{
		Scenario:   scenario,
		CapturedAt: started,
		ServerAddr: serverAddr,
		Account:    account,
		Hello: CaptureHello{
			Version:         hello.Version,
			Patch:           hello.Patch,
			Locale:          hello.Locale,
			ServerRecvIVHex: hex.EncodeToString(hello.ServerRecvIV[:]),
			ServerSendIVHex: hex.EncodeToString(hello.ServerSendIV[:]),
		},
		Exchanges:       exchanges,
		TotalDurationMs: roundMs(time.Since(started)),
	}
}

// CaptureConfig configures CaptureLoginSession.
type CaptureConfig struct {
	Scenario    string
	Addr        string
	Username    string
	Password    string
	ClientKey   string
	Flow        LoginFlowOptions
	DialTimeout time.Duration
	IOTimeout   time.Duration
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

// CaptureLoginSession connects to a login server, executes LoginPassword ->
// ServerList -> (optional ServerStatus) -> CharList, disconnects cleanly,
// and returns the recorded SessionCapture alongside the parsed responses.
func CaptureLoginSession(ctx context.Context, cfg CaptureConfig) (*SessionCapture, *LoginSessionResult, error) {
	if cfg.Addr == "" {
		cfg.Addr = DefaultLoginAddr
	}
	if cfg.Scenario == "" {
		cfg.Scenario = "login_to_charlist"
	}

	rec := NewRecorder()
	opts := []Option{
		WithObserver(rec.Observer()),
	}
	if cfg.ClientKey != "" {
		opts = append(opts, WithClientKey(cfg.ClientKey))
	}
	if cfg.DialTimeout > 0 {
		opts = append(opts, WithDialTimeout(cfg.DialTimeout))
	}
	if cfg.IOTimeout > 0 {
		opts = append(opts, WithReadTimeout(cfg.IOTimeout), WithWriteTimeout(cfg.IOTimeout))
	}
	if cfg.DialContext != nil {
		opts = append(opts, WithDialContext(cfg.DialContext))
	}

	client, err := Dial(ctx, cfg.Addr, opts...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = client.Close() }()

	result, err := client.RunLoginFlow(ctx, cfg.Username, cfg.Password, cfg.Flow)
	closeErr := client.Close()
	cap := rec.Snapshot(cfg.Scenario, cfg.Addr, cfg.Username, client.Hello())
	if err != nil {
		return cap, result, err
	}
	if closeErr != nil {
		return cap, result, fmt.Errorf("testclient: close after capture: %w", closeErr)
	}
	return cap, result, nil
}

// WriteCapture persists a SessionCapture as indented JSON, creating parent
// directories if necessary.
func WriteCapture(path string, cap *SessionCapture) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("testclient: create capture dir: %w", err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cap); err != nil {
		return fmt.Errorf("testclient: marshal capture: %w", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("testclient: write capture %s: %w", path, err)
	}
	return nil
}

// ReadCapture loads a previously saved SessionCapture JSON file.
func ReadCapture(path string) (*SessionCapture, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("testclient: read capture %s: %w", path, err)
	}
	var cap SessionCapture
	if err := json.Unmarshal(data, &cap); err != nil {
		return nil, fmt.Errorf("testclient: unmarshal capture %s: %w", path, err)
	}
	return &cap, nil
}

// redactLoginPasswordPayload replaces the password maple-string in a
// Recv_LOGIN_PASSWORD payload with "REDACTED" so captures never persist secrets.
func redactLoginPasswordPayload(payload []byte) []byte {
	var err error
	out := func() []byte {
		defer packet.Recover(&err)
		r := packet.NewReader(payload)
		user := r.ReadLengthPrefixedString()
		_ = r.ReadLengthPrefixedString()
		rest := r.Bytes()

		w := packet.NewWriter()
		w.WriteMapleString(user)
		w.WriteMapleString("REDACTED")
		w.WriteBytes(rest)
		return w.Bytes()
	}()
	if err != nil {
		// Malformed payload: do not risk leaking raw credential bytes.
		return []byte{}
	}
	return out
}

func roundMs(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000.0
}
