package channel

import (
	"context"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The lobbies of the Monster Carnival, the challenges between the parties in them, and the
// life of a match. Port of the CPQ parts of scripting/npc/NPCConversationManager.java,
// net/server/coordinator/matchchecker/listener/MatchCheckerCPQChallenge.java and
// server/partyquest/MonsterCarnival.java.

var (
	_ script.CarnivalHost = (*npcTalk)(nil)
	_ script.Contender    = (*npcTalk)(nil)
	_ script.Contender    = (*otherPlayer)(nil)
	_ script.DojoFighter  = (*otherPlayer)(nil)
)

// The texts of constants/string/LanguageConstants.java, in English.
const (
	cpqBlue            = "Maple Blue"
	cpqRed             = "Maple Red"
	cpqPlayerExit      = " left the Carnival of Monsters."
	cpqExtendTime      = "The time has been extended."
	cpqLeaderNotFound  = "Could not find the Leader."
	cpqError           = "There was a problem. Please re-create a room."
	cpqChallengeAnswer = "The group is currently facing a challenge."
	cpqChallengeSent   = "A challenge has been sent to the group in the room. Please wait a while."
	cpqChallengeDenied = "The group in the room canceled your challenge."
	cpqFindError       = "We could not find a group in this room.\r\nProbably the group was scrapped inside the room!"
	cpqEntryLobby      = "You will now receive challenges from other groups. If you do not accept a challenge within 3 minutes, you will be taken out."
	cpqEntry           = "You can select \"Summon Monsters\", \"Ability\", or \"Protector\" as your tactic during the Monster Carnival. Use Tab and F1 ~ F12 for quick access!"
	cpqCountError      = "An unexpected error regarding the other party has occurred."
	cpqChallengeScript = "cpqchallenge"
	cpqLobbyWait       = 3 * time.Minute
	cpqLobbyClockDelay = 1500 * time.Millisecond
	cpqStartClock      = 10
	cpqLength          = 10 * time.Minute // what the clock of a match shows from its start
	cpqExtendedLength  = 3 * time.Minute
)

// cpqGame is one of the two carnivals.
type cpqGame struct {
	lobby, step, match, exit, disband int32 // match: what the next map of a field adds
	start                             time.Duration
}

var cpqGames = map[bool]cpqGame{
	false: {lobby: 980000100, step: 100, match: 1, exit: 980000000, disband: 980000010, start: 11 * time.Second},
	true:  {lobby: 980031000, step: 1000, match: 100, exit: 980030000, disband: 980030010, start: 10 * time.Second},
}

// isCPQMap, isPurpleCPQMap and isCPQLobby are from server/maps/MapleMap.java.
func isCPQMap(id int32) bool {
	switch id {
	case 980000101, 980000201, 980000301, 980000401, 980000501, 980000601, 980031100, 980032100, 980033100:
		return true
	}
	return false
}

func isPurpleCPQMap(id int32) bool {
	switch id {
	case 980000301, 980000401, 980031200, 980032200, 980033200:
		return true
	}
	return false
}

func isCPQLobby(id int32) bool {
	return id >= 980000100 && id <= 980000600 && id%100 == 0
}

// cpqRoom is a field of a channel on which a match is, as Channel.java usedMC has it.
type cpqRoom struct {
	where channelKey
	room  int32
}

func roomOf(where channelKey, cpq2 bool, field int32) cpqRoom {
	if cpq2 {
		field += 100
	}
	return cpqRoom{where, field}
}

// cpqChallenge is a match that the party leader in a lobby has yet to accept.
type cpqChallenge struct {
	cpq2              bool
	challenger, lobby int32 // the party leaders
}

// challenge records a match to be accepted, unless one of the two has one.
func (q *partyQuests) challenge(c *cpqChallenge) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.matches[c.challenger] != nil || q.matches[c.lobby] != nil {
		return false
	}
	if q.matches == nil {
		q.matches = map[int32]*cpqChallenge{}
	}
	q.matches[c.challenger], q.matches[c.lobby] = c, c
	return true
}

