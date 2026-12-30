package channel

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Port of client/command/commands/gm2.

// Port of constants/id and constants/inventory/ItemConstants.java.
const (
	mapJail       = 300000012
	mobARPQBomb   = 9300166
	shopGM        = 1337
	npcGachaInfo  = 10000
	flagSandbox   = 0x40
	flagShared    = 0x100
	maxSearchHits = 100
)

var gm2Commands = map[string]cmdFunc{
	"recharge":      (*cmdCall).recharge,
	"whereami":      (*cmdCall).whereAmI,
	"hide":          func(c *cmdCall) { c.cast(skillSuperGMHide, false) },
	"unhide":        func(c *cmdCall) { c.cast(skillSuperGMHide, false) }, // it toggles too
	"sp":            (*cmdCall).sp,
	"ap":            (*cmdCall).ap,
	"empowerme":     (*cmdCall).empowerMe,
	"buffmap":       (*cmdCall).buffMap,
	"buff":          (*cmdCall).buffSkill,
	"bomb":          (*cmdCall).bomb,
	"dc":            (*cmdCall).disconnect,
	"cleardrops":    (*cmdCall).clearDrops,
	"clearslot":     (*cmdCall).clearSlot,
	"clearsavelocs": (*cmdCall).clearSavedLocations,
	"warp":          (*cmdCall).warpCommand,
	"warphere":      (*cmdCall).warpHere,
	"summon":        (*cmdCall).warpHere,
	"warpto":        (*cmdCall).reach,
	"reach":         (*cmdCall).reach,
	"follow":        (*cmdCall).reach,
	"gmshop":        (*cmdCall).gmShop,
	"heal":          func(c *cmdCall) { c.s.healPools() },
	"item":          (*cmdCall).giveItem,
	"drop":          (*cmdCall).dropItem,
	"level":         (*cmdCall).setLevel,
	"levelpro":      (*cmdCall).levelPro,
	"setslot":       (*cmdCall).setSlot,
	"setstat":       (*cmdCall).setStat,
	"maxstat":       (*cmdCall).maxStat,
	"maxskill":      (*cmdCall).maxSkill,
	"resetskill":    (*cmdCall).resetSkill,
	"search":        (*cmdCall).search,
	"jail":          (*cmdCall).jail,
	"unjail":        (*cmdCall).unjail,
	"job":           (*cmdCall).job,
	"unbug":         (*cmdCall).unbug,
	"id":            (*cmdCall).lookUpID,
	"gachalist":     func(c *cmdCall) { c.a.OpenNPC(npcGachaInfo, "gachaponInfo") },
	"loot":          (*cmdCall).loot,
	"mobskill":      (*cmdCall).mobSkill,
}

// victim returns the player of the world named by the i'th parameter. If there is none it
// says so, as most commands do.
func (c *cmdCall) victim(i int) *member {
	m := c.find(c.arg(i))
	if m == nil {
		c.message("Player '" + c.arg(i) + "' could not be found.")
	}
	return m
}

// points is a number for AP or SP, between 0 and MAX_AP.
func (c *cmdCall) points(i int) (int32, bool) {
	n, ok := c.int(i)
	return min(max(n, 0), chat.DefaultMaxAP), ok
}

// Port of AbstractCharacterObject.changeRemainingAp.
func setRemainingAP(s *session, p *Player, ap int32) {
	ch := p.Char
	ch.RemainingAP, p.unsaved = ap, true
	s.send(statChanged(p, true,
		statValue{character.StatStr, ch.Str}, statValue{character.StatDex, ch.Dex},
		statValue{character.StatInt, ch.Int}, statValue{character.StatLuk, ch.Luk},
		statValue{character.StatAvailableAP, ch.RemainingAP}))
}

// Port of Character.updateRemainingSp: of the skill book of the current job.
func setRemainingSP(s *session, p *Player, sp int32) {
	ch := p.Char
	ch.RemainingSP[ch.Job.SkillBook()], p.unsaved = sp, true
	s.send(statChanged(p, true, statValue{character.StatAvailableSP, sp}))
}

// Port of ApCommand.java.
func (c *cmdCall) ap() {
	switch {
	case len(c.args) < 1:
		c.yellow("Syntax: !ap [<playername>] <newap>")
	case len(c.args) < 2:
		if n, ok := c.points(0); ok {
			setRemainingAP(c.s, c.p, n)
		}
	default:
		if v := c.victim(0); v != nil {
			if n, ok := c.points(1); ok {
				c.on(v, func(s *session, p *Player) { setRemainingAP(s, p, n) })
			}
		}
	}
}

