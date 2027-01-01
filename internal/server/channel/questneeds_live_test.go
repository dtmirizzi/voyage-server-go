package channel

import (
	"strconv"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
)

// Each kind of requirement of a quest, against a player who does not meet it and then one
// who does.
func TestQuestRequirements(t *testing.T) {
	t.Parallel()
	check, err := data.Parse([]byte(`{
		"201": {"0": {"lvmin": 40}},
		"202": {"0": {"lvmax": 40}},
		"203": {"0": {"job": {"0": 100, "1": 200}}},
		"204": {"0": {"money": 9000}},
		"205": {"0": {"quest": {"0": {"id": 100, "state": 2}}}},
		"206": {"0": {"questComplete": 1}},
		"207": {"0": {"mbmin": 2}},
		"208": {"0": {"pet": {"0": {"id": 5000000}}}},
		"209": {"0": {"pettamenessmin": 50}},
		"210": {"0": {"interval": 60}},
		"211": {"0": {"npc": 1102005, "fieldEnter": {"0": 1}, "end": "2099010100"}},
		"212": {"0": {"end": "2000010100"}},
		"213": {"0": {"buff": 1}}
	}`), "Check.img")
	if err != nil {
		t.Fatal(err)
	}
	book := testBook(t)
	book.quest = func(name string) *data.Node {
		if name == "Check.img" {
			return check
		}
		return nil
	}
	d := newDuo(t, fakeData{}, newMobMap(1), func(p *Player) {
		p.Char.Level, p.Char.Meso = 30, 10
		p.Cards, p.Pets, p.Quests = nil, [3]*Pet{}, nil
	})
	meets := func() (met map[int]bool) {
		d.change(t, 200, func(p *Player) {
			talk := p.session.npcTalk()
			met = make(map[int]bool)
			for id := 201; id <= 213; id++ {
				met[id] = talk.meets(book.def(int16(id)), atStart, kizan)
			}
		})
		return met
	}
	want := func(when string, got map[int]bool, yes ...int) {
		t.Helper()
		expected := map[int]bool{}
		for _, id := range yes {
			expected[id] = true
		}
		for id, met := range got {
			if met != expected[id] {
				t.Errorf("%s: quest %s met = %v", when, strconv.Itoa(id), met)
			}
		}
	}
	// A quest done a moment ago can't be done again yet; the others are met or not.
	d.change(t, 200, func(p *Player) {
		p.Quests = append(p.Quests, &Quest{ID: 210, Status: questCompleted, CompletedAt: d.now().UnixMilli()})
	})
	got := meets()
	// quest 206 counts the one just completed
	want("before", got, 202, 206, 211)
	d.change(t, 200, func(p *Player) {
		p.Char.Level, p.Char.Meso, p.Char.Job = 41, 9000, character.Job(200)
		p.quest(210).CompletedAt = d.now().Add(-2 * time.Hour).UnixMilli()
		p.Quests = append(p.Quests, &Quest{ID: 100, Status: questCompleted})
		p.Cards = []MonsterCard{{ID: 2380000, Level: 1}, {ID: 2380001, Level: 1}}
		p.Pets[0] = &Pet{ItemID: 5000000, Tameness: 60}
	})
	want("after", meets(), 201, 203, 204, 205, 206, 207, 208, 209, 210, 211)
}

func TestTimeLeft(t *testing.T) {
	t.Parallel()
	for ms, want := range map[int64]string{
		5_000:     "5 seconds",
		65_000:    "1 minutes, 5 seconds",
		7_265_000: "2 hours, 1 minutes, 5 seconds",
	} {
		if got := timeLeft(ms); got != want {
			t.Errorf("%d: %q", ms, got)
		}
	}
}
