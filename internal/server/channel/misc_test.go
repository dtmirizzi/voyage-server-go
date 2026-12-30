package channel

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func itoa(n int32) string { return strconv.Itoa(int(n)) }

func TestLooks(t *testing.T) {
	t.Parallel()
	m := newMobMap(1)
	m.m.Seats = 2
	p := newDuo(t, fakeData{}, m, func(p *Player) {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5160000, 9, 1))
	})
	face := func(n int32) string { return pkt(opcodes.Send_FACIAL_EXPRESSION, evanID, le32(n)) }
	p.says(t, req(opcodes.Recv_FACE_EXPRESSION, 3), nil, []string{face(3)})
	p.says(t, req(opcodes.Recv_FACE_EXPRESSION, 4), nil, nil) // too soon
	p.change(t, 200, func(p *Player) { p.misc.lastFace = time.Time{} })
	p.says(t, req(opcodes.Recv_FACE_EXPRESSION, 9), nil, nil) // has no item for it
	p.says(t, req(opcodes.Recv_FACE_EXPRESSION, 8), nil, []string{face(8)})

	// It has no such item, and then takes the effect off.
	p.says(t, req(opcodes.Recv_USE_ITEMEFFECT, 5010000), nil, nil)
	p.says(t, req(opcodes.Recv_USE_ITEMEFFECT, 0), nil, []string{pkt(opcodes.Send_SHOW_ITEM_EFFECT, evanID, le32(0))})
	p.says(t, req(opcodes.Recv_USE_DEATHITEM, 5), []string{pkt(opcodes.Send_SHOW_ITEM_EFFECT, evanID, le32(5))}, nil)

	chair := func(n int32) string { return pkt(opcodes.Send_SHOW_CHAIR, evanID, le32(n)) }
	p.says(t, req(opcodes.Recv_USE_CHAIR, 3010001), nil, nil) // not its own
	p.says(t, req(opcodes.Recv_USE_CHAIR, 3010000), []string{enabled}, []string{chair(3010000)})
	_, seen := p.enter(t, 1, 1)
	if all := strings.Join(hexes(seen), " "); !strings.Contains(all, le32(5)+le32(3010000)) {
		t.Errorf("a newcomer does not see the chair and the effect: %s", all)
	}
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)
	p.says(t, req(opcodes.Recv_CANCEL_CHAIR, int16(-1)), []string{pkt(opcodes.Send_CANCEL_CHAIR, "00")}, []string{chair(0)})
	p.says(t, req(opcodes.Recv_CANCEL_CHAIR, int16(1)), []string{pkt(opcodes.Send_CANCEL_CHAIR, "01"+"0100")}, nil)
	p.says(t, req(opcodes.Recv_CANCEL_CHAIR, int16(2)), nil, nil) // the map has two
}

func TestShownSkills(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), func(p *Player) {
		p.Char.Skills.Change(skillGrenade, character.Skill{Level: 3, Expiration: -1})
	})
	throw := []any{10, 20, 30, skillGrenade}
	p.says(t, req(opcodes.Recv_GRENADE_EFFECT, throw...), nil,
		[]string{pkt(opcodes.Send_THROW_GRENADE, evanID, le32(10), le32(20), le32(30), le32(skillGrenade), le32(3))})
	p.says(t, req(opcodes.Recv_GRENADE_EFFECT, 1, 2, 3, skillPoisonBomb), nil, nil) // which it does not have
	p.says(t, req(opcodes.Recv_SKILL_EFFECT, 3121004, []byte{1, 2, 3, 4}), nil,
		[]string{pkt(opcodes.Send_SKILL_EFFECT, evanID, le32(3121004), "01020304")})
	p.says(t, req(opcodes.Recv_SKILL_EFFECT, 1000, []byte{1, 2, 3, 4}), nil, nil)
	p.says(t, req(opcodes.Recv_LEFT_KNOCKBACK), []string{pkt(opcodes.Send_LEFT_KNOCK_BACK), enabled}, nil)
	p.says(t, req(opcodes.Recv_USE_HAMMER), []string{pkt(opcodes.Send_VICIOUS_HAMMER, "3d", le32(0))}, nil)
	p.says(t, req(opcodes.Recv_WEDDING_TALK, int8(0)), []string{pkt(opcodes.Send_WEDDING_CEREMONY_END, le32(0), le32(0)), enabled}, nil)
	p.says(t, req(opcodes.Recv_CUSTOM_PACKET, 7), nil, nil) // no game master
	for _, op := range []opcodes.RecvOpcode{opcodes.Recv_USE_INNER_PORTAL, opcodes.Recv_CANCEL_DEBUFF, opcodes.Recv_ADMIN_LOG} {
		p.says(t, req(op), nil, nil)
	}
}

