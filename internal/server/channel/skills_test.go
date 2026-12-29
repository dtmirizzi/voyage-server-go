package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The skills of the tests, whose data is read from the real files.
const (
	nimbleFeet = 1002
	ironBody   = 1001003
	rage       = 1101006
	haste      = 4101004
	magicGuard = 2001002
)

// The packets, spelled out from tools/PacketCreator.java giveBuff and cancelBuff.
const (
	noFirstMask = "0000000000000000"
	speedJump   = "0000000080010000"
	hasteTime   = 200 * time.Second
)

func give(mask string, moves bool, fields ...string) string {
	s := "2000" + noFirstMask + mask
	for _, f := range fields {
		s += f
	}
	s += "0000" + "0000"
	if moves {
		s += "00"
	}
	return s
}

func buffField(value int, source int32, length time.Duration) string {
	return le16(value) + le32(source) + le32(int32(length.Milliseconds()))
}

func specialMove(skill int32, level int8) *packet.Writer {
	return req(opcodes.Recv_SPECIAL_MOVE, int32(0), skill, level, int16(0))
}

// caster is Evan, who knows the skills of the tests, with the Spouse looking on.
type caster struct {
	*testServer
	evan, spouse *testClient
	alarms       *alarms
}

func newCaster(t *testing.T) caster {
	t.Helper()
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	c := caster{alarms: &alarms{}}
	store := newFakeStore()
	store.players[200] = func() *Player {
		p := seedEvan()
		p.Cooldowns = nil
		p.Char.HP, p.Char.MP = 500, 500
		p.Char.Skills.Change(nimbleFeet, character.Skill{Level: 3, Expiration: -1})
		for _, id := range []int32{ironBody, rage, haste, magicGuard} {
			p.Char.Skills.Change(id, character.Skill{Level: 20, Expiration: -1})
		}
		return p
	}
	c.testServer = startServer(t, store, testMaps, assets, func(srv *Server) { srv.after = c.alarms.after })
	c.evan, _ = c.enter(t, 20, 200)
	c.spouse, _ = c.enter(t, 21, 210)
	c.evan.receiveAll(quietPeriod)
	c.spouse.receiveAll(quietPeriod)
	return c
}

// castPools is STAT_CHANGED of HP and MP, which every cast sends.
func castPools(mp int) string { return stats("01", le32(0x1400), le16(500)+le16(mp)) }

func shownUse(skill int32, level int) string {
	return "c600" + "c8000000" + "01" + le32(skill) + "78" + le8(level) // a level 120 character
}

func TestHaste(t *testing.T) {
	c := newCaster(t)
	cast := give(speedJump, true, buffField(40, haste, hasteTime), buffField(20, haste, hasteTime))

	c.evan.send(specialMove(haste, 20))
	expectHexes(t, "haste", c.evan, castPools(470), cast)
	expectHexes(t, "seen", c.spouse, shownUse(haste, 20))
	// a level the character does not have is not answered
	c.evan.send(specialMove(haste, 19))
	c.evan.expectSilence()

	// Cast again, the first one's time no longer ends it.
	c.evan.send(specialMove(haste, 20))
	expectHexes(t, "again", c.evan, castPools(440), cast)
	c.spouse.receiveAll(quietPeriod)
	if n := c.alarms.ring(hasteTime); n != 2 {
		t.Fatalf("%d alarms", n)
	}
	expectHexes(t, "expiry", c.evan, "2100"+noFirstMask+speedJump+"01")
	expectHexes(t, "expiry seen", c.spouse, pkt(opcodes.Send_CANCEL_FOREIGN_BUFF, "c8000000", noFirstMask, speedJump))
}