// dismiss forgets the match of a player, and returns it.
func (q *partyQuests) dismiss(character int32) *cpqChallenge {
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.matches[character]
	if c != nil {
		delete(q.matches, c.challenger)
		delete(q.matches, c.lobby)
	}
	return c
}

func (q *partyQuests) setChallenged(character int32, on bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !on {
		delete(q.challenged, character)
		return
	}
	if q.challenged == nil {
		q.challenged = map[int32]bool{}
	}
	q.challenged[character] = true
}

func (q *partyQuests) isChallenged(character int32) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.challenged[character]
}

// setLobbyTimer replaces the timer that takes a player out of a lobby; nil stops it.
func (q *partyQuests) setLobbyTimer(character int32, t *time.Timer) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if old := q.lobby[character]; old != nil {
		old.Stop()
	}
	if t == nil {
		delete(q.lobby, character)
		delete(q.lobbyTurn, character)
		return
	}
	if q.lobby == nil {
		q.lobby = map[int32]*time.Timer{}
	}
	q.lobby[character] = t
}

func (q *partyQuests) newLobbyTurn(character int32) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.lobbyTurn == nil {
		q.lobbyTurn = map[int32]int{}
	}
	q.turns++
	q.lobbyTurn[character] = q.turns
	return q.turns
}

func (q *partyQuests) lobbyDue(character int32, turn int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lobbyTurn[character] == turn
}

// partyRoster returns the members of the party of a character, nil if it has none.
func (srv *Server) partyRoster(character int32) (id, leader int32, members []partyMember) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	p := hub.parties[hub.partyByChar[character]]
	if p == nil {
		return 0, 0, nil
	}
	for _, m := range p.members {
		members = append(members, *m)
	}
	return p.id, p.leaderID, members
}

// partyHere returns the players of a party that are on a channel.
func (srv *Server) partyHere(where channelKey, members []partyMember) (here []*member) {
	ids := make([]int32, len(members))
	for i, m := range members {
		ids[i] = m.id
	}
	for _, m := range srv.onlineMembersByIDs(where.world, ids) {
		if m.channel == where.channel {
			here = append(here, m)
		}
	}
	return here
}

// toMapOf sends a packet to all on a map of a channel.
func (srv *Server) toMapOf(where channelKey, mapID int32, w *packet.Writer) {
	for _, m := range srv.membersOn(fieldKey{where.world, where.channel, mapID, 0}) {
		m.send(w)
	}
}

// Team is client/Character.java getTeam.
func (t *npcTalk) Team() int8 { return int8(t.p.misc2.team) }

// SetTeam is client/Character.java setTeam.
func (t *npcTalk) SetTeam(team int8) {
	t.p.misc2.team = int(team)
	t.s.srv.publish(t.p)
}

// SetChallenged is client/Character.java setChallenged.
func (t *npcTalk) SetChallenged(on bool) { t.s.srv.pq.setChallenged(t.p.Char.ID, on) }

// LeaveLobby is client/Character.java clearCpqTimer.
func (t *npcTalk) LeaveLobby() { t.s.srv.pq.setLobbyTimer(t.p.Char.ID, nil) }

// FestivalPoints is client/Character.java getFestivalPoints.
func (t *npcTalk) FestivalPoints() int32 { return t.festival }

// FieldTaken is NPCConversationManager.java fieldTaken and fieldTaken2.
func (t *npcTalk) FieldTaken(cpq2 bool, field int32) bool {
	srv, game, where := t.s.srv, cpqGames[cpq2], t.here()
	srv.pq.mu.Lock()
	used := srv.pq.rooms[roomOf(where, cpq2, field)]
	srv.pq.mu.Unlock()
	if used {
		return true
	}
	for _, part := range []int32{0, 1, 2} {
		// The maps of a field: the lobby, the match and the one after it.
		id := game.lobby + field*game.step + part*game.match
		if len(srv.membersOn(fieldKey{where.world, where.channel, id, 0})) > 0 {
			return true
		}
	}
	return false
}