func TestAranCombo(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	p.says(t, req(opcodes.Recv_ARAN_COMBO_COUNTER), nil, nil) // an Evan
	p.change(t, 200, func(p *Player) {
		p.Char.Job = 2110
		p.Char.Skills.Change(skillComboAbility, character.Skill{Level: 1, Expiration: -1})
	})
	combo := func(n int32) []string { return []string{pkt(opcodes.Send_SHOW_COMBO, le32(n))} }
	p.says(t, req(opcodes.Recv_ARAN_COMBO_COUNTER), combo(1), nil)
	p.says(t, req(opcodes.Recv_ARAN_COMBO_COUNTER), combo(2), nil)
	p.change(t, 200, func(p *Player) { p.misc.comboAt = testNow.Add(-4 * time.Second) })
	p.says(t, req(opcodes.Recv_ARAN_COMBO_COUNTER), combo(1), nil)
}

func TestKeysMacrosAndSlots(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	// Key 2 is cleared; a skill of another job is not bound, one of its own is.
	p.says(t, req(opcodes.Recv_CHANGE_KEYMAP, 0, 4, 2, int8(0), 0, 10, int8(1), 1001004, 11, int8(1), 22111000, 12, int8(4), 9), nil, nil)
	p.says(t, req(opcodes.Recv_CHANGE_KEYMAP, 1, 0), nil, nil)       // no potion for HP
	p.says(t, req(opcodes.Recv_CHANGE_KEYMAP, 2, 2000000), nil, nil) // one for MP
	p.says(t, req(opcodes.Recv_SKILL_MACRO, int8(1), "two", int8(1), 1, 2, 3), nil, nil)
	p.says(t, req(opcodes.Recv_CHANGE_QUICKSLOT, 9, 8, 7, 6, 5, 4, 3, 2), nil, nil)
	p.says(t, req(opcodes.Recv_CHANGE_QUICKSLOT, 1), nil, nil) // broken
	p.change(t, 200, func(p *Player) {
		want := map[int32]KeyBinding{11: {1, 22111000}, 12: {4, 9}, 89: {5, 53}, autoHPKey: {7, 0}, autoMPKey: {7, 2000000}}
		if len(p.Keys) != len(want) {
			t.Errorf("keys %v", p.Keys)
		}
		for k, b := range want {
			if p.Keys[k] != b {
				t.Errorf("key %d is %v and not %v", k, p.Keys[k], b)
			}
		}
		if m := p.Char.Macros[0]; *m != (character.SkillMacro{Name: "two", Shout: 1, Skill1: 1, Skill2: 2, Skill3: 3}) {
			t.Errorf("macro %+v", m)
		}
		if p.Quickslots != [8]byte{9, 8, 7, 6, 5, 4, 3, 2} || !p.unsaved {
			t.Errorf("quickslots %v, unsaved %v", p.Quickslots, p.unsaved)
		}
	})
	p.evan.send(req(opcodes.Recv_CHANGE_KEYMAP, 1, 2000004)) // it has none
	if _, closed := p.evan.receiveAll(quietPeriod); !closed {
		t.Error("a potion it does not have")
	}
}

