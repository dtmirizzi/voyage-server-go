package channel_test

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/database"
	"github.com/dtmirizzi/voyage-go/server/channel"
)

// outsideStore implements channel.Store without anything unexported.
type outsideStore struct{}

var _ channel.Store = outsideStore{}

func (outsideStore) AccountLoginState(context.Context, int32) (database.LoginState, sql.NullTime, error) {
	return database.NotLoggedIn, sql.NullTime{}, nil
}

func (outsideStore) SetLoginState(context.Context, int32, database.LoginState, time.Time) error {
	return nil
}

func (outsideStore) ClearLoginState(context.Context, int32) error { return nil }

func (outsideStore) Player(context.Context, int32) (*channel.Player, error) {
	return nil, database.ErrNotFound
}

func (outsideStore) Notes(context.Context, string) ([]channel.Note, error) { return nil, nil }

func (outsideStore) TakeParcelNotice(context.Context, int32) (arrived, quick bool, err error) {
	return false, false, nil
}

func (outsideStore) SetLastLogout(context.Context, int32, time.Time) error { return nil }

func (outsideStore) SaveCharacter(_ context.Context, u channel.CharacterUpdate) error {
	_ = u.CharacterID()
	_, _ = u.Statement()
	return nil
}

func (outsideStore) SaveProgress(context.Context, channel.CharacterUpdate) error { return nil }

// Regression test for F-6 in docs/FINDINGS.md: SaveCharacter took an unexported type, so
// this file did not compile.
func TestStoreFromAnotherPackage(t *testing.T) {
	if channel.New(channel.DefaultConfig(), outsideStore{}, nil, nil, &channel.Handoff{}, slog.New(slog.DiscardHandler)) == nil {
		t.Fatal("no server")
	}
}
