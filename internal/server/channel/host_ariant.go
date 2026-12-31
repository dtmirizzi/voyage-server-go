package channel

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The Ariant Coliseum, in which players collect jewels. Port of
// server/partyquest/AriantColiseum.java and of startAriantBattle in
// scripting/npc/NPCConversationManager.java.

var (
	_ script.ArenaHost    = (*npcTalk)(nil)
	_ script.ArenaFighter = (*npcTalk)(nil)
	_ script.Arena        = (*arena)(nil)
)

const (
	ariantJewel     = 4031868
	ariantLobbyMap  = 980010000
	ariantKingsRoom = 980010010

	// The sizes and levels of ExpeditionType.java ARIANT, ARIANT1 and ARIANT2.
	ariantFewest, ariantMost   = 2, 6
	ariantLeast, ariantHighest = 21, 30

	// The clock counts down ariantLength; the result comes up a little after it stands at
	// nought, then the king's room.
	ariantLength  = 8 * time.Minute
	ariantBoardAt = ariantLength + 13*time.Second
	ariantKingsAt = ariantBoardAt + 5*time.Second
	ariantWhen    = 15 * time.Second // after the room is full
	ariantUpdates = 500 * time.Millisecond
)

// From constants/game/GameConstants.java.
func isAriantLobby(mapID int32) bool { return mapID/1000 == 980010 && mapID%10 == 0 }
func isAriantArena(mapID int32) bool { return mapID/1000 == 980010 && mapID%10 == 1 }

// arena is one match. partyQuests.mu guards what may change.
type arena struct {
	srv   *Server
	where channelKey
	mapID int32
	exp   *script.Expedition

	members []int32 // those still in it
	score   map[int32]int32
	tier    map[int32]int32
	ranks   map[int32]int32 // places by jewels at the end, from 1
	dirty   bool
	lost    int32 // jewels that were dropped
	clear   bool  // the results have been shown
	over    bool
	timers  []*time.Timer
}

// do runs something holding the mutex that guards the match.
func (a *arena) do(what func()) {
	a.srv.pq.mu.Lock()
	defer a.srv.pq.mu.Unlock()
	what()
}

// Score is AriantColiseum.java getAriantScore.
func (a *arena) Score(id int32) (score int32) {
	a.do(func() { score = a.score[id] })
	return score
}

// RewardTier is AriantColiseum.java getAriantRewardTier.
func (a *arena) RewardTier(id int32) (tier int32) {
	a.do(func() { tier = a.tier[id] })
	return tier
}

// ClearScore is AriantColiseum.java clearAriantScore.
func (a *arena) ClearScore(id int32) { a.do(func() { delete(a.score, id) }) }

// ClearRewardTier is AriantColiseum.java clearAriantRewardTier.
func (a *arena) ClearRewardTier(id int32) { a.do(func() { delete(a.tier, id) }) }

// Rank is AriantColiseum.java getAriantRank.
func (a *arena) Rank(id int32) (rank int32) {
	a.do(func() { rank = a.ranks[id] })
	return max(rank, 1)
}

// StartAriantBattleWhenFull is NPCConversationManager.java startAriantBattleWhenFull.
func (t *npcTalk) StartAriantBattleWhenFull(kind string) {
	full := func() bool {
		e := t.Expedition(kind)
		return e != nil && e.Registering && len(e.Members) >= int(expeditionSizes[kind][1])
	}
	if !full() {
		return
	}
	s, room := t.s, t.p.Map.ID()
	s.srv.after(ariantWhen, func() {
		s.post(func(*Player) {
			if full() {
				t.startAriant(t.Expedition(kind), room, room)
			}
		})
	})
}

// StartAriantBattle is NPCConversationManager.java startAriantBattle.
func (t *npcTalk) StartAriantBattle(_ string, e *script.Expedition, lobby int32) string {
	return t.startAriant(e, lobby, t.p.Map.ID())
}