func TestSkillsOnKeys(t *testing.T) {
	t.Parallel()
	c := character.New()
	c.Job = 112
	for skill, want := range map[int32]bool{
		1121000: true, 1101004: true, 1000: true, 1211000: false, 1311000: false, 2001004: false, 9001000: false,
		skillFullSwing: false, 21110007: false, 1009: false,
	} {
		if got := mayBind(c, skill); got != want {
			t.Errorf("skill %d on a key: %v", skill, got)
		}
	}
}

func TestTeleportMapsAndBookCover(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	list := func(kind, vip string, ids ...int32) []string {
		all := pkt(opcodes.Send_MAP_TRANSFER_RESULT, kind, vip)
		n := 5
		if vip == "01" {
			n = 10
		}
		for i := range n {
			if i < len(ids) {
				all += le32(ids[i])
			} else {
				all += le32(noMap)
			}
		}
		return []string{all}
	}
	p.says(t, req(opcodes.Recv_TROCK_ADD_MAP, int8(1), int8(0)), list("03", "00", 100000000, 102000000, 1), nil)
	p.says(t, req(opcodes.Recv_TROCK_ADD_MAP, int8(0), int8(0), 100000000), list("02", "00", 102000000, 1), nil)
	p.says(t, req(opcodes.Recv_TROCK_ADD_MAP, int8(1), int8(1)), list("03", "01", 101000000, 1), nil)
	p.says(t, req(opcodes.Recv_MONSTER_BOOK_COVER, 2388001), []string{pkt(opcodes.Send_MONSTER_BOOK_SET_COVER, le32(2388001))}, nil)
	p.says(t, req(opcodes.Recv_MONSTER_BOOK_COVER, 2000000), nil, nil)
}

func TestSpendAP(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	spend := func(stat character.Stat) { p.evan.send(req(opcodes.Recv_DISTRIBUTE_AP, 0, int32(stat))) }
	spend(character.StatStr)
	spend(character.StatMaxHP)
	p.evan.receiveAll(quietPeriod)
	p.change(t, 200, func(p *Player) {
		c := p.Char
		if c.Str != 41 || c.MaxHP < 1008 || c.MaxHP > 1012 || c.RemainingAP != 1 || c.HPMPAPUsed != 1 {
			t.Errorf("str %d, max HP %d, AP %d, %d used", c.Str, c.MaxHP, c.RemainingAP, c.HPMPAPUsed)
		}
		c.RemainingAP = 10
	})
	// By the button: 3 to LUK and 4 to INT, and then more than there is.
	p.evan.send(req(opcodes.Recv_AUTO_DISTRIBUTE_AP, 0, 2, 512, 3, 256, 4))
	p.evan.receiveAll(quietPeriod)
	p.change(t, 200, func(p *Player) {
		if c := p.Char; c.Luk != 46 || c.Int != 46 || c.RemainingAP != 3 {
			t.Errorf("luk %d, int %d, AP %d", c.Luk, c.Int, c.RemainingAP)
		}
	})
	p.says(t, req(opcodes.Recv_AUTO_DISTRIBUTE_AP, 0, 1, 512, 4), []string{enabled}, nil)
	p.change(t, 200, func(p *Player) { p.Char.RemainingAP = 0 })
	spend(character.StatDex)
	expectHexes(t, "no AP", p.evan, pkt(opcodes.Send_SERVERMESSAGE, "05"+mapleString("Couldn't execute AP assign operation.")), enabled)
	p.evan.send(req(opcodes.Recv_AUTO_DISTRIBUTE_AP, 0, 9))
	p.evan.expect(enabled)
	p.change(t, 200, func(p *Player) { p.Char.RemainingAP = 5 })
	p.evan.send(req(opcodes.Recv_AUTO_DISTRIBUTE_AP, 0, 9))
	if _, closed := p.evan.receiveAll(quietPeriod); !closed {
		t.Error("nine stats")
	}
}

