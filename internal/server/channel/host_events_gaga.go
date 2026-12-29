package channel

// How often a character has finished the quest to rescue Gaga, which the client is not
// told. Port of server/events/RescueGaga.java, and of the eventstats of client/Character.java.
//
// Java reads it with the character and writes it on saving; here it is kept in the database
// as it happens.

import (
	"context"
	"database/sql"
	"errors"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

var (
	_ script.GagaRescuer = (*npcTalk)(nil)
	_ script.GagaRescuer = (*eventPlayer)(nil)
	_ gagaStore          = (*DB)(nil)
)

// gagaStore keeps the count.
type gagaStore interface {
	RescuedGaga(ctx context.Context, character int32) (int32, error)
	AddRescuedGaga(ctx context.Context, character int32) error
}

// RescuedGaga is how often the character has, 0 for never.
func (db *DB) RescuedGaga(ctx context.Context, character int32) (n int32, err error) {
	err = db.sql.QueryRowContext(ctx, "SELECT info FROM eventstats WHERE characterid = ? AND name = 'rescueGaga'", character).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// AddRescuedGaga counts one more.
func (db *DB) AddRescuedGaga(ctx context.Context, character int32) error {
	_, err := db.sql.ExecContext(ctx,
		"INSERT INTO eventstats (characterid, name, info) VALUES (?, 'rescueGaga', 1) ON DUPLICATE KEY UPDATE info = info + 1", character)
	return err
}

// gagas is the store of the count, which a channel without a database lacks.
func (t *npcTalk) gagas() gagaStore {
	if store, ok := t.s.srv.store.(gagaStore); ok {
		return store
	}
	panic("this method is not ported yet")
}

// RescuedGaga is RescueGaga.java getCompleted.
func (t *npcTalk) RescuedGaga() int32 {
	n, err := t.gagas().RescuedGaga(context.Background(), t.s.player.Char.ID)
	if err != nil {
		panic(err)
	}
	return n
}

// RescueGagaAgain is complete.
func (t *npcTalk) RescueGagaAgain() {
	if err := t.gagas().AddRescuedGaga(context.Background(), t.s.player.Char.ID); err != nil {
		panic(err)
	}
}

// RescuedGaga asks the player's session.
func (e *eventPlayer) RescuedGaga() (n int32) {
	e.do(func(t *npcTalk) { n = t.RescuedGaga() })
	return n
}

// RescueGagaAgain counts in the player's session.
func (e *eventPlayer) RescueGagaAgain() { e.do((*npcTalk).RescueGagaAgain) }
