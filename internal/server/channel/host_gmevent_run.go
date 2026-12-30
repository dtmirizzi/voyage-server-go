package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The physical fitness test and Ola Ola: a player is on a clock, and the portal to the
// course opens. Port of server/events/gm/Fitness.java and Ola.java, and of what
// MapleMap.java does with the portal join00.

// Port of constants/id/MapId.java.
const (
	eventOxQuiz      = 109020001
	eventFindJewel   = 109010000
	eventFitness     = 109040000
	eventFitnessLast = 109040004
	eventOlaOla0     = 109030001
	eventOlaOla1     = 109030101
	eventOlaOla4     = 109030401
	eventOlaLast1    = 109030003
	eventOlaLast2    = 109030103
	eventOlaMax      = 109030403
)

const (
	fitnessTime = 900 * time.Second
	olaTime     = 360 * time.Second

	// TimerManager.register(r, 5000, 29500) in Fitness.java: first after 29.5 s, then
	// every 5.
	fitnessFirstMessage = 29500 * time.Millisecond
	fitnessMessageEvery = 5 * time.Second
)

const portalOpenedText = "The portal has now opened. Press the up arrow key at the portal to enter."

func isFitnessMap(id int32) bool { return id >= eventFitness && id <= eventFitnessLast }
func isOlaMap(id int32) bool     { return id >= eventOlaOla0 && id <= eventOlaMax }

// isStartingEventMap is the port of MapleMap.java isStartingEventMap.
func isStartingEventMap(id int32) bool {
	return id == eventFitness || id == eventOxQuiz || id == eventFindJewel || id == eventOlaOla0 || id == eventOlaOla1
}

// eventRun is one player's clock in such an event. Its owner's alone.
type eventRun struct {
	duration      time.Duration // 0 once reset
	started       time.Time
	end, messages *time.Timer
}

func (r *eventRun) running() bool { return r != nil && r.duration > 0 }

func (r *eventRun) left(now time.Time) time.Duration { return r.duration - now.Sub(r.started) }

// reset is resetTimes.
func (r *eventRun) reset() {
	if r == nil {
		return
	}
	r.duration, r.started = 0, time.Time{}
	for _, t := range []*time.Timer{r.end, r.messages} {
		if t != nil {
			t.Stop()
		}
	}
}

// laterFor runs f as the session's player after a while. It does nothing if the player has
// left.
func (s *session) laterFor(after time.Duration, f func()) *time.Timer {
	return s.srv.after(after, func() { s.post(func(*Player) { f() }) })
}

// returnToTown is chr.changeMap(chr.getMap().getReturnMap()).
func (s *session) returnToTown() {
	m := mapData(s.player.Map)
	if m == nil || m.ReturnMap == gamemap.MapIDNone {
		return
	}
	if err := s.changeMap(int32(m.ReturnMap), randomSpawnPoint); err != nil {
		s.log.Warn("cannot leave the event", "map", m.ReturnMap, "err", err)
	}
}

// startRun makes a run of so long, shows its clock and opens the portal. messages are the
// repeating ones of the fitness test.
func (s *session) startRun(duration time.Duration, messages func(*eventRun)) *eventRun {
	run := &eventRun{duration: duration, started: s.srv.now()}
	run.end = s.laterFor(duration, func() {
		id := s.player.Map.ID()
		if duration == fitnessTime {
			if isFitnessMap(id) {
				s.returnToTown()
			}
			return
		}
		if isOlaMap(id) {
			s.returnToTown()
		}
		run.reset()
	})
	s.srv.setEventStarted(s.player.field(), true)
	s.send(clockShown(int32(duration / time.Second)))
	if messages != nil {
		messages(run)
	}
	s.srv.setEventPortal(s.player.field(), true)
	s.tell(chat.NoticeBlue, portalOpenedText)
	return run
}

// startFitness is Fitness.java startFitness.
func (s *session) startFitness() {
	s.player.fitness = s.startRun(fitnessTime, func(run *eventRun) {
		var tick func()
		tick = func() {
			run.messages = s.laterFor(fitnessMessageEvery, tick)
			s.fitnessMessage(run)
		}
		run.messages = s.laterFor(fitnessFirstMessage, tick)
	})
}

