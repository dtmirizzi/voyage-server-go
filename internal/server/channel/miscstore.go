package channel

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// MiscStore is what the small handlers need of the database, a part of Store.
type MiscStore interface {
	// CharacterID returns the id and the world of the character with a name, or -1 for
	// both if there is none.
	CharacterID(ctx context.Context, name string) (id int32, world int, err error)

	AddReport(ctx context.Context, r Report) error

	// FameGiven returns the fame that a character gave after a time.
	FameGiven(ctx context.Context, from int32, after time.Time) ([]Fame, error)
	AddFame(ctx context.Context, from, to int32, at time.Time) error

	// AddNewYearCard stores a card and returns its id.
	AddNewYearCard(ctx context.Context, c NewYearCard) (int32, error)
	// NewYearCard returns a card, or nil if there is none with that id.
	NewYearCard(ctx context.Context, id int32) (*NewYearCard, error)
	AcceptNewYearCard(ctx context.Context, id int32, at time.Time) error

	// MaxCharacterLevel returns the highest level among an account's characters, 0 for none.
	// Port of scripting/portal/PortalPlayerInteraction.java hasLevel30Character.
	MaxCharacterLevel(ctx context.Context, accountID int32) (int, error)

	// Ban bans the account of the character with a name for good, and returns whether there
	// is one.
	Ban(ctx context.Context, name, reason string) (bool, error)
	// Block bans an account until a time. kind is what the client shows as the reason.
	Block(ctx context.Context, account int32, kind int32, reason string, until time.Time) error

	// NameChangeHistory returns whether a character has a pending or recent name change
	// request (within the cooldown).  Port of the namechanges table query in
	// TransferNameHandler.java.
	NameChangeHistory(ctx context.Context, charID int32, cooldown time.Duration) (pending, recent bool, err error)
	// WorldTransferHistory returns whether a character has a pending or recent world
	// transfer request.  Port of the worldtransfers table.
	WorldTransferHistory(ctx context.Context, charID int32, cooldown time.Duration) (pending, recent bool, err error)
	// CharNameExists returns true when a character with the given name already exists.
	CharNameExists(ctx context.Context, name string) (bool, error)
	// RecordNameChange inserts a pending name-change row.
	RecordNameChange(ctx context.Context, charID int32, oldName, newName string) error
}

func (d *DB) exec(ctx context.Context, what, query string, args ...any) (id int64, err error) {
	res, err := d.sql.ExecContext(ctx, query, args...)
	if err == nil {
		id, err = res.LastInsertId()
	}
	if err != nil {
		return 0, fmt.Errorf("channel: %s: %w", what, err)
	}
	return id, nil
}

// CharacterID is the port of client/Character.java getIdByName, and of getReceiverId in
// net/server/channel/handlers/NewYearCardHandler.java, which takes % and _ for wildcards.
func (d *DB) CharacterID(ctx context.Context, name string) (id int32, world int, err error) {
	ok, err := d.one(ctx, []any{&id, &world}, "SELECT id, world FROM characters WHERE name = ?", name)
	if err != nil {
		return -1, -1, fmt.Errorf("channel: find character: %w", err)
	}
	if !ok {
		return -1, -1, nil
	}
	return id, world, nil
}

// AddReport is the port of addReport in net/server/channel/handlers/ReportHandler.java.
func (d *DB) AddReport(ctx context.Context, r Report) error {
	_, err := d.exec(ctx, "store report",
		"INSERT INTO reports (reporttime, reporterid, victimid, reason, chatlog, description) VALUES (?, ?, ?, ?, ?, ?)",
		r.At, r.Reporter, r.Victim, r.Reason, r.Chatlog, r.Description)
	return err
}

// FameGiven is the port of the famelog part of client/Character.java loadCharFromDB.
func (d *DB) FameGiven(ctx context.Context, from int32, after time.Time) (given []Fame, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var f Fame
		err := row.Scan(&f.To, &f.At)
		given = append(given, f)
		return err
	}, "SELECT characterid_to, `when` FROM famelog WHERE characterid = ? AND `when` > ?", from, after)
	if err != nil {
		return nil, fmt.Errorf("channel: load fame given: %w", err)
	}
	return given, nil
}

