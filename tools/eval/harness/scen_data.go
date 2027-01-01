package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// Sweeps over what the game data and the scripts name: portals, maps, reactors, quests,
// items, skills and monsters.

func mapImage(id int) map[string]any {
	n := fmt.Sprintf("%09d", id)
	return wz(filepath.Join("Map", "Map", "Map"+n[:1], n+".img"))
}

func allMapIDs() []int {
	files, _ := filepath.Glob(filepath.Join(spec.assets, "Map", "Map", "Map*", "*.img.json"))
	var out []int
	for _, f := range files {
		n, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".img.json"))
		if err == nil {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

type place struct {
	mapID int
	a, b  string
}

// placesOf finds, for each script name, a map where it is used.
func scriptPlaces() (portals, enter map[string]place, reactors map[int]int) {
	portals, enter, reactors = map[string]place{}, map[string]place{}, map[int]int{}
	for _, id := range allMapIDs() {
		m := mapImage(id)
		for _, k := range sortedKeys(child(m, "portal")) {
			p := child(m, "portal", k)
			if sn := str(p["script"]); sn != "" {
				if _, ok := portals[sn]; !ok {
					portals[sn] = place{mapID: id, a: str(p["pn"])}
				}
			}
		}
		for _, key := range []string{"onUserEnter", "onFirstUserEnter"} {
			if sn := str(child(m, "info")[key]); sn != "" {
				if _, ok := enter[key+"/"+sn]; !ok {
					enter[key+"/"+sn] = place{mapID: id}
				}
			}
		}
		for _, k := range sortedKeys(child(m, "reactor")) {
			r := num(child(m, "reactor", k)["id"])
			if _, ok := reactors[r]; !ok {
				reactors[r] = id
			}
		}
	}
	return portals, enter, reactors
}

func sortedNames(m map[string]place) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	slices.Sort(k)
	return k
}

func usePortal(s *Session, name string) {
	p := w()
	p.WriteByteInt(0)
	p.WriteMapleString(name)
	p.WriteShort(0)
	s.Send("portal:"+name, opcodes.Recv_CHANGE_MAP_SPECIAL, p.Bytes())
}

func worldScenarios() []Scenario {
	var out []Scenario
	portals, enter, reactors := scriptPlaces()
	for _, n := range sortedNames(portals) {
		pl := portals[n]
		for _, st := range []struct {
			id string
			c  Char
		}{{"rich", rich(pl.mapID, 112)}, {"beginner", beginner(pl.mapID)}} {
			out = append(out, Scenario{ID: "portal/" + n + "/" + st.id, Group: "portal", Char: st.c, Run: func(s *Session) {
				s.EnterWorld(false)
				usePortal(s, pl.a)
				usePortal(s, pl.a)
			}})
		}
	}
	for _, n := range sortedNames(enter) {
		pl := enter[n]
		out = append(out, Scenario{ID: "mapscript/" + n, Group: "mapscript", Char: rich(pl.mapID, 112),
			Run: func(s *Session) { s.EnterWorld(true) }})
		// entering a map somebody is already in
		if strings.HasPrefix(n, "onFirstUserEnter/") {
			there := rich(pl.mapID, 112)
			out = append(out, Scenario{ID: "mapscript/" + n + "/occupied", Group: "mapscript", Char: rich(pl.mapID, 112),
				Peer: &there, Run: func(s *Session) { s.EnterWorld(true) }})
		}
	}
	var rids []int
	for r := range reactors {
		rids = append(rids, r)
	}
	slices.Sort(rids)
	for _, r := range rids {
		out = append(out, Scenario{ID: fmt.Sprintf("reactor/%d", r), Group: "reactor", Char: gm(reactors[r]), Run: func(s *Session) {
			s.EnterWorld(false)
			for i := range 6 {
				p := w()
				p.WriteInt(s.OID(fmt.Sprintf("reactor:%d", r)))
				p.WriteInt(0)
				p.WriteShort(0)
				p.WriteInt(0)
				p.WriteInt(0)
				s.Send("hit"+strconv.Itoa(i), opcodes.Recv_DAMAGE_REACTOR, p.Bytes())
			}
		}})
	}

	// every map with something in it is entered, so that what it shows is compared
	ids := allMapIDs()
	for start := 0; start < len(ids); start += 25 {
		chunk := ids[start:min(start+25, len(ids))]
		out = append(out, Scenario{ID: fmt.Sprintf("warp/%09d", chunk[0]), Group: "warp", Char: gm(npcMap), Run: func(s *Session) {
			s.EnterWorld(false)
			for _, id := range chunk {
				if st := s.Chat(fmt.Sprintf("map:%d", id), fmt.Sprintf("!warp %d", id)); st.Closed {
					return
				}
			}
		}})
	}
	return out
}