func TestSpendSP(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	raise := func(id int32) { p.evan.send(req(opcodes.Recv_DISTRIBUTE_SP, 0, id)) }
	raise(22111000) // the third book of an Evan
	if got, _ := p.evan.receiveAll(quietPeriod); len(got) != 2 {
		t.Errorf("got %v", hexes(got))
	}
	raise(20011001) // a beginner's, which has points of its own
	if _, closed := p.evan.receiveAll(quietPeriod); closed {
		t.Error("hung up on a beginner's skill")
	}
	p.change(t, 200, func(p *Player) {
		skill, _ := p.Char.Skills.Get(22111000)
		if skill.Level != 1 || p.Char.RemainingSP[2] != 299 {
			t.Errorf("level %d, SP %v", skill.Level, p.Char.RemainingSP)
		}
	})
	raise(1121000)
	if _, closed := p.evan.receiveAll(quietPeriod); !closed {
		t.Error("a skill of another job")
	}
}

func TestRest(t *testing.T) {
	t.Parallel()
	m := newMobMap(1)
	m.m.Recovery = 1
	p := newDuo(t, fakeData{}, m, func(p *Player) { p.Char.HP, p.Char.MP = 10, 10 })
	rest := func(hp, mp int16) *testClient {
		p.evan.send(req(opcodes.Recv_HEAL_OVER_TIME, 0, 0, hp, mp))
		return p.evan
	}
	rest(20, 3)
	expectHexes(t, "who rests", p.evan, pkt(opcodes.Send_STAT_CHANGED, "01", le32(int32(character.StatHP)), le16(30)),
		pkt(opcodes.Send_STAT_CHANGED, "01", le32(int32(character.StatMP)), le16(13)))
	expectHexes(t, "who sees it", p.spouse, pkt(opcodes.Send_SHOW_FOREIGN_EFFECT, evanID, "0a14"))
	rest(0, 3) // too soon
	rest(116, 0)
	p.evan.expectSilence()
}

func TestGachaExp(t *testing.T) {
	t.Parallel()
	need := character.ExpNeededForLevel(30)
	for _, c := range []struct{ have, won, level, exp, left int32 }{
		{5, 10, 30, 15, 0},
		{need - 5, 10, 31, 0, 5},
	} {
		p := newDuo(t, fakeData{}, newMobMap(1), func(p *Player) { p.Char.Level, p.Char.Exp, p.Char.GachaExp = 30, c.have, c.won })
		p.evan.send(req(opcodes.Recv_USE_GACHA_EXP))
		p.evan.receiveAll(quietPeriod)
		p.change(t, 200, func(p *Player) {
			if g := p.Char; g.Level != c.level || g.Exp != c.exp || g.GachaExp != c.left {
				t.Errorf("%+v: level %d, exp %d, left %d", c, g.Level, g.Exp, g.GachaExp)
			}
		})
	}
}

func TestFame(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	give := func(to int32, mode int8) { p.evan.send(req(opcodes.Recv_GIVE_FAME, to, mode)) }
	answer := func(parts ...string) string { return pkt(opcodes.Send_FAME_RESPONSE, parts...) }
	give(200, 1)
	p.evan.expect(answer("01"))
	give(210, 1)
	expectHexes(t, "who gives", p.evan, answer("00", mapleString("Spouse"), "01", le16(1), le16(0)))
	expectHexes(t, "who gets", p.spouse, pkt(opcodes.Send_STAT_CHANGED, "00", le32(int32(character.StatFame)), le16(1)),
		answer("05", mapleString("Evan"), "01"))
	give(210, 1)
	p.evan.expect(answer("03")) // one a day
	p.store.mu.Lock()
	p.store.misc.fame[200][0].At = testNow.Add(-48 * time.Hour)
	p.store.mu.Unlock()
	give(210, 0)
	p.evan.expect(answer("04")) // one a month for the same one
	p.change(t, 200, func(p *Player) { p.Char.Level = 14 })
	give(210, 0)
	p.evan.expect(answer("02"))
}