// Port of SpCommand.java.
func (c *cmdCall) sp() {
	switch {
	case len(c.args) < 1:
		c.yellow("Syntax: !sp [<playername>] <newsp>")
	case len(c.args) == 1:
		if n, ok := c.points(0); ok {
			setRemainingSP(c.s, c.p, n)
		}
	default:
		if v := c.victim(0); v != nil {
			if n, ok := c.points(1); ok {
				c.on(v, func(s *session, p *Player) { setRemainingSP(s, p, n) })
				c.message("SP given.")
			}
		}
	}
}

// Port of BombCommand.java.
func (c *cmdCall) bomb() {
	if len(c.args) == 0 {
		c.summon(c.s, mobARPQBomb)
		return
	}
	v := c.find(c.args[0])
	if v == nil {
		c.message("Player '" + c.args[0] + "' could not be found on this world.")
		return
	}
	c.on(v, func(s *session, _ *Player) { c.summon(s, mobARPQBomb) })
	note := chat.ServerNotice(chat.NoticePinkText, c.p.Char.Name+" used !bomb on "+v.name)
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	c.srv.broadcastGM(c.p.world, note)
}

func (*cmdCall) summon(s *session, id int32) {
	if err := s.summonMobs(id, 1); err != nil {
		s.log.Warn("could not summon", "monster", id, "err", err)
	}
}

// Port of BuffCommand.java.
func (c *cmdCall) buffSkill() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !buff <buffid>")
		return
	}
	if id, ok := c.int(0); ok {
		c.cast(id, false)
	}
}

// Port of BuffMapCommand.java.
func (c *cmdCall) buffMap() {
	for _, id := range []int32{skillSuperGMHaste, skillSuperGMSymbol, skillSuperGMBless, skillSuperGMBody, 1005} {
		c.cast(id, true)
	}
}

// Port of EmpowerMeCommand.java.
func (c *cmdCall) empowerMe() {
	for _, id := range []int32{
		2311003, 2301004, 1301007, 4101004, 2001002, 1101007, 1005, 2301003, 5121009,
		1111002, 4111001, 4111002, 4211003, 4211005, 1321000, 2321004, 3121002,
	} {
		c.cast(id, false)
	}
}

// Port of ClearDropsCommand.java: MapleMap.clearDrops(player).
func (c *cmdCall) clearDrops() {
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		f := c.srv.fields[c.p.field()]
		if f == nil {
			return
		}
		for _, d := range slices.Clone(f.drops) {
			if !d.taken {
				c.srv.removeDrop(f, d, dropRemoved(d.oid, 0, c.p.Char.ID))
			}
		}
	}()
	c.message("Cleared dropped items")
}

// Port of ClearSavedLocationsCommand.java. Without a name Java fails after clearing, so
// nothing is said.
func (c *cmdCall) clearSavedLocations() {
	v := c.p.member
	if len(c.args) > 0 {
		if v = c.victim(0); v == nil {
			return
		}
	}
	c.on(v, func(_ *session, p *Player) {
		if len(p.savedLocations) > 0 {
			clear(p.savedLocations)
			p.unsaved = true
		}
	})
	if len(c.args) > 0 {
		c.message("Cleared " + c.args[0] + "'s saved locations.")
	}
}

// Port of ClearSlotCommand.java.
func (c *cmdCall) clearSlot() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !clearslot <all, equip, use, setup, etc or cash.>")
		return
	}
	empty := func(kinds ...character.InventoryType) {
		for _, kind := range kinds {
			inv := c.p.Char.Inventory(kind)
			for _, it := range slices.Clone(inv.Items()) {
				c.s.take(inv, it, it.Quantity, false)
			}
		}
	}
	one := map[string]struct {
		kind character.InventoryType
		said string
	}{
		"equip": {character.InventoryEquip, "Equipment Slot Cleared."},
		"use":   {character.InventoryUse, "Use Slot Cleared."},
		"setup": {character.InventorySetup, "Set-Up Slot Cleared."},
		"etc":   {character.InventoryEtc, "ETC Slot Cleared."},
		"cash":  {character.InventoryCash, "Cash Slot Cleared."},
	}
	if c.args[0] == "all" {
		empty(character.InventoryEquip, character.InventoryUse, character.InventoryEtc, character.InventorySetup, character.InventoryCash)
		c.yellow("All Slots Cleared.")
	} else if slot, ok := one[c.args[0]]; ok {
		empty(slot.kind)
		c.yellow(slot.said)
	} else {
		c.yellow("Slot" + c.args[0] + " does not exist!")
	}
}

