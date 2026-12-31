package channel

import (
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Nett's Pyramid: five stages of as many monsters as one can beat, alone or as a party,
// while the Act Gauge runs down; and Pharaoh Yeti's Tomb.
//
// Port of server/partyquest/Pyramid.java, and of startPyramid and enterPharaohsTomb in
// scripting/npc/NPCConversationManager.java.

var (
	_ script.PyramidHost = (*npcTalk)(nil)
	_ script.Pyramid     = (*pyramid)(nil)
)

// From constants/id/MapId.java.
const (
	pyramidDunes     = 926010000
	pyramidResult    = 926010001
	pyramidSoloBase  = 926010100
	pyramidPartyBase = 926020100
)

const (
	pyramidHell        = 3
	pyramidLastStage   = 5
	pyramidSoloRooms   = 5
	pyramidPartyRooms  = 10
	pyramidTick        = time.Second
	pyramidWaveSeconds = 3
	pyramidTombTime    = 60 * time.Second
	yeti               = 9700021
	yetiIn90Seconds    = 9700023 // unseen; the Yeti comes out of it
)

var (
	pyramidLevels = [4][2]int32{{40, 60}, {46, 60}, {51, 60}, {61, 200}} // PyramidMode
	pyramidYetis  = [pyramidLastStage][]int32{{}, {yetiIn90Seconds}, {yeti}, {yeti, yetiIn90Seconds}, {yeti, yeti}}

	// By mode.
	soloDecrease, soloCool, soloMiss    = [4]int32{1, 2, 2, 3}, [4]int32{5, 6, 7, 8}, [4]int32{4, 5, 6, 7}
	partyDecrease, partyCool, partyMiss = [4]int32{3, 3, 5, 8}, [4]int32{5, 5, 8, 7}, [4]int32{10, 12, 14, 15}

	// For so many hits: a Pharaoh's Blessing (or none), and from the second on one use
	// of Rage of Pharaoh.
	pyramidBonusHits = [...]int32{250, 500, 1000, 1500, 2000, 2500, 3000}
	pyramidBonusBuff = [...]int32{2022585, 2022586, 2022587, 0, 2022588, 0, 0}
)

// isRage is Pyramid.java isRage: whether a skill is Rage of Pharaoh.
func isRage(skill int32) bool { return skill%10000000 == 1020 || skill == 20011020 }

type pyramidScore struct {
	kill, cool, miss, skill int32
	bonuses                 int
}

// pyramid is one run. Its mutex may be taken while holding srv.mu, so what it holds is
// never held while calling what takes srv.mu.
type pyramid struct {
	srv      *Server
	where    channelKey
	mode     int32
	firstMap int32

	gaugeTotal, decrease, coolAdd, missSub int32

	mu      sync.Mutex
	scores  map[int32]*pyramidScore
	team    []int32        // those still taking part
	arrived map[int32]bool // those who have been on the stage's map

	stage, seconds, passed, earned, speech int32
	over, won                              bool
}

func (p *pyramid) stageMap() int32 { return p.firstMap + (p.stage-1)*100 }

func (p *pyramid) key(mapID int32) fieldKey {
	return fieldKey{p.where.world, p.where.channel, mapID, 0}
}

// StartPyramid is NPCConversationManager.java startPyramid: "" or what is in the way.
func (t *npcTalk) StartPyramid(mode int32, solo bool) string {
	levels := pyramidLevels[mode] // Java fails on a mode there is not
	srv, where := t.s.srv, t.here()
	team := []*member{t.p.member}
	if !solo {
		_, leader, members := srv.partyRoster(t.p.Char.ID)
		if members == nil || leader != t.p.Char.ID {
			return "leader"
		}
		for _, m := range srv.partyHere(where, members) {
			if m != t.p.member && m.now.Load().mapID == t.p.Map.ID() {
				team = append(team, m)
			}
		}
		if len(team) < 2 || len(team) > 4 || len(team) < len(members) {
			return "party"
		}
	}
	for _, m := range team {
		level := m.now.Load().level
		if m == t.p.member {
			level = int32(t.p.Char.Level)
		}
		if level < levels[0] || level > levels[1] {
			return "level"
		}
	}
	if !srv.startPyramid(where, mode, solo, team) {
		return "full"
	}
	return ""
}

// startPyramid takes the team into a free room, and reports false if all are in use.
func (srv *Server) startPyramid(where channelKey, mode int32, solo bool, team []*member) bool {
	p := &pyramid{
		srv: srv, where: where, mode: mode, scores: map[int32]*pyramidScore{}, arrived: map[int32]bool{},
		gaugeTotal: 200, decrease: partyDecrease[mode], coolAdd: partyCool[mode], missSub: partyMiss[mode],
	}
	base, rooms := int32(pyramidPartyBase), int32(pyramidPartyRooms)
	if solo {
		base, rooms = pyramidSoloBase, pyramidSoloRooms
		p.gaugeTotal, p.decrease, p.coolAdd, p.missSub = 100, soloDecrease[mode], soloCool[mode], soloMiss[mode]
	}
	base += mode * 1000
	for _, m := range team {
		p.team = append(p.team, m.id)
		p.scores[m.id] = &pyramidScore{}
	}
	if !srv.reservePyramidRoom(p, base, rooms) {
		return false
	}
	for _, m := range team {
		srv.changeMember(m, func(n *npcTalk) { n.pyramid = p })
	}
	p.nextStage()
	p.tickLater()
	return true
}

// reservePyramidRoom finds a room whose five maps are empty and that no run holds, whose
// players may still be on their way.
func (srv *Server) reservePyramidRoom(p *pyramid, base, rooms int32) bool {
	srv.pq.mu.Lock()
	defer srv.pq.mu.Unlock()
	for room := range rooms {
		first := base + room
		if srv.pq.pyramids[p.key(first)] != nil {
			continue
		}
		free := true
		for i := int32(0); i < pyramidLastStage && free; i++ {
			free = len(srv.membersOn(p.key(first+i*100))) == 0
		}
		if !free {
			continue
		}
		if to, err := srv.maps.Map(first); err != nil || to == nil {
			srv.log.Error("no pyramid", "map", first, "error", err)
			return false
		}
		p.firstMap = first
		if srv.pq.pyramids == nil {
			srv.pq.pyramids = map[fieldKey]*pyramid{}
		}
		srv.pq.pyramids[p.key(first)] = p
		return true
	}
	return false
}

// emptied clears a map of monsters and drops, and opens its spawn places again.
func (srv *Server) emptied(key fieldKey) *liveMap {
	lm := srv.liveMap(nil, key)
	if lm == nil {
		return nil
	}
	lm.ClearDrops()
	lm.KillAllMonsters()
	lm.locked(func(_ *Server, f *field) {
		for _, point := range f.points {
			point.denied = false
		}
	})
	return lm
}

func (p *pyramid) nextStage() {
	srv := p.srv
	p.mu.Lock()
	mapID := p.firstMap + p.stage*100
	p.mu.Unlock()
	next := srv.emptied(p.key(mapID))

	p.mu.Lock()
	p.stage++
	p.seconds = 180
	if p.stage == 1 {
		p.seconds = 120
	}
	p.passed, p.earned, p.speech = 0, 0, 55+rand.Int32N(7)
	clear(p.arrived)
	stage, seconds, team := p.stage, p.seconds, slices.Clone(p.team)
	scores := maps.Clone(p.scores)
	p.mu.Unlock()

	for _, m := range srv.onlineMembersByIDs(p.where.world, team) {
		p.mu.Lock()
		s := *scores[m.id]
		p.mu.Unlock()
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(mapID, portalByID(0)); err != nil {
				panic(err)
			}
			n.s.sendPyramidCounts(s)
			n.s.send(clockShown(seconds))
			n.s.send(pyramidGauge(0))
			for _, effect := range []string{"killing/first/start", "killing/first/stage", "killing/first/number/" + strconv.Itoa(int(stage))} {
				n.s.send(carnivalEffect(carnivalEffectScreen, effect))
			}
		})
	}
	if next == nil {
		return
	}
	var spots []packet.Point
	next.locked(func(_ *Server, f *field) {
		for _, point := range f.points {
			spots = append(spots, point.at)
		}
	})
	for _, id := range pyramidYetis[stage-1] {
		if len(spots) == 0 {
			break // Java fails
		}
		at := spots[rand.IntN(len(spots))]
		next.SpawnMonster(id, script.Point{X: at.X, Y: at.Y})
	}
}

