package script

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The Java classes of Java.type, with the members that the server's scripts use. What needs
// more than this repository has is asked of an optional interface, of the player or of the
// QuestData; without it the method is not ported.

// The optional interfaces of a Player that the classes and their objects use.

// InventoryHost knows how full a player's inventory is.
type InventoryHost interface {
	// Slots is how many slots of a tab are taken, and how many it has.
	Slots(t character.InventoryType) (used, limit int32)
	// NextFreeSlot is client/inventory/Inventory.java getNextFreeSlot: -1 if full.
	NextFreeSlot(t character.InventoryType) int16
}

// BuffHost knows a player's buffs.
type BuffHost interface {
	// BuffSource is client/Character.java getBuffSource: the skill or item (negative) that
	// gave the buff, or -1.
	BuffSource(stat int64) int32
}

// SlotRemover can take items out of a slot, as InventoryManipulator.removeFromSlot does.
type SlotRemover interface {
	RemoveFromSlot(t character.InventoryType, slot, quantity int16, fromDrop bool)
}

// RingBearer can give out and break marriage rings, as RingActionHandler does.
type RingBearer interface {
	GiveMarriageRings(partner *Client, ringID int32)
	BreakMarriageRing(ringItemID int32)
}

// PlayerNPCSpawner can become a player NPC: PlayerNPC.spawnPlayerNPC.
type PlayerNPCSpawner interface {
	SpawnPlayerNPC(mapID int32) bool
}

// The optional interfaces of the QuestData.

// CommandLevel is the commands of one GM level, and what each does.
type CommandLevel struct{ Names, Descriptions []string }

// CommandLister is client/command/CommandsExecutor.java getGmCommands.
type CommandLister interface{ GMCommands() []CommandLevel }

// GachaponLister is server/gachapon/Gachapon.java getLootInfo: the menu of the machines,
// and then the loot of each, in the order of GachaponType.
type GachaponLister interface{ GachaponLoot() []string }

// QuestConsumables is server/ItemInformationProvider.java getQuestConsumablesInfo.
type QuestConsumables interface {
	QuestConsumable(itemID int32) (exp, grade int32, ok bool)
}

// NameChecker is client/Character.java canCreateChar.
type NameChecker interface{ CanCreateName(name string) bool }

// enum is a constant of a Java enum.
type enum struct {
	class, name string
}

func (e enum) constant() string { return e.class + "." + e.name }

// enumHandle is the constant as scripts see it, with its own methods.
func enumHandle(host constant, name string, own methods) handle {
	h := methods{"name": {func() string { return name }}, "toString": {func() string { return name }}}
	return handle{host, h.extend(own)}
}

// field is a static field that holds a constant.
func field(h handle) []any { return []any{property(func() any { return h })} }

// Port of client/Job.java.
func jobClass(javaEnv) javaClass {
	statics := methods{}
	for id := int32(0); id <= int32(character.Evan10); id++ {
		if job, ok := character.JobByID(id); ok {
			statics[job.String()] = field(jobHandle(id))
		}
	}
	return javaClass{statics: statics}
}

type inventoryTypeRef struct {
	enum
	t character.InventoryType
}

// Port of client/inventory/InventoryType.java.
func inventoryTypeClass(javaEnv) javaClass {
	statics := methods{}
	for name, t := range map[string]character.InventoryType{
		"UNDEFINED": character.InventoryUndefined, "EQUIP": character.InventoryEquip,
		"USE": character.InventoryUse, "SETUP": character.InventorySetup, "ETC": character.InventoryEtc,
		"CASH": character.InventoryCash, "CANHOLD": character.InventoryCanHold, "EQUIPPED": character.InventoryEquipped,
	} {
		statics[name] = field(enumHandle(inventoryTypeRef{enum{"client.inventory.InventoryType", name}, t}, name, methods{
			"getType": {func() int8 { return int8(t) }},
		}))
	}
	return javaClass{statics: statics}
}

// inventoryMethods is what scripts call on client/inventory/Inventory.java. The items in it
// are not ported.
func inventoryMethods(host InventoryHost, t character.InventoryType) methods {
	// Port of isFull and getNumFreeSlot.
	full := func(margin int32) bool {
		used, limit := host.Slots(t)
		return used+margin >= limit
	}
	h := notPorted([]string{"getItem", "listById"})
	if locator, ok := host.(ItemLocator); ok {
		h["getItem"] = []any{func(slot int16) handle { return itemHandle(locator.ItemInSlot(t, slot)) }}
	}
	return h.extend(methods{
		"getNextFreeSlot": {func() int16 { return host.NextFreeSlot(t) }},
		"isFull":          {func() bool { return full(0) }, full},
		"getNumFreeSlot": {func() int16 {
			used, limit := host.Slots(t)
			return int16(max(limit-used, 0))
		}},
	})
}

