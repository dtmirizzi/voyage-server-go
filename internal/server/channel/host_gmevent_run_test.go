package channel

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// OXAnswer makes every answer O.
func (pqGameData) OXAnswer(int, int) (int, bool) { return 0, true }

// courseMap is a map of an event, that leads out through join00.
func courseMap() string {
	return `{"info": {"returnMap": 109050001, "VRTop": -500, "VRBottom": 500, "VRLeft": -900, "VRRight": 900},
		"foothold": {"1": {"0": {"1": {"x1": -900, "y1": 100, "x2": 900, "y2": 100, "prev": 0, "next": 0}}}},
		"portal": {"0": {"pn": "sp", "pt": 0, "x": 0, "y": 90, "tm": 999999999, "tn": ""},
			"1": {"pn": "join00", "pt": 2, "x": 0, "y": 90, "tm": 109050001, "tn": "sp"}}}`
}

func newCourse(t *testing.T, mapID int32) *pqServer {
	t.Helper()
	return newPQServer(t, mapID, map[int32]string{mapID: courseMap(), 109050001: courseMap(), eventFitnessLast: courseMap()}, nil,
		func(p *Player) {
			if p.Char.ID == 200 {
				p.Char.GMLevel = 3
			}
		})
}

func (p *pqServer) command(id int32, text string) string {
	p.clients[id].send(req(opcodes.Recv_GENERAL_CHAT, text, int8(0)))
	return p.got(id)
}

// join takes a player through the portal join00.
func (p *pqServer) join(id int32) string {
	p.clients[id].send(req(opcodes.Recv_CHANGE_MAP, int8(0), int32(-1), "join00", int16(0), int8(0)))
	return p.got(id)
}

func (p *pqServer) onMapNow(t *testing.T, id int32) int32 {
	t.Helper()
	return onSession(t, p.testServer, id, func(s *session) int32 { return s.player.Map.ID() })
}

func text(kind chat.NoticeType, s string) string { return wire(chat.ServerNotice(kind, s)) }

// Fitness.java, the portal join00 and !stopmapevent.
func TestPhysicalFitness(t *testing.T) {
	t.Parallel()
	p := newCourse(t, eventFitness)
	wantPacket(t, p.join(210), wire(blockedMap(1)), "the portal before the event")

	got := p.command(200, "!startmapevent")
	for _, want := range []*packet.Writer{clockShown(900), chat.ServerNotice(chat.NoticeBlue, portalOpenedText)} {
		wantPacket(t, got, wire(want), "starting")
	}
	// half a minute in, the first message
	onSession(t, p.testServer, 200, func(s *session) bool {
		s.player.fitness.started = s.srv.now().Add(-fitnessFirstMessage)
		return true
	})
	if p.later.ring(fitnessFirstMessage) != 1 {
		t.Fatal("no messages are due")
	}
	wantPacket(t, p.got(200), text(chat.NoticeBlue, fitnessMessages[len(fitnessMessages)-1].text), "the first message")
	// and a while later the last one, then none
	onSession(t, p.testServer, 200, func(s *session) bool {
		s.player.fitness.started = s.srv.now().Add(-fitnessTime + 10*time.Second)
		return true
	})
	p.later.ring(fitnessMessageEvery)
	wantPacket(t, p.got(200), text(chat.NoticeBlue, fitnessMessages[0].text), "the last message")

	// the end takes the player off the course
	if p.later.ring(fitnessTime) != 1 {
		t.Fatal("no end is due")
	}
	p.waitMap(t, 200, 109050001)
	// off the course the messages stop the clock
	p.got(200)
	p.later.ring(fitnessMessageEvery)
	p.got(200)
	if onSession(t, p.testServer, 200, func(s *session) bool { return s.player.fitness.running() }) {
		t.Error("the clock still runs")
	}

	// the event is on, so the portal stays open for who comes, until it is stopped
	if got := p.join(210); p.onMapNow(t, 210) != 109050001 {
		t.Errorf("the open portal: %s", got)
	}
}