// FieldLobbied is NPCConversationManager.java fieldLobbied and fieldLobbied2.
func (t *npcTalk) FieldLobbied(cpq2 bool, field int32) bool {
	game, where := cpqGames[cpq2], t.here()
	return len(t.s.srv.membersOn(fieldKey{where.world, where.channel, game.lobby + field*game.step, 0})) > 0
}

// CPQLobby is NPCConversationManager.java cpqLobby and cpqLobby2.
func (t *npcTalk) CPQLobby(cpq2 bool, field int32) {
	srv, game, where := t.s.srv, cpqGames[cpq2], t.here()
	_, _, members := srv.partyRoster(t.p.Char.ID)
	lobby := game.lobby + field*game.step
	if m, err := srv.maps.Map(lobby); err != nil || m == nil {
		srv.log.Error("no carnival lobby", "map", lobby, "error", err)
		return
	}
	for _, m := range srv.partyHere(where, members) {
		id := m.id
		srv.pq.setChallenged(id, false)
		turn := srv.pq.newLobbyTurn(id)
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(lobby, portalByID(0)); err != nil {
				panic(err)
			}
			n.tell(6, cpqEntryLobby)
		})
		// Java shows the clock to the map of the one who asked, once for each member.
		srv.after(cpqLobbyClockDelay, func() { srv.toMapOf(where, lobby, clockShown(int32(cpqLobbyWait/time.Second))) })
		srv.pq.setLobbyTimer(id, srv.after(cpqLobbyWait, func() {
			if !srv.pq.lobbyDue(id, turn) {
				return
			}
			if o, _ := srv.findOnlineByID(where.world, id); o != nil {
				srv.changeMember(o, func(n *npcTalk) {
					if err := n.s.changeMap(game.exit, portalByID(0)); err != nil {
						panic(err)
					}
				})
			}
		}))
	}
}

func portalByID(id int) func(*gamemap.Map) *gamemap.Portal {
	return func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(id) }
}

// ChallengeParty is NPCConversationManager.java challengeParty and challengeParty2.
func (t *npcTalk) ChallengeParty(cpq2 bool, field int32) string {
	srv, game, where := t.s.srv, cpqGames[cpq2], t.here()
	_, _, mine := srv.partyRoster(t.p.Char.ID)
	waiting := srv.membersOn(fieldKey{where.world, where.channel, game.lobby + field*game.step, 0})
	if !cpq2 {
		if mine == nil {
			return "" // Java fails
		}
		if len(waiting) != len(mine) {
			return cpqCountError
		}
	}
	leader := int32(0)
	for _, m := range waiting {
		id, of, _ := srv.partyRoster(m.id)
		if id == 0 {
			return cpqFindError
		}
		if of == m.id {
			leader = m.id
			break
		}
	}
	if leader == 0 {
		return cpqLeaderNotFound
	}
	if srv.pq.isChallenged(leader) || !srv.pq.challenge(&cpqChallenge{cpq2, t.p.Char.ID, leader}) {
		return cpqChallengeAnswer
	}
	// MatchCheckerCPQChallenge.java onMatchCreated: the leader in the lobby is asked.
	script, npc := cpqChallengeScript, int32(0)
	if cpq2 {
		script += "2"
	}
	if game := t.game(); game != nil {
		if cm := game.scripts.NPCConversation(t.client); cm != nil {
			npc = cm.NPC()
		}
	}
	o, _ := srv.findOnlineByID(where.world, leader)
	if o == nil {
		srv.pq.dismiss(leader)
		return cpqFindError
	}
	party := scriptMembers(mine)
	o.session.post(func(p *Player) {
		n := p.session.npcTalk()
		if !n.game().scripts.StartNPCWithParty(n.client, npc, script, party) {
			srv.pq.dismiss(leader)
		}
	})
	return cpqChallengeSent
}

