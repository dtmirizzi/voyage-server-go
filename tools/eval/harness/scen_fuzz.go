package main

import (
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// Every recv opcode the Java server handles on a channel is sent payloads made from the
// reads its handler makes, from two starting states.

var recvByName = func() map[string]opcodes.RecvOpcode {
	m := map[string]opcodes.RecvOpcode{}
	for i := range 0x400 {
		op := opcodes.RecvOpcode(i)
		m[op.String()] = op
	}
	return m
}()

var loginOnly = map[string]bool{
	"LOGIN_PASSWORD": true, "SERVERLIST_REQUEST": true, "SERVERLIST_REREQUEST": true, "CHARLIST_REQUEST": true,
	"CHAR_SELECT": true, "PLAYER_LOGGEDIN": true,
}

// fill makes a payload that follows the reads of a handler, with v choosing the values.
func fill(reads []string, s *Session, variant int, mode int, rng *rand.Rand) []byte {
	var b []byte
	pick := func(vals ...int) int {
		return vals[rng.IntN(len(vals))]
	}
	value := func(width int) []byte {
		var v int64
		switch variant {
		case 0: // zeros
		case 1:
			v = 1
		case 2:
			v = 1<<(8*width-1) - 1
		case 3:
			v = -1
		default: // things that mean something in this scenario
			switch width {
			case 1:
				v = int64(pick(0, 1, 2, 3, 4, 5))
			case 2:
				v = int64(pick(0, 1, 2, 3, 5, 11, -1, -5, 100))
			default:
				peer := int32(0)
				if s.Peer != nil {
					peer = s.Peer.F.CharID
				}
				v = int64(pick(int(s.F.CharID), int(peer), 2000000, 4000000, 1302000, 100000000, 1, 0, 10, 1000, 1000000,
					int(s.OID("npc:9010000")), int(s.OID("drop")), int(s.OID("mob:100100"))))
			}
		}
		var t [8]byte
		binary.LittleEndian.PutUint64(t[:], uint64(v))
		return t[:width]
	}
	text := func() {
		t := ""
		switch variant {
		case 1:
			t = "a"
		case 2:
			t = strings.Repeat("A", 300)
		case 3:
			t = "%s'\"\\<>"
		default:
			if variant > 3 {
				t = "hello"
				if s.Peer != nil && rng.IntN(2) == 0 {
					t = s.Peer.F.Name
				}
			}
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(len(t)))
		b = append(b, t...)
	}
	for i, r := range reads {
		if i == 0 && mode >= 0 && (r == "readByte" || r == "readUnsignedByte" || r == "readShort") {
			if r == "readShort" {
				b = binary.LittleEndian.AppendUint16(b, uint16(mode))
			} else {
				b = append(b, byte(mode))
			}
			continue
		}
		switch r {
		case "readByte", "readUnsignedByte":
			b = append(b, value(1)...)
		case "readShort":
			b = append(b, value(2)...)
		case "readInt":
			b = append(b, value(4)...)
		case "readLong":
			b = append(b, value(8)...)
		case "readPos":
			b = append(b, value(2)...)
			b = append(b, value(2)...)
		case "readString":
			text()
		case "skip", "readBytes":
			b = append(b, 0, 0, 0, 0)
		}
	}
	// conditional reads follow the ones listed: give them something to read
	for range 4 {
		b = append(b, value(4)...)
	}
	return b
}

func fuzzScenarios() []Scenario {
	var names []string
	for n := range spec.handlers {
		if _, ok := recvByName[n]; ok && !loginOnly[n] && !strings.HasPrefix(spec.handlers[n], "net.server.handlers.login") {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	states := []struct {
		id   string
		char Char
	}{{"beginner", beginner(104040000)}, {"rich", rich(quietMap, 412)}, {"gm", gm(100000000)}}
	var out []Scenario
	for _, name := range names {
		class := spec.handlers[name]
		op := recvByName[name]
		modes, reads := handlerShape(class)
		modal := len(reads) > 0 && (reads[0] == "readByte" || reads[0] == "readUnsignedByte")
		for _, st := range states {
			char, peer := st.char, rich(st.char.Cols["map"].(int), 112)
			out = append(out, Scenario{ID: "opcode/" + name + "/" + st.id, Group: "opcode", Char: char, Peer: &peer,
				Run: func(s *Session) {
					s.EnterWorld(false)
					rng := rand.New(rand.NewPCG(1, uint64(op)))
					send := func(label string, b []byte) { s.Send(label, op, b) }
					send("empty", nil)
					for v := range 4 {
						send("v"+strconv.Itoa(v), fill(reads, s, v, -1, rng))
					}
					for k := range 6 {
						send("plausible"+strconv.Itoa(k), fill(reads, s, 4+k, -1, rng))
					}
					if modal {
						for _, m := range modes {
							if m > 40 {
								continue
							}
							send("mode"+strconv.Itoa(m), fill(reads, s, 4, m, rng))
							send("mode"+strconv.Itoa(m)+"b", fill(reads, s, 5, m, rng))
						}
					}
					if len(reads) > 0 {
						b := fill(reads, s, 4, -1, rng)
						send("truncated", b[:max(len(b)-17, 1)])
					}
					s.Chat("alive", "still here")
				}})
		}
	}
	return out
}
