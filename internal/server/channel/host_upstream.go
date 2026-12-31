package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var (
	_ script.HPAdder       = (*npcTalk)(nil)
	_ script.StatCanceller = (*npcTalk)(nil)
	_ script.GuildWorld    = (*channelEvents)(nil)
)

// AddHP is client/Character.java addHP.
func (t *npcTalk) AddHP(delta int32) { t.changing(); t.s.applyDamageHPMP(delta, 0) }

// CancelBuffStats is client/Character.java cancelBuffStats.
func (t *npcTalk) CancelBuffStats(stat int64) {
	t.changing()
	t.s.cancelBuffs(func(b *buff) bool {
		return slices.ContainsFunc(b.stats, func(s statup) bool { return s.stat == buffStat{value: uint64(stat)} })
	})
}

// QueueGuild is World.java putGuildQueued.
func (ce *channelEvents) QueueGuild(guildID int32) bool {
	_, waiting := ce.srv.events.queued.LoadOrStore(guildKey{ce.ch.WorldID(), guildID}, int32(ce.ch.ID()))
	return !waiting
}

// UnqueueGuild is removeGuildQueued.
func (ce *channelEvents) UnqueueGuild(guildID int32) {
	ce.srv.events.queued.Delete(guildKey{ce.ch.WorldID(), guildID})
}

// GuildQuestChannel is getGuildQuestChannel: 0 when the guild is registered nowhere.
func (ce *channelEvents) GuildQuestChannel(guildID int32) int32 {
	channel, _ := ce.srv.events.queued.Load(guildKey{ce.ch.WorldID(), guildID})
	id, _ := channel.(int32)
	return id
}

// GuildQuestNotice tells the members of a guild its place in line.
// Port of EventManager.java sendGuildQuestNotice.
func (ce *channelEvents) GuildQuestNotice(guildID, place int32) {
	w := guildQuestWaitingNotice(ce.ch.ID(), place)
	hub := ce.srv.social()
	var ids []int32
	hub.mu.Lock()
	if g := hub.guilds[guildID]; g != nil && g.world == ce.ch.WorldID() {
		ids = g.memberIDs()
	}
	hub.mu.Unlock()
	for _, m := range ce.srv.onlineMembersByIDs(ce.ch.WorldID(), ids) {
		m.send(w)
	}
}

// guildQuestWaitingNotice is net/server/guild/GuildPackets.java guildQuestWaitingNotice.
func guildQuestWaitingNotice(channel int, place int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x4C)
	w.WriteByteInt(channel - 1)
	w.WriteInt(place)
	return w
}

var _ script.FestivalHost = (*npcTalk)(nil)

// The Festival methods are those of client/Character.java.
func (t *npcTalk) SetFestivalPoints(points int32)   { t.festival = points }
func (t *npcTalk) FestivalSeconds() int32           { return t.played }
func (t *npcTalk) SetFestivalSeconds(seconds int32) { t.played = seconds }

var _ script.CarnivalMember = (*npcTalk)(nil)

// InMonsterCarnival is getMonsterCarnival() != null of client/Character.java.
func (t *npcTalk) InMonsterCarnival() bool { return t.p.misc.carnival != nil }

var _ script.MonsterSpawner = (*npcTalk)(nil)

// SpawnMonsterAt is spawnMonster of scripting/AbstractPlayerInteraction.java.
func (t *npcTalk) SpawnMonsterAt(mobID, x, y int32) {
	srv := t.s.srv
	info, ok := srv.data.Mob(mobID)
	if !ok {
		srv.log.Error("no such monster", "monster", mobID)
		return
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if f := srv.fields[t.p.field()]; f != nil {
		if m := (&mob{id: mobID, info: info, at: standing(packet.Point{X: x, Y: y}, 0)}); f.add(m) {
			srv.showNewMob(f, m)
		}
	}
}
