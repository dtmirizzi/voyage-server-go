package channel

import (
	"fmt"
	"slices"
	"strings"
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

// The texts of constants/string/LanguageConstants.java, in English, and of
// NPCConversationManager.java and MatchCheckerCPQChallenge.java.
const (
	cpqError           = "Unable to enter due to the party being changed."
	cpqExtendTime      = "Because the carnival ended in a draw, there will be a 2 minute overtime."
	cpqChallengeAnswer = "The Carnival Field you've selected is currently accepting applications from another party. Please try again later."
	cpqChallengeSent   = "The opposing party is currently deciding whether to face your party or not. Please be aware that you may not be able to enter the Carnival Field if you change your party."
	cpqChallengeDenied = "The opposing party has declined your invitation."
	cpqFindError       = "We could not find a group in this room.\r\nProbably the group was scrapped inside the room!"
	cpqTaken           = "Someone else has already created the Carnival Field. Please come back in a bit."
	cpqChanged         = "The person in charge of this Carnival Field has changed. Please try again."
	cpqSizes           = "The two parties participating in Monster Carnival must have an equal number of party members."
	cpqUnfair          = "Any party with an average level that exceeds 10 can't participate in the Monster Carnival. It wouldn't be fair."
	cpqNotHere         = "Some of the members in your party are not here."
	cpqSoon            = "The Monster Carnival will begin in 10 seconds!"
	cpqDeclined        = "You have declined an invitation from "
	cpqChallengeScript = "cpqchallenge"
	cpqLobbyWait       = 3 * time.Minute
	cpqLobbyClockDelay = 1500 * time.Millisecond
	cpqStartClock      = 10
	cpqStart           = 11 * time.Second
	cpqLevelDifference = 10
)

// cpqLobbyNotes are what a party reads while it waits in a field, and after how long.
var cpqLobbyNotes = []struct {
	after time.Duration
	note  string
}{
	{3 * time.Second, "You will receive invitations from other parties for the next 3 minutes."},
	{15 * time.Second, "The team that earns more Carnival Points (CP) in 10 minutes by defeating monsters will win the match."},
	{30 * time.Second, `You may select "Summon Monsters", "Skill", or "Protector" as your tactic during the Monster Carnival. Use Tab and F1~F12 for quicker access!`},
	{45 * time.Second, "When in the Monster Carnival, you will not lose EXP upon death."},
}

// cpqGame is one of the two carnivals.
type cpqGame struct {
	lobby, step, fields    int32
	revival, match, result int32 // what a field's other maps add to its lobby and field
	exit                   int32
	least, most            int32 // the levels
}

var cpqGames = map[bool]cpqGame{
	true:  {lobby: 980000100, step: 100, fields: 6, revival: 2, match: 1, result: 1, exit: 980000000, least: 30, most: 50},
	false: {lobby: 980031000, step: 1000, fields: 3, revival: 200, match: 100, result: 100, exit: 980030000, least: 51, most: 70},
}

func (g cpqGame) lobbyOf(field int32) int32 { return g.lobby + field*g.step }

// sizes are the fewest and the most of a party that a field takes: getCPQMinSize and
// getCPQMaxSize.
func (srv *Server) cpqSizes(cpq1 bool, field int32) (fewest, most int) {
	two := int32(2)
	if cpq1 {
		two = 4
	}
	fewest, most = 3, 6
	if field < two {
		fewest = 2
	}
	if cpq1 || field < 2 {
		most = 4
	}
	if game, ok := srv.data.(*NPCs); ok && game.scripts.Settings.SoloExpeditions {
		fewest = 1
	}
	return fewest, most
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

func roomOf(where channelKey, cpq1 bool, field int32) cpqRoom {
	if !cpq1 {
		field += 100
	}
	return cpqRoom{where, field}
}

// cpqChallenge is a match that the party leader in a lobby has yet to accept.
type cpqChallenge struct {
	cpq1              bool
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

// cpqTaken is NPCConversationManager.java isCPQFieldTaken.
func (t *npcTalk) fieldTaken(cpq1 bool, field int32) bool {
	srv, game, where := t.s.srv, cpqGames[cpq1], t.here()
	srv.pq.mu.Lock()
	used := srv.pq.rooms[roomOf(where, cpq1, field)]
	srv.pq.mu.Unlock()
	lobby := game.lobbyOf(field)
	return used || len(srv.membersOn(fieldKey{where.world, where.channel, lobby, 0})) > 0 ||
		len(srv.membersOn(fieldKey{where.world, where.channel, lobby + game.revival, 0})) > 0
}

// waitingLeader is getCPQWaitingLeader: the leader of the party that waits in a field.
func (t *npcTalk) waitingLeader(cpq1 bool, field int32) (*member, []partyMember) {
	srv, game, where := t.s.srv, cpqGames[cpq1], t.here()
	if field < 0 || field >= game.fields {
		return nil, nil
	}
	srv.pq.mu.Lock()
	used := srv.pq.rooms[roomOf(where, cpq1, field)]
	srv.pq.mu.Unlock()
	if used {
		return nil, nil
	}
	for _, m := range srv.membersOn(fieldKey{where.world, where.channel, game.lobbyOf(field), 0}) {
		if id, leader, members := srv.partyRoster(m.id); id != 0 && leader == m.id {
			return m, members
		}
	}
	return nil, nil
}

func averageLevel(members []partyMember) int {
	sum := 0
	for _, m := range members {
		sum += int(m.level)
	}
	return sum / max(len(members), 1)
}

// CPQFields is the list of sendCPQFields.
func (t *npcTalk) CPQFields(cpq1 bool) string {
	var fields strings.Builder
	for i := range cpqGames[cpq1].fields {
		var about string
		if leader, members := t.waitingLeader(cpq1, i); leader != nil {
			about = fmt.Sprintf("%s/%dusers/Avg. Level %d", leader.name, len(members), averageLevel(members))
		} else if !t.fieldTaken(cpq1, i) {
			fewest, most := t.s.srv.cpqSizes(cpq1, i)
			about = fmt.Sprintf("%d~%d ppl", fewest, most)
		} else {
			continue
		}
		fmt.Fprintf(&fields, "#L%d# Carnival Field %d(%s)#l\r\n", i, i+1, about)
	}
	return fields.String()
}

// CPQWaitingParty is getCPQWaitingLeader with the leader's party.
func (t *npcTalk) CPQWaitingParty(cpq1 bool, field int32) ([]script.PartyMember, bool) {
	leader, members := t.waitingLeader(cpq1, field)
	if leader == nil {
		return nil, false
	}
	all := make([]script.PartyMember, len(members))
	for i, m := range members {
		all[i] = script.PartyMember{ID: m.id, Name: m.name, Level: m.level, JobID: int32(m.job), MapID: m.mapID, Channel: int32(m.channel), Online: m.online}
	}
	return all, true
}

// WhyNotCPQ is NPCConversationManager.java whyNotCPQ.
func (t *npcTalk) WhyNotCPQ(cpq1 bool) string {
	srv, game, where := t.s.srv, cpqGames[cpq1], t.here()
	_, _, members := srv.partyRoster(t.p.Char.ID)
	if members == nil {
		panic("there is no party") // Java fails here
	}
	here := srv.membersOn(fieldKey{where.world, where.channel, t.p.Map.ID(), t.p.instance})
	for _, one := range members {
		i := slices.IndexFunc(here, func(m *member) bool { return m.id == one.id })
		level := int32(one.level)
		if i >= 0 {
			level = int32(here[i].now.Load().level)
		}
		if level < game.least || level > game.most {
			return fmt.Sprintf("One of the members in your party may not be Level %d~%d. Please alter your party to meet the requirements.", game.least, game.most)
		}
		if i < 0 {
			return cpqNotHere
		}
	}
	return ""
}

// WhyNotCPQField is NPCConversationManager.java whyNotCPQField.
func (t *npcTalk) WhyNotCPQField(cpq1 bool, field int32) string {
	if field < 0 || field >= cpqGames[cpq1].fields {
		return cpqFindError
	}
	_, _, mine := t.s.srv.partyRoster(t.p.Char.ID)
	if mine == nil {
		panic("there is no party") // Java fails here
	}
	fewest, most := t.s.srv.cpqSizes(cpq1, field)
	if leader, theirs := t.waitingLeader(cpq1, field); leader != nil {
		difference := averageLevel(theirs) - averageLevel(mine)
		switch {
		case len(theirs) != len(mine):
			return cpqSizes
		case cpq1 && max(difference, -difference) > cpqLevelDifference:
			return cpqUnfair
		case t.s.srv.pq.isChallenged(leader.id):
			return cpqChallengeAnswer
		}
	} else if t.fieldTaken(cpq1, field) {
		return cpqTaken
	} else if len(mine) < fewest || len(mine) > most {
		return fmt.Sprintf("Carnival Field %d can only be opened to a party of %d~%d. Please organize your party to meet this requirement.", field+1, fewest, most)
	}
	return ""
}

// showCPQClock shows the clock a little later, as whoever has just come in still loads
// the map.
func (srv *Server) showCPQClock(where channelKey, mapID int32, seconds int32) {
	srv.after(cpqLobbyClockDelay, func() { srv.toMapOf(where, mapID, clockShown(seconds)) })
}

// EnterCPQLobby is NPCConversationManager.java enterCPQLobby.
func (t *npcTalk) EnterCPQLobby(cpq1 bool, field int32) string {
	no := t.WhyNotCPQ(cpq1)
	if no == "" {
		no = t.WhyNotCPQField(cpq1, field)
	}
	if no != "" {
		return no
	}
	if t.fieldTaken(cpq1, field) { // since they were asked
		return cpqChanged
	}
	srv, where := t.s.srv, t.here()
	lobby, exit, asker := cpqGames[cpq1].lobbyOf(field), t.p.Map.ID(), t.p.Char.ID
	if m, err := srv.maps.Map(lobby); err != nil || m == nil {
		srv.log.Error("no carnival lobby", "map", lobby, "error", err)
		return ""
	}
	_, _, members := srv.partyRoster(asker)
	for _, m := range srv.partyHere(where, members) {
		id := m.id
		srv.pq.setChallenged(id, false)
		turn := srv.pq.newLobbyTurn(id)
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(lobby, portalByID(0)); err != nil {
				panic(err)
			}
		})
		srv.pq.setLobbyTimer(id, srv.after(cpqLobbyWait, func() {
			if !srv.pq.lobbyDue(id, turn) {
				return
			}
			if o, _ := srv.findOnlineByID(where.world, id); o != nil {
				srv.changeMember(o, func(n *npcTalk) {
					if n.p.Map.ID() != lobby {
						return
					}
					if err := n.s.changeMap(exit, portalByID(0)); err != nil {
						panic(err)
					}
				})
			}
		}))
	}
	srv.showCPQClock(where, lobby, int32(cpqLobbyWait/time.Second))
	for _, note := range cpqLobbyNotes {
		srv.after(note.after, func() {
			on := srv.membersOn(fieldKey{where.world, where.channel, lobby, 0})
			if slices.ContainsFunc(on, func(m *member) bool { return m.id == asker }) {
				srv.toMapOf(where, lobby, chat.ServerNotice(6, note.note))
			}
		})
	}
	return ""
}

func portalByID(id int) func(*gamemap.Map) *gamemap.Portal {
	return func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(id) }
}