// scriptMembers are the members of a party that are online.
func scriptMembers(members []partyMember) (all []script.PartyMember) {
	for _, m := range members {
		if m.online {
			all = append(all, script.PartyMember{
				ID: m.id, Name: m.name, Level: m.level, JobID: int32(m.job),
				MapID: m.mapID, Channel: int32(m.channel), Online: true,
			})
		}
	}
	return all
}

// AnswerChallenge is MatchCheckerCoordinator.java answerMatchConfirmation, with onMatchAccepted
// and onMatchDeclined of MatchCheckerCPQChallenge.java.
func (t *npcTalk) AnswerChallenge(accept bool) {
	srv := t.s.srv
	c := srv.pq.dismiss(t.p.Char.ID)
	if c == nil || c.lobby != t.p.Char.ID {
		return
	}
	challenger, _ := srv.findOnlineByID(t.p.world, c.challenger)
	if challenger == nil {
		return
	}
	if !accept {
		challenger.send(chat.ServerNotice(5, cpqChallengeDenied))
		return
	}
	t.startCPQ(c.cpq2, c.challenger, t.p.Map.ID()+1)
	srv.pq.setChallenged(c.challenger, false)
}

// StartCPQ is NPCConversationManager.java startCPQ and startCPQ2.
func (t *npcTalk) StartCPQ(cpq2 bool, challenger *script.Client, field int32) {
	if s := sessionOf(challenger); s != nil {
		t.startCPQ(cpq2, challenger.Player.ID(), field)
	}
}

func (t *npcTalk) startCPQ(cpq2 bool, challenger, field int32) {
	srv, game, where := t.s.srv, cpqGames[cpq2], t.here()
	lobbyLeader, lobby := t.p.Char.ID, t.p.Map.ID()
	_, _, ours := srv.partyRoster(lobbyLeader)
	for _, m := range srv.partyHere(where, ours) {
		srv.pq.setLobbyTimer(m.id, nil)
	}
	_, _, theirs := srv.partyRoster(challenger)
	if theirs == nil {
		srv.log.Warn("carnival: no opponent found", "character", lobbyLeader)
		return
	}
	clock := func() { srv.toMapOf(where, lobby, clockShown(cpqStartClock)) }
	for _, m := range srv.partyHere(where, theirs) {
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(lobby, portalByID(0)); err != nil {
				panic(err)
			}
		})
	}
	if cpq2 {
		clock()
	} else {
		srv.after(cpqLobbyClockDelay, clock)
	}
	mapID, room := lobby+1, field/100%10
	if cpq2 {
		mapID, room = lobby+100, field/1000%10
	}
	srv.after(game.start, func() {
		_, _, red := srv.partyRoster(lobbyLeader)
		_, _, blue := srv.partyRoster(challenger)
		if red == nil || blue == nil || !srv.cpqPartyFits(where, lobby, red) || !srv.cpqPartyFits(where, lobby, blue) {
			srv.warpOutOfLobby(where, lobby)
			return
		}
		srv.startCarnival(where, cpq2, mapID, room, red, blue)
	})
}

// cpqPartyFits is NPCConversationManager.java isCPQParty: all of a party are on the lobby
// map, at the level for it.
func (srv *Server) cpqPartyFits(where channelKey, lobby int32, members []partyMember) bool {
	least, most := int32(51), int32(70)
	if isCPQLobby(lobby) {
		least, most = 30, 50
	}
	on := srv.membersOn(fieldKey{where.world, where.channel, lobby, 0})
	for _, p := range members {
		i := slices.IndexFunc(on, func(m *member) bool { return m.id == p.id })
		if i < 0 {
			return false
		}
		// The party's note of the level is from when the member joined.
		ctx, cancel := context.WithTimeout(context.Background(), askWait)
		level, err := ask(ctx, on[i].session, func(pl *Player) int32 { return int32(pl.Char.Level) })
		cancel()
		if err != nil || level < least || level > most {
			return false
		}
	}
	return true
}

