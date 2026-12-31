package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

// Server is one of the two implementations under test.
type Server struct {
	Name     string
	Login    string
	Channels []string
	DB       *DB
}

type Pkt struct {
	Op   uint16
	Body []byte
}

type conn struct {
	c    *testclient.Client
	ch   chan Pkt
	done chan struct{}
	mu   sync.Mutex
}

func dial(addr string) (*conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, err := testclient.Dial(ctx, addr, testclient.WithReadTimeout(0))
	if err != nil {
		return nil, err
	}
	k := &conn{c: c, ch: make(chan Pkt, 8192), done: make(chan struct{})}
	go func() {
		defer close(k.done)
		for {
			op, body, err := c.Recv()
			if err != nil {
				return
			}
			if op == opcodes.Send_PING {
				_ = c.Send(opcodes.Recv_PONG, nil)
				continue
			}
			select {
			case k.ch <- Pkt{uint16(op), body}:
			default:
				return // flooding
			}
		}
	}()
	return k, nil
}

func (k *conn) closed() bool {
	select {
	case <-k.done:
		return true
	default:
		return false
	}
}

// drain collects packets until the line is quiet.
func (k *conn) drain(first, quiet, max time.Duration) []Pkt {
	var out []Pkt
	end := time.After(max)
	wait := first
	for {
		select {
		case p := <-k.ch:
			out = append(out, p)
			if !ambient(p) {
				wait = quiet
			}
		case <-time.After(wait):
			return out
		case <-end:
			return out
		case <-k.done:
			for {
				select {
				case p := <-k.ch:
					out = append(out, p)
				default:
					return out
				}
			}
		}
	}
}

// Step is what one client action produced.
type Step struct {
	Label  string
	Pkts   []Pkt
	Closed bool
}

// Session is one player on one server.
type Session struct {
	S      *Server
	F      *Fixture
	login  *conn
	ch     *conn
	Steps  []Step
	OIDs   map[int32]string // object id -> canonical label
	byKind map[string]int32 // "npc:9010000" -> first oid seen
	oidSeq map[string]int
	Err    error
}

func newSession(s *Server, f *Fixture) *Session {
	return &Session{S: s, F: f, OIDs: map[int32]string{}, byKind: map[string]int32{}, oidSeq: map[string]int{}}
}

func (s *Session) label(oid int32, kind string) {
	if oid == 0 {
		return
	}
	if _, ok := s.byKind[kind]; !ok {
		s.byKind[kind] = oid
	}
	if _, ok := s.OIDs[oid]; ok {
		return
	}
	s.oidSeq[kind]++
	s.OIDs[oid] = fmt.Sprintf("%s#%d", kind, s.oidSeq[kind])
}

func i32(b []byte, at int) int32 {
	if at+4 > len(b) {
		return 0
	}
	return int32(binary.LittleEndian.Uint32(b[at:]))
}

func (s *Session) learn(p Pkt) {
	b := p.Body
	switch opcodes.SendOpcode(p.Op) {
	case opcodes.Send_SPAWN_NPC:
		s.label(i32(b, 0), fmt.Sprintf("npc:%d", i32(b, 4)))
		s.byKind[fmt.Sprintf("npc:%d", i32(b, 4))] = i32(b, 0) // the latest one
	case opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER:
		s.label(i32(b, 1), fmt.Sprintf("npc:%d", i32(b, 5)))
	case opcodes.Send_SPAWN_MONSTER:
		s.label(i32(b, 0), fmt.Sprintf("mob:%d", i32(b, 5)))
		s.byKind[fmt.Sprintf("mob:%d", i32(b, 5))] = i32(b, 0)
	case opcodes.Send_SPAWN_MONSTER_CONTROL:
		if len(b) > 9 {
			s.label(i32(b, 1), fmt.Sprintf("mob:%d", i32(b, 6)))
		}
	case opcodes.Send_DROP_ITEM_FROM_MAPOBJECT:
		s.label(i32(b, 1), "drop")
		s.byKind["drop"] = i32(b, 1)
	case opcodes.Send_REACTOR_SPAWN:
		s.label(i32(b, 0), fmt.Sprintf("reactor:%d", i32(b, 4)))
	}
}