// tellParty sends a line to all of the party of a character: MatchCheckerCPQChallenge.java.
func (srv *Server) tellParty(where channelKey, character int32, text string) {
	_, _, members := srv.partyRoster(character)
	for _, m := range srv.partyHere(where, members) {
		m.send(chat.ServerNotice(6, text))
	}
}

// ChallengeCPQ is NPCConversationManager.java challengeCPQ.
func (t *npcTalk) ChallengeCPQ(cpq1 bool, field int32) string {
	srv, where := t.s.srv, t.here()
	no := t.WhyNotCPQ(cpq1)
	if no == "" {
		no = t.WhyNotCPQField(cpq1, field)
	}
	if no != "" {
		return no
	}
	leader, _ := t.waitingLeader(cpq1, field)
	if leader == nil {
		return cpqFindError
	}
	if !srv.pq.challenge(&cpqChallenge{cpq1, t.p.Char.ID, leader.id}) {
		return cpqChallengeAnswer
	}
	// MatchCheckerCPQChallenge.java onMatchCreated: the leader in the lobby is asked.
	name, npc := cpqChallengeScript, int32(0)
	if !cpq1 {
		name += "2"
	}
	if game := t.game(); game != nil {
		if cm := game.scripts.NPCConversation(t.client); cm != nil {
			npc = cm.NPC()
		}
	}
	_, _, mine := srv.partyRoster(t.p.Char.ID)
	party, id := scriptMembers(mine), leader.id
	leader.session.post(func(p *Player) {
		n := p.session.npcTalk()
		if !n.game().scripts.StartNPCWithParty(n.client, npc, name, party) {
			srv.pq.dismiss(id)
		}
	})
	srv.tellParty(where, t.p.Char.ID, cpqChallengeSent)
	return ""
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
		srv.tellParty(t.here(), c.challenger, cpqChallengeDenied)
		srv.toMapOf(t.here(), t.p.Map.ID(), chat.ServerNotice(6, cpqDeclined+challenger.name))
		return
	}
	t.startCPQ(c.cpq1, c.challenger)
	srv.pq.setChallenged(c.challenger, false)
}

