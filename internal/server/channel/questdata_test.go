package channel

import (
	"strconv"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// The parts of the game data that the tests use. 20010 and 20011 are as in the real data;
// the others are made up.
const (
	checkData = `{
		"20010": {"0": {"npc": 1102004, "startscript": "q20010s", "lvmax": 10, "job": {"0": 1000}}, "1": {"npc": 1102005, "endscript": "q20010e"}},
		"20011": {"0": {"npc": 1102005, "startscript": "q20011s", "job": {"0": 1000}, "quest": {"0": {"id": 20010, "state": 2}}},
			"1": {"npc": 1102005, "endscript": "q20011e", "mob": {"0": {"id": 9300328, "count": 1}}}},
		"100": {"0": {"npc": 1102005, "lvmin": 5}, "1": {"npc": 1102005, "item": {"0": {"id": 4000001, "count": 3}}}},
		"101": {"0": {"npc": 1102005, "interval": 60}, "1": {"npc": 1102005, "money": 100}},
		"102": {"0": {"npc": 1102005}, "1": {"npc": 1102005}},
		"103": {"0": {"npc": 1102005}, "1": {"npc": 1102005, "infoNumber": "7103", "infoex": {"0": {"value": "ok"}}}},
		"104": {"0": {"npc": 1102005, "startscript": "x"}, "1": {"npc": 1102005}},
		"106": {"0": {"npc": 1102005}, "1": {"npc": 1102005}},
		"3250": {"1": {"infoNumber": "7067"}},
		"105": {"0": {"npc": 1102005}, "1": {"npc": 1102005, "item": {"0": {"id": 1302000, "count": 1}}}}
	}`
	actData = `{
		"100": {"0": {"item": {"0": {"id": 4000001, "count": 3}}},
			"1": {"exp": 7, "money": 50, "pop": 2, "nextQuest": 101, "item": {"0": {"id": 4000001, "count": -3}, "1": {"id": 2000000, "count": 2}}}},
		"101": {"1": {"money": -100, "item": {"0": {"id": 2000000, "count": 1, "prop": -1}, "1": {"id": 2000001, "count": 1, "prop": -1}}}},
		"106": {"0": {"quest": {"0": {"id": 100, "state": 2}}, "info": "go",
				"skill": {"0": {"id": 1000, "skillLevel": 1}, "1": {"id": 1121000, "skillLevel": 2, "masterLevel": 10, "job": {"0": 1000}},
					"2": {"id": 1121001, "skillLevel": 1, "job": {"0": 112}}, "3": {"id": 9999999, "skillLevel": 1}}},
			"1": {"item": {"0": {"id": 2000000, "count": 1, "gender": 1}, "1": {"id": 2000001, "count": 1, "job": 1024},
				"2": {"id": 2000020, "count": 1, "job": 2}, "3": {"id": 2000022, "count": 1, "prop": 5}, "4": {"id": 2000023, "count": 1, "prop": 5},
				"5": {"id": 1302000, "count": 1, "period": 10}}}},
		"102": {"1": {"buffItemID": 2022000}},
		"20010": {"0": {}, "1": {}}
	}`
	questInfoData = `{"102": {"timeLimit": 60}}`
	itemData      = `{
		"1002869": {"info": {"slotMax": 1, "tradeBlock": 1, "incPDD": 3}}, "1052177": {"info": {"slotMax": 1, "tuc": 7}},
		"1302000": {"info": {"slotMax": 1}}, "4000001": {"info": {"quest": 1}}, "4000002": {"info": {"only": 1}},
		"2000000": {"info": {}}, "2000001": {"info": {}}, "2000020": {"info": {"tradeBlock": 1}}, "2000021": {"info": {"tradeBlock": 1}},
		"2000022": {"info": {}}, "2000023": {"info": {}}
	}`
)

func testBook(t *testing.T) *questBook {
	t.Helper()
	files := map[string]*data.Node{}
	for name, src := range map[string]string{"Check.img": checkData, "Act.img": actData, "QuestInfo.img": questInfoData, "items": itemData} {
		n, err := data.Parse([]byte(src), name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = n
	}
	b := emptyBook()
	b.quest = func(name string) *data.Node { return files[name] }
	b.item = func(id int32) *data.Node { return files["items"].ChildByPath(strconv.Itoa(int(id))) }
	b.name = func(int32) string { return "Sword" }
	return b
}