// Port of DcCommand.java. Nobody disconnects a game master above itself: it goes instead.
func (c *cmdCall) disconnect() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !dc <playername>")
		return
	}
	v := c.find(c.args[0])
	if v == nil {
		return
	}
	if c.p.Char.GMLevel < v.gmLevel.Load() {
		v = c.p.member
	}
	v.session.close()
}

// Port of GmShopCommand.java.
func (c *cmdCall) gmShop() {
	if sh := c.srv.shop(shopGM, false); sh != nil {
		c.s.openShop(sh)
	}
}

// itemArgs reads the item and the quantity of !item and !drop.
func (c *cmdCall) itemArgs(syntax string) (id int32, quantity int16, ok bool) {
	if len(c.args) < 1 {
		c.yellow(syntax)
		return 0, 0, false
	}
	id, ok = c.int(0)
	book := c.srv.book()
	if !ok || book == nil {
		return 0, 0, false
	}
	if _, exists := book.ItemName(id); !exists {
		c.yellow("Item id '" + c.args[0] + "' does not exist.")
		return 0, 0, false
	}
	quantity = 1
	if len(c.args) >= 2 {
		n, err := strconv.ParseInt(c.args[1], 10, 16)
		if err != nil {
			return 0, 0, false
		}
		quantity = int16(n)
	}
	return id, quantity, true
}

// pet makes the pet of !item and !drop, whose second parameter is its days of life.
func (c *cmdCall) pet(id int32, syntax string) *character.Item {
	if len(c.args) < 2 {
		c.yellow(syntax)
		return nil
	}
	days, ok := c.int(1)
	if !ok {
		return nil
	}
	pet, ok := c.s.npcTalk().newPet(id)
	if !ok {
		return nil
	}
	c.p.keepPet(pet)
	it := character.NewItem(id, 0, 1)
	it.PetID = pet.ID
	it.SetExpiration(c.srv.now().Add(time.Duration(max(days, 1)) * 24 * time.Hour).UnixMilli())
	return it
}

// newThing makes an item that is not a pet, with the stats of the game's data.
func (c *cmdCall) newThing(id int32, quantity int16) *character.Item {
	if character.ItemInventoryType(id) == character.InventoryEquip {
		return c.srv.book().newEquip(id)
	}
	return character.NewItem(id, 0, quantity)
}

// Port of ItemCommand.java. BLOCK_GENERATE_CASH_ITEM is off.
func (c *cmdCall) giveItem() {
	id, quantity, ok := c.itemArgs("Syntax: !item <itemid> <quantity>")
	if !ok {
		return
	}
	talk := c.s.npcTalk()
	if character.IsPet(id) {
		if it := c.pet(id, "Pet Syntax: !item <itemid> <expiration>"); it != nil {
			it.Owner = c.p.Char.Name
			talk.addNew(it)
		}
		return
	}
	it := c.newThing(id, quantity)
	it.Owner, it.Flag = c.p.Char.Name, 0
	if c.p.Char.GMLevel < 3 {
		it.Flag = flagShared | character.FlagUntradeable
	}
	it.SetExpiration(-1)
	switch {
	case it.InventoryType() == character.InventoryEquip:
		talk.addNew(it)
	case quantity > 0 || character.IsRechargeable(id):
		talk.addStack(c.srv.book(), it, false)
	}
}

// Port of ItemDropCommand.java.
func (c *cmdCall) dropItem() {
	id, quantity, ok := c.itemArgs("Syntax: !drop <itemid> <quantity>")
	if !ok {
		return
	}
	var it *character.Item
	low := c.p.Char.GMLevel < 3
	sandbox := func() {
		if low {
			it.Flag |= flagShared | character.FlagUntradeable | flagSandbox
			it.Owner = "TRIAL-MODE"
		}
	}
	if character.IsPet(id) {
		if it = c.pet(id, "Pet Syntax: !drop <itemid> <expiration>"); it == nil {
			return
		}
		it.Owner = ""
	} else {
		it = c.newThing(id, quantity)
		it.Owner = c.p.Char.Name
	}
	sandbox()
	c.s.throw(newDrop(it, 0, c.p.Char.ID, c.srv.now()), false)
}