// AddFame is the port of client/Character.java hasGivenFame.
func (d *DB) AddFame(ctx context.Context, from, to int32, at time.Time) error {
	_, err := d.exec(ctx, "store fame", "INSERT INTO famelog (characterid, characterid_to, `when`) VALUES (?, ?, ?)", from, to, at)
	return err
}

// AddNewYearCard is the port of client/newyear/NewYearCardRecord.java saveNewYearCard.
func (d *DB) AddNewYearCard(ctx context.Context, c NewYearCard) (int32, error) {
	id, err := d.exec(ctx, "store new year card", "INSERT INTO newyear (senderid, sendername, receiverid, receivername, message, "+
		"senderdiscard, receiverdiscard, received, timesent, timereceived) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		c.SenderID, c.SenderName, c.ReceiverID, c.ReceiverName, c.Message,
		c.SenderDiscarded, c.ReceiverDiscarded, c.Received, c.SentAt, c.ReceivedAt)
	return int32(id), err
}

// NewYearCard is the port of client/newyear/NewYearCardRecord.java loadNewYearCard.
func (d *DB) NewYearCard(ctx context.Context, id int32) (*NewYearCard, error) {
	c := &NewYearCard{ID: id}
	ok, err := d.one(ctx, []any{&c.SenderID, &c.SenderName, &c.ReceiverID, &c.ReceiverName, &c.Message,
		&c.SenderDiscarded, &c.ReceiverDiscarded, &c.Received, &c.SentAt, &c.ReceivedAt},
		"SELECT senderid, sendername, receiverid, receivername, message, senderdiscard, receiverdiscard, received, "+
			"timesent, timereceived FROM newyear WHERE id = ?", id)
	if err != nil {
		return nil, fmt.Errorf("channel: load new year card %d: %w", id, err)
	}
	if !ok {
		return nil, nil
	}
	return c, nil
}

// AcceptNewYearCard is the port of client/newyear/NewYearCardRecord.java updateNewYearCard.
func (d *DB) AcceptNewYearCard(ctx context.Context, id int32, at time.Time) error {
	_, err := d.exec(ctx, "accept new year card", "UPDATE newyear SET received = 1, timereceived = ? WHERE id = ?", at.UnixMilli(), id)
	return err
}

// Ban is the port of client/Character.java ban(String, String, false), without bans of
// addresses.
func (d *DB) Ban(ctx context.Context, name, reason string) (bool, error) {
	var account int32
	ok, err := d.one(ctx, []any{&account}, "SELECT accountid FROM characters WHERE name = ?", name)
	if err != nil {
		return false, fmt.Errorf("channel: ban: %w", err)
	}
	if !ok {
		return false, nil
	}
	_, err = d.exec(ctx, "ban", "UPDATE accounts SET banned = 1, banreason = ? WHERE id = ?", reason, account)
	return err == nil, err
}

// Block is the port of client/Character.java block.
func (d *DB) Block(ctx context.Context, account, kind int32, reason string, until time.Time) error {
	_, err := d.exec(ctx, "block", "UPDATE accounts SET banreason = ?, tempban = ?, greason = ? WHERE id = ?", reason, until, kind, account)
	return err
}

// MaxCharacterLevel returns the highest level of an account's characters, 0 if it has none.
// Port of scripting/portal/PortalPlayerInteraction.java hasLevel30Character.
func (d *DB) MaxCharacterLevel(ctx context.Context, accountID int32) (int, error) {
	var level sql.NullInt64
	if err := d.sql.QueryRowContext(ctx, "SELECT MAX(`level`) FROM characters WHERE accountid = ?", accountID).Scan(&level); err != nil {
		return 0, err
	}
	return int(level.Int64), nil
}