func energyPacket(info string, amount int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SESSION_VALUE)
	w.WriteMapleString(info)
	w.WriteMapleString(strconv.Itoa(int(amount)))
	return w
}

func pyramidGauge(gauge int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PYRAMID_GAUGE)
	w.WriteInt(gauge)
	return w
}

func (s *session) sendPyramidCounts(score pyramidScore) {
	s.send(energyPacket("massacre_hit", score.kill))
	s.send(energyPacket("massacre_cool", score.cool))
	s.send(energyPacket("massacre_miss", score.miss))
	s.send(energyPacket("massacre_skill", score.skill))
}

func (p *pyramid) tickLater() { p.srv.after(pyramidTick, p.tick) }

// gauge is what is left of the Act Gauge. p.mu must be held.
func (p *pyramid) gauge() int32 { return p.gaugeTotal - p.passed*p.decrease + p.earned }

func (p *pyramid) tick() {
	srv := p.srv
	p.mu.Lock()
	if p.over {
		p.mu.Unlock()
		return
	}
	team, mapID := slices.Clone(p.team), p.stageMap()
	p.mu.Unlock()

	// Whoever died and went on, left or went offline is out; the others play on.
	there := map[int32]bool{}
	online := srv.onlineMembersByIDs(p.where.world, team)
	for _, m := range online {
		there[m.id] = m.channel == p.where.channel && m.now.Load().mapID == mapID
	}

	p.mu.Lock()
	p.team = slices.DeleteFunc(p.team, func(id int32) bool {
		here, on := there[id]
		if here {
			p.arrived[id] = true
		}
		return !on || !here && p.arrived[id]
	})
	p.passed++
	stageOver := p.passed >= p.seconds
	lost := len(p.team) == 0 || !stageOver && p.gauge() <= 0
	p.over = lost || stageOver && p.stage == pyramidLastStage
	p.won = p.over && !lost
	over, passed, left, speech := p.over, p.passed, p.seconds-p.passed, p.speech
	p.mu.Unlock()

	switch {
	case over:
		p.finish()
		return
	case stageOver:
		p.nextStage()
	default:
		if lm := srv.liveMap(nil, p.key(mapID)); lm != nil {
			if passed%pyramidWaveSeconds == 0 {
				lm.InstanceMapRespawn()
			}
			if left == speech {
				p.tell(mapID, carnivalEffect(carnivalEffectScreen, "killing/yeti"+strconv.Itoa(rand.IntN(5))))
			}
		}
	}
	p.tickLater()
}