// Port of JailCommand.java.
func (c *cmdCall) jail() {
	const syntax = "Syntax: !jail <playername> [<minutes>]"
	if len(c.args) < 1 {
		c.yellow(syntax)
		return
	}
	minutes := int32(5)
	if len(c.args) >= 2 {
		n, ok := c.int(1)
		if !ok {
			return
		}
		if minutes = n; minutes <= 0 {
			c.yellow(syntax)
			return
		}
	}
	v := c.victim(0)
	if v == nil {
		return
	}
	now, longer := c.srv.now().UnixMilli(), int64(minutes)*time.Minute.Milliseconds()
	typist := c.s
	c.on(v, func(s *session, p *Player) {
		// Character.addJailExpirationTime.
		left := p.Char.JailExpiration - now
		p.Char.JailExpiration, p.unsaved = now+max(left, 0)+longer, true
		if p.Map.ID() == mapJail {
			typist.tell(chat.NoticePinkText, p.Char.Name+"'s time in jail has been extended for "+decimal(minutes)+" minutes.")
			return
		}
		p.rememberOnWarp()
		if err := s.changeMap(mapJail, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) }); err != nil {
			s.log.Warn("could not jail", "err", err)
			return
		}
		typist.tell(chat.NoticePinkText, p.Char.Name+" was jailed for "+decimal(minutes)+" minutes.")
	})
}

// Port of UnJailCommand.java.
func (c *cmdCall) unjail() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !unjail <playername>")
		return
	}
	v := c.victim(0)
	if v == nil {
		return
	}
	now, typist := c.srv.now().UnixMilli(), c.s
	c.on(v, func(s *session, p *Player) {
		if p.Char.JailExpiration-now <= 0 {
			typist.tell(chat.NoticePinkText, "This player is already free.")
			return
		}
		p.Char.JailExpiration, p.unsaved = 0, true
		s.tell(chat.NoticePinkText, "By lack of concrete proof you are now unjailed. Enjoy freedom!")
		typist.tell(chat.NoticePinkText, p.Char.Name+" was unjailed.")
	})
}

// Port of JobCommand.java. There are no made jobs here, so from 2200 on none is one.
func (c *cmdCall) job() {
	if len(c.args) != 1 && len(c.args) != 2 {
		c.message("Syntax: !job <job id> <opt: IGN of another person>")
		return
	}
	v := c.p.member
	if len(c.args) == 2 {
		if v = c.victim(0); v == nil {
			return
		}
	}
	id, ok := c.int(len(c.args) - 1)
	if !ok {
		return
	}
	if id < 0 || id >= 2200 {
		c.message("Jobid " + decimal(id) + " is not available.")
		return
	}
	c.on(v, func(s *session, _ *Player) { s.npcTalk().changeJob(id) })
	c.s.equipChanged()
}

// resetExp is what !level and !maxstat begin with: loseExp of all of it. Setting the
// character's own rates is nothing here, where they are always the world's.
func (c *cmdCall) resetExp() {
	if c.p.chat.expDisabled && c.s.eventInstance() == nil {
		return
	}
	c.p.Char.Exp, c.p.unsaved = 0, true
	c.s.send(statChanged(c.p, false, statValue{character.StatExp, 0}))
}

// Port of LevelCommand.java.
func (c *cmdCall) setLevel() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !level <newlevel>")
		return
	}
	n, ok := c.int(0)
	c.resetExp() // Java has done this when it reads the number
	if !ok {
		return
	}
	// Below level 1 there is nothing; Java would go on to make the level negative.
	c.p.Char.Level = max(min(n, c.p.Char.Job.MaxLevel(false)), 1) - 1
	c.s.npcTalk().levelUpTaking(false)
}

// Port of LevelProCommand.java.
func (c *cmdCall) levelPro() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !levelpro <newlevel>")
		return
	}
	n, ok := c.int(0)
	if !ok {
		return
	}
	for limit := min(c.p.Char.Job.MaxLevel(false), n); c.p.Char.Level < limit; {
		c.s.npcTalk().levelUpTaking(false)
	}
}