// startOla is Ola.java startOla.
func (s *session) startOla() { s.player.ola = s.startRun(olaTime, nil) }

// fitnessMessages are what is said when so many seconds are left, within a second.
var fitnessMessages = []struct {
	left int
	text string
}{
	{10, "You have 10 sec left. Those of you unable to beat the game, we hope you beat it next time! Great job everyone!! See you later~"},
	{100, "Alright, you don't have much time remaining. Please hurry up a little!"},
	{240, "The 4th stage is the last one for [The Maple Physical Fitness Test]. Please don't give up at the last minute and try your best. The reward is waiting for you at the very top!"},
	{300, "The 3rd stage offers traps where you may see them, but you won't be able to step on them. Please be careful of them as you make your way up."},
	{360, "For those who have heavy lags, please make sure to move slowly to avoid falling all the way down because of lags."},
	{500, "Please remember that if you die during the event, you'll be eliminated from the game. If you're running out of HP, either take a potion or recover HP first before moving on."},
	{600, "The most important thing you'll need to know to avoid the bananas thrown by the monkeys is *Timing* Timing is everything in this!"},
	{660, "The 2nd stage offers monkeys throwing bananas. Please make sure to avoid them by moving along at just the right timing."},
	{700, "Please remember that if you die during the event, you'll be eliminated from the game. You still have plenty of time left, so either take a potion or recover HP first before moving on."},
	{780, "Everyone that clears [The Maple Physical Fitness Test] on time will be given an item, regardless of the order of finish, so just relax, take your time, and clear the 4 stages."},
	{840, "There may be a heavy lag due to many users at stage 1 all at once. It won't be difficult, so please make sure not to fall down because of heavy lag."},
	{870, "[MapleStory Physical Fitness Test] consists of 4 stages, and if you happen to die during the game, you'll be eliminated from the game, so please be careful of that."},
}

// fitnessMessage is what Fitness.java checkAndMessage does each time.
func (s *session) fitnessMessage(run *eventRun) {
	if s.player.fitness == nil {
		run.reset()
	}
	if !isFitnessMap(s.player.Map.ID()) {
		run.reset()
		return
	}
	left := run.left(s.srv.now())
	for _, m := range fitnessMessages {
		at := time.Duration(m.left) * time.Second
		if left > at-time.Second && left < at+time.Second {
			s.tell(chat.NoticeBlue, m.text)
			return
		}
	}
}

// finishEventRun stops the clock of who gets to the end of the course.
// Port of the last maps in net/server/channel/handlers/ChangeMapHandler.java.
func (s *session) finishEventRun() {
	switch s.player.Map.ID() {
	case eventFitnessLast:
		s.player.fitness.reset()
	case eventOlaLast1, eventOlaLast2:
		s.player.ola.reset()
	}
}

// ---- the map ----

// eventClocks are the clocks a player sees on the map it enters. srv.mu must be held by the
// player's owner. Port of the fitness, Ola Ola and join00 parts of MapleMap.java addPlayer.
func (srv *Server) enterEventMap(p *Player) {
	if f := srv.fields[p.field()]; f != nil && isStartingEventMap(p.Map.ID()) && !f.eventStarted {
		setEventPortalOf(f, false)
	}
	for _, run := range []*eventRun{p.fitness, p.ola} {
		if run.running() {
			p.send(clockShown(int32(run.left(srv.now()) / time.Second)))
		}
	}
}

func (srv *Server) setEventStarted(key fieldKey, on bool) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if f := srv.fields[key]; f != nil {
		f.eventStarted = on
	}
}

func (srv *Server) setEventPortal(key fieldKey, open bool) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if f := srv.fields[key]; f != nil {
		setEventPortalOf(f, open)
	}
}

// setEventPortalOf opens or closes the portal join00. srv.mu must be held.
func setEventPortalOf(f *field, open bool) {
	if f.land == nil {
		return
	}
	if portal := f.land.PortalByName("join00"); portal != nil {
		setIn(&f.portalStates, int32(portal.ID), open)
	}
}

// portalOpen is the port of server/maps/GenericPortal.java getPortalStatus.
func (srv *Server) portalOpen(key fieldKey, portal *gamemap.Portal) bool {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if f := srv.fields[key]; f != nil {
		if open, ok := f.portalStates[int32(portal.ID)]; ok {
			return open
		}
	}
	return portal.Status
}