func TestCooldownBlocks(t *testing.T) {
	c := newCaster(t)
	cooling := "ea00" + le32(nimbleFeet) + le16(60)
	buffed := give("0000000080000000", true, buffField(20, nimbleFeet, 12*time.Second))

	c.evan.send(specialMove(nimbleFeet, 3))
	expectHexes(t, "nimble feet", c.evan, cooling, castPools(490), buffed)
	c.evan.send(specialMove(nimbleFeet, 3))
	c.evan.expectSilence()
	c.evan.send(req(opcodes.Recv_CANCEL_BUFF, int32(nimbleFeet)))
	expectHexes(t, "canceled", c.evan, "2100"+noFirstMask+"0000000080000000"+"01")
	c.evan.send(specialMove(nimbleFeet, 3)) // canceling does not end the cooldown
	c.evan.expectSilence()

	c.alarms.ring(time.Minute)
	expectHexes(t, "over", c.evan, "ea00"+le32(nimbleFeet)+"0000")
	c.evan.send(specialMove(nimbleFeet, 3))
	expectHexes(t, "again", c.evan, cooling, castPools(480), buffed)
}

// Of two buffs of a stat the higher one counts, and the other one comes back after it.
func TestBuffsStack(t *testing.T) {
	c := newCaster(t)
	const wdef, watkWdef = "0000000002000000", "0000000003000000"
	iron := give(wdef, false, buffField(40, ironBody, 5*time.Minute))

	c.evan.send(specialMove(ironBody, 20))
	expectHexes(t, "iron body", c.evan, castPools(485), iron)
	// Rage lowers the defense, so Iron Body's still counts, and is said again.
	c.evan.send(specialMove(rage, 20))
	expectHexes(t, "rage", c.evan, castPools(465),
		give(watkWdef, false, buffField(12, rage, 160*time.Second), buffField(-12, rage, 160*time.Second)), iron)
	// Without Iron Body, Rage's counts, and nothing is gone.
	c.evan.send(req(opcodes.Recv_CANCEL_BUFF, int32(ironBody)))
	expectHexes(t, "without iron body", c.evan,
		give(watkWdef, false, buffField(12, rage, 160*time.Second), buffField(-12, rage, 160*time.Second)))
}

func TestMagicGuard(t *testing.T) {
	c := newCaster(t)
	const mask = "0000000000020000"
	c.evan.send(specialMove(magicGuard, 20))
	expectHexes(t, "magic guard", c.evan, castPools(488), give(mask, false, buffField(80, magicGuard, 10*time.Minute)))

	// Of 100 damage from the map, 80 go to MP.
	c.evan.send(req(opcodes.Recv_TAKE_DAMAGE, int32(0), int8(-3), int8(0), int32(100)))
	expectHexes(t, "hit", c.evan, stats("01", le32(0x1400), le16(480)+le16(408)))

	// Death ends it, before anything else.
	c.evan.send(req(opcodes.Recv_TAKE_DAMAGE, int32(0), int8(-3), int8(0), int32(30000)))
	got, _ := c.evan.receiveAll(quietPeriod)
	if want := "2100" + noFirstMask + mask; len(got) < 2 || hexes(got)[1] != want {
		t.Errorf("got %v, want %s second", hexes(got), want)
	}
}

func TestCooldownsAreSaved(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	t.Cleanup(func() {
		if _, err := db.sql.Exec("DELETE FROM cooldowns WHERE charid = ?", id); err != nil {
			t.Error(err)
		}
	})
	p, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	p.Cooldowns = []Cooldown{{SkillID: nimbleFeet, Start: time.Now().UnixMilli(), Length: time.Hour.Milliseconds()}}
	query, args := character.UpdateCharacterSQL(p.Char)
	u := characterUpdate{id: id, query: query, args: args, progress: copyProgress(p)}
	for range 2 { // the second one replaces the first
		if err := db.SaveProgress(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	back, err := db.Player(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Cooldowns; len(got) != 1 || got[0].SkillID != nimbleFeet ||
		got[0].Length <= 59*time.Minute.Milliseconds() || got[0].Length > time.Hour.Milliseconds() {
		t.Errorf("cooldowns %+v", got)
	}
}