func TestOlaOla(t *testing.T) {
	t.Parallel()
	p := newCourse(t, eventOlaOla1)
	wantPacket(t, p.command(200, "!startmapevent"), wire(clockShown(360)), "starting")
	p.command(200, "!stopmapevent")

	// who enters sees its clock, and once the event is stopped finds the portal closed
	onSession(t, p.testServer, 200, func(s *session) bool {
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		s.srv.enterEventMap(s.player)
		return true
	})
	wantPacket(t, p.got(200), wire(clockShown(359))[:4], "the clock of who enters")
	wantPacket(t, p.join(210), wire(blockedMap(1)), "the stopped event")

	p.later.ring(olaTime)
	p.waitMap(t, 200, 109050001)
	if onSession(t, p.testServer, 200, func(s *session) bool { return s.player.ola.running() }) {
		t.Error("the clock still runs")
	}
}

// LeaveEventCommand.java and ChangeMapHandler.java stop the clocks.
func TestEventClocksStop(t *testing.T) {
	t.Parallel()
	p := newCourse(t, eventFitness)
	p.command(200, "!startmapevent")
	onSession(t, p.testServer, 200, func(s *session) bool {
		s.player.remember("EVENT", savedLocation{109050001, 0})
		return true
	})
	p.command(200, "@leaveevent")
	p.waitMap(t, 200, 109050001)
	if onSession(t, p.testServer, 200, func(s *session) bool { return s.player.fitness != nil }) {
		t.Error("leaving kept the clock")
	}
	p.do(t, 210, func(n *npcTalk) {
		if err := n.s.changeMap(eventFitnessLast, portalByID(0)); err != nil {
			panic(err)
		}
		n.s.player.fitness = &eventRun{duration: fitnessTime}
		n.s.player.mapLoaded = true
	})
	p.got(210)
	p.join(210)
	if onSession(t, p.testServer, 210, func(s *session) bool { return s.player.fitness.running() }) {
		t.Error("the end of the course kept the clock")
	}
}

// OxQuiz.java.
func TestOxQuiz(t *testing.T) {
	t.Parallel()
	p := newCourse(t, eventOxQuiz)
	p.do(t, 210, func(n *npcTalk) { // on the X side, the wrong one
		n.p.Position = packet.Point{X: -500, Y: 50}
		n.s.srv.publish(n.p)
	})
	got := p.command(200, "!startmapevent")
	round := onSession(t, p.testServer, 200, func(s *session) int {
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		return s.srv.fields[s.player.field()].quiz.round
	})
	wantPacket(t, got, wire(oxQuizPacket(round, 1)), "the question")
	p.got(210)

	quiz := func(f func(q *oxQuiz)) {
		p.mu.Lock()
		defer p.mu.Unlock()
		f(p.fields[fieldKey{0, 1, eventOxQuiz, 0}].quiz)
	}
	quiz(func(q *oxQuiz) { q.gms = -5 }) // as if many played
	p.later.ring(oxAnswerTime)
	wantPacket(t, p.got(200), text(chat.NoticeBlue, "Correct!"), "the right side")
	p.waitMap(t, 210, 109050001)
	quiz(func(q *oxQuiz) {
		if q.question != 2 {
			t.Errorf("question %d", q.question)
		}
	})

	// two or fewer besides the game masters end it
	p.later.ring(oxAnswerTime)
	got = p.got(200)
	wantPacket(t, got, text(chat.NoticeLightBlue, "The event has ended"), "the end")
	quiz(func(q *oxQuiz) {
		if q != nil {
			t.Error("the quiz goes on")
		}
	})
}

// The answers are those of Etc/OXQuiz.img.
func TestOxAnswers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, sub := range []string{"Character", "Quest", "Skill", "Mob", "Etc"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "Etc", "OXQuiz.img.json"), []byte(`{"1": {"1": {"a": 0}, "2": {"a": 1}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := OpenAssets(dir, discard)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for q := range 3 {
		answer, ok := a.OXAnswer(1, q+1)
		got = append(got, fmt.Sprint(answer, ok))
	}
	if want := []string{"0 true", "1 true", "0 false"}; !slices.Equal(got, want) {
		t.Errorf("answers %v", got)
	}
}
