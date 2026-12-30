package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// inGuildHQ is Evan, with the money for a guild, and Spouse in the Guild Headquarters.
func inGuildHQ(t *testing.T, change func(*Player)) *duo {
	t.Helper()
	p := &duo{store: storeOn(guildHQMap, func(p *Player) {
		p.Char.Meso, p.Char.GuildID, p.Char.Level = 20_000_000, 0, 30
		if change != nil {
			change(p)
		}
	})}
	p.testServer = startServer(t, p.store, mobMaps{guildHQMap: newMobMap(guildHQMap)}, fakeData{}, nil)
	p.evan, _ = p.enter(t, 20, 200)
	p.spouse, _ = p.enter(t, 21, 210)
	p.evan.receiveAll(quietPeriod)
	return p
}

func duoGuild(p *duo, id int32) (guild int32, rank int8) {
	hub := p.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	gid := hub.guildByChar[id]
	if g := hub.guilds[gid]; g != nil {
		for _, m := range g.members {
			if m.id == id {
				return gid, m.guildRank
			}
		}
	}
	return 0, 0
}

func TestGuildCreationWithCofounder(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	p.evan.send(req(opcodes.Recv_GUILD_OPERATION, int8(2), "Founders"))
	// GuildPackets.createGuildMessage asks Spouse.
	contains(t, received(p.spouse), mapleString("Founders"), "Spouse is asked")
	if gid, _ := duoGuild(p, 200); gid != 0 {
		t.Fatal("founded before anyone agreed")
	}
	p.spouse.send(req(opcodes.Recv_GUILD_OPERATION, int8(0x1E), 200, int8(1)))
	waitFor(t, func() bool { gid, _ := duoGuild(p, 210); return gid != 0 })
	g1, r1 := duoGuild(p, 200)
	g2, r2 := duoGuild(p, 210)
	if g1 == 0 || g1 != g2 || r1 != 1 || r2 != 2 {
		t.Errorf("guilds %d/%d ranks %d/%d, want one guild, ranks 1 and 2", g1, g2, r1, r2)
	}
	contains(t, received(p.spouse), mapleString("You have successfully cofounded a Guild."), "Spouse")
	if meso := onSession(t, p.testServer, 200, func(s *session) int32 { return s.player.Char.Meso }); meso != 18_500_000 {
		t.Errorf("%d mesos left", meso)
	}
}

func TestGuildCreationDeclined(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	p.evan.send(req(opcodes.Recv_GUILD_OPERATION, int8(2), "Founders"))
	p.spouse.receiveAll(quietPeriod)
	p.spouse.send(req(opcodes.Recv_GUILD_OPERATION, int8(0x1E), 200, int8(0)))
	// genericGuildMessage(0x26) to everyone asked, and the founding party is gone.
	contains(t, received(p.evan), pkt(opcodes.Send_GUILD_OPERATION, "26"), "Evan")
	if gid, _ := duoGuild(p, 200); gid != 0 {
		t.Error("founded anyway")
	}
	waitFor(t, func() bool { return p.party(200) == nil })
}

func TestMessengerIsLeftOnLogoff(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	p.evan.send(req(opcodes.Recv_MESSENGER, int8(0), 0))
	p.evan.receiveAll(quietPeriod)
	in := func() bool {
		hub := p.social()
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.messengerByChar[200] != 0
	}
	if !in() {
		t.Fatal("not in a messenger")
	}
	_ = p.evan.conn.Close()
	waitFor(t, func() bool { return !in() })
}

// Port of closePlayerInteractions, which entering the Cash Shop calls.
func TestMessengerIsLeftForTheCashShop(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	p.evan.send(req(opcodes.Recv_MESSENGER, int8(0), 0))
	p.evan.receiveAll(quietPeriod)
	p.evan.send(req(opcodes.Recv_ENTER_CASHSHOP))
	hub := p.social()
	waitFor(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.messengerByChar[200] == 0
	})
}

// Port of ChangeChannelHandler.java: not while a minigame or a shop is open.
func TestChannelChangeRefusedInMiniGame(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	hub := economyOf(p.Server)
	hub.mu.Lock()
	hub.miniGameByChar[200] = &miniGame{}
	hub.mu.Unlock()
	defer func() {
		hub.mu.Lock()
		delete(hub.miniGameByChar, 200)
		hub.mu.Unlock()
	}()
	p.evan.send(req(opcodes.Recv_CHANGE_CHANNEL, int8(1), 0))
	// PacketCreator.blockedMessage2(1).
	contains(t, received(p.evan), pkt(opcodes.Send_BLOCKED_SERVER, "01"), "Evan")
}