// OID is the object id this server gave something, 0 if it never showed it.
func (s *Session) OID(kind string) int32 { return s.byKind[kind] }

func (s *Session) record(label string, k *conn, first, quiet time.Duration) Step {
	pk := k.drain(first, quiet, 5*time.Second)
	for _, p := range pk {
		s.learn(p)
	}
	st := Step{Label: label, Pkts: pk, Closed: k.closed()}
	s.Steps = append(s.Steps, st)
	return st
}

const (
	firstWait = 400 * time.Millisecond
	quietWait = 120 * time.Millisecond
)

// Send sends on the channel connection (or the login one before it) and records the answer.
func (s *Session) Send(label string, op opcodes.RecvOpcode, payload []byte) Step {
	k := s.ch
	if k == nil {
		k = s.login
	}
	if s.Err != nil || k == nil {
		return Step{}
	}
	if k.closed() {
		s.Steps = append(s.Steps, Step{Label: label, Closed: true})
		return Step{Closed: true}
	}
	if err := k.c.Send(op, payload); err != nil {
		s.Steps = append(s.Steps, Step{Label: label, Closed: true})
		return Step{Closed: true}
	}
	return s.record(label, k, firstWait, quietWait)
}

func w() *packet.Writer { return packet.NewWriter() }

// Chat says something, which is also how commands are given.
func (s *Session) Chat(label, text string) Step {
	p := w()
	p.WriteMapleString(text)
	p.WriteByteInt(0)
	return s.Send(label, opcodes.Recv_GENERAL_CHAT, p.Bytes())
}

func (s *Session) Sleep(d time.Duration) { time.Sleep(d) }

// OpenLogin dials the login server.
func (s *Session) OpenLogin() {
	k, err := dial(s.S.Login)
	if err != nil {
		s.Err = fmt.Errorf("login dial: %w", err)
		return
	}
	s.login = k
}

// EnterWorld runs the login sequence and joins the channel. With record, every answer is a step.
func (s *Session) EnterWorld(record bool) {
	s.OpenLogin()
	if s.Err != nil {
		return
	}
	n := len(s.Steps)
	s.Send("login", opcodes.Recv_LOGIN_PASSWORD,
		testclient.BuildLoginPasswordPayload(s.F.Account, fixturePassword, s.F.hwid()))
	s.Send("serverlist", opcodes.Recv_SERVERLIST_REQUEST, nil)
	s.Send("charlist", opcodes.Recv_CHARLIST_REQUEST, testclient.BuildCharListPayload(0, uint8(s.F.Channel)))
	st := s.Send("select", opcodes.Recv_CHAR_SELECT,
		testclient.BuildCharSelectPayload(s.F.CharID, s.F.macs(), s.F.host()))
	ok := false
	for _, p := range st.Pkts {
		if opcodes.SendOpcode(p.Op) == opcodes.Send_SERVER_IP {
			ok = true
		}
	}
	if !ok {
		s.Err = fmt.Errorf("no server ip")
		return
	}
	s.login.c.Close()
	k, err := dial(s.S.Channels[s.F.Channel])
	if err != nil {
		s.Err = fmt.Errorf("channel dial: %w", err)
		return
	}
	s.ch = k
	if err := k.c.Send(opcodes.Recv_PLAYER_LOGGEDIN, testclient.BuildPlayerLoggedInPayload(s.F.CharID)); err != nil {
		s.Err = err
		return
	}
	s.record("enter", k, 3*time.Second, 300*time.Millisecond)
	if !record {
		s.Steps = s.Steps[:n]
	}
}

// Close logs out, waits for the save.
func (s *Session) Close() {
	for _, k := range []*conn{s.ch, s.login} {
		if k != nil {
			k.c.Close()
			<-k.done
		}
	}
	s.S.DB.waitLoggedOut(s.F.AccountID)
}
