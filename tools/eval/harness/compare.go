package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// ambient packets are sent by timers, not by what the player did; they are not compared.
var ambientOps = map[opcodes.SendOpcode]bool{
	opcodes.Send_PING: true, opcodes.Send_MOVE_MONSTER: true,
}

func ambient(p Pkt) bool { return ambientOps[opcodes.SendOpcode(p.Op)] }

func opName(op uint16) string { return opcodes.SendOpcode(op).String() }

// FILETIME is 100ns ticks since 1601; anything within a few days of now is a clock reading.
var nowFT = uint64(time.Now().Unix()+11644473600) * 10_000_000

const ftWindow = uint64(3*24*3600) * 10_000_000

func (s *Session) normalise(p Pkt) string {
	b := append([]byte(nil), p.Body...)
	// SET_FIELD on entering the world carries three random damage seeds
	if opcodes.SendOpcode(p.Op) == opcodes.Send_SET_FIELD && len(b) > 20 && b[4] == 1 && b[5] == 1 {
		copy(b[8:20], make([]byte, 12))
	}
	switch opcodes.SendOpcode(p.Op) {
	case opcodes.Send_SERVERLIST: // how many are on each channel
		maskChannelLoads(b)
	case opcodes.Send_DROP_ITEM_FROM_MAPOBJECT: // the amount of a meso drop is rolled
		if len(b) > 10 && b[5] == 1 {
			copy(b[6:10], make([]byte, 4))
		}
	}
	maskCashSerials(b)
	var sb strings.Builder
	for i := 0; i < len(b); {
		if i+8 <= len(b) {
			v := binary.LittleEndian.Uint64(b[i:])
			if v > nowFT-ftWindow && v < nowFT+ftWindow*40 {
				sb.WriteString("<now>")
				i += 8
				continue
			}
		}
		if i+4 <= len(b) {
			v := int32(binary.LittleEndian.Uint32(b[i:]))
			if v >= 100000 {
				if l, ok := s.OIDs[v]; ok {
					sb.WriteString("<" + l + ">")
					i += 4
					continue
				}
			}
		}
		sb.WriteString(hex.EncodeToString(b[i : i+1]))
		i++
	}
	return opName(p.Op) + " " + sb.String()
}

// An unexpiring cash item is written as 01, its serial number, then the default expiry.
// Serial numbers come from a database sequence and drift apart between the two.
func maskCashSerials(b []byte) {
	never := []byte{0x00, 0x80, 0x05, 0xbb, 0x46, 0xe6, 0x17, 0x02}
	for i := 9; i+len(never) <= len(b); i++ {
		if b[i-9] == 1 && bytes.Equal(b[i:i+len(never)], never) {
			clear(b[i-8 : i])
		}
	}
}

// Diff is one way the two servers disagreed.
type Diff struct {
	Step string `json:"step"`
	Kind string `json:"kind"` // missing, extra, content, order, closed, db
	What string `json:"what"` // opcode or table
	Java string `json:"java,omitempty"`
	Go   string `json:"go,omitempty"`
}

func clip(s string) string {
	if len(s) > 4000 {
		return s[:4000] + "..."
	}
	return s
}

func comparePackets(j, g *Session) []Diff {
	var out []Diff
	n := max(len(j.Steps), len(g.Steps))
	for i := 0; i < n; i++ {
		var a, b Step
		if i < len(j.Steps) {
			a = j.Steps[i]
		}
		if i < len(g.Steps) {
			b = g.Steps[i]
		}
		label := a.Label
		if label == "" {
			label = b.Label
		}
		if a.Closed != b.Closed {
			out = append(out, Diff{Step: label, Kind: "closed", What: "connection", Java: fmt.Sprint(a.Closed), Go: fmt.Sprint(b.Closed)})
		}
		var as, bs []string
		for _, p := range a.Pkts {
			if !ambient(p) {
				as = append(as, p.Norm)
			}
		}
		for _, p := range b.Pkts {
			if !ambient(p) {
				bs = append(bs, p.Norm)
			}
		}
		if strings.Join(as, "|") == strings.Join(bs, "|") {
			continue
		}
		onlyA, onlyB := subtract(as, bs), subtract(bs, as)
		var left []string
	pair:
		for _, x := range onlyA {
			for n, y := range onlyB {
				if sameButForTimers(x, y) {
					onlyB = append(onlyB[:n], onlyB[n+1:]...)
					continue pair
				}
			}
			left = append(left, x)
		}
		timed := len(left) < len(onlyA)
		onlyA = left
		if timed && len(onlyA) == 0 && len(onlyB) == 0 {
			continue
		}
		if len(onlyA) == 0 && len(onlyB) == 0 {
			out = append(out, Diff{Step: label, Kind: "order", What: opsOf(as), Java: clip(opsOf(as)), Go: clip(opsOf(bs))})
			continue
		}
		// pair packets of the same opcode as content differences
		for _, x := range onlyA {
			op := strings.SplitN(x, " ", 2)[0]
			k := -1
			for n, y := range onlyB {
				if strings.HasPrefix(y, op+" ") {
					k = n
					break
				}
			}
			if k < 0 {
				out = append(out, Diff{Step: label, Kind: "missing", What: op, Java: clip(x)})
				continue
			}
			out = append(out, Diff{Step: label, Kind: "content", What: op, Java: clip(x), Go: clip(onlyB[k])})
			onlyB = append(onlyB[:k], onlyB[k+1:]...)
		}
		for _, y := range onlyB {
			out = append(out, Diff{Step: label, Kind: "extra", What: strings.SplitN(y, " ", 2)[0], Go: clip(y)})
		}
	}
	return out
}