// Port of SetSlotCommand.java.
func (c *cmdCall) setSlot() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !setslot <newlevel>")
		return
	}
	n, ok := c.int(0)
	if !ok {
		return
	}
	slots := int(n / 4 * 4)
	for kind := character.InventoryType(1); kind < 5; kind++ {
		now := int(c.p.Char.Inventory(kind).SlotLimit())
		if slots <= -now {
			continue
		}
		if c.p.Char.GainSlots(kind, slots-now) {
			c.p.unsaved = true
			c.s.send(inventoryGrow(kind, c.p.Char.Inventory(kind).SlotLimit()))
		}
	}
	c.yellow("Slots updated.")
}

// setBaseStats is AbstractCharacterObject.updateStrDexIntLuk: a stat under 4 is left.
func setBaseStats(s *session, p *Player, x int32) {
	ch := p.Char
	if x >= 4 {
		ch.Str, ch.Dex, ch.Int, ch.Luk = x, x, x, x
		p.unsaved = true
		s.srv.publish(p)
	}
	s.send(statChanged(p, true,
		statValue{character.StatStr, ch.Str}, statValue{character.StatDex, ch.Dex},
		statValue{character.StatInt, ch.Int}, statValue{character.StatLuk, ch.Luk}))
}

// Port of SetStatCommand.java.
func (c *cmdCall) setStat() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !setstat <newstat>")
		return
	}
	if x, ok := c.int(0); ok {
		setBaseStats(c.s, c.p, max(min(x, math.MaxInt16), 4))
	}
}

// Port of MaxStatCommand.java.
func (c *cmdCall) maxStat() {
	ch := c.p.Char
	c.resetExp()
	ch.Level, c.p.unsaved = 255, true
	setBaseStats(c.s, c.p, math.MaxInt16)
	ch.Fame = 13337
	ch.MaxHP, ch.MaxMP = maxPool, maxPool
	c.p.clampPools()
	c.s.send(statChanged(c.p, true,
		statValue{character.StatMaxHP, ch.ClientMaxHP()}, statValue{character.StatHP, ch.HP},
		statValue{character.StatMaxMP, ch.ClientMaxMP()}, statValue{character.StatMP, ch.MP}))
	c.s.send(statChanged(c.p, false, statValue{character.StatLevel, 255}))
	c.s.send(statChanged(c.p, false, statValue{character.StatFame, ch.Fame}))
	c.srv.publish(c.p)
	c.yellow("Stats maxed out.")
}

// everySkill calls do for each skill that String/Skill.img names and the game has, with
// its highest level. Then the Dash of the class that the player is not is taken.
func (c *cmdCall) everySkill(do func(id int32, max int8)) {
	book, game := c.srv.book(), c.srv.data
	if book == nil {
		return
	}
	for _, name := range book.skillNames() {
		id, err := strconv.ParseInt(name, 10, 32)
		if err != nil {
			break // Java ends at the first that is no number
		}
		if game.SkillExists(int32(id)) {
			do(int32(id), int8(game.SkillLevels(int32(id))))
		}
	}
	other := int32(21001001)
	if job := c.p.Char.Job; job.IsA(character.Aran1) || job.IsA(character.Legend) {
		other = 5001005
	}
	c.changeSkill(other, -1, -1)
}

func (c *cmdCall) changeSkill(id int32, level, master int8) {
	c.s.npcTalk().changeSkill(id, scriptSkill(level, master))
}

// Port of MaxSkillCommand.java.
func (c *cmdCall) maxSkill() {
	c.everySkill(func(id int32, max int8) { c.changeSkill(id, max, max) })
	c.yellow("Skills maxed out.")
}

// Port of ResetSkillCommand.java.
func (c *cmdCall) resetSkill() {
	c.everySkill(func(id int32, max int8) { c.changeSkill(id, 0, max) })
	c.yellow("Skills reseted.")
}

