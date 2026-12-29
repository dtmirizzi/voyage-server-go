package admin

import (
	"crypto/rand"
	"sync"
	"time"
)

// Port of BotApi.java's token store: one live token per bot account, good for
// 60 seconds and for one login. A new token replaces the old.

const (
	// TokenMS is BotApi.java TOKEN_MS.
	TokenMS = 60_000
	// TokenLength is BotApi.java TOKEN_LENGTH.
	TokenLength = 12
	// tokenChars is BotApi.java TOKEN_CHARS.
	tokenChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

type tokenEntry struct {
	digest [32]byte
	until  time.Time
}

// Tokens holds the live bot login tokens.  Safe for concurrent use.
type Tokens struct {
	mu sync.Mutex
	m  map[int32]tokenEntry
}

// NewTokens makes an empty token store.
func NewTokens() *Tokens { return &Tokens{m: make(map[int32]tokenEntry)} }

// Mint makes a new token for the account, replacing any earlier one, and returns
// the token and when it runs out (epoch ms, as the Java API returns).
func (t *Tokens) Mint(accountID int32) (string, int64) {
	var raw [TokenLength]byte
	// rejection-free index: len(tokenChars) == 62 <= 64
	for i := range raw {
		for {
			var b [1]byte
			_, _ = rand.Read(b[:])
			if b[0] < 248 {
				raw[i] = tokenChars[int(b[0])%len(tokenChars)]
				break
			}
		}
	}
	tok := string(raw[:])
	until := time.Now().Add(TokenMS * time.Millisecond)
	t.mu.Lock()
	now := time.Now()
	for id, e := range t.m {
		if now.After(e.until) {
			delete(t.m, id)
		}
	}
	t.m[accountID] = tokenEntry{digest: digestHex(tok), until: until}
	t.mu.Unlock()
	return tok, until.UnixMilli()
}

// Use reports whether the given token is the account's live token. A valid token
// is used up (removed) on success. Port of BotApi.useToken.
func (t *Tokens) Use(accountID int32, given string) bool {
	if t == nil || given == "" {
		return false
	}
	want := digestHex(given)
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.m[accountID]
	if !ok || time.Now().After(e.until) {
		delete(t.m, accountID)
		return false
	}
	if !equalDigest(e.digest, want) {
		return false
	}
	delete(t.m, accountID)
	return true
}
