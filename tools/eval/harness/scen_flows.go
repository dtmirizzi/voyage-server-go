package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

// Whole features played through with well formed packets, with a second player watching.

// pk builds a payload: int is 4 bytes, int16 2, byte and int8 1, string length prefixed.
func pk(v ...any) []byte {
	p := w()
	for _, x := range v {
		switch x := x.(type) {
		case int:
			p.WriteInt(int32(x))
		case int32:
			p.WriteInt(x)
		case int16:
			p.WriteShort(int(x))
		case byte:
			p.WriteByteInt(int(x))
		case int8:
			p.WriteByteInt(int(x))
		case string:
			p.WriteMapleString(x)
		case []byte:
			p.WriteBytes(x)
		}
	}
	return p.Bytes()
}

type b = byte
type h = int16

func flow(id string, char Char, peer *Char, run func(*Session)) Scenario {
	return Scenario{ID: "flow/" + id, Group: "flow", Char: char, Peer: peer, Run: func(s *Session) {
		s.EnterWorld(false)
		run(s)
	}}
}

func say(s *Session, cmds ...string) {
	for _, c := range cmds {
		s.Chat(c, c)
	}
}

const huntMap = 100000001 // a house in Henesys: nothing lives there, so what is spawned is all there is

func move(x, y int16, stance int8, fh int16) []byte {
	b, err := testclient.BuildMovePlayerPayload(x, y, []movement.Command{movement.AbsoluteMove{
		Type: movement.Normal, Pos: packet.Point{X: int32(x), Y: int32(y)}, Foothold: fh, Stance: stance, Duration: 100,
	}})
	if err != nil {
		panic(err)
	}
	return b
}

func attack(s *Session, mob int, skill int32, dmg ...int32) []byte {
	return testclient.BuildCloseRangeAttackPayload(testclient.CloseRangeAttackRequest{
		Skill: skill, Lines: uint8(len(dmg)), Stance: 5, Tick: 1000,
		Targets: []testclient.AttackTarget{{OID: s.OID(fmt.Sprintf("mob:%d", mob)), Damages: dmg}},
	})
}