type buffStatRef struct {
	enum
	bit int64
}

// Port of client/BuffStat.java, of which scripts use two.
func buffStatClass(javaEnv) javaClass {
	statics := methods{}
	for name, bit := range map[string]int64{"MORPH": 0x2, "HPREC": 0x2000000} {
		statics[name] = field(enumHandle(buffStatRef{enum{"client.BuffStat", name}, bit}, name, nil))
	}
	return javaClass{statics: statics}
}

// expeditionKind is the parameter of methods that take an ExpeditionType.
type expeditionKind struct{ enum }

// Port of server/expeditions/ExpeditionType.java.
func expeditionTypeClass(env javaEnv) javaClass {
	statics := methods{}
	for _, e := range []struct {
		name                                 string
		minSize, maxSize, minLevel, maxLevel int32
		minutes                              int32 // of registration
	}{
		{"BALROG_EASY", 3, 6, 50, 70, 5}, {"BALROG_NORMAL", 6, 30, 50, 255, 5}, {"SCARGA", 6, 30, 100, 255, 5},
		{"SHOWA", 3, 30, 100, 255, 5}, {"ZAKUM", 6, 30, 50, 255, 5}, {"HORNTAIL", 6, 30, 80, 255, 5},
		{"CHAOS_ZAKUM", 6, 30, 120, 255, 5}, {"CHAOS_HORNTAIL", 6, 30, 120, 255, 5}, {"ARIANT", 2, 6, 21, 30, 3},
		{"ARIANT1", 2, 6, 21, 30, 3}, {"ARIANT2", 2, 6, 21, 30, 3}, {"PINKBEAN", 6, 30, 120, 255, 5},
		{"CWKPQ", 10, 20, 90, 255, 5},
	} {
		statics[e.name] = field(enumHandle(expeditionKind{enum{"server.expeditions.ExpeditionType", e.name}}, e.name, methods{
			"getMinSize": {func() int32 {
				if env.settings().SoloExpeditions {
					return 1
				}
				return e.minSize
			}},
			"getMaxSize":             {func() int32 { return e.maxSize }},
			"getMinLevel":            {func() int32 { return e.minLevel }},
			"getMaxLevel":            {func() int32 { return e.maxLevel }},
			"getRegistrationMinutes": {func() int32 { return e.minutes }},
		}))
	}
	return javaClass{statics: statics}
}

type gachaponRef struct{ enum }

// Port of server/gachapon/Gachapon.java GachaponType, a class inside Gachapon.
func gachaponClass(env javaEnv) javaClass {
	var all array
	for _, name := range strings.Fields("GLOBAL HENESYS ELLINIA PERION KERNING_CITY SLEEPYWOOD " +
		"MUSHROOM_SHRINE SHOWA_SPA_MALE SHOWA_SPA_FEMALE LUDIBRIUM NEW_LEAF_CITY EL_NATH NAUTILUS_HARBOR") {
		all = append(all, enumHandle(gachaponRef{enum{"server.gachapon.Gachapon.GachaponType", name}}, name, nil))
	}
	lister, ok := env.quests().(GachaponLister)
	types := methods{
		"values": {func() array { return all }},
		"getLootInfo": static(ok, func() array {
			var info array
			for _, line := range lister.GachaponLoot() {
				info = append(info, line)
			}
			return info
		}),
	}
	return javaClass{statics: methods{"GachaponType": {property(func() any { return types })}}}
}

// Port of java.awt.Point's constructors.
func pointClass(javaEnv) javaClass {
	return javaClass{construct: []any{
		func() handle { return pointHandle(Point{}) },
		func(x, y int32) handle { return pointHandle(Point{x, y}) },
	}}
}

// rectRef is the parameter of methods that take a Rectangle.
type rectRef struct{ Rect }