func TestReport(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	admin, _ := p.enter(t, 1, 1)
	p.evan.receiveAll(quietPeriod)
	p.evan.send(req(opcodes.Recv_REPORT, int8(1), "Spouse", int8(2), "rude", "hello"))
	p.evan.receiveAll(quietPeriod)
	expectHexes(t, "a game master", admin, pkt(opcodes.Send_SERVERMESSAGE, "06"+mapleString("Spouse was reported for: rude")+le32(0)))
	p.store.mu.Lock()
	want := Report{At: testNow, Reporter: 200, Victim: 210, Reason: 2, Chatlog: "hello", Description: "rude"}
	if r := p.store.misc.reports; len(r) != 1 || r[0] != want {
		t.Errorf("stored %+v", r)
	}
	p.store.mu.Unlock()
	p.change(t, 200, func(p *Player) {
		if p.Char.Meso != 987654321-300 {
			t.Errorf("%d mesos", p.Char.Meso)
		}
		p.Char.Meso = 299
	})
	p.evan.send(req(opcodes.Recv_REPORT, int8(0), "Spouse", int8(0), "bot"))
	p.evan.expect(pkt(opcodes.Send_SUE_CHARACTER_RESULT, "04"))
	p.change(t, 200, func(p *Player) { p.misc.reportsUsed = maxReports })
	p.evan.send(req(opcodes.Recv_REPORT, int8(0), "Spouse", int8(0), "bot"))
	p.evan.expect(pkt(opcodes.Send_SUE_CHARACTER_RESULT, "02"))
}

func TestCharInfo(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	p.evan.send(req(opcodes.Recv_CHAR_INFO_REQUEST, 0, 210))
	p.evan.expect(pkt(opcodes.Send_CHAR_INFO, spouseID, "1e", le16(1100), le16(0), "01", "0000", "0000", "00", "00", "00", "00",
		le32(1), le32(0), le32(0), le32(0), le32(0), le32(0), "0000"))
	p.evan.send(req(opcodes.Recv_CHAR_INFO_REQUEST, 0, 999))
	p.evan.expect(enabled)
	p.spouse.send(req(opcodes.Recv_CHAR_INFO_REQUEST, 0, 200))
	got, _ := p.spouse.receiveAll(quietPeriod)
	pet := "1e" + le32(5000000) + mapleString("Snowy") + "0c" + le16(30000) + "5a" + "0000" + le32(0)
	if all := hexes(got); len(all) == 0 || !strings.Contains(all[len(all)-1], pet) {
		t.Errorf("got %v", all)
	}
}

func TestNames(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	for name, taken := range map[string]string{"Newcomer": "00", "Spouse": "01", "no": "01", "xGMx": "01", "a b c": "01"} {
		p.says(t, req(opcodes.Recv_CHECK_CHAR_NAME, name), []string{pkt(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE, mapleString(name), taken)}, nil)
	}
	p.says(t, req(opcodes.Recv_USE_MAPLELIFE, "Newcomer"), []string{pkt(opcodes.Send_MAPLELIFE_RESULT, le32(0)), enabled}, nil)
	p.says(t, req(opcodes.Recv_USE_MAPLELIFE, "Newcomer"), []string{
		pkt(opcodes.Send_SERVERMESSAGE, "05"+mapleString("Please wait a moment before trying again.")),
		pkt(opcodes.Send_MAPLELIFE_ERROR, "00", le32(3)), enabled}, nil)
}

