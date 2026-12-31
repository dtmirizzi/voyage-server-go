package main

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// Every NPC script is talked to, and every answer the client could give is followed,
// depth first from what the Java server says.

type answer struct {
	name string
	body []byte
}

type dialog struct {
	kind byte
	text string
	rest []byte
}

func lastDialog(st Step) (dialog, bool) {
	for i := len(st.Pkts) - 1; i >= 0; i-- {
		p := st.Pkts[i]
		b := p.Body
		if opcodes.SendOpcode(p.Op) != opcodes.Send_NPC_TALK || len(b) < 9 || b[0] != 4 {
			continue
		}
		n := int(binary.LittleEndian.Uint16(b[7:]))
		if 9+n > len(b) {
			continue
		}
		return dialog{kind: b[5], text: string(b[9 : 9+n]), rest: b[9+n:]}, true
	}
	return dialog{}, false
}

var selections = regexp.MustCompile(`#L(\d+)#`)

func answers(d dialog) []answer {
	var out []answer
	add := func(name string, kind byte, action int8, extra ...byte) {
		out = append(out, answer{name, append([]byte{kind, byte(action)}, extra...)})
	}
	sel := func(n int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(n)) }
	str := func(t string) []byte { return append(binary.LittleEndian.AppendUint16(nil, uint16(len(t))), t...) }
	switch d.kind {
	case 0:
		prev, next := len(d.rest) > 0 && d.rest[0] == 1, len(d.rest) > 1 && d.rest[1] == 1
		add("next", 0, 1)
		if prev {
			add("prev", 0, 0)
		}
		if !next && !prev {
			add("close", 0, -1)
		}
	case 1, 12:
		add("yes", d.kind, 1)
		add("no", d.kind, 0)
		add("close", d.kind, -1)
	case 4:
		for i, m := range selections.FindAllStringSubmatch(d.text, -1) {
			if i == 8 {
				break
			}
			n, _ := strconv.Atoi(m[1])
			add("sel"+m[1], 4, 1, sel(n)...)
		}
		add("sel99", 4, 1, sel(99)...)
		add("close", 4, 0)
	case 3:
		if len(d.rest) >= 12 {
			def := int(int32(binary.LittleEndian.Uint32(d.rest)))
			lo := int(int32(binary.LittleEndian.Uint32(d.rest[4:])))
			hi := int(int32(binary.LittleEndian.Uint32(d.rest[8:])))
			add("def", 3, 1, sel(def)...)
			add("min", 3, 1, sel(lo)...)
			add("max", 3, 1, sel(hi)...)
			add("over", 3, 1, sel(hi+1)...)
		}
		add("close", 3, 0)
	case 2:
		add("text", 2, 1, str("abc")...)
		add("empty", 2, 1, str("")...)
		add("close", 2, 0)
	case 7:
		if len(d.rest) >= 1 {
			n := int(d.rest[0])
			add("style0", 7, 1, 0)
			add("stylelast", 7, 1, byte(max(n-1, 0)))
			add("styleover", 7, 1, byte(n))
		}
		add("close", 7, 0)
	}
	return out
}

const (
	maxDepth   = 7
	maxPathsOf = 60
	npcMap     = 180000000
)

var pathCount sync.Map // npc -> *int

type path struct {
	names  []string
	bodies [][]byte
	seen   map[string]bool // dialogs already passed, to cut loops
}

// Replay is a path through an NPC's dialog.
type Replay struct {
	NPC    int
	State  string
	Names  []string
	Bodies [][]byte
}

func npcState(state string) Char {
	c := gm(npcMap)
	if state == "rich" {
		c.Cols["job"] = 112
		c.Cols["level"] = 120
		return c
	}
	c = beginner(npcMap)
	c.Cols["gm"] = 6
	c.Cols["meso"] = 0
	return c
}

func (r *Replay) scenario() Scenario {
	return npcScenario(r.NPC, r.State, npcState(r.State), path{names: r.Names, bodies: r.Bodies, seen: map[string]bool{}})
}

func npcScenario(id int, state string, char Char, p path) Scenario {
	name := fmt.Sprintf("npc/%d/%s/%s", id, state, strings.Join(p.names, "."))
	var lastStep int
	sc := Scenario{ID: name, Group: "npc", Char: char, Replay: &Replay{id, state, p.names, p.bodies}}
	sc.Run = func(s *Session) {
		s.EnterWorld(false)
		kind := fmt.Sprintf("npc:%d", id)
		if s.OID(kind) == 0 {
			s.Chat("spawn", fmt.Sprintf("!npc %d", id))
		}
		talk := w()
		talk.WriteInt(s.OID(kind))
		talk.WriteInt(0)
		s.Send("talk", opcodes.Recv_NPC_TALK, talk.Bytes())
		for i, b := range p.bodies {
			s.Send(fmt.Sprintf("%d:%s", i, p.names[i]), opcodes.Recv_NPC_TALK_MORE, b)
		}
		lastStep = len(s.Steps) - 1
	}
	sc.Expand = func(j *Session) []Scenario {
		if lastStep < 0 || lastStep >= len(j.Steps) || len(p.bodies) >= maxDepth {
			return nil
		}
		d, ok := lastDialog(j.Steps[lastStep])
		if !ok {
			return nil
		}
		key := fmt.Sprintf("%d|%s|%x", d.kind, d.text, d.rest)
		if p.seen[key] {
			return nil
		}
		seen := map[string]bool{key: true}
		for k := range p.seen {
			seen[k] = true
		}
		var more []Scenario
		limit := maxPathsOf
		if state == "poor" {
			limit = maxPathsOf / 3
		}
		n, _ := pathCount.LoadOrStore(fmt.Sprintf("%d/%s", id, state), new(counter))
		for _, a := range answers(d) {
			if !n.(*counter).take(limit) {
				break
			}
			more = append(more, npcScenario(id, state, char, path{
				names:  append(append([]string(nil), p.names...), a.name),
				bodies: append(append([][]byte(nil), p.bodies...), a.body),
				seen:   seen,
			}))
		}
		return more
	}
	return sc
}

type counter struct {
	mu sync.Mutex
	n  int
}

func (c *counter) take(limit int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return c.n <= limit
}

func npcScenarios() []Scenario {
	// a player who is not a GM cannot spawn the NPC, so the GM's rank stands for both;
	// the two states differ in what the character owns and is.
	richGM, poorGM := npcState("rich"), npcState("poor")
	var out []Scenario
	for _, n := range scriptNames("npc") {
		id, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		out = append(out, npcScenario(id, "rich", richGM, path{seen: map[string]bool{}}))
		out = append(out, npcScenario(id, "poor", poorGM, path{seen: map[string]bool{}}))
	}
	return out
}