// warpOutOfLobby is NPCConversationManager.java warpoutCPQLobby.
func (srv *Server) warpOutOfLobby(where channelKey, lobby int32) {
	out := cpqGames[lobby >= cpqGames[true].exit].exit
	for _, m := range srv.membersOn(fieldKey{where.world, where.channel, lobby, 0}) {
		srv.changeMember(m, func(n *npcTalk) {
			n.p.misc.carnival = nil
			n.p.misc2.team = -1
			if err := n.s.changeMap(out, portalByID(0)); err != nil {
				panic(err)
			}
		})
	}
}

// startCarnival is the constructor of MonsterCarnival.java.
func (srv *Server) startCarnival(where channelKey, cpq2 bool, mapID, room int32, red, blue []partyMember) {
	m, err := srv.maps.Map(mapID)
	data := mapData(m)
	if err != nil || data == nil || data.Carnival == nil {
		srv.log.Error("no carnival map", "map", mapID, "error", err)
		return
	}
	teams := [2][]*member{srv.partyHere(where, red), srv.partyHere(where, blue)}
	c := &carnival{cpq2: cpq2, where: where, mapID: mapID, room: room, rules: data.Carnival}
	for team, on := range teams {
		for _, p := range on {
			c.members[team] = append(c.members[team], p.id)
		}
	}

	// Each match has a fresh map, as Java's getDisposableMap.
	key := fieldKey{where.world, where.channel, mapID, 0}
	srv.mu.Lock()
	delete(srv.fields, key)
	srv.mu.Unlock()
	srv.loadField(key, m)
	srv.mu.Lock()
	if f := srv.fields[key]; f != nil {
		f.carnival = c
	}
	c.ends = srv.now().Add(cpqLength)
	srv.mu.Unlock()

	portals := [2]int{0, 0}
	if isPurpleCPQMap(mapID) {
		portals = [2]int{2, 1}
	}
	for team, on := range teams {
		for _, p := range on {
			srv.changeMember(p, func(n *npcTalk) {
				n.p.misc.carnival = &carnivalPlayer{match: c, team: team}
				n.p.misc2.team = team
				n.festival = 0
				if err := n.s.changeMap(mapID, portalByID(portals[team])); err != nil {
					panic(err)
				}
				n.tell(6, cpqEntry)
			})
		}
	}
	if len(teams[0]) == 0 || len(teams[1]) == 0 {
		for _, p := range append(teams[0], teams[1]...) {
			p.send(chat.ServerNotice(5, cpqError))
		}
		return
	}

	srv.pq.mu.Lock()
	if srv.pq.rooms == nil {
		srv.pq.rooms = map[cpqRoom]bool{}
	}
	// The room that Java marks is the one after the field's, see startCPQ there.
	srv.pq.rooms[roomOf(where, cpq2, room)] = true
	srv.pq.mu.Unlock()
	srv.carnivalTimers(c, time.Duration(data.Carnival.TimeDefault)*time.Second)
}

// carnivalTimers has a match end after that long, with its end looked at 10 seconds before.
func (srv *Server) carnivalTimers(c *carnival, length time.Duration) {
	timer := srv.after(length, func() { srv.carnivalTimeUp(c) })
	effect := srv.after(length-10*time.Second, func() { srv.carnivalComplete(c) })
	srv.mu.Lock()
	defer srv.mu.Unlock()
	c.timers = []*time.Timer{timer, effect}
}