func TestNewYearCard(t *testing.T) {
	t.Parallel()
	p := newDuo(t, miscGame(t, "testdata", `{"2160101": {"info": {}}, "4300000": {"info": {}}, "4301000": {"info": {}}}`), newMobMap(1), func(p *Player) {
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(newYearCard, 7, 1))
	})
	failed := func(why string) []string { return []string{pkt(opcodes.Send_NEW_YEAR_CARD_RES, "05", why)} }
	send := func(to string) []any { return []any{int8(0), int16(7), newYearCard, to, "Happy 2024"} }
	p.says(t, req(opcodes.Recv_NEW_YEAR_CARD_REQUEST, send("Nobody")...), failed("13"), nil)
	p.says(t, req(opcodes.Recv_NEW_YEAR_CARD_REQUEST, send("Evan")...), failed("0f"), nil)
	p.evan.send(req(opcodes.Recv_NEW_YEAR_CARD_REQUEST, send("Spouse")...))
	got, _ := p.evan.receiveAll(quietPeriod)
	if all := hexes(got); len(all) == 0 || !strings.HasPrefix(all[len(all)-1], pkt(opcodes.Send_NEW_YEAR_CARD_RES, "04", le32(500), evanID, mapleString("Evan"), "00")) {
		t.Fatalf("got %v", all)
	}
	// the reminders start with the sending: NotiArrived to whoever it is for
	reminded, _ := p.spouse.receiveAll(quietPeriod)
	if want := pkt(opcodes.Send_NEW_YEAR_CARD_RES, "0c", le32(500), mapleString("Evan")); !slices.Contains(hexes(reminded), want) {
		t.Errorf("not reminded: %v", hexes(reminded))
	}
	p.says(t, req(opcodes.Recv_NEW_YEAR_CARD_REQUEST, send("Spouse")...), failed("11"), nil) // the card is used

	p.spouse.send(req(opcodes.Recv_NEW_YEAR_CARD_REQUEST, int8(1), 500))
	got, _ = p.spouse.receiveAll(quietPeriod)
	shown := pkt(opcodes.Send_NEW_YEAR_CARD_RES, "0d", le32(500))
	all := strings.Join(hexes(got), " ")
	if !strings.Contains(all, mapleString("[New Year] Evan: Happy 2024")) || !strings.Contains(all, shown+spouseID) || !strings.Contains(all, shown+evanID) {
		t.Errorf("who gets it: %s", all)
	}
	p.spouse.send(req(opcodes.Recv_NEW_YEAR_CARD_REQUEST, int8(1), 500)) // again
	p.spouse.expectSilence()
	p.change(t, 200, func(p *Player) {
		if c := p.NewYearCards[len(p.NewYearCards)-1]; !c.Received {
			t.Errorf("the sender's card: %+v", c)
		}
	})
}

const boxItems = `{
	"2370000": {"spec": {"exp": 500}, "info": {"maxLevel": 130}},
	"2022428": {"reward": {"0": {"item": 2000000, "prob": 1, "count": 3, "worldMsg": "wow"}}},
	"2100000": {"mob": {"0": {"id": 100100, "prob": 100}, "1": {"id": 100101, "prob": 0}}},
	"2430000": {"spec": {"npc": 9000019, "script": "thing"}},
	"1902000": {"info": {"uiData": "x", "exp": 10, "grade": 3, "questId": 7103, "consumeItem": {"0": {"0": 2000000, "1": 4}}}},
	"4031332": {"info": {}}, "4031333": {"info": {}},
	"5000000": {"interact": {"1": {"prob": 50, "inc": 2}, "2": {"prob": 0, "inc": 2}}}
}`

func writeScript(t *testing.T, dir, name, src string) {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConversationsWithoutAClick(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		script string
		job    character.Job
		ask    *packet.Writer
		npc    int32
	}{
		{itoa(npcLilin), 0, req(opcodes.Recv_CLICK_GUIDE), npcLilin},
		{itoa(npcMimo), 1000, req(opcodes.Recv_CLICK_GUIDE), npcMimo},
		{"waterOfLife", 0, req(opcodes.Recv_WATER_OF_LIFE), npcMar},
		{"gachaponRemote", 0, req(opcodes.Recv_USE_REMOTE, remoteGachaponTicket, 9), npcGachaponNautilus},
	} {
		dir := t.TempDir()
		writeScript(t, dir, "npc/"+c.script+".js", `function start() { cm.sendOk("hi"); }`)
		p := newDuo(t, miscGame(t, dir, boxItems), newMobMap(1), func(p *Player) {
			p.Char.Job = c.job
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(remoteGachaponTicket, 9, 1))
		})
		p.says(t, c.ask, []string{dialog(c.npc, "00", "hi", "0000")}, nil)
	}
}