// Port of java.awt.Rectangle.
func rectangleClass(javaEnv) javaClass {
	return javaClass{construct: []any{func(x, y, width, height int32) handle {
		r := Rect{x, y, width, height}
		return handle{rectRef{r}, methods{
			"x":        {property(func() any { return r.X })},
			"y":        {property(func() any { return r.Y })},
			"width":    {property(func() any { return r.Width })},
			"height":   {property(func() any { return r.Height })},
			"contains": {func(p pointRef) bool { return r.Contains(p.Point) }},
		}}
	}}}
}

// Port of server/life/LifeFactory.java getMonster. The monster is on no map yet, and only
// its id is known until it is.
func lifeFactoryClass(javaEnv) javaClass {
	return javaClass{statics: methods{
		"getMonster": {monsterHandle},
	}}
}

func monsterHandle(id int32) handle {
	mob := mobRef{id: id, boss: new(bool), options: &mobOptions{}}
	*mob.boss = true
	h := notPorted([]string{
		"changeDifficulty", "getLevel", "getMap", "getPosition",
	}).extend(methods{
		"getId":        {func() int32 { return id }},
		"setBoss":      {func(boss bool) { *mob.boss = boss }},
		"setPosition":  {func(at pointRef) { mob.options.at = &at.Point }},
		"disableDrops": {func() { mob.options.noDrops = true }},
		"enableDrops":  {func() { mob.options.noDrops = false }},
	})
	return handle{mob, h}
}

// itemRef is the parameter of methods that take an Item that is in no inventory.
type itemRef struct{ *ItemStack }

// Port of client/inventory/Item.java Item(int, short, short).
func itemClass(javaEnv) javaClass {
	return javaClass{construct: []any{func(id int32, position, quantity int16) handle {
		item := &ItemStack{id, quantity}
		return handle{itemRef{item}, methods{
			"getItemId":   {func() int32 { return id }},
			"getPosition": {func() int16 { return position }},
			"getQuantity": {func() int16 { return item.Quantity }},
			"setQuantity": {func(n int16) { item.Quantity = n }},
		}}
	}}}
}

// packetRef is the parameter of methods that take a Packet.
type packetRef struct{ payload []byte }

func packetHandle(w *packet.Writer) handle {
	return handle{packetRef{w.Bytes()}, methods{}}
}

// Port of the factories of tools/PacketCreator.java that scripts call.
func packetCreatorClass(javaEnv) javaClass {
	effect := func(mode int32) []any {
		return []any{func(name string) handle { return packetHandle(environmentChange(name, mode)) }}
	}
	foreign := func(player, effect int32) handle {
		w := packet.NewOpcodeWriter(opcodes.Send_SHOW_FOREIGN_EFFECT)
		w.WriteInt(player)
		w.WriteByteInt(int(effect))
		return packetHandle(w)
	}
	return javaClass{statics: methods{
		"showEffect":  effect(3),
		"playSound":   effect(4),
		"musicChange": effect(6),
		"crogBoatPacket": {func(docked bool) handle {
			w := packet.NewOpcodeWriter(opcodes.Send_CONTI_MOVE)
			w.WriteByteInt(10)
			if docked {
				w.WriteByteInt(4)
			} else {
				w.WriteByteInt(5)
			}
			return packetHandle(w)
		}},
		"getClock": {func(seconds int32) handle { return packetHandle(clock(seconds)) }},
		"serverNotice": {func(kind int32, message string) handle {
			return packetHandle(serverNotice(kind, message))
		}},
		"earnTitleMessage":  {func(message string) handle { return packetHandle(earnTitle(message)) }},
		"showSpecialEffect": {func(n int32) handle { return packetHandle(showSpecialEffect(int(n))) }},
		"playPortalSound":   {func() handle { return packetHandle(showSpecialEffect(7)) }},
		"showForeignEffect": {func(n int32) handle { return foreign(-1, n) }, foreign},
		"openRPSNPC": {func() handle {
			w := packet.NewOpcodeWriter(opcodes.Send_RPS_GAME)
			w.WriteByteInt(8)
			w.WriteInt(9000019) // constants/id/NpcId.java RPS_ADMIN
			return packetHandle(w)
		}},
		"bunnyPacket": {func() handle { return packetHandle(showInfoText("Protect the Moon Bunny!!!")) }},
	}}
}