func (p *pyramid) tell(mapID int32, w *packet.Writer) {
	for _, m := range p.srv.membersOn(p.key(mapID)) {
		m.send(w)
	}
}

func (p *pyramid) finish() {
	srv := p.srv
	p.mu.Lock()
	mapID, team, won, mode := p.stageMap(), slices.Clone(p.team), p.won, p.mode
	p.mu.Unlock()
	if !won {
		p.tell(mapID, carnivalEffect(carnivalEffectScreen, "killing/fail"))
	}
	for _, m := range srv.onlineMembersByIDs(p.where.world, team) {
		srv.changeMember(m, func(n *npcTalk) {
			if won {
				n.UpdateAreaInfo(script.PyramidPassedInfo, strconv.Itoa(int(mode)))
			}
			if err := n.s.changeMap(pyramidResult+mode, portalByID(0)); err != nil {
				panic(err)
			}
		})
	}
	if lm := srv.liveMap(nil, p.key(mapID)); lm != nil {
		lm.ClearDrops()
		lm.KillAllMonsters()
	}
	srv.pq.mu.Lock()
	delete(srv.pq.pyramids, p.key(p.firstMap))
	srv.pq.mu.Unlock()
}

// earn wins back gauge, as far as it is not full. p.mu must be held.
func (p *pyramid) earn(amount int32) { p.earned = min(p.earned+amount, p.passed*p.decrease) }

// pyramidHit is what a blow on a monster did to the run.
type pyramidHit struct {
	harm  bool  // the monster is hurt
	gone  bool  // it is taken off the map for a miss
	buff  int32 // a Pharaoh's Blessing that was won, or 0
	tells []*packet.Writer
	gauge *packet.Writer // for everyone on the map
}

// hit is Pyramid.java hit, for damage of 0 or more dealt to m: harm is false when that does
// it no harm. Character id is on the map of that id.
func (p *pyramid) hit(id, mapID int32, m *mob, damage, skill int32) (h pyramidHit) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.scores[id]
	if p.over || s == nil || mapID != p.stageMap() || m.hp <= 0 {
		return h
	}
	h.harm = damage > 0
	if m.id == yeti && !isRage(skill) {
		h.harm = false
	}
	if h.harm {
		if m.info.Cool && damage >= m.info.CoolDamage && rand.Int32N(100) < m.info.CoolDamageProb {
			s.cool++
			p.earn(p.coolAdd)
			h.gauge = pyramidGauge(p.earned)
			h.tells = append(h.tells, energyPacket("massacre_cool", s.cool))
		} else {
			s.kill++
			p.earn(1)
			h.gauge = pyramidGauge(p.earned)
			h.tells = append(h.tells, energyPacket("massacre_hit", s.kill))
		}
		if s.bonuses < len(pyramidBonusHits) && s.kill+s.cool >= pyramidBonusHits[s.bonuses] {
			h.buff = pyramidBonusBuff[s.bonuses]
			if s.bonuses > 0 {
				s.skill++
				h.tells = append(h.tells, energyPacket("massacre_skill", s.skill))
			}
			s.bonuses++
		}
		return h
	}
	s.miss++
	p.earn(-p.missSub)
	h.gauge = pyramidGauge(p.earned)
	h.tells = append(h.tells, energyPacket("massacre_miss", s.miss))
	h.gone = m.info.RemoveOnMiss
	return h
}