// StartCPQ is NPCConversationManager.java startCPQ.
func (t *npcTalk) StartCPQ(challenger *script.Client, cpq1 bool) {
	if challenger != nil {
		t.startCPQ(cpq1, challenger.Player.ID())
	}
}

// CancelCPQLobby is NPCConversationManager.java cancelCPQLobby.
func (t *npcTalk) CancelCPQLobby() {
	srv := t.s.srv
	srv.pq.setLobbyTimer(t.p.Char.ID, nil)
	_, _, members := srv.partyRoster(t.p.Char.ID)
	for _, m := range members {
		srv.pq.setLobbyTimer(m.id, nil)
	}
}

func (t *npcTalk) startCPQ(cpq1 bool, challenger int32) {
	srv, game, where := t.s.srv, cpqGames[cpq1], t.here()
	host, lobby := t.p.Char.ID, t.p.Map.ID()
	field := (lobby - game.lobby) / game.step
	red, _, ours := srv.partyRoster(host)
	blue, _, theirs := srv.partyRoster(challenger)
	if field < 0 || field >= game.fields || lobby != game.lobbyOf(field) || red == 0 || blue == 0 || ours == nil {
		return // they, or the challengers, have left meanwhile
	}
	t.CancelCPQLobby()
	for _, m := range srv.partyHere(where, theirs) {
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(lobby, portalByID(0)); err != nil {
				panic(err)
			}
		})
	}
	srv.showCPQClock(where, lobby, cpqStartClock)
	for _, m := range srv.partyHere(where, append(slices.Clone(ours), theirs...)) {
		m.send(chat.ServerNotice(6, cpqSoon))
	}
	srv.after(cpqStart, func() {
		nowRed, _, ours := srv.partyRoster(host)
		nowBlue, _, theirs := srv.partyRoster(challenger)
		if nowRed == red && nowBlue == blue && len(ours) == len(theirs) &&
			srv.cpqReady(where, cpq1, field, ours) && srv.cpqReady(where, cpq1, field, theirs) {
			srv.startCarnival(where, cpq1, field, ours, theirs)
			return
		}
		srv.leaveCPQLobby(where, cpq1, lobby)
	})
}