// ---- the Ox quiz ----

// Port of server/events/gm/OxQuiz.java.

const (
	oxAnswerTime = 30 * time.Second
	oxExp        = 200
)

// oxAnswers is what has the answers of Etc/OXQuiz.img.
type oxAnswers interface {
	OXAnswer(round, question int) (int, bool)
}

// oxQuiz is the quiz of a map. Guarded by srv.mu.
type oxQuiz struct {
	round, question int
	gms             int // on the map when the question was asked
}

func (srv *Server) oxAnswer(round, question int) (int, bool) {
	data := srv.data
	if n, ok := data.(*NPCs); ok {
		data = n.GameData
	}
	if a, ok := data.(oxAnswers); ok {
		return a.OXAnswer(round, question)
	}
	return 0, false
}

// Port of tools/PacketCreator.java showOXQuiz.
func oxQuizPacket(round, question int) *packet.Writer {
	w := packet.NewOpcodeWriter(oxQuizOpcode)
	w.WriteByteInt(1) // ask it
	w.WriteByteInt(round)
	w.WriteShort(question)
	return w
}

// startOxQuiz asks the first question on a map, unless a quiz is on.
func (srv *Server) startOxQuiz(key fieldKey) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[key]
	if f == nil || f.quiz != nil {
		return
	}
	// The data has no round 0, so one quiz in nine stops at its first answers, as in Java.
	f.quiz = &oxQuiz{round: int(srv.random(9)), question: 1}
	var all []*member
	srv.onField(key, func(o *member, _ *view) { all = append(all, o) })
	srv.askOx(key, f.quiz, all)
}

// askOx is sendQuestion, for those on the map. srv.mu must be held.
func (srv *Server) askOx(key fieldKey, q *oxQuiz, on []*member) {
	q.gms = 0
	w := oxQuizPacket(q.round, q.question)
	for _, m := range on {
		if m.gmLevel.Load() > 1 {
			q.gms++
		}
		m.send(w)
	}
	srv.after(oxAnswerTime, func() { srv.judgeOx(key, q) })
}

// judgeOx sends home who stands on the wrong side, rewards the others, and goes on to the
// next question while more than two play.
func (srv *Server) judgeOx(key fieldKey, q *oxQuiz) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[key]
	if f == nil || f.quiz != q {
		return
	}
	var on []*member
	var at []packet.Point
	srv.onField(key, func(o *member, v *view) { on, at = append(on, o), append(at, v.position) })
	answer, known := srv.oxAnswer(q.round, q.question)
	if !known && len(on) > 0 {
		srv.log.Error("the Ox quiz has no such question", "round", q.round, "question", q.question)
		return // Java fails here, and the quiz stays
	}
	again := oxQuizPacket(q.round, q.question)
	var stay []*member
	for i, m := range on {
		m.send(again)
		x, y := at[i].X, at[i].Y
		correct := y > -26 && (x > -234 && answer == 0 || x < -234 && answer == 1)
		gm := m.gmLevel.Load() > 1
		if correct || gm {
			stay = append(stay, m)
		}
		s := m.session
		if !s.post(func(*Player) {
			if correct {
				s.tell(chat.NoticeBlue, "Correct!")
			}
			if correct || gm {
				s.npcTalk().gainExp(oxExp)
			} else {
				s.returnToTown()
			}
		}) {
			s.close()
		}
	}
	switch {
	case q.round == 1 && q.question == 29, (q.round == 2 || q.round == 3) && q.question == 17,
		(q.round == 4 || q.round == 8) && q.question == 12, q.round == 5 && q.question == 26,
		q.round == 9 && q.question == 44, (q.round == 6 || q.round == 7) && q.question == 16:
		q.question = 100
	default:
		q.question++
	}
	if len(stay)-q.gms <= 2 {
		ended := chat.ServerNotice(chat.NoticeLightBlue, "The event has ended")
		for _, m := range stay {
			m.send(ended)
		}
		setEventPortalOf(f, true)
		f.quiz = nil
		return
	}
	srv.askOx(key, q, stay)
}