// Port of SearchCommand.java.
func (c *cmdCall) search() {
	if len(c.args) < 2 {
		c.yellow("Syntax: !search <type> <name>")
		return
	}
	book := c.srv.book()
	if book == nil {
		return
	}
	var out strings.Builder
	search, start := strings.ToLower(c.join(1)), c.srv.now()
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), search) }
	line := func(id int32, name string) { out.WriteString("#b" + decimal(id) + "#k - #r" + name + "\r\n") }
	simple := func(file string) {
		for _, e := range namesOf(book.stringsOf(file)) {
			if has(e.name) {
				line(e.id, e.name)
			}
		}
	}
	switch c.args[0] {
	case "npc":
		simple("Npc.img")
	case "mob", "monster":
		simple("Mob.img")
	case "skill":
		simple("Skill.img")
	case "map":
		if root := book.stringsOf("Map.img"); root != nil {
			for _, area := range root.Children() {
				for _, m := range area.Children() {
					name := data.GetStringPathDefault("mapName", m, "NO-NAME")
					street := data.GetStringPathDefault("streetName", m, "NO-NAME")
					if id, err := strconv.ParseInt(m.Name(), 10, 32); err == nil && (has(name) || has(street)) {
						line(int32(id), street+" - "+name)
					}
				}
			}
		}
	case "quest":
		for _, q := range book.matchingQuests(search) {
			line(q.id, q.name)
		}
	case "item":
		for _, e := range book.allItems() {
			if out.Len() >= 32654 {
				out.WriteString("#bCouldn't load all items, there are too many results.\r\n")
				break
			}
			if has(e.name) {
				line(e.id, e.name)
			}
		}
	default:
		out.WriteString("#bInvalid search.\r\nSyntax: '!search [type] [name]', where [type] is MAP, QUEST, NPC, ITEM, MOB, or SKILL.")
	}
	if out.Len() == 0 {
		out.WriteString("#bNo " + c.args[0] + "s found.\r\n")
	}
	took := strconv.FormatFloat(float64(c.srv.now().Sub(start).Milliseconds())/1000, 'f', -1, 64)
	if !strings.Contains(took, ".") {
		took += ".0" // as Java writes a double
	}
	out.WriteString("\r\n#kLoaded within " + took + " seconds.")
	c.talk(npcMapleAdministrator, out.String())
}

// matchingQuests is Quest.getMatchedQuests, by id: of those whose name or parent holds the
// text. Each is named as SearchCommand shows it.
func (b *questBook) matchingQuests(search string) []named {
	if b.quest == nil {
		return nil
	}
	root := b.quest("QuestInfo.img")
	if root == nil {
		return nil
	}
	var all []named
	for _, q := range root.Children() {
		id, err := strconv.ParseInt(q.Name(), 10, 32)
		if err != nil {
			continue
		}
		name, parent := data.GetStringPathDefault("name", q, ""), data.GetStringPathDefault("parent", q, "")
		if !strings.Contains(strings.ToLower(name), search) && !strings.Contains(strings.ToLower(parent), search) {
			continue
		}
		if parent != "" {
			name = parent + " - " + name
		}
		all = append(all, named{int32(id), name})
	}
	slices.SortFunc(all, func(a, b named) int { return int(a.id - b.id) })
	return all
}

// Port of IdCommand.java, which looks in the handbook beside the server's scripts.
func (c *cmdCall) lookUpID() {
	if len(c.args) < 2 {
		c.yellow("Syntax: !id <type> <query>")
		return
	}
	kind, query := c.args[0], c.join(1)
	c.yellow("Querying for entry... May take some time... Please try to refine your search.")
	file, ok := map[string]string{
		"map": "Map.txt", "etc": "Etc.txt", "npc": "NPC.txt", "use": "Use.txt", "weapon": "Equip/Weapon.txt",
	}[kind]
	if !ok {
		c.yellow("Your query type is not supported.")
		return
	}
	game, ok := c.srv.data.(*NPCs)
	if !ok {
		c.yellow("Error reading file, please contact your administrator.")
		return
	}
	text, err := os.ReadFile(filepath.Join(game.home, "handbook", filepath.FromSlash(file))) //nolint:gosec // one of five names
	if err != nil {
		c.s.log.Error("could not read the handbook", "file", file, "err", err)
		c.yellow("Error reading file, please contact your administrator.")
		return
	}
	var hits []string
	for line := range strings.Lines(string(text)) {
		id, name, ok := strings.Cut(strings.TrimRight(line, "\r\n"), " - ")
		if ok && strings.TrimSpace(name) != "" && strings.Contains(strings.ToLower(name), strings.ToLower(query)) {
			hits = append(hits, "Id for "+name+" is: #b"+id+"#k")
		}
	}
	if len(hits) == 0 || strings.TrimSpace(query) == "" {
		c.yellow("Id not found for item: " + query + ", of type: " + kind + ".")
		return
	}
	shown := min(len(hits), maxSearchHits)
	summary := "Results found: #r" + strconv.Itoa(len(hits)) + "#k | Returned: #b" + strconv.Itoa(shown) + "#k/100 | Refine search query to improve time."
	c.talk(npcMapleAdministrator, strings.Join(hits[:shown], "\r\n")+"\r\n"+summary)
}