func opsOf(l []string) string {
	var o []string
	for _, x := range l {
		o = append(o, strings.SplitN(x, " ", 2)[0])
	}
	return strings.Join(o, ",")
}

func subtract(a, b []string) []string {
	n := map[string]int{}
	for _, x := range b {
		n[x]++
	}
	var out []string
	for _, x := range a {
		if n[x] > 0 {
			n[x]--
			continue
		}
		out = append(out, x)
	}
	return out
}

func compareDB(a, b map[string][]string) []Diff {
	tables := map[string]bool{}
	for t := range a {
		tables[t] = true
	}
	for t := range b {
		tables[t] = true
	}
	var names []string
	for t := range tables {
		names = append(names, t)
	}
	sort.Strings(names)
	var out []Diff
	for _, t := range names {
		x, y := subtract(a[t], b[t]), subtract(b[t], a[t])
		if len(x) == 0 && len(y) == 0 {
			continue
		}
		what := t
		if len(x) == 1 && len(y) == 1 {
			// name the columns
			var cols []string
			m := map[string]string{}
			for _, f := range strings.Fields(x[0]) {
				k, v, _ := strings.Cut(f, "=")
				m[k] = v
			}
			var xs, ys []string
			for _, f := range strings.Fields(y[0]) {
				k, v, _ := strings.Cut(f, "=")
				if old, ok := m[k]; ok && old != v {
					cols = append(cols, k)
					xs = append(xs, k+"="+old)
					ys = append(ys, k+"="+v)
				}
			}
			out = append(out, Diff{Step: "db", Kind: "db", What: t + "(" + strings.Join(cols, ",") + ")", Java: strings.Join(xs, " "), Go: strings.Join(ys, " ")})
			continue
		}
		out = append(out, Diff{Step: "db", Kind: "db", What: what, Java: clip(strings.Join(x, " ; ")), Go: clip(strings.Join(y, " ; "))})
	}
	return out
}

// maskChannelLoads zeroes the 4-byte load after each channel's name in SERVERLIST.
func maskChannelLoads(b []byte) {
	for i := 0; i+8 < len(b); i++ {
		n := int(binary.LittleEndian.Uint16(b[i:]))
		if n < 3 || n > 24 || i+2+n+4 > len(b) || !strings.Contains(string(b[i+2:i+2+n]), "-") {
			continue
		}
		copy(b[i+2+n:i+2+n+4], make([]byte, 4))
		i += 1 + n + 4
	}
}

// sameButForTimers reports two packets that differ only by the few milliseconds by which
// a running clock was read.
func sameButForTimers(a, b string) bool {
	x, y := strings.SplitN(a, " ", 2), strings.SplitN(b, " ", 2)
	if len(x) != 2 || len(y) != 2 || x[0] != y[0] || len(x[1]) != len(y[1]) {
		return false
	}
	p, e1 := hex.DecodeString(x[1])
	q, e2 := hex.DecodeString(y[1])
	if e1 != nil || e2 != nil {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] == q[i] {
			continue
		}
		ok := false
		for at := max(i-3, 0); at <= i && at+4 <= len(p); at++ {
			u, v := int32(binary.LittleEndian.Uint32(p[at:])), int32(binary.LittleEndian.Uint32(q[at:]))
			if d := u - v; d != 0 && d > -40 && d < 40 && u > 2000 && v > 2000 {
				i, ok = at+3, true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