// Below level 10 no party is made or joined, unless USE_PARTY_FOR_STARTERS.
func TestPartyNeedsLevelTen(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, func(p *Player) {
		if p.Char.ID == 210 {
			p.Char.Level = 9
		}
	})
	// PartyPackets.partyStatusMessage(10).
	contains(t, ask3(p.spouse, req(opcodes.Recv_PARTY_OPERATION, int8(1))), pkt(opcodes.Send_PARTY_OPERATION, "0a"), "Spouse")
	ask3(p.evan, req(opcodes.Recv_PARTY_OPERATION, int8(1)))
	p.spouse.receiveAll(quietPeriod)
	contains(t, ask3(p.evan, req(opcodes.Recv_PARTY_OPERATION, int8(4), "Spouse")),
		mapleString("The player you have invited does not meet the requirements."), "Evan")
}

func ask3(c *testClient, w *packet.Writer) string {
	c.send(w)
	return received(c)
}

// An emblem is changed only by the master, in the Guild Headquarters, for a fee.
func TestEmblemChangeRules(t *testing.T) {
	t.Parallel()
	p := inGuildHQ(t, nil)
	foundAlone(t, p.Server, 200, "Emblems")
	p.evan.receiveAll(quietPeriod)
	change := req(opcodes.Recv_GUILD_OPERATION, int8(0x0F), int16(1001), int8(3), int16(2002), int8(5))
	mesos := func() int32 {
		return onSession(t, p.testServer, 200, func(s *session) int32 { return s.player.Char.Meso })
	}
	before := mesos()
	onSession(t, p.testServer, 200, func(s *session) bool { s.player.Map = fakeMap{id: 1}; return true })
	ask3(p.evan, change)
	if now := mesos(); now != before {
		t.Errorf("paid %d outside the Guild Headquarters", before-now)
	}
	movedToGuildHQ(t, p.Server, 200)
	ask3(p.evan, change)
	if now := mesos(); now != before-5_000_000 {
		t.Errorf("paid %d, want 5,000,000", before-now)
	}
}

// Port of the loseItem part of TakeDamageHandler.java.
func TestMonsterKnocksItemsOutOfTheBag(t *testing.T) {
	t.Parallel()
	d := newFightData()
	d.mob.LoseItems = []loseItem{{id: 4000000, prop: 100, x: 2}}
	f := newFight(t, d, func(p *Player) {
		p.Char.Inventory(character.InventoryEtc).AddItem(character.NewItem(4000000, 1, 5))
	})
	have := func() int {
		return onSession(t, f.testServer, 200, func(s *session) int {
			return s.player.Char.Inventory(character.InventoryEtc).CountByID(4000000)
		})
	}
	before := have()
	onSession(t, f.testServer, 200, func(s *session) bool { s.knockOutItems(firstMob); return true })
	if now := have(); now != before-2 {
		t.Errorf("%d items, had %d", now, before)
	}
	f.fieldOf(t, 1, func(fl *field) {
		if len(fl.drops) != 2 || len(fl.mobs) != 0 {
			t.Errorf("%d drops and %d monsters", len(fl.drops), len(fl.mobs))
		}
	})
}

// Port of aggroUpdatePuppetController in Monster.java.
func TestPuppetDrawsMonsters(t *testing.T) {
	t.Parallel()
	f := newFight(t, newFightData(), nil)
	controller := func() (id int32) {
		f.theMob(t, func(m *mob) {
			if m.controller != nil {
				id = m.controller.id
			}
		})
		return id
	}
	if got := controller(); got != 200 {
		t.Fatalf("%d controls the snail", got)
	}
	var at packet.Point
	f.theMob(t, func(m *mob) { at = packet.Point{X: m.at.X + 20, Y: m.at.Y} })
	onSession(t, f.testServer, 210, func(s *session) bool { s.summon(3111002, 1, at, 0, 100); return true })
	if got := controller(); got != 210 {
		t.Errorf("%d controls the snail near Spouse's puppet", got)
	}
	time.Sleep(quietPeriod)
}