// Port of tools/packets/WeddingPackets.java OnWeddingProgress.
func weddingPacketsClass(javaEnv) javaClass {
	return javaClass{statics: methods{
		"OnWeddingProgress": {func(blessing bool, groom, bride int32, step int8) handle {
			op := opcodes.Send_WEDDING_PROGRESS
			if blessing {
				op = opcodes.Send_WEDDING_CEREMONY_END
			}
			w := packet.NewOpcodeWriter(op)
			if !blessing {
				w.WriteByteInt(int(step))
			}
			w.WriteInt(groom)
			w.WriteInt(bride)
			return packetHandle(w)
		}},
	}}
}

// Port of the fields of config/YamlConfig.java config.server that scripts read.
func yamlConfigClass(env javaEnv) javaClass {
	s := env.settings()
	value := func(v any) []any { return []any{property(func() any { return v })} }
	server := methods{
		"USE_CPQ":                     value(s.UseCPQ),
		"USE_ENABLE_SOLO_EXPEDITIONS": value(s.SoloExpeditions),
		"USE_FAST_DOJO_UPGRADE":       value(s.FastDojoUpgrade),
		"USE_FULL_ARAN_SKILLSET":      value(s.FullAranSkillset),
		"WEDDING_BLESS_EXP":           value(s.WeddingBlessExp),
		"WEDDING_BLESSER_SHOWFX":      value(s.WeddingBlesserShowFX),
	}
	return javaClass{statics: methods{"config": value(methods{"server": value(server)})}}
}

// Port of constants/game/ExpTable.java getExpNeededForLevel, which fails below zero.
func expTableClass(javaEnv) javaClass {
	return javaClass{statics: methods{"getExpNeededForLevel": {func(level int32) int32 {
		if level > 200 {
			return 2000000000
		}
		return character.ExpNeededForLevel(level)
	}}}}
}

// Port of constants/id/MapId.java isPartyDojo.
func mapIDClass(javaEnv) javaClass {
	return javaClass{statics: methods{
		"isPartyDojo": {func(id int32) bool { return id >= 925030100 && id <= 925033804 }},
	}}
}

// Port of net/server/channel/Channel.java getRelativeWeddingTicketExpireTime.
func channelClass(env javaEnv) javaClass {
	return javaClass{statics: methods{
		"getRelativeWeddingTicketExpireTime": {func(slot int32) int64 {
			return int64(slot) * int64(env.settings().WeddingInterval) * 60_000
		}},
	}}
}

// Port of net/server/guild/Guild.java getIncreaseGuildCost.
func guildClass(env javaEnv) javaClass {
	return javaClass{statics: methods{"getIncreaseGuildCost": {func(size int32) int32 {
		return env.settings().IncreaseGuildCost(size)
	}}}}
}

// IncreaseGuildCost is what a guild of that capacity pays for five more members.
func (s Settings) IncreaseGuildCost(size int32) int32 {
	cost := s.GuildExpandBase + max(0, (size-15)/5)*s.GuildExpandTier
	if size > 30 {
		return min(s.GuildExpandMax, max(cost, 5000000))
	}
	return cost
}

// Port of net/server/Server.java. Its worlds are not ported.
func serverClass(env javaEnv) javaClass {
	instance := notPorted([]string{"getWorld"}).extend(methods{
		"canEnterDeveloperRoom": {func() bool { return env.settings().DeveloperRoom }},
	})
	if env.m != nil && env.m.Worlds != nil {
		control := env.m.Worlds
		instance["getWorld"] = []any{func(world int32) methods { return worldHandle(control, world) }}
	}
	return service(instance)
}

func characterClass(env javaEnv) javaClass {
	names, ok := env.quests().(NameChecker)
	return javaClass{statics: methods{
		"canCreateChar": static(ok, func(name string) bool { return names.CanCreateName(name) }),
	}}
}

func commandsClass(env javaEnv) javaClass {
	lister, ok := env.quests().(CommandLister)
	texts := func(all []string) list {
		var l list
		for _, text := range all {
			l = append(l, text)
		}
		return l
	}
	instance := methods{"getGmCommands": static(ok, func() list {
		var levels list
		for _, level := range lister.GMCommands() {
			// a Pair of tools/Pair.java
			levels = append(levels, methods{
				"getLeft":  {func() list { return texts(level.Names) }},
				"getRight": {func() list { return texts(level.Descriptions) }},
			})
		}
		return levels
	})}
	return service(instance)
}

