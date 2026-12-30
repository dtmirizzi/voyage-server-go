package channel_test

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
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

func (outsideStore) CharacterID(context.Context, string) (int32, int, error) { return -1, -1, nil }

func (outsideStore) AddReport(context.Context, channel.Report) error { return nil }

func (outsideStore) FameGiven(context.Context, int32, time.Time) ([]channel.Fame, error) {
	return nil, nil
}

func (outsideStore) AddFame(context.Context, int32, int32, time.Time) error { return nil }

func (outsideStore) AddNewYearCard(context.Context, channel.NewYearCard) (int32, error) {
	return 0, nil
}

func (outsideStore) NewYearCard(context.Context, int32) (*channel.NewYearCard, error) {
	return nil, database.ErrNotFound
}

func (outsideStore) AcceptNewYearCard(context.Context, int32, time.Time) error { return nil }

func (outsideStore) Ban(context.Context, string, string) (bool, error) { return false, nil }

func (outsideStore) Block(context.Context, int32, int32, string, time.Time) error { return nil }

func (outsideStore) NameChangeHistory(context.Context, int32, time.Duration) (bool, bool, error) {
	return false, false, nil
}
func (outsideStore) WorldTransferHistory(context.Context, int32, time.Duration) (bool, bool, error) {
	return false, false, nil
}
func (outsideStore) CharNameExists(context.Context, string) (bool, error)          { return false, nil }
func (outsideStore) RecordNameChange(context.Context, int32, string, string) error { return nil }

// Regression test for F-6 in docs/FINDINGS.md: SaveCharacter took an unexported type, so
// this file did not compile.
func TestStoreFromAnotherPackage(t *testing.T) {
	if channel.New(channel.DefaultConfig(), outsideStore{}, nil, nil, &channel.Handoff{}, slog.New(slog.DiscardHandler)) == nil {
		t.Fatal("no server")
	}
}

func (outsideStore) DeleteNote(context.Context, int32) (int32, error)                     { return 0, nil }
func (outsideStore) SendNote(context.Context, string, string, string, int64, int32) error { return nil }

func (outsideStore) MaxCharacterLevel(context.Context, int32) (int, error) { return 0, nil }