// carnivalComplete is MonsterCarnival.java complete.
func (srv *Server) carnivalComplete(c *carnival) {
	srv.mu.Lock()
	over := c.over
	c.timeup = [2]int32{c.teams[0].total, c.teams[1].total}
	points := c.timeup
	f := srv.fields[c.key()]
	var heard []func()
	if !over && points[0] != points[1] && f != nil {
		heard = srv.killAll(f, func(*mob) bool { return true })
	}
	srv.mu.Unlock()
	for _, hear := range heard {
		hear()
	}
	if over || points[0] == points[1] {
		return
	}
	winner := 0
	if points[1] > points[0] {
		winner = 1
	}
	for team := range c.members {
		effect, sound := "quest/carnival/win", "MobCarnival/Win"
		if team != winner {
			effect, sound = "quest/carnival/lose", "MobCarnival/Lose"
		}
		for _, m := range srv.onlineMembersByIDs(c.where.world, c.members[team]) {
			m.send(carnivalEffect(carnivalEffectScreen, effect))
			m.send(carnivalEffect(carnivalEffectSound, sound))
			m.session.later(func(p *Player) { p.session.dispelDebuffs() })
		}
	}
}

// carnivalTimeUp is MonsterCarnival.java timeUp, extendTime and finish.
func (srv *Server) carnivalTimeUp(c *carnival) {
	srv.mu.Lock()
	over, points, totals := c.over, c.timeup, [2]int32{c.teams[0].total, c.teams[1].total}
	draw := points[0] == points[1]
	if !over && draw {
		c.ends = srv.now().Add(cpqExtendedLength)
	}
	srv.mu.Unlock()
	if over {
		return
	}
	if draw {
		srv.toMapOf(c.where, c.mapID, chat.ServerNotice(5, cpqExtendTime))
		srv.toMapOf(c.where, c.mapID, clockShown(int32(cpqExtendedLength/time.Second)))
		srv.carnivalTimers(c, time.Duration(c.rules.TimeExpand)*time.Second)
		return
	}
	winner := 0
	if points[1] > points[0] {
		winner = 1
	}
	step := int32(1)
	if c.cpq2 {
		step = 100
	}
	srv.endCarnival(c, true, func(team int) (int32, int32) {
		if team == winner {
			return c.mapID + 2*step, totals[team]
		}
		return c.mapID + 3*step, totals[team]
	})
}

// endCarnival is MonsterCarnival.java dispose: the players leave the match, for the map that
// to says for their team, with the festival points it says. cured is for a match that was
// played to its end, after which Java takes their debuffs away.
func (srv *Server) endCarnival(c *carnival, cured bool, to func(team int) (mapID, festival int32)) {
	srv.mu.Lock()
	if c.over {
		srv.mu.Unlock()
		return
	}
	c.over = true
	for _, t := range c.timers {
		t.Stop()
	}
	if f := srv.fields[c.key()]; f != nil && f.carnival == c {
		f.carnival = nil
	}
	srv.mu.Unlock()
	srv.pq.mu.Lock()
	delete(srv.pq.rooms, roomOf(c.where, c.cpq2, c.room))
	srv.pq.mu.Unlock()
	for team := range c.members {
		out, festival := to(team)
		for _, m := range srv.onlineMembersByIDs(c.where.world, c.members[team]) {
			srv.changeMember(m, func(n *npcTalk) {
				if in := n.p.misc.carnival; in == nil || in.match != c {
					return
				}
				n.p.misc.carnival = nil
				n.p.misc2.team = -1
				n.festival += festival
				if err := n.s.changeMap(out, portalByID(0)); err != nil {
					panic(err)
				}
				if cured {
					n.s.dispelDebuffs()
				}
			})
		}
	}
}

// carnivalLeft ends a match because a player has left it: its party or the game.
// Port of MonsterCarnival.java playerDisconnected and leftParty.
func (srv *Server) carnivalLeft(c *carnival, character int32) {
	srv.mu.Lock()
	over := c.over
	srv.mu.Unlock()
	if over {
		return
	}
	name := cpqBlue // as in Java, also for one who is on no team
	if slices.Contains(c.members[0], character) {
		name = cpqRed
	}
	srv.toMapOf(c.where, c.mapID, chat.ServerNotice(5, name+cpqPlayerExit))
	out := cpqGames[c.cpq2].disband
	srv.endCarnival(c, false, func(int) (int32, int32) { return out, 0 })
}