// Port of LootCommand.java: Character.pickupItem of all that is the player's or its
// party's, however far it lies.
func (c *cmdCall) loot() {
	key, me := c.p.field(), c.p.Char
	var mine []*drop
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		f := c.srv.fields[key]
		if f == nil {
			return
		}
		for _, d := range f.drops {
			if d.owner != me.ID && (me.PartyID <= 0 || d.owner != me.PartyID) {
				continue
			}
			if now := c.srv.now(); !d.taken && now.Sub(d.since) >= pickupAfter && (d.owner == me.ID || d.free(now)) {
				d.taken = true
				mine = append(mine, d)
			}
		}
	}()
	for _, d := range mine {
		got := false
		func() {
			defer func() {
				c.srv.mu.Lock()
				defer c.srv.mu.Unlock()
				d.taken = false
				if f := c.srv.fields[key]; got && f != nil {
					c.srv.removeDrop(f, d, dropRemoved(d.oid, 2, me.ID))
				}
			}()
			got = c.s.pickUp(d)
		}()
	}
}

// Port of MobSkillCommand.java: every monster on the map uses the skill on the player.
func (c *cmdCall) mobSkill() {
	id, ok := c.int(0)
	level, more := c.int(1)
	game, has := c.srv.data.(mobSkillLevels)
	if !ok || !more || !has {
		return
	}
	skill, ok := game.mobSkillLevel(id, level)
	if !ok {
		return
	}
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	f := c.srv.fields[c.p.field()]
	if f == nil {
		return
	}
	for _, m := range slices.Clone(f.mobs) {
		c.srv.applyMobSkill(f, m, skill, c.p.member, false)
	}
}

// Port of RechargeCommand.java.
func (c *cmdCall) recharge() {
	book := c.srv.book()
	if book == nil {
		return
	}
	for _, it := range c.p.Char.Inventory(character.InventoryUse).Items() {
		star, bullet := it.ItemID/10000 == 207, it.ItemID/10000 == 233
		arrow := it.ItemID/1000 == 2060 || it.ItemID/1000 == 2061
		use := it.ItemID / 1000
		if !star && !bullet && !arrow && use != 2000 && use != 2010 && use != 2020 && use != 2022 {
			continue
		}
		full := book.itemInfo(it.ItemID).slotMax
		// ItemInformationProvider.getExtraSlotMaxFromPlayer: Claw and Gun Mastery.
		mastery := int32(0)
		switch {
		case star && c.p.Char.Job.IsA(character.NightWalker1):
			mastery = 14100000
		case star:
			mastery = 4100000
		case bullet:
			mastery = 5200000
		}
		if have, ok := c.p.Char.Skills.Get(mastery); ok {
			full += int16(have.Level) * 10
		}
		it.Quantity, c.p.unsaved = full, true
		c.s.refresh(it)
	}
	c.message("USE Recharged.")
}

// Port of UnBugCommand.java.
func (c *cmdCall) unbug() {
	for _, m := range c.sameMap() {
		m.send(chat.EnableActions())
	}
}

// Port of WarpCommand.java. Game masters may leave any map.
func (c *cmdCall) warpCommand() {
	id, ok := c.mapArg("Syntax: !warp <mapid>")
	if !ok {
		return
	}
	if c.p.Char.HP <= 0 {
		c.drop(chat.NoticePopup, "This command cannot be used when you're dead.")
		return
	}
	c.warp(id, randomSpawnPoint)
}

// mapArg reads the map that a warp command names, which must be one.
func (c *cmdCall) mapArg(syntax string) (int32, bool) {
	if len(c.args) < 1 {
		c.yellow(syntax)
		return 0, false
	}
	id, ok := c.int(0)
	if ok {
		m, err := c.srv.maps.Map(id)
		ok = err == nil && m != nil
	}
	if !ok {
		c.yellow("Map ID " + c.args[0] + " is invalid.")
	}
	return id, ok
}