// startAriant takes the members of e, who must be on the map room, to the arena of the
// lobby map.
func (t *npcTalk) startAriant(e *script.Expedition, lobby, room int32) string {
	if !isAriantLobby(lobby) {
		return "You cannot start an Ariant tournament from outside the Battle Arena Entrance."
	}
	if e == nil {
		return "Please register on an expedition before attempting to start an Ariant tournament."
	}
	srv, where := t.s.srv, t.here()
	ids := make([]int32, len(e.Members))
	for i, m := range e.Members {
		ids[i] = m.ID
	}
	players := srv.onlineMembersByIDs(where.world, ids)
	if len(players) < ariantFewest || len(players) > ariantMost {
		return fmt.Sprintf("Make sure there are between #r%d ~ %d players#k in this room to start the battle.", ariantFewest, ariantMost)
	}
	for _, m := range players {
		if m.channel != where.channel || m.now.Load().mapID != room {
			return "All competing players should be on this area to start the battle."
		}
		if srv.partyOf(m.id) != 0 {
			return "All competing players must not be on a party to start the battle."
		}
		if level := t.s.clientOf(m).Player.Level(); level < ariantLeast || level > ariantHighest {
			return "There are competing players outside of the acceptable level range in this room. All players must be on #blevel between 21~30#k to start the battle."
		}
	}
	mapID := lobby + 1
	if len(srv.membersOn(fieldKey{where.world, where.channel, mapID, 0})) > 0 {
		return "Other players are already competing on the Ariant tournament in this room. Please wait a while until the arena becomes available again."
	}
	to, err := srv.maps.Map(mapID)
	if err != nil || to == nil {
		srv.log.Error("no arena", "map", mapID, "error", err)
		return "" // Java fails
	}
	if e.FinishRegistration != nil {
		e.FinishRegistration()
	}
	a := &arena{srv: srv, where: where, mapID: mapID, score: map[int32]int32{}, tier: map[int32]int32{}}
	a.exp, a.ranks = e, map[int32]int32{}
	for _, m := range players {
		a.members = append(a.members, m.id)
		a.score[m.id], a.tier[m.id] = 0, 0
	}
	a.dirty = true

	key := fieldKey{where.world, where.channel, mapID, 0}
	srv.mu.Lock()
	delete(srv.fields, key) // Java's resetFully
	srv.mu.Unlock()
	srv.loadField(key, to)

	for _, m := range players {
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(mapID, portalByID(0)); err != nil {
				panic(err)
			}
			n.arena = a
			n.s.updateAriantScore(0)
			if game := n.game(); game != nil {
				game.scripts.MatchTried(n.client.Player, script.QuestAriant)
			}
			n.tell(6, "The Ariant Coliseum Challenge will now begin!")
		})
	}
	// Java sends the ranking once at the start, and again with the first update.
	var first map[int32]int32
	a.do(func() { first = maps.Clone(a.score) })
	a.sendScores(first)
	board := srv.after(ariantBoardAt, a.showResults)
	finish := srv.after(ariantKingsAt, a.finish)
	a.do(func() { a.timers = []*time.Timer{board, finish} })
	a.tick()
	return ""
}

// tick sends the scores to the players if they have changed, and goes on doing so.
func (a *arena) tick() {
	a.srv.after(ariantUpdates, func() {
		over := false
		var scores map[int32]int32 // nil unless they are to be sent
		a.do(func() {
			over = a.over
			if !over && a.dirty {
				a.dirty, scores = false, maps.Clone(a.score)
			}
		})
		if scores != nil {
			a.sendScores(scores)
		}
		if !over {
			a.tick()
		}
	})
}

// sendScores sends the players their ranking.
// Port of tools/PacketCreator.java updateAriantPQRanking.
func (a *arena) sendScores(scores map[int32]int32) {
	to := a.srv.onlineMembersByIDs(a.where.world, slices.Sorted(maps.Keys(scores)))
	w := packet.NewOpcodeWriter(opcodes.Send_ARIANT_ARENA_USER_SCORE)
	w.WriteByteInt(len(to))
	for _, m := range to {
		w.WriteMapleString(m.name)
		w.WriteInt(scores[m.id])
	}
	for _, m := range to {
		m.send(w)
	}
}

// sendGone takes one who left off the ranking: updateAriantPQRanking with a score of -1.
func (a *arena) sendGone(name string) {
	w := packet.NewOpcodeWriter(opcodes.Send_ARIANT_ARENA_USER_SCORE)
	w.WriteByteInt(1)
	w.WriteMapleString(name)
	w.WriteInt(-1)
	for _, m := range a.srv.membersOn(fieldKey{a.where.world, a.where.channel, a.mapID, 0}) {
		m.send(w)
	}
}