// cpqReady is NPCConversationManager.java isCPQReady: all of a party are in the lobby, at
// the level for it, and as many as the field takes.
func (srv *Server) cpqReady(where channelKey, cpq1 bool, field int32, members []partyMember) bool {
	game := cpqGames[cpq1]
	fewest, most := srv.cpqSizes(cpq1, field)
	if len(members) < fewest || len(members) > most {
		return false
	}
	on := srv.membersOn(fieldKey{where.world, where.channel, game.lobbyOf(field), 0})
	for _, p := range members {
		i := slices.IndexFunc(on, func(m *member) bool { return m.id == p.id })
		if i < 0 {
			return false
		}
		if level := int32(on[i].now.Load().level); level < game.least || level > game.most {
			return false
		}
	}
	return true
}

// leaveCPQLobby is NPCConversationManager.java leaveCPQLobby.
func (srv *Server) leaveCPQLobby(where channelKey, cpq1 bool, lobby int32) {
	for _, m := range srv.membersOn(fieldKey{where.world, where.channel, lobby, 0}) {
		srv.pq.setLobbyTimer(m.id, nil)
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(cpqGames[cpq1].exit, portalByID(0)); err != nil {
				panic(err)
			}
			n.tell(5, cpqError)
		})
	}
}

// pqPartyLeft is what the party quests do when a player leaves its party.
func (s *session) pqPartyLeft() {
	p := s.player
	if p == nil {
		return
	}
	s.srv.pq.dismiss(p.Char.ID)
	if in := p.misc.carnival; in != nil {
		s.carnivalLeave(in.match, true)
	}
}

// enterCarnival takes a player out of its match if it has come to a map of neither the
// field nor its revival room, and shows one that stays the clock and the points.
// Port of the carnival in server/maps/MapleMap.java addPlayer and of playerEntered in
// server/partyquest/MonsterCarnival.java. srv.mu must be held.
func (s *session) enterCarnival() {
	me := s.player
	if isAriantArena(me.Map.ID()) {
		s.send(clockShown(int32(ariantLength / time.Second)))
	}
	in := me.misc.carnival
	if in == nil || in.match == nil {
		return
	}
	c := in.match
	if at := int(me.Map.ID()); at != int(c.mapID) && (c.land == nil || at != c.land.ReturnMap) {
		s.later(func(p *Player) { p.session.carnivalLeave(c, false) })
		return
	}
	s.send(clockShown(c.secondsLeft(s.srv.now())))
	team, other := &c.teams[in.team], &c.teams[1-in.team]
	w := packet.NewOpcodeWriter(opcodes.Send_MONSTER_CARNIVAL_START)
	w.WriteByteInt(in.team)
	for _, n := range []int32{in.cp, in.total, team.cp, team.total, other.cp, other.total} {
		w.WriteShort(int(n))
	}
	for _, times := range team.summoned {
		w.WriteByteInt(times)
	}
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