// closestPortal is MapleMap.findClosestPortal.
func closestPortal(at packet.Point) func(*gamemap.Map) *gamemap.Portal {
	return func(m *gamemap.Map) *gamemap.Portal {
		var best *gamemap.Portal
		least := int64(math.MaxInt64)
		for _, p := range m.Portals {
			dx, dy := int64(p.Pos.X)-int64(at.X), int64(p.Pos.Y)-int64(at.Y)
			if d := dx*dx + dy*dy; d < least {
				best, least = p, d
			}
		}
		return best
	}
}

// Port of ReachCommand.java.
func (c *cmdCall) reach() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !reach <playername>")
		return
	}
	v := c.find(c.args[0])
	switch {
	case v == nil:
		c.drop(chat.NoticeLightBlue, "Unknown player.")
	case v.channel != c.p.channel:
		c.message("Player '" + v.name + "' is at channel " + strconv.Itoa(v.channel) + ".")
	default:
		there := v.now.Load()
		c.warp(there.mapID, closestPortal(there.position))
	}
}

// Port of SummonCommand.java. One on another channel is put on the map first and then told
// to change channel, where Java waits for it to have changed.
func (c *cmdCall) warpHere() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !warphere <playername>")
		return
	}
	v := c.findHere(c.args[0])
	if v == nil {
		v = c.find(c.args[0])
	}
	if v == nil {
		c.drop(chat.NoticeLightBlue, "Unknown player.")
		return
	}
	mapID, portal, channel := c.p.Map.ID(), closestPortal(c.p.Position), c.p.channel
	c.on(v, func(s *session, p *Player) {
		if p.channel != channel {
			s.tell(chat.NoticeBlue, "Changing channel, please wait a moment.")
		}
		p.rememberOnWarp()
		if err := s.changeMap(mapID, portal); err != nil {
			s.log.Warn("could not be summoned", "map", mapID, "err", err)
			return
		}
		if p.channel != channel {
			s.changeChannel(context.Background(), channel)
		}
	})
}

// Port of WhereaMiCommand.java.
func (c *cmdCall) whereAmI() {
	var players, monsters []string
	for _, m := range c.sameMap() {
		players = append(players, ">> "+m.name+" - "+decimal(m.id)+" - Oid: "+decimal(m.id))
	}
	var alive []*mob
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		if f := c.srv.fields[c.p.field()]; f != nil {
			for _, m := range f.mobs {
				if m.hp > 0 {
					alive = append(alive, m)
					monsters = append(monsters, decimal(m.id)+" - Oid: "+decimal(m.oid))
				}
			}
		}
	}()
	list := func(title string, lines []string) {
		c.yellow(title)
		for _, line := range lines {
			c.message(line)
		}
	}
	c.yellow("Map ID: " + decimal(c.p.Map.ID()))
	list("Players on this map:", players)
	if c.p.instance == 0 {
		var stand []string
		for _, n := range c.srv.playerNPCsOn(int32(c.p.world), c.p.Map.ID()) {
			stand = append(stand, ">> "+n.Name+" - Scriptid: "+decimal(n.ScriptID)+" - Oid: "+decimal(n.ID))
		}
		if len(stand) > 0 {
			list("PlayerNPCs on this map:", stand)
		}
	}
	var npcs []string
	game, named := c.srv.data.(*NPCs)
	for _, n := range c.srv.npcsOn(c.p.field(), c.p.Map) {
		name := "MISSINGNO"
		if named {
			name = game.name(n.id)
		}
		npcs = append(npcs, ">> "+name+" - "+decimal(n.id)+" - Oid: "+decimal(n.oid))
	}
	if len(npcs) > 0 {
		list("NPCs on this map:", npcs)
	}
	if len(monsters) > 0 {
		for i, m := range alive {
			monsters[i] = ">> " + c.mobName(m.id) + " - " + monsters[i]
		}
		list("Monsters on this map:", monsters)
	}
}

// mobSkillLevels is a GameData that has the monsters' skills.
type mobSkillLevels interface {
	mobSkillLevel(skill, level int32) (*MobSkill, bool)
}

func scriptSkill(level, master int8) script.Skill {
	return script.Skill{Level: level, MasterLevel: int32(master), Expiration: -1}
}