func questScenarios() []Scenario {
	check := wz("Quest/Check.img")
	scripted := map[int]bool{}
	for _, n := range scriptNames("quest") {
		if id, err := strconv.Atoi(n); err == nil {
			scripted[id] = true
		}
	}
	var out []Scenario
	for _, k := range sortedKeys(check) {
		qid, err := strconv.Atoi(k)
		if err != nil {
			continue
		}
		req := func(stage string) (npc int, level, job int, items []Item, done []Quest) {
			c := child(check, k, stage)
			npc = num(c["npc"])
			level = max(num(c["lvmin"]), 30)
			jobs := child(c, "job")
			if len(jobs) > 0 {
				job = num(jobs[sortedKeys(jobs)[0]])
			}
			pos := map[int]int{}
			for _, i := range sortedKeys(child(c, "item")) {
				it := child(c, "item", i)
				id, n := num(it["id"]), num(it["count"])
				if inv := id / 1000000; n > 0 && inv >= 1 && inv <= 5 {
					pos[inv]++
					items = append(items, Item{ID: id, Inv: inv, Pos: pos[inv], Qty: n})
				}
			}
			for _, i := range sortedKeys(child(c, "quest")) {
				q := child(c, "quest", i)
				if st := num(q["state"]); st > 0 {
					done = append(done, Quest{num(q["id"]), st})
				}
			}
			return
		}
		for stage, action := range map[string]int{"0": 1, "1": 2} {
			npc, level, job, items, done := req(stage)
			if scripted[qid] {
				action += 3
			}
			char := Char{Cols: map[string]any{"map": npcMap, "gm": 6, "level": min(level, 200), "job": job, "meso": 1_000_000,
				"equipslots": 48, "useslots": 48, "setupslots": 48, "etcslots": 48}, Items: items, Quests: done}
			if stage == "1" {
				char.Quests = append(char.Quests, Quest{qid, 1})
			}
			kind := "quest"
			if scripted[qid] {
				kind = "questscript"
			}
			out = append(out, Scenario{ID: fmt.Sprintf("%s/%d/%s", kind, qid, stage), Group: kind, Char: char, Run: func(s *Session) {
				s.EnterWorld(false)
				nk := fmt.Sprintf("npc:%d", npc)
				if npc != 0 && s.OID(nk) == 0 {
					s.Chat("spawn", fmt.Sprintf("!npc %d", npc))
				}
				p := w()
				p.WriteByteInt(action)
				p.WriteShort(qid)
				p.WriteInt(int32(npc))
				if action <= 2 {
					p.WriteShort(0)
					p.WriteShort(0)
				}
				s.Send("action", opcodes.Recv_QUEST_ACTION, p.Bytes())
				if action >= 4 {
					for i := range 6 {
						st := s.Steps[len(s.Steps)-1]
						d, ok := lastDialog(st)
						if !ok || len(answers(d)) == 0 {
							break
						}
						s.Send("say"+strconv.Itoa(i), opcodes.Recv_NPC_TALK_MORE, answers(d)[0].body)
					}
				}
			}})
		}
	}
	return out
}