func flowScenarios() []Scenario {
	var out []Scenario
	add := func(id string, char Char, peer *Char, run func(*Session)) {
		out = append(out, flow(id, char, peer, run))
	}
	two := func(mapID int) *Char { c := rich(mapID, 112); return &c }

	add("move", rich(quietMap, 112), two(quietMap), func(s *Session) {
		for i := range 5 {
			s.Send("move"+strconv.Itoa(i), opcodes.Recv_MOVE_PLAYER, move(int16(i*40), 34, 2, 1))
		}
		s.Send("emote", opcodes.Recv_FACE_EXPRESSION, pk(3))
		s.Send("chair", opcodes.Recv_USE_CHAIR, pk(3010000))
		s.Send("uncha", opcodes.Recv_CANCEL_CHAIR, pk(h(-1)))
		s.Send("info", opcodes.Recv_CHAR_INFO_REQUEST, pk(0, int(s.Peer.F.CharID)))
		s.Send("fame", opcodes.Recv_GIVE_FAME, pk(int(s.Peer.F.CharID), b(1)))
		s.Send("fame2", opcodes.Recv_GIVE_FAME, pk(int(s.Peer.F.CharID), b(0)))
		s.Send("channel", opcodes.Recv_CHANGE_CHANNEL, pk(b((s.F.Channel+1)%3), 0))
	})

	for _, m := range []int{100100, 130101, 1210100, 2220000, 8800000, 9300018, 8510000} {
		for _, job := range []int{0, 112, 412} {
			add(fmt.Sprintf("kill/%d/%d", m, job), gm(huntMap), two(huntMap), func(s *Session) {
				say(s, fmt.Sprintf("!spawn %d 2", m))
				s.Send("hit", opcodes.Recv_CLOSE_RANGE_ATTACK, attack(s, m, 0, 5))
				s.Send("touch", opcodes.Recv_TAKE_DAMAGE, pk(1, int8(-1), b(0), 10, m, int(s.OID(fmt.Sprintf("mob:%d", m))), b(0), b(0), b(0)))
				s.Send("kill", opcodes.Recv_CLOSE_RANGE_ATTACK, attack(s, m, 0, 2_000_000_000))
				s.Settle()
				s.Send("pickup", opcodes.Recv_ITEM_PICKUP, pk(1, b(0), h(0), h(0), int(s.OID("drop"))))
				say(s, fmt.Sprintf("!spawn %d", m))
				s.Send("six", opcodes.Recv_CLOSE_RANGE_ATTACK, attack(s, m, 0, 1, 2, 3, 4, 5, 6))
				s.Sleep(time.Second)
				say(s, "!killall")
			})
		}
	}
	for job, skills := range map[int][]int{112: {1121008, 1001004, 1111003}, 412: {4121007, 4001334}, 222: {2221006, 2001004}} {
		add(fmt.Sprintf("attackskill/%d", job), func() Char {
			c := rich(huntMap, job)
			c.Cols["gm"] = 6
			for _, id := range skills {
				c.Skills = append(c.Skills, Skill{id, 20, 30})
			}
			return c
		}(), two(huntMap), func(s *Session) {
			say(s, "!spawn 2220000 3")
			op := opcodes.Recv_CLOSE_RANGE_ATTACK
			switch job {
			case 412:
				op = opcodes.Recv_RANGED_ATTACK
			case 222:
				op = opcodes.Recv_MAGIC_ATTACK
			}
			for _, id := range skills {
				s.Send(fmt.Sprintf("skill:%d", id), op, attack(s, 2220000, int32(id), 100, 200))
			}
		})
	}
	add("death", gm(huntMap), two(huntMap), func(s *Session) {
		say(s, "!spawn 100100")
		s.Send("die", opcodes.Recv_TAKE_DAMAGE, pk(1, int8(-2), b(0), 100000, b(0)))
		s.Send("revive", opcodes.Recv_CHANGE_MAP, pk(b(1), 0, "", b(0), b(0), b(0)))
		s.Send("after", opcodes.Recv_HEAL_OVER_TIME, pk(1, 0, h(10), h(5), b(0)))
	})
	add("heal", rich(quietMap, 112), nil, func(s *Session) {
		for i, v := range [][2]int{{10, 0}, {0, 3}, {140, 0}, {30000, 30000}, {-5, -5}} {
			s.Send("heal"+strconv.Itoa(i), opcodes.Recv_HEAL_OVER_TIME, pk(1, 0x1400, h(v[0]), h(v[1]), b(0)))
		}
	})

	mv := func(s *Session, label string, inv b, src, dst, qty int) {
		s.Send(label, opcodes.Recv_ITEM_MOVE, pk(1, inv, h(src), h(dst), h(qty)))
	}
	add("inventory", rich(quietMap, 112), two(quietMap), func(s *Session) {
		mv(s, "equiphat", 1, 1, -1, 1)
		mv(s, "unequip", 1, -1, 10, 1)
		mv(s, "weapon", 1, 3, -11, 1)
		mv(s, "swap", 1, 2, 4, 1)
		mv(s, "split", 2, 1, 20, 10)
		mv(s, "merge", 2, 20, 1, 10)
		mv(s, "badslot", 2, 90, 1, 1)
		mv(s, "badtype", 7, 1, 2, 1)
		mv(s, "drop", 2, 1, 0, 5)
		s.Settle()
		s.Send("pickup", opcodes.Recv_ITEM_PICKUP, pk(1, b(0), h(0), h(0), int(s.OID("drop"))))
		mv(s, "dropequip", 1, 2, 0, 1)
		s.Settle()
		s.PeerSend("peerpickup", opcodes.Recv_ITEM_PICKUP, pk(1, b(0), h(0), h(0), int(s.OID("drop"))))
		s.Send("meso", opcodes.Recv_MESO_DROP, pk(1, 1000))
		s.Settle()
		s.PeerSend("peermeso", opcodes.Recv_ITEM_PICKUP, pk(1, b(0), h(0), h(0), int(s.OID("drop"))))
		s.Send("toolittle", opcodes.Recv_MESO_DROP, pk(1, 1))
		s.Send("toomuch", opcodes.Recv_MESO_DROP, pk(1, 100000))
		s.Send("sort", opcodes.Recv_ITEM_SORT, pk(1, b(2)))
		s.Send("merge2", opcodes.Recv_ITEM_SORT2, pk(1, b(2)))
		s.Send("scroll", opcodes.Recv_USE_UPGRADE_SCROLL, pk(1, h(4), h(-11), h(0)))
		s.Send("return", opcodes.Recv_USE_RETURN_SCROLL, pk(1, h(3), 2030000))
	})
	add("ap", func() Char { c := rich(quietMap, 112); c.Cols["ap"] = 30; return c }(), nil, func(s *Session) {
		for _, m := range []int{64, 128, 256, 512, 2048, 8192, 1, 0} {
			s.Send("ap"+strconv.Itoa(m), opcodes.Recv_DISTRIBUTE_AP, pk(1, m))
		}
		s.Send("auto", opcodes.Recv_AUTO_DISTRIBUTE_AP, pk(1, 8, 64, 3, 128, 2))
	})
	add("keys", rich(quietMap, 112), nil, func(s *Session) {
		s.Send("keymap", opcodes.Recv_CHANGE_KEYMAP, pk(0, 2, 2, b(1), 1001004, 18, b(4), 0))
		s.Send("autohp", opcodes.Recv_CHANGE_KEYMAP, pk(1, 2000000))
		s.Send("automp", opcodes.Recv_CHANGE_KEYMAP, pk(2, 2000006))
		s.Send("macro", opcodes.Recv_SKILL_MACRO, pk(b(1), "go", b(0), 1001004, 1001005, 0))
		s.Send("quick", opcodes.Recv_CHANGE_QUICKSLOT, pk(1, 2, 3, 4, 5, 6, 7, 8))
		s.Send("cover", opcodes.Recv_MONSTER_BOOK_COVER, pk(2380000))
	})

	add("chat", gm(quietMap), two(quietMap), func(s *Session) {
		peer, me := s.Peer.F, s.F
		s.Chat("plain", "hello")
		s.Chat("empty", "")
		s.Chat("long", strings.Repeat("x", 200))
		for i, t := range []int{0, 1, 2, 3} {
			s.Send("multi"+strconv.Itoa(i), opcodes.Recv_MULTI_CHAT, pk(b(t), b(1), int(peer.CharID), "yo"))
		}
		s.Send("whisper", opcodes.Recv_WHISPER, pk(b(6), peer.Name, "psst"))
		s.Send("find", opcodes.Recv_WHISPER, pk(b(5), peer.Name))
		s.Send("findself", opcodes.Recv_WHISPER, pk(b(5), me.Name))
		s.Send("findnone", opcodes.Recv_WHISPER, pk(b(5), "nobody"))
		s.Send("spouse", opcodes.Recv_SPOUSE_CHAT, pk(peer.Name, "hi"))
		s.Send("m.open", opcodes.Recv_MESSENGER, pk(b(0), 0))
		s.Send("m.invite", opcodes.Recv_MESSENGER, pk(b(3), peer.Name))
		s.PeerSend("m.join", opcodes.Recv_MESSENGER, pk(b(0), 1))
		s.Send("m.chat", opcodes.Recv_MESSENGER, pk(b(6), me.Name+" : hi"))
		s.Send("m.close", opcodes.Recv_MESSENGER, pk(b(2)))
		s.Send("note", opcodes.Recv_USE_CASH_ITEM, pk(h(6), 5090000, peer.Name, "a note"))
	})

	party := func(s *Session) {
		s.Send("create", opcodes.Recv_PARTY_OPERATION, pk(b(1)))
		s.Send("invite", opcodes.Recv_PARTY_OPERATION, pk(b(4), s.Peer.F.Name))
		id := 0
		for _, st := range s.Steps {
			for _, p := range st.Pkts {
				if opcodes.SendOpcode(p.Op) == opcodes.Send_PARTY_OPERATION && len(p.Body) >= 5 && p.Body[0] == 4 {
					id = int(i32(p.Body, 1))
				}
			}
		}
		s.PeerSend("join", opcodes.Recv_PARTY_OPERATION, pk(b(3), id))
	}
	add("party", gm(huntMap), two(huntMap), func(s *Session) {
		party(s)
		s.Send("chat", opcodes.Recv_MULTI_CHAT, pk(b(1), b(1), int(s.Peer.F.CharID), "party"))
		say(s, "!spawn 2220000")
		s.Send("kill", opcodes.Recv_CLOSE_RANGE_ATTACK, attack(s, 2220000, 0, 2_000_000))
		say(s, "!warp 910000000")
		s.PeerSend("search", opcodes.Recv_PARTY_SEARCH_START, pk(10, 50, 3, 1))
		s.Send("leader", opcodes.Recv_PARTY_OPERATION, pk(b(6), int(s.Peer.F.CharID)))
		s.PeerSend("expel", opcodes.Recv_PARTY_OPERATION, pk(b(5), int(s.F.CharID)))
		s.PeerSend("leave", opcodes.Recv_PARTY_OPERATION, pk(b(2)))
		s.Send("deny", opcodes.Recv_DENY_PARTY_REQUEST, pk(b(0x16), s.Peer.F.Name))
	})
	add("buddy", rich(quietMap, 112), two(quietMap), func(s *Session) {
		s.Send("add", opcodes.Recv_BUDDYLIST_MODIFY, pk(b(1), s.Peer.F.Name, "Group"))
		s.PeerSend("accept", opcodes.Recv_BUDDYLIST_MODIFY, pk(b(2), int(s.F.CharID)))
		s.Send("chat", opcodes.Recv_MULTI_CHAT, pk(b(0), b(1), int(s.Peer.F.CharID), "friend"))
		s.Send("delete", opcodes.Recv_BUDDYLIST_MODIFY, pk(b(3), int(s.Peer.F.CharID)))
		s.Send("addself", opcodes.Recv_BUDDYLIST_MODIFY, pk(b(1), s.F.Name, "Group"))
		s.Send("addnone", opcodes.Recv_BUDDYLIST_MODIFY, pk(b(1), "nobody", "Group"))
	})
	add("guild", gm(200000301), two(200000301), func(s *Session) {
		party(s)
		s.Send("create", opcodes.Recv_GUILD_OPERATION, pk(b(2), "G"+s.F.Name))
		s.PeerSend("agree", opcodes.Recv_GUILD_OPERATION, pk(b(0x1e), 0, b(1)))
		s.Send("invite", opcodes.Recv_GUILD_OPERATION, pk(b(5), s.Peer.F.Name))
		s.Send("notice", opcodes.Recv_GUILD_OPERATION, pk(b(0x10), "news"))
		s.Send("ranks", opcodes.Recv_GUILD_OPERATION, pk(b(0x0d), "a", "b", "c", "d", "e"))
		s.Send("emblem", opcodes.Recv_GUILD_OPERATION, pk(b(0x0f), h(1001), b(1), h(5001), b(2)))
		s.Send("bbs", opcodes.Recv_BBS_OPERATION, pk(b(0), b(0), b(0), "title", "text", 0))
		s.Send("bbslist", opcodes.Recv_BBS_OPERATION, pk(b(2), 0))
		s.PeerSend("leave", opcodes.Recv_GUILD_OPERATION, pk(b(7), int(s.Peer.F.CharID), s.Peer.F.Name))
		s.Send("chat", opcodes.Recv_MULTI_CHAT, pk(b(2), b(1), int(s.Peer.F.CharID), "guild"))
	})
	add("trade", rich(quietMap, 112), two(quietMap), func(s *Session) {
		me, peer := int(s.F.CharID), int(s.Peer.F.CharID)
		_ = me
		s.Send("open", opcodes.Recv_PLAYER_INTERACTION, pk(b(0), b(3)))
		s.Send("invite", opcodes.Recv_PLAYER_INTERACTION, pk(b(2), peer))
		s.PeerSend("visit", opcodes.Recv_PLAYER_INTERACTION, pk(b(4), 0, b(0)))
		s.Send("put", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x0f), b(2), h(1), h(10), b(1)))
		s.Send("meso", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x10), 5000))
		s.PeerSend("put", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x0f), b(4), h(1), h(5), b(1)))
		s.Send("chat", opcodes.Recv_PLAYER_INTERACTION, pk(b(6), "deal"))
		s.Send("confirm", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x11)))
		s.PeerSend("confirm", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x11)))
		s.Send("open2", opcodes.Recv_PLAYER_INTERACTION, pk(b(0), b(3)))
		s.Send("cancel", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x0a)))
	})
	for _, game := range []struct {
		id   string
		kind b
		item int
	}{{"omok", 1, 4080000}, {"cards", 2, 4080100}, {"shop", 4, 5140000}, {"merchant", 5, 5030000}} {
		mapID := 910000001
		c := rich(mapID, 112)
		c.Items = append(c.Items, Item{ID: 4080000, Inv: 4, Pos: 10}, Item{ID: 4080100, Inv: 4, Pos: 11}, Item{ID: 5030000, Inv: 5, Pos: 10})
		add("room/"+game.id, c, two(mapID), func(s *Session) {
			switch game.kind {
			case 1, 2:
				s.Send("open", opcodes.Recv_PLAYER_INTERACTION, pk(b(0), game.kind, "room", b(0), b(0)))
				s.PeerSend("visit", opcodes.Recv_PLAYER_INTERACTION, pk(b(4), int(s.F.CharID), b(0)))
				s.PeerSend("ready", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x3a)))
				s.Send("start", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x3d)))
				s.Send("move", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x40), 7, 7, b(1)))
				s.Send("tie", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x32)))
				s.PeerSend("answer", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x33), b(1)))
				s.PeerSend("exit", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x0a)))
			default:
				var slot int
				id := game.item
				if game.kind == 4 {
					id = 5140000
					slot = 5
				} else {
					slot = 10
				}
				s.Send("open", opcodes.Recv_PLAYER_INTERACTION, pk(b(0), game.kind, "shop", b(0), h(slot), id))
				s.Send("put", opcodes.Recv_PLAYER_INTERACTION, pk(b(map[b]int{4: 0x16, 5: 0x21}[game.kind]), b(2), h(1), h(5), h(2), 1000))
				s.Send("openit", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x0b), b(1)))
				s.PeerSend("visit", opcodes.Recv_PLAYER_INTERACTION, pk(b(4), int(s.F.CharID), b(0)))
				s.PeerSend("buy", opcodes.Recv_PLAYER_INTERACTION, pk(b(map[b]int{4: 0x17, 5: 0x22}[game.kind]), b(0), h(1)))
				s.PeerSend("exit", opcodes.Recv_PLAYER_INTERACTION, pk(b(0x0a)))
				s.Send("close", opcodes.Recv_PLAYER_INTERACTION, pk(b(map[b]int{4: 0x0a, 5: 0x29}[game.kind])))
			}
		})
	}

	add("pet", func() Char {
		c := rich(quietMap, 112)
		c.Items = append(c.Items, Item{ID: 5000000, Inv: 5, Pos: 12, Pet: true}, Item{ID: 2120000, Inv: 2, Pos: 20, Qty: 10})
		return c
	}(), two(quietMap), func(s *Session) {
		pet := int(s.F.CharID)*10 + 12
		long := []byte{byte(pet), byte(pet >> 8), byte(pet >> 16), byte(pet >> 24), 0, 0, 0, 0}
		s.Send("spawn", opcodes.Recv_SPAWN_PET, pk(1, h(12), b(1)))
		s.Send("move", opcodes.Recv_MOVE_PET, pk(long, h(0), h(0), b(1), b(0), h(10), h(34), h(0), h(0), h(1), b(2), h(100)))
		s.Send("chat", opcodes.Recv_PET_CHAT, pk(long, b(0), b(1), "woof"))
		s.Send("command", opcodes.Recv_PET_COMMAND, pk(long, b(0), b(0)))
		s.Send("food", opcodes.Recv_PET_FOOD, pk(1, h(20), 2120000))
		s.Send("exclude", opcodes.Recv_PET_EXCLUDE_ITEMS, pk(long, b(1), 4000000))
		s.Settle()
		s.Send("loot", opcodes.Recv_PET_LOOT, pk(long, b(0), 1, h(0), h(0), int(s.OID("drop"))))
		s.Send("despawn", opcodes.Recv_SPAWN_PET, pk(1, h(12), b(1)))
	})

	add("cashshop", rich(quietMap, 112), two(quietMap), func(s *Session) {
		s.Send("enter", opcodes.Recv_ENTER_CASHSHOP, pk(1))
		s.Send("check", opcodes.Recv_CHECK_CASH, nil)
		for i, sn := range []int{10000000, 20000000, 50200004, 50000000, 1} {
			s.Send("buy"+strconv.Itoa(i), opcodes.Recv_CASHSHOP_OPERATION, pk(b(3), b(0), 1, sn))
		}
		s.Send("wish", opcodes.Recv_CASHSHOP_OPERATION, pk(b(5), 20000000, 0, 0, 0, 0, 0, 0, 0, 0, 0))
		s.Send("slots", opcodes.Recv_CASHSHOP_OPERATION, pk(b(6), b(0), 1, b(0), b(2)))
		s.Send("storage", opcodes.Recv_CASHSHOP_OPERATION, pk(b(7), b(0), 1, b(0)))
		s.Send("charslot", opcodes.Recv_CASHSHOP_OPERATION, pk(b(8), b(0), 1, 54300000))
		s.Send("coupon", opcodes.Recv_COUPON_CODE, pk(h(0), "NOSUCHCODE"))
		s.Send("leave", opcodes.Recv_CHANGE_MAP, nil)
	})
	add("mts", rich(quietMap, 112), nil, func(s *Session) {
		s.Send("enter", opcodes.Recv_ENTER_MTS, nil)
		s.Send("charge", opcodes.Recv_MTS_CHECK_CASH, nil)
		s.Send("sell", opcodes.Recv_MTS_OPERATION, pk(b(2), b(2), b(2), 4000000, make([]byte, 9), h(10), make([]byte, 20), 1000))
		s.Send("page", opcodes.Recv_MTS_OPERATION, pk(b(5), 1, 0, 0))
		s.Send("search", opcodes.Recv_MTS_OPERATION, pk(b(0x13), 1, 0, 0, 0, "x"))
	})
	add("duey", rich(100000000, 112), two(100000000), func(s *Session) {
		s.Send("open", opcodes.Recv_DUEY_ACTION, pk(b(0)))
		s.Send("send", opcodes.Recv_DUEY_ACTION, pk(b(3), b(2), h(1), h(5), 1000, s.Peer.F.Name, b(0)))
		s.PeerSend("receive", opcodes.Recv_DUEY_ACTION, pk(b(0)))
		s.Send("close", opcodes.Recv_DUEY_ACTION, pk(b(8)))
	})
	add("maker", func() Char {
		c := rich(quietMap, 112)
		c.Skills = append(c.Skills, Skill{1007, 3, 3})
		c.Items = append(c.Items, Item{ID: 4260000, Inv: 4, Pos: 20, Qty: 200}, Item{ID: 4011000, Inv: 4, Pos: 21, Qty: 200})
		return c
	}(), nil, func(s *Session) {
		s.Send("make", opcodes.Recv_MAKER_SKILL, pk(1, 4250000, b(0), 0))
		s.Send("crystal", opcodes.Recv_MAKER_SKILL, pk(3, 4000000))
		s.Send("disassemble", opcodes.Recv_MAKER_SKILL, pk(4, 1302000, 1, 2))
	})
	add("relog", rich(quietMap, 112), two(quietMap), func(s *Session) {
		s.Send("map", opcodes.Recv_CHANGE_MAP, pk(b(0), 100000000, "", b(0), b(0), b(0)))
		s.Send("transition", opcodes.Recv_PLAYER_MAP_TRANSFER, nil)
		s.Send("door", opcodes.Recv_USE_INNER_PORTAL, pk(b(0), "sp", h(0), h(0), h(0), h(0)))
		s.Send("report", opcodes.Recv_REPORT, pk(b(0), s.Peer.F.Name, b(1), "bad", "log"))
		s.Send("family", opcodes.Recv_OPEN_FAMILY, nil)
		s.Send("familyadd", opcodes.Recv_ADD_FAMILY, pk(s.Peer.F.Name))
		s.PeerSend("accept", opcodes.Recv_ACCEPT_FAMILY, pk(int(s.F.CharID), s.F.Name, b(1)))
		s.Send("pedigree", opcodes.Recv_OPEN_FAMILY_PEDIGREE, pk(s.F.Name))
		s.Send("precept", opcodes.Recv_CHANGE_FAMILY_MESSAGE, pk("be good"))
	})

	// every shop, bought from and sold to
	for _, shop := range shopList() {
		c := gm(quietMap)
		add(fmt.Sprintf("shop/%d", shop.npc), c, nil, func(s *Session) {
			nk := fmt.Sprintf("npc:%d", shop.npc)
			if s.OID(nk) == 0 {
				s.Chat("spawn", fmt.Sprintf("!npc %d", shop.npc))
			}
			s.Send("talk", opcodes.Recv_NPC_TALK, pk(int(s.OID(nk)), 0))
			for i, it := range shop.items {
				s.Send("buy"+strconv.Itoa(i), opcodes.Recv_NPC_SHOP, pk(b(0), h(i), it, h(1), 0))
			}
			s.Send("sell", opcodes.Recv_NPC_SHOP, pk(b(1), h(1), 4000000, h(3)))
			s.Send("sellequip", opcodes.Recv_NPC_SHOP, pk(b(1), h(2), 1302000, h(1)))
			s.Send("recharge", opcodes.Recv_NPC_SHOP, pk(b(2), h(5)))
			s.Send("badslot", opcodes.Recv_NPC_SHOP, pk(b(0), h(999), 2000000, h(1), 0))
			s.Send("leave", opcodes.Recv_NPC_SHOP, pk(b(3)))
		})
	}
	add("storage", gm(quietMap), nil, func(s *Session) {
		if s.OID("npc:1012009") == 0 {
			s.Chat("spawn", "!npc 1012009")
		}
		s.Send("talk", opcodes.Recv_NPC_TALK, pk(int(s.OID("npc:1012009")), 0))
		s.Send("store", opcodes.Recv_STORAGE, pk(b(5), h(1), 2000000, h(10)))
		s.Send("storeequip", opcodes.Recv_STORAGE, pk(b(5), h(1), 1002140, h(1)))
		s.Send("meso", opcodes.Recv_STORAGE, pk(b(7), -1000))
		s.Send("arrange", opcodes.Recv_STORAGE, pk(b(6)))
		s.Send("take", opcodes.Recv_STORAGE, pk(b(4), b(2), b(0)))
		s.Send("takemeso", opcodes.Recv_STORAGE, pk(b(7), 500))
		s.Send("close", opcodes.Recv_STORAGE, pk(b(8)))
	})
	return out
}

type shopStock struct {
	npc   int
	items []int
}

// shopList is the shops of the database both servers were seeded with.
func shopList() []shopStock {
	if javaS == nil {
		return nil
	}
	rows, err := javaS.DB.Query(`SELECT s.npcid, i.itemid FROM shops s JOIN shopitems i ON i.shopid = s.shopid ORDER BY s.npcid, i.position DESC, i.shopitemid`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []shopStock
	for rows.Next() {
		var npc, item int
		if rows.Scan(&npc, &item) != nil {
			break
		}
		if len(out) == 0 || out[len(out)-1].npc != npc {
			out = append(out, shopStock{npc: npc})
		}
		if s := &out[len(out)-1]; len(s.items) < 3 {
			s.items = append(s.items, item)
		}
	}
	return out
}