// leaveWaitingRoom frees the place of one who disconnects in a waiting room:
// AriantColiseum.java leaveWaitingRoom.
func (s *session) leaveWaitingRoom() {
	t := s.npcTalk()
	for _, kind := range []string{"ARIANT", "ARIANT1", "ARIANT2"} {
		if e := t.Expedition(kind); e != nil && e.Registering && e.Remove != nil {
			e.Remove(s.player.Char.ID)
		}
	}
}

// showResults is AriantColiseum.java showArenaResults.
func (a *arena) showResults() {
	srv := a.srv
	over := false
	a.do(func() { over, a.clear = a.over, true })
	if over {
		return
	}
	key := fieldKey{a.where.world, a.where.channel, a.mapID, 0}
	for _, m := range srv.membersOn(key) {
		m.send(packet.NewOpcodeWriter(opcodes.Send_ARIANT_ARENA_SHOW_RESULT))
	}
	var heard []func()
	dropped := int32(0)
	srv.mu.Lock()
	if f := srv.fields[key]; f != nil {
		heard = srv.killAll(f, func(*mob) bool { return true })
		for _, d := range f.drops {
			if d.item != nil && d.id == ariantJewel {
				dropped++
			}
		}
	}
	srv.mu.Unlock()
	for _, hear := range heard {
		hear()
	}
	var score, ranks map[int32]int32
	a.do(func() {
		a.distribute(dropped)
		score = maps.Clone(a.score)
		a.ranks = ranksOf(score)
		ranks = a.ranks
	})
	a.record(score, ranks)
}

// ranksOf gives each one more than the number of those with more jewels.
func ranksOf(score map[int32]int32) map[int32]int32 {
	ranks := make(map[int32]int32, len(score))
	for id, mine := range score {
		ranks[id] = 1
		for _, other := range score {
			if other > mine {
				ranks[id]++
			}
		}
	}
	return ranks
}

// record is AriantColiseum.java recordResults: the one with the most jewels has won;
// several with as many have drawn.
func (a *arena) record(score, ranks map[int32]int32) {
	first := 0
	for _, rank := range ranks {
		if rank == 1 {
			first++
		}
	}
	for _, m := range a.srv.onlineMembersByIDs(a.where.world, slices.Sorted(maps.Keys(score))) {
		result := "lose"
		if ranks[m.id] == 1 {
			result = "vic"
			if first > 1 {
				result = "draw"
			}
		}
		a.srv.changeMember(m, func(n *npcTalk) {
			if game := n.game(); game != nil {
				game.scripts.MatchEnded(n.client.Player, script.QuestAriant, result)
			}
		})
	}
}

// distribute is AriantColiseum.java distributeAriantPoints. pq.mu must be held.
func (a *arena) distribute(dropped int32) {
	first, second, winner := int32(-1), int32(-1), int32(0)
	var others []int32
	for _, id := range slices.Sorted(maps.Keys(a.score)) {
		s := a.score[id]
		if s > first {
			first, second, winner = s, first, id
		} else if s > second {
			second = s
		}
		others = append(others, s)
		a.tier[id] = s / 10
	}
	// Java means to take the winner's score off the list, and takes off the one at that
	// index, or fails if there is none there.
	if first < 0 || int(first) >= len(others) {
		return
	}
	others = slices.Delete(others, int(first), int(first)+1)
	if isUnfairMatch(first, second, dropped+a.lost, others) {
		a.tier[winner] = 1
	}
}

// isUnfairMatch is from AriantColiseum.java.
func isUnfairMatch(winner, second, lost int32, others []int32) bool {
	if winner <= 0 {
		return false
	}
	sum := float64(lost)
	for _, s := range others {
		sum += float64(s)
	}
	return sum/float64(winner) < 0.81770726891980117713114871015349 &&
		(sum < 7 || float64(second+lost)/float64(winner) < 0.5929)
}

// stop ends the timers, and reports whether the match was still on. pq.mu must be held.
func (a *arena) stop() bool {
	if a.over {
		return false
	}
	a.over = true
	for _, t := range a.timers {
		t.Stop()
	}
	return true
}

