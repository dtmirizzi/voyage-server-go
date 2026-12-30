package channel

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// miscRecords is what the handlers of the long tail store in a fakeStore.
type miscRecords struct {
	reports []Report
	fame    map[int32][]Fame
	cards   []NewYearCard
	banned  []string
	blocked []int32
}

var characterNames = map[string]int32{"admin": 1, "evan": 200, "spouse": 210, "linked": 201}

func (s *fakeStore) CharacterID(_ context.Context, name string) (id int32, world int, err error) {
	if id, ok := characterNames[strings.ToLower(name)]; ok {
		return id, 0, nil
	}
	return -1, -1, nil
}

func (s *fakeStore) AddReport(_ context.Context, r Report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.misc.reports = append(s.misc.reports, r)
	return nil
}

func (s *fakeStore) FameGiven(_ context.Context, from int32, after time.Time) ([]Fame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.misc.fame[from]), func(f Fame) bool { return !f.At.After(after) }), nil
}

func (s *fakeStore) AddFame(_ context.Context, from, to int32, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.misc.fame == nil {
		s.misc.fame = map[int32][]Fame{}
	}
	s.misc.fame[from] = append(s.misc.fame[from], Fame{to, at})
	return nil
}

func (s *fakeStore) AddNewYearCard(_ context.Context, c NewYearCard) (int32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.ID = int32(len(s.misc.cards)) + 500
	s.misc.cards = append(s.misc.cards, c)
	return c.ID, nil
}

func (s *fakeStore) NewYearCard(_ context.Context, id int32) (*NewYearCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.misc.cards {
		if c.ID == id {
			return &c, nil
		}
	}
	return nil, nil
}

func (s *fakeStore) AcceptNewYearCard(_ context.Context, id int32, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.misc.cards {
		if c := &s.misc.cards[i]; c.ID == id {
			c.Received, c.ReceivedAt = true, at.UnixMilli()
		}
	}
	return nil
}

func (s *fakeStore) Ban(_ context.Context, name, _ string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if characterNames[strings.ToLower(name)] == 0 {
		return false, nil
	}
	s.misc.banned = append(s.misc.banned, name)
	return true, nil
}

func (s *fakeStore) Block(_ context.Context, account, _ int32, _ string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.misc.blocked = append(s.misc.blocked, account)
	return nil
}

func (s *fakeStore) NameChangeHistory(_ context.Context, _ int32, _ time.Duration) (bool, bool, error) {
	return false, false, nil
}
func (s *fakeStore) WorldTransferHistory(_ context.Context, _ int32, _ time.Duration) (bool, bool, error) {
	return false, false, nil
}
func (s *fakeStore) CharNameExists(_ context.Context, _ string) (bool, error) {
	return false, nil
}
func (s *fakeStore) RecordNameChange(_ context.Context, _ int32, _, _ string) error {
	return nil
}

// pkt is a packet in hexadecimal, from its parts in hexadecimal.
func pkt(op opcodes.SendOpcode, parts ...string) string {
	return le16(int(op)) + strings.Join(parts, "")
}

// req makes a request: int32 is an int, int16 a short, int8 a byte.
func req(op opcodes.RecvOpcode, parts ...any) *packet.Writer {
	w := request(op)
	for _, p := range parts {
		switch v := p.(type) {
		case int32:
			w.WriteInt(v)
		case int:
			w.WriteInt(int32(v))
		case int16:
			w.WriteShort(int(v))
		case int8:
			w.WriteByteInt(int(v))
		case int64:
			w.WriteLong(v)
		case string:
			w.WriteMapleString(v)
		case []byte:
			w.WriteBytes(v)
		default:
			panic("what is it?")
		}
	}
	return w
}

const (
	evanID   = "c8000000"
	spouseID = "d2000000"
)

// duo is a server with Evan (20/200) and Spouse (21/210) on map 1.
type duo struct {
	*testServer
	store        *fakeStore
	evan, spouse *testClient
}

func newDuo(t *testing.T, game GameData, m mobMap, change func(*Player)) *duo {
	t.Helper()
	p := &duo{store: storeOn(1, change)}
	p.testServer = startServer(t, p.store, mobMaps{1: m, 2: newMobMap(2)}, game, nil)
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	return p
}

// says has Evan send something, and checks what both of them get.
func (p *duo) says(t *testing.T, w *packet.Writer, evan, spouse []string) {
	t.Helper()
	p.evan.send(w)
	expectHexes(t, "who does it", p.evan, evan...)
	expectHexes(t, "who sees it", p.spouse, spouse...)
}

// miscGame is questGame with items of its own.
func miscGame(t *testing.T, dir, items string) *NPCs {
	t.Helper()
	g := questGame(t, dir)
	n, err := data.Parse([]byte(items), "items")
	if err != nil {
		t.Fatal(err)
	}
	old := g.book.item
	g.book.item = func(id int32) *data.Node {
		if it := n.ChildByPath(strings.TrimSpace(itoa(id))); it != nil {
			return it
		}
		return old(id)
	}
	g.mobs = func() *data.Node { return nil }
	return g
}

func (s *fakeStore) MaxCharacterLevel(_ context.Context, accountID int32) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	best := 0
	for _, load := range s.players {
		if p := load(); p != nil && p.Char.AccountID == accountID && int(p.Char.Level) > best {
			best = int(p.Char.Level)
		}
	}
	return best, nil
}