func itemIDs(dir, img string) []int {
	var out []int
	for _, k := range sortedKeys(wz(filepath.Join("Item", dir, img+".img"))) {
		if n, err := strconv.Atoi(k); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// useScenarios gives a character a handful of items and uses each in turn.
func useScenarios() []Scenario {
	var out []Scenario
	kinds := []struct {
		id, dir string
		inv     int
		op      opcodes.RecvOpcode
	}{
		{"use", "Consume", 2, opcodes.Recv_USE_ITEM},
		{"scripted", "Consume", 2, opcodes.Recv_SCRIPTED_ITEM},
		{"summonbag", "Consume", 2, opcodes.Recv_USE_SUMMON_BAG},
		{"cash", "Cash", 5, opcodes.Recv_USE_CASH_ITEM},
		{"chair", "Install", 3, opcodes.Recv_USE_CHAIR},
	}
	for _, k := range kinds {
		files, _ := filepath.Glob(filepath.Join(spec.assets, "Item", k.dir, "*.img.json"))
		var ids []int
		for _, f := range files {
			for _, id := range itemIDs(k.dir, strings.TrimSuffix(filepath.Base(f), ".img.json")) {
				group := id / 10000
				switch k.id {
				case "use":
					if group != 200 && group != 201 && group != 202 && group != 203 && group != 205 && group != 221 && group != 222 && group != 224 {
						continue
					}
				case "scripted":
					if group != 243 {
						continue
					}
				case "summonbag":
					if group != 210 {
						continue
					}
				case "cash":
					if id%10 != 0 || group < 505 {
						continue
					}
				case "chair":
					if group != 301 {
						continue
					}
				}
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		for start := 0; start < len(ids); start += 12 {
			chunk := ids[start:min(start+12, len(ids))]
			char := rich(quietMap, 112)
			char.Cols["hp"], char.Cols["mp"] = 100, 100
			var items []Item
			for _, it := range char.Items {
				if it.Inv != k.inv {
					items = append(items, it)
				}
			}
			for i, id := range chunk {
				items = append(items, Item{ID: id, Inv: k.inv, Pos: i + 1, Qty: 3})
			}
			char.Items = items
			out = append(out, Scenario{ID: fmt.Sprintf("item/%s/%d", k.id, chunk[0]), Group: "item", Char: char, Run: func(s *Session) {
				s.EnterWorld(false)
				for i, id := range chunk {
					p := w()
					switch k.id {
					case "chair":
						p.WriteInt(int32(id))
					case "cash":
						p.WriteShort(i + 1)
						p.WriteInt(int32(id))
						p.WriteMapleString("hello")
						p.WriteByteInt(0)
						p.WriteInt(0)
						p.WriteInt(0)
					default:
						p.WriteInt(1)
						p.WriteShort(i + 1)
						p.WriteInt(int32(id))
					}
					if s.Send(fmt.Sprintf("item:%d", id), k.op, p.Bytes()).Closed {
						return
					}
				}
			}})
		}
	}
	return out
}

func jobSkills() map[int][]int {
	files, _ := filepath.Glob(filepath.Join(spec.assets, "Skill", "*.img.json"))
	out := map[int][]int{}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".img.json")
		job, err := strconv.Atoi(name)
		if err != nil || job >= 800 {
			continue
		}
		for _, k := range sortedKeys(child(wz(filepath.Join("Skill", name+".img")), "skill")) {
			if n, err := strconv.Atoi(k); err == nil {
				out[job] = append(out[job], n)
			}
		}
	}
	return out
}

// skillScenarios casts every skill of every job, and spends a skill point on it.
func skillScenarios() []Scenario {
	var out []Scenario
	js := jobSkills()
	var jobs []int
	for j := range js {
		jobs = append(jobs, j)
	}
	slices.Sort(jobs)
	for _, job := range jobs {
		ids := js[job]
		char := rich(104040000, job)
		for _, id := range ids {
			char.Skills = append(char.Skills, Skill{id, 1, 30})
		}
		peer := beginner(104040000)
		out = append(out, Scenario{ID: fmt.Sprintf("skill/%d", job), Group: "skill", Char: char, Peer: &peer, Run: func(s *Session) {
			s.EnterWorld(false)
			for _, id := range ids {
				p := w()
				p.WriteInt(1)
				p.WriteInt(int32(id))
				p.WriteByteInt(1)
				p.WriteShort(0)
				p.WriteShort(0)
				p.WriteShort(0)
				if s.Send(fmt.Sprintf("cast:%d", id), opcodes.Recv_SPECIAL_MOVE, p.Bytes()).Closed {
					return
				}
				p = w()
				p.WriteInt(1)
				p.WriteInt(int32(id))
				s.Send(fmt.Sprintf("sp:%d", id), opcodes.Recv_DISTRIBUTE_SP, p.Bytes())
			}
		}})
	}
	return out
}
