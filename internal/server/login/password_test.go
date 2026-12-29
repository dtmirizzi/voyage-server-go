package login

import (
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/database"
)

// fakeBotTokens implements the BotTokens interface for testing.
type fakeBotTokens struct {
	mu   sync.Mutex
	m    map[int32]string // accountID → valid token
	used map[int32]int    // accountID → count of Use calls
}

func newFakeBotTokens() *fakeBotTokens {
	return &fakeBotTokens{
		m:    make(map[int32]string),
		used: make(map[int32]int),
	}
}

func (f *fakeBotTokens) add(accountID int32, token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[accountID] = token
}

func (f *fakeBotTokens) Use(accountID int32, token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.used[accountID]++
	valid, ok := f.m[accountID]
	if !ok {
		return false
	}
	if valid != token {
		return false
	}
	// Consumed on success, like admin.Tokens.Use.
	delete(f.m, accountID)
	return true
}

// botAccount returns a bot account in a seeded store. The name and id are
// chosen so they do not collide with the seeded accounts.
func botAccount(store *fakeStore, name string, id int32) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.accounts[id] = &fakeAccount{
		name: name,
		Account: database.Account{
			ID: id, Password: "", Bot: true, CharacterSlots: 3, AcceptedTOS: true,
		},
	}
}

func TestBotTokenLogin(t *testing.T) {
	store := seededStore()
	botAccount(store, "bot1", 100)

	tokens := newFakeBotTokens()
	tokens.add(100, "valid-token-123")

	cfg := DefaultConfig()
	cfg.BotTokens = tokens

	t.Run("valid token logs in", func(t *testing.T) {
		store2 := seededStore()
		botAccount(store2, "bot1", 100)
		conn, _ := startSession(t, testServer(t, cfg, store2), tcpAddr("127.0.0.1"))
		c := handshake(t, conn)
		c.send(passwordRequest("bot1", "valid-token-123"))
		got := c.receive()
		if len(got) < 8 || got[:8] != "00000000" {
			t.Fatalf("got result code %s, want loginOK (00000000)", got[:8])
		}
		if tokens.used[100] != 1 {
			t.Errorf("Use called %d times, want 1", tokens.used[100])
		}
	})

	t.Run("wrong token rejected", func(t *testing.T) {
		store3 := seededStore()
		botAccount(store3, "bot1", 100)
		conn, _ := startSession(t, testServer(t, cfg, store3), tcpAddr("127.0.0.1"))
		c := handshake(t, conn)
		c.send(passwordRequest("bot1", "wrong-token"))
		c.expect("0000040000000000") // loginWrongPassword
	})

	t.Run("nil BotTokens means bot cannot log in", func(t *testing.T) {
		cfgNil := DefaultConfig()
		cfgNil.BotTokens = nil
		store4 := seededStore()
		botAccount(store4, "bot1", 100)
		conn, _ := startSession(t, testServer(t, cfgNil, store4), tcpAddr("127.0.0.1"))
		c := handshake(t, conn)
		c.send(passwordRequest("bot1", "any-token"))
		c.expect("0000040000000000") // loginWrongPassword
	})

	t.Run("non-bot accounts unaffected", func(t *testing.T) {
		conn, _ := startSession(t, testServer(t, cfg, seededStore()), tcpAddr("127.0.0.1"))
		c := handshake(t, conn)
		c.send(passwordRequest("admin", "parity-test"))
		got := c.receive()
		if len(got) < 8 || got[:8] != "00000000" {
			t.Fatalf("admin got result code %s, want loginOK (00000000)", got[:8])
		}
	})
}

func TestBotTokenConsumedOnce(t *testing.T) {
	store := seededStore()
	botAccount(store, "bot1", 100)

	tokens := newFakeBotTokens()
	tokens.add(100, "single-use-token")

	cfg := DefaultConfig()
	cfg.BotTokens = tokens

	// First login succeeds and consumes the token.
	srv := testServer(t, cfg, store)
	conn1, done1 := startSession(t, srv, tcpAddr("127.0.0.1"))
	c1 := handshake(t, conn1)
	c1.send(passwordRequest("bot1", "single-use-token"))
	got := c1.receive()
	if len(got) < 8 || got[:8] != "00000000" {
		t.Fatalf("got result code %s, want loginOK (00000000)", got[:8])
	}
	// Close the first connection so the account is no longer logged in.
	_ = conn1.Close()
	waitDone(t, done1)

	// Second login with the same token fails (consumed).
	conn2, done2 := startSession(t, srv, tcpAddr("127.0.0.1"))
	c2 := handshake(t, conn2)
	c2.send(passwordRequest("bot1", "single-use-token"))
	c2.expect("0000040000000000") // loginWrongPassword
	_ = conn2.Close()
	waitDone(t, done2)
}