// pqPartyLeft is what the party quests do when a player leaves its party.
func (s *session) pqPartyLeft() {
	p := s.player
	if p == nil {
		return
	}
	s.srv.pq.dismiss(p.Char.ID)
	if in := p.misc.carnival; in != nil && in.match != nil {
		s.srv.carnivalLeft(in.match, p.Char.ID)
	}
}

// enterCarnival shows a player that comes to a map the clock and the points of its match.
// Port of the carnival in server/maps/MapleMap.java addPlayer. srv.mu must be held.
func (s *session) enterCarnival() {
	me := s.player
	if isAriantArena(me.Map.ID()) {
		s.send(clockShown(int32(ariantLength / time.Second)))
	}
	in := me.misc.carnival
	if in == nil || in.match == nil {
		return
	}
	s.send(clockShown(int32(in.match.ends.Sub(s.srv.now()) / time.Second)))
	if !isCPQMap(me.Map.ID()) {
		return
	}
	team, other := in.match.teams[in.team], in.match.teams[1-in.team]
	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_START)
	w.WriteByteInt(in.team)
	w.WriteShort(int(in.cp))
	w.WriteShort(int(in.total))
	w.WriteShort(int(team.cp))
	w.WriteShort(int(team.total))
	w.WriteShort(int(other.cp))
	w.WriteShort(int(other.total))
	w.WriteShort(0)
	w.WriteLong(0)
	s.send(w)
}

// carnivalDeath is what dying on a carnival map costs, in place of all else that dying does.
// It reports false on other maps. One who is on such a map but in no match has no points
// to lose, and loses nothing else either.
// Port of the part of client/Character.java playerDead.
func (s *session) carnivalDeath() bool {
	me := s.player
	m := mapData(me.Map)
	if m == nil || m.Carnival == nil || !isCPQMap(me.Map.ID()) {
		return false
	}
	team, cp := me.misc2.team, int32(0)
	if in := me.misc.carnival; in != nil {
		team, cp = in.team, in.cp
	}
	lost := min(int32(m.Carnival.DeathCP), cp)
	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_DIED)
	w.WriteByteInt(team)
	w.WriteMapleString(me.Char.Name)
	w.WriteByteInt(int(lost))
	s.toMap(w)
	s.gainCP(-lost)
	return true
}

// The other players that a script finds.

func (o *otherPlayer) Team() int8 { return get(o, (*npcTalk).Team) }
func (o *otherPlayer) SetTeam(team int8) {
	o.m.session.post(func(p *Player) {
		p.misc2.team = int(team)
		o.m.session.srv.publish(p)
	})
}
func (o *otherPlayer) LeaveLobby()           { o.m.session.srv.pq.setLobbyTimer(o.m.id, nil) }
func (o *otherPlayer) InColiseum() bool      { return get(o, (*npcTalk).InColiseum) }
func (o *otherPlayer) SetChallenged(on bool) { o.m.session.srv.pq.setChallenged(o.m.id, on) }
func (o *otherPlayer) AnswerChallenge(accept bool) {
	o.m.session.srv.changeMember(o.m, func(n *npcTalk) { n.AnswerChallenge(accept) })
}
func (o *otherPlayer) DojoPoints() int32 { return get(o, (*npcTalk).DojoPoints) }
func (o *otherPlayer) SetDojoPoints(n int32) {
	o.m.session.post(func(p *Player) { p.Char.DojoPoints = n })
}
func (o *otherPlayer) DojoEnergy() int32 { return get(o, (*npcTalk).DojoEnergy) }
func (o *otherPlayer) SetDojoEnergy(n int32) {
	o.m.session.srv.changeMember(o.m, func(t *npcTalk) { t.SetDojoEnergy(n) })
}