func itemInformationClass(env javaEnv) javaClass {
	names, haveNames := env.quests().(GameNames)
	consumables, haveConsumables := env.quests().(QuestConsumables)
	instance := methods{
		"getName": static(haveNames, func(id int32) *string {
			if name, ok := names.ItemName(id); ok {
				return &name
			}
			return nil
		}),
		"getQuestConsumablesInfo": static(haveConsumables, func(id int32) methods {
			exp, grade, ok := consumables.QuestConsumable(id)
			if !ok {
				return nil
			}
			return methods{
				"exp":   {property(func() any { return exp })},
				"grade": {property(func() any { return grade })},
			}
		}),
	}
	return service(instance)
}

// Port of server/ShopFactory.java getShop and server/Shop.java sendShop.
func shopFactoryClass(javaEnv) javaClass {
	instance := methods{"getShop": {func(id int32) methods {
		return methods{"sendShop": {func(c clientRef) {
			host, ok := c.Player.(Shopper)
			if !ok {
				panic("this method is not ported yet")
			}
			if !host.OpenShop(id) {
				panic(fmt.Sprintf("there is no shop %d", id))
			}
		}}}
	}}}
	return service(instance)
}

// playerAs is the player as a T, for a static method that takes the player.
func playerAs[T any](c *Client) T {
	if c != nil {
		if host, ok := c.Player.(T); ok {
			return host
		}
	}
	panic("this method is not ported yet")
}

func manipulatorClass(env javaEnv) javaClass {
	return javaClass{statics: methods{
		"removeFromSlot": static(forPlayer[SlotRemover](env),
			func(c clientRef, t inventoryTypeRef, slot, quantity int16, fromDrop bool) {
				playerAs[SlotRemover](c.Client).RemoveFromSlot(t.t, slot, quantity, fromDrop)
			}),
	}}
}

func ringClass(env javaEnv) javaClass {
	ported := forPlayer[RingBearer](env)
	return javaClass{statics: methods{
		"giveMarriageRings": static(ported, func(player, partner charRef, ring int32) {
			playerAs[RingBearer](player.Client).GiveMarriageRings(partner.Client, ring)
		}),
		"breakMarriageRing": static(ported, func(player charRef, ring int32) {
			playerAs[RingBearer](player.Client).BreakMarriageRing(ring)
		}),
	}}
}

func playerNPCClass(env javaEnv) javaClass {
	return javaClass{statics: methods{
		"spawnPlayerNPC": static(forPlayer[PlayerNPCSpawner](env), func(mapID int32, player charRef) bool {
			return playerAs[PlayerNPCSpawner](player.Client).SpawnPlayerNPC(mapID)
		}),
	}}
}

// BossLogHost keeps how often characters have tried a boss:
// server/expeditions/ExpeditionBossLog.java.
type BossLogHost interface {
	// AttemptBossByName reports whether the character may go to a boss that people walk up
	// to one by one, and if so counts the visit.
	AttemptBossByName(character int32, boss string) bool
	BossAttempts(character int32, boss string) int32
}

// expeditionBossLogClass is the Java class server.expeditions.ExpeditionBossLog.
func expeditionBossLogClass(env javaEnv) javaClass {
	var host BossLogHost
	ported := false
	if env.c != nil {
		host, ported = env.c.Player.(BossLogHost)
	}
	return javaClass{statics: methods{
		"attemptBoss":   static(ported, func(id int32, boss string) bool { return host.AttemptBossByName(id, boss) }),
		"countAttempts": static(ported, func(id int32, boss string) int32 { return host.BossAttempts(id, boss) }),
	}}
}

// localDateClass is java.time.LocalDate, of which the scripts ask today's date and print it.
func localDateClass(env javaEnv) javaClass {
	now := time.Now
	if env.m != nil {
		now = env.m.now
	}
	return javaClass{statics: methods{"now": {func() string { return now().Format(time.DateOnly) }}}}
}

// The constants of server/partyquest/Pyramid.java: the area infos in which the mode someone
// passed and has had no prize for, and the monsters beaten, are kept.
const (
	PyramidKillsInfo  = 7760
	PyramidPassedInfo = 9708
)

// pyramidClass is the Java class server.partyquest.Pyramid.
func pyramidClass(javaEnv) javaClass {
	return javaClass{statics: methods{
		"PASSED_INFO": {property(func() any { return int32(PyramidPassedInfo) })},
		"KILLS_INFO":  {property(func() any { return int32(PyramidKillsInfo) })},
		"getKills": {func(c charRef) int32 {
			n, _ := strconv.ParseInt(c.Player.GetAreaInfo(PyramidKillsInfo), 10, 32)
			return int32(n)
		}},
	}}
}