// useRage is Pyramid.java useSkill: false when no Rage of Pharaoh is left.
func (s *session) useRage() bool {
	p := s.npcTalk().pyramid
	if p == nil {
		return false
	}
	p.mu.Lock()
	score := p.scores[s.player.Char.ID]
	if p.over || score == nil || score.skill < 1 {
		p.mu.Unlock()
		return false
	}
	score.skill--
	left := score.skill
	p.mu.Unlock()
	s.send(energyPacket("massacre_skill", left))
	return true
}

// SendScore is Pyramid.java sendScore: the result, once.
func (p *pyramid) SendScore(c *script.Client) {
	s := sessionOf(c)
	if s == nil {
		return
	}
	id := s.player.Char.ID
	p.mu.Lock()
	score := p.scores[id]
	delete(p.scores, id)
	p.team = slices.DeleteFunc(p.team, func(one int32) bool { return one == id })
	won, mode := p.won, p.mode
	p.mu.Unlock()
	t := s.npcTalk()
	t.pyramid = nil
	if score == nil {
		return
	}
	rank, exp := score.result(won, mode)
	s.cancelBuffs(func(b *buff) bool {
		return b.source < 0 && slices.Contains(pyramidBonusBuff[:], -b.source)
	})
	s.send(energyPacket("massacre_hit", score.kill))
	s.send(energyPacket("massacre_cool", score.cool))
	s.send(energyPacket("massacre_miss", score.miss))
	w := packet.NewOpcodeWriter(opcodes.Send_PYRAMID_SCORE)
	w.WriteByteInt(int(rank))
	w.WriteInt(exp)
	s.send(w)
	t.gainExpShown(exp, true, true)
	before, _ := strconv.ParseInt(t.GetAreaInfo(script.PyramidKillsInfo), 10, 32)
	t.UpdateAreaInfo(script.PyramidKillsInfo, strconv.Itoa(int(int32(before)+score.kill+score.cool)))
}

// result works out the rank and the exp of a score.
func (s *pyramidScore) result(won bool, mode int32) (rank byte, exp int32) {
	hits := s.kill + s.cool
	exp = s.kill*2 + s.cool*10
	switch {
	case !won || hits < 500:
		return 4, exp
	case hits >= 3000:
		return 0, exp + 60500 + 5500*mode
	case hits >= 2000:
		return 1, exp + 55000 + 5000*mode
	case hits >= 1500:
		return 2, exp + 46750 + 4250*mode
	}
	return 3, exp + 22000 + 2000*mode
}

// Pyramid is AbstractPlayerInteraction.java getPyramid.
func (t *npcTalk) Pyramid() script.Pyramid {
	if t.pyramid == nil {
		return nil
	}
	return t.pyramid
}

// EnterPharaohsTomb is Pyramid.java enterTomb: a minute with the little Yetis, alone. It
// reports false when every tomb is in use.
func (t *npcTalk) EnterPharaohsTomb(mode int32) bool {
	srv, s := t.s.srv, t.s
	hell := mode == pyramidHell
	first, last, little := int32(926010010), int32(926010069), int32(9700019)
	if hell {
		first, last, little = 926010070, 926010089, 9700029
	}
	srv.pq.tombMu.Lock()
	defer srv.pq.tombMu.Unlock()
	for id := first; id <= last; id++ {
		key := fieldKey{t.p.world, t.p.channel, id, 0}
		if len(srv.membersOn(key)) > 0 {
			continue
		}
		tomb := srv.emptied(key)
		if tomb == nil {
			continue
		}
		if err := s.changeMap(id, portalByID(0)); err != nil {
			panic(err)
		}
		s.send(clockShown(int32(pyramidTombTime / time.Second)))
		s.send(carnivalEffect(carnivalEffectScreen, "killing/bonus/bonus"))
		s.send(carnivalEffect(carnivalEffectScreen, "killing/bonus/stage"))
		for i := range min(30+10*mode, 50) { // on the two ledges and the floor
			spot := script.Point{X: -480 + rand.Int32N(961), Y: 60}
			switch i % 4 {
			case 0:
				spot = script.Point{X: -480 + rand.Int32N(276), Y: -115}
			case 1:
				spot = script.Point{X: 205 + rand.Int32N(276), Y: -115}
			}
			tomb.SpawnMonster(little, spot)
		}
		if before := t.tombClock; before != nil { // they left that one early
			before.Stop()
		}
		t.tombClock = srv.after(pyramidTombTime, func() {
			s.later(func(p *Player) {
				if p.Map.ID() == id {
					if err := p.session.changeMap(pyramidDunes, portalByID(0)); err != nil {
						p.session.log.Error("could not leave the tomb", "err", err)
					}
				}
			})
		})
		return true
	}
	return false
}