// finish is AriantColiseum.java enterKingsRoom.
func (a *arena) finish() {
	on := false
	a.do(func() { on = a.stop() })
	if !on {
		return
	}
	if a.exp.Withdraw != nil {
		a.exp.Withdraw()
	}
	for _, m := range a.srv.membersOn(fieldKey{a.where.world, a.where.channel, a.mapID, 0}) {
		a.srv.changeMember(m, func(n *npcTalk) {
			if n.p.Char.HP <= 0 { // the arena sends its dead there as well
				n.UpdateHP(50)
			}
			if err := n.s.changeMap(ariantKingsRoom, portalByID(0)); err != nil {
				panic(err)
			}
		})
	}
}

// leaveArena takes a player out of its match: it has left the map or the game.
// Port of AriantColiseum.java leaveArena and playerDisconnected.
func (s *session) leaveArena(disconnected bool) {
	t := s.npc
	if t == nil || t.arena == nil {
		return
	}
	a, id := t.arena, s.player.Char.ID
	var rest []int32
	left, disposed, forfeited := false, false, false
	a.do(func() {
		if !disconnected && a.clear && isAriantArena(s.player.Map.ID()) {
			return // to the king's room
		}
		i := slices.Index(a.members, id)
		if i < 0 {
			return
		}
		a.members = slices.Delete(a.members, i, i+1)
		left = true
		if !a.clear {
			forfeited = true
			delete(a.score, id)
		}
		fewest := 2
		if a.clear {
			fewest = 1
		}
		// Java also gives up a match that has already ended.
		if len(a.members) < fewest {
			a.stop()
			disposed, rest = true, slices.Clone(a.members)
		}
	})
	if !left {
		return
	}
	t.arena = nil
	if forfeited {
		if game := t.game(); game != nil {
			game.scripts.MatchEnded(t.client.Player, script.QuestAriant, "gvup")
		}
		a.sendGone(t.p.member.name)
	}
	if a.exp.Remove != nil {
		a.exp.Remove(id)
	}
	if n := s.player.Char.Inventory(character.InventoryEtc).CountByID(ariantJewel); n > 0 {
		s.takeByID(character.InventoryEtc, ariantJewel, int32(n), true)
	}
	if !disposed {
		return
	}
	// Java keeps a given-up expedition on the channel until the match's time is up, and for
	// good if that is more than 5 minutes off; here it is gone at once.
	if a.exp.Dispose != nil {
		a.exp.Dispose(false)
	}
	for _, m := range a.srv.onlineMembersByIDs(a.where.world, rest) {
		a.srv.changeMember(m, func(n *npcTalk) {
			if n.arena != a {
				return
			}
			n.arena = nil
			if jewels := n.p.Char.Inventory(character.InventoryEtc).CountByID(ariantJewel); jewels > 0 {
				n.s.takeByID(character.InventoryEtc, ariantJewel, int32(jewels), true)
			}
			if err := n.s.changeMap(ariantLobbyMap, portalByID(0)); err != nil {
				panic(err)
			}
		})
	}
}

// updateAriantScore counts the jewels of the player, after dropping some of them if dropped
// is more than 0. Port of client/Character.java updateAriantScore.
func (s *session) updateAriantScore(dropped int32) {
	t := s.npc
	if t == nil || t.arena == nil {
		return
	}
	a, id := t.arena, s.player.Char.ID
	jewels := int32(s.player.Char.Inventory(character.InventoryEtc).CountByID(ariantJewel))
	a.do(func() {
		a.score[id], a.dirty = jewels, true
		a.lost += dropped
	})
}

// InColiseum reports whether the player is or was in a match.
func (t *npcTalk) InColiseum() bool { return t.arena != nil }

// Arena is client/Character.java getAriantColiseum.
func (t *npcTalk) Arena() script.Arena {
	if t.arena == nil {
		return nil
	}
	return t.arena
}

// AriantPoints is client/Character.java getAriantPoints.
func (t *npcTalk) AriantPoints() int32 { return t.p.Char.AriantPoints }

// GainAriantPoints is client/Character.java gainAriantPoints.
func (t *npcTalk) GainAriantPoints(n int32) { t.p.Char.AriantPoints += n }