func TestItemsToUse(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeScript(t, dir, "item/thing.js", `function start() { im.sendOk("hi"); }`)
	p := newDuo(t, miscGame(t, dir, boxItems), newMobMap(1), func(p *Player) {
		use := p.Char.Inventory(character.InventoryUse)
		for i, id := range []int32{2370000, 2022428, 2100000, 2430000} {
			use.AddItemFromDB(character.NewItem(id, int16(10+i), 2))
		}
	})
	count := func(id int32) (n int) {
		p.change(t, 200, func(p *Player) { n = int(p.Char.Inventory(character.InventoryUse).CountByID(id)) })
		return n
	}
	do := func(op opcodes.RecvOpcode, parts ...any) string {
		t.Helper()
		p.evan.send(req(op, parts...))
		got, closed := p.evan.receiveAll(quietPeriod)
		if closed {
			t.Fatal("hung up")
		}
		return strings.Join(hexes(got), " ")
	}
	do(opcodes.Recv_USE_SOLOMON_ITEM, 0, int16(10), 2370000)
	p.change(t, 200, func(p *Player) {
		if p.Char.GachaExp != 507 {
			t.Errorf("gachapon exp %d", p.Char.GachaExp)
		}
	})
	if got := do(opcodes.Recv_USE_ITEM_REWARD, int16(11), 2022428); !strings.Contains(got, mapleString("wow")) || count(2000000) != 8 || count(2022428) != 1 {
		t.Errorf("the box: %s, %d and %d left", got, count(2000000), count(2022428))
	}
	if got := do(opcodes.Recv_USE_SUMMON_BAG, 0, int16(12), 2100000); !strings.Contains(got, le32(100100)) || count(2100000) != 1 {
		t.Errorf("the bag: %s", got)
	}
	p.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 1 || f.mobs[0].at.Y != 99 {
			t.Errorf("%d monsters", len(f.mobs))
		}
	})
	if got := do(opcodes.Recv_SCRIPTED_ITEM, 0, int16(13), 2430000); !strings.Contains(got, mapleString("hi")) {
		t.Errorf("the scripted item: %s", got)
	}
	do(opcodes.Recv_NPC_TALK_MORE, int8(0), int8(-1))
	p.evan.send(req(opcodes.Recv_USE_REMOTE, remoteGachaponTicket, 1))
	if _, closed := p.evan.receiveAll(quietPeriod); !closed {
		t.Error("a ticket it does not have")
	}
}

func TestItemWindow(t *testing.T) {
	t.Parallel()
	p := newDuo(t, miscGame(t, "testdata", boxItems), newMobMap(1), nil)
	feed := req(opcodes.Recv_USE_ITEMUI, int8(2), int16(1), 1902000)
	p.says(t, feed, []string{enabled}, nil) // quest 103 has not started
	p.evan.send(req(opcodes.Recv_OPEN_ITEMUI, int16(7103)))
	p.evan.receiveAll(quietPeriod)
	for range 9 { // it has 5 potions; the most is 30
		p.evan.send(feed)
	}
	p.evan.receiveAll(quietPeriod)
	p.change(t, 200, func(p *Player) {
		if q := p.quest(103); q == nil || q.Status != questStarted || q.NPC != npcItemUI {
			t.Errorf("the quest: %+v", q)
		}
		if q := p.quest(7103); q == nil || q.ProgressData() != "20" {
			t.Errorf("the progress: %+v", q)
		}
		if n := p.Char.Inventory(character.InventoryUse).CountByID(2000000); n != 0 {
			t.Errorf("%d potions", n)
		}
	})
}
