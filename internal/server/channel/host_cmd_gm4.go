package channel

import (
	"context"
	"math"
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
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// Port of client/command/commands/gm4.

var gm4Commands = map[string]cmdFunc{
	"servermessage":   (*cmdCall).serverMessage,
	"proitem":         (*cmdCall).proItem,
	"seteqstat":       (*cmdCall).setEquipStats,
	"exprate":         rateCommand("!exprate", "Exp", func(r *world.Rates) *int { return &r.Exp }),
	"mesorate":        rateCommand("!mesorate", "Meso", func(r *world.Rates) *int { return &r.Meso }),
	"droprate":        rateCommand("!droprate", "Drop", func(r *world.Rates) *int { return &r.Drop }),
	"bossdroprate":    rateCommand("!bossdroprate", "Boss Drop", func(r *world.Rates) *int { return &r.BossDrop }),
	"questrate":       rateCommand("!questrate", "Quest", func(r *world.Rates) *int { return &r.Quest }),
	"travelrate":      rateCommand("!travelrate", "Travel", func(r *world.Rates) *int { return &r.Travel }),
	"fishrate":        rateCommand("!fishrate", "Fishing", func(r *world.Rates) *int { return &r.Fishing }),
	"itemvac":         (*cmdCall).itemVac,
	"forcevac":        (*cmdCall).forceVac,
	"zakum":           (*cmdCall).zakum,
	"horntail":        (*cmdCall).horntail,
	"pinkbean":        spawnBoss(8820001),
	"pap":             spawnBoss(8500001),
	"pianus":          spawnBoss(8510000),
	"cake":            (*cmdCall).cake,
	"playernpc":       (*cmdCall).playerNPC,
	"playernpcremove": (*cmdCall).playerNPCRemove,
	"pnpc":            (*cmdCall).pNPC,
	"pnpcremove":      (*cmdCall).pNPCRemove,
	"pmob":            (*cmdCall).pMob,
	"pmobremove":      (*cmdCall).pMobRemove,
}

// ---- The world ----

// Port of ServerMessageCommand.java, and of setServerMessage in
// net/server/world/World.java and net/server/channel/Channel.java.
func (c *cmdCall) serverMessage() {
	text := c.last()
	for _, ch := range c.s.ch.World().Channels() {
		ch.SetServerMessage(text)
	}
	c.srv.toWorld(c.p.world, chat.ServerNotice(chat.NoticeTicker, text))
}

// rateCommand is one of the !...rate commands. A rate is at least 1.
func rateCommand(name, label string, of func(*world.Rates) *int) cmdFunc {
	return func(c *cmdCall) {
		if len(c.args) < 1 {
			c.yellow("Syntax: " + name + " <newrate>")
			return
		}
		n, ok := c.int(0)
		if !ok {
			return
		}
		w := c.s.ch.World()
		rates := w.Rates()
		*of(&rates) = max(int(n), 1)
		w.SetRates(rates)
		c.srv.toWorld(c.p.world, chat.ServerNotice(chat.NoticeLightBlue,
			"[Rate] "+label+" Rate has been changed to "+strconv.Itoa(max(int(n), 1))+"x."))
	}
}

// ---- Items ----

// Port of ProItemCommand.java.
func (c *cmdCall) proItem() {
	if len(c.args) < 2 {
		c.yellow("Syntax: !proitem <itemid> <stat value> [<spdjmp value>]")
		return
	}
	id, ok := c.int(0)
	book := c.srv.book()
	if !ok || book == nil {
		return
	}
	if _, named := book.ItemName(id); !named {
		c.yellow("Item id '" + c.args[0] + "' does not exist.")
		return
	}
	var values [2]int16 // the stats, and speed and jump
	for i := range values {
		if 1+i < len(c.args) {
			n, err := strconv.ParseInt(c.args[1+i], 10, 16)
			if err != nil {
				return
			}
			values[i] = int16(max(n, 0))
		}
	}
	if character.ItemInventoryType(id) != character.InventoryEquip {
		c.drop(chat.NoticeLightBlue, "Make sure it's an equippable item.")
		return
	}
	it := c.newThing(id, 1)
	if it == nil {
		return
	}
	it.Owner = c.p.Char.Name
	e := it.Equip
	stat := values[0]
	e.Str, e.Dex, e.Int, e.Luk, e.MAtk, e.WAtk, e.Acc, e.Avoid = stat, stat, stat, stat, stat, stat, stat, stat
	e.WDef, e.MDef, e.HP, e.MP = stat, stat, stat, stat
	e.Speed, e.Jump = values[1], values[1]
	it.Flag |= character.FlagUntradeable
	c.s.addFromDrop(it)
}

// Port of SetEqStatCommand.java: every piece of equipment in the bag gets the stats.
func (c *cmdCall) setEquipStats() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !seteqstat <stat value> [<spdjmp value>]")
		return
	}
	n, ok := c.int(0)
	if !ok {
		return
	}
	stat, move := int16(max(n, 0)), int16(0)
	if len(c.args) >= 2 {
		m, ok := c.int(1)
		if !ok {
			return
		}
		move = int16(m)
	}
	for _, it := range c.p.Char.Inventory(character.InventoryEquip).Items() {
		e := it.Equip
		if e == nil {
			continue
		}
		e.WDef, e.Acc, e.Avoid, e.MAtk, e.MDef, e.HP, e.MP, e.WAtk = stat, stat, stat, stat, stat, stat, stat, stat
		e.Dex, e.Int, e.Str, e.Luk = stat, stat, stat, stat
		e.Jump, e.Speed = move, move
		it.Flag |= character.FlagUntradeable
		c.p.unsaved = true
		c.s.refresh(it)
	}
}

// mapDrops returns the object ids of what lies on the player's map.
func (c *cmdCall) mapDrops() []int32 {
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	var oids []int32
	if f := c.srv.fields[c.p.field()]; f != nil {
		for _, d := range f.drops {
			oids = append(oids, d.oid)
		}
	}
	return oids
}

// Port of ItemVacCommand.java: the player picks up all that it may, from anywhere.
func (c *cmdCall) itemVac() {
	if c.srv.book() == nil {
		return
	}
	for _, oid := range c.mapDrops() {
		c.s.pickUpDrop(oid, false)
	}
}

// Port of ForceVacCommand.java: everything on the map is taken, whoever it is for, and
// goes even if there is no room for it.
func (c *cmdCall) forceVac() {
	if c.srv.book() == nil {
		return
	}
	key := c.p.field()
	for _, oid := range c.mapDrops() {
		var d *drop
		func() {
			c.srv.mu.Lock()
			defer c.srv.mu.Unlock()
			if f := c.srv.fields[key]; f != nil {
				if found := f.drop(oid); found != nil && !found.taken {
					d, found.taken = found, true
				}
			}
		}()
		if d == nil {
			continue
		}
		took := c.vacuum(d)
		func() {
			c.srv.mu.Lock()
			defer c.srv.mu.Unlock()
			d.taken = false
			if f := c.srv.fields[key]; took && f != nil {
				c.srv.removeDrop(f, d, dropRemoved(d.oid, 2, c.p.Char.ID))
			}
		}()
	}
}

// vacuum gives the player what a drop holds, and reports whether the drop is to go.
func (c *cmdCall) vacuum(d *drop) bool {
	talk := c.s.npcTalk()
	switch {
	case d.item == nil:
		talk.GainMeso(d.id)
	case c.srv.book().use(d.id).consumeOnPickup:
		c.s.consumeDrop(d.id)
	case d.id == itemNXCard100, d.id == itemNXCard250:
		c.s.takeNX(d.id)
	case d.id >= 5000000 && d.id <= 5000100:
		pet, ok := talk.newPet(d.id)
		if !ok {
			return false
		}
		c.p.keepPet(pet)
		it := character.NewItem(d.id, 0, d.item.Quantity)
		it.PetID = pet.ID
		talk.addNew(it)
	default:
		c.s.addFromDrop(d.item.Copy())
	}
	return true
}

// ---- Bosses ----

func spawnBoss(id int32) cmdFunc {
	return func(c *cmdCall) { c.summon(c.s, id) }
}

// Port of CakeCommand.java, with MobId.GIANT_CAKE.
func (c *cmdCall) cake() {
	const giantCake = 9400606
	var change func(*MobInfo)
	if len(c.args) == 1 {
		hp, err := strconv.ParseFloat(c.args[0], 64)
		if err != nil {
			return
		}
		n := int32(math.MaxInt32)
		if hp > 0 && hp <= math.MaxInt32 {
			n = int32(hp)
		}
		change = func(m *MobInfo) { m.HP = n }
	}
	if err := c.s.summonChanged(giantCake, 1, change); err != nil {
		c.s.log.Debug("no monster to spawn", "err", err)
	}
}

// Port of HorntailCommand.java.
func (c *cmdCall) horntail() {
	if m := c.s.liveMap(c.p.field()); m != nil {
		m.SpawnHorntail(script.Point{X: c.p.Position.X, Y: c.p.Position.Y})
	}
}

// Port of ZakumCommand.java: a body that cannot be hit until its eight arms are dead.
func (c *cmdCall) zakum() {
	const zakum, firstArm, lastArm = 8800000, 8800003, 8800010
	if _, ok := c.srv.data.Mob(zakum); !ok {
		return
	}
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		if f := c.srv.fields[c.p.field()]; f != nil {
			c.srv.addFakeMob(f, zakum, c.p.Position)
		}
	}()
	for id := int32(firstArm); id <= lastArm; id++ {
		c.summon(c.s, id)
	}
}

// ---- Player NPCs ----

// Port of PlayerNpcCommand.java and server/life/PlayerNPC.java spawnPlayerNPC with a place.
func (c *cmdCall) playerNPC() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !playernpc <playername>")
		return
	}
	const failed = "Could not deploy PlayerNPC. Either there's no room available here or depleted out scriptids to use."
	v := c.findHere(c.args[0])
	if v == nil {
		c.message(failed)
		return
	}
	srv, mapID, at := c.srv, c.p.Map.ID(), data.Point{X: int(c.p.Position.X), Y: int(c.p.Position.Y)}
	c.on(v, func(_ *session, p *Player) {
		if !srv.spawnPlayerNPCAt(mapID, p.playerNPCSeed(), &at) {
			c.message(failed)
		}
	})
}

// Port of PlayerNpcRemoveCommand.java and server/life/PlayerNPC.java removePlayerNPC.
func (c *cmdCall) playerNPCRemove() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !playernpcremove <playername>")
		return
	}
	v := c.findHere(c.args[0])
	store, ok := c.srv.store.(playerNPCRemover)
	if v == nil || !ok {
		return
	}
	c.srv.removePlayerNPCs(store, v.name)
}

// removePlayerNPCs takes the player NPCs of a name from the store and off every map.
func (srv *Server) removePlayerNPCs(store playerNPCRemover, name string) {
	srv.loadPlayerNPCs()
	all := &srv.playerNPCs
	all.create.Lock()
	defer all.create.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := store.DeletePlayerNPCs(ctx, name); err != nil {
		srv.log.Error("could not remove player NPCs", "name", name, "err", err)
		return
	}
	var gone []playerNPC
	func() {
		all.mu.Lock()
		defer all.mu.Unlock()
		for key, list := range all.maps {
			mine := func(n playerNPC) bool { return strings.EqualFold(n.Name, name) }
			for _, n := range list {
				if mine(n) {
					gone = append(gone, n)
				}
			}
			all.maps[key] = slices.DeleteFunc(slices.Clone(list), mine)
		}
	}()
	for _, n := range gone {
		srv.toPlayerNPCMap(n.World, n.Map, removeNPCController(n.ID), removePlayerNPC(n.ID))
	}
}

// ---- plife ----

// plifeOf returns the life placed on a map of a world, or nothing.
func (srv *Server) plifeOf(world, mapID int32) []plife {
	store, ok := srv.store.(plifeStore)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	list, err := store.MapLife(ctx, world, mapID)
	if err != nil {
		srv.log.Error("could not load the placed life", "map", mapID, "err", err)
	}
	return list
}

// addMapLife puts the placed monsters on a new field, which nobody sees yet, and returns
// the NPCs for when it is kept. srv.mu must not be held.
// Port of server/maps/MapFactory.java loadLifeFromDb and loadLifeRaw.
func (srv *Server) addMapLife(f *field, now time.Time) (npcs []mapNPC) {
	for _, l := range srv.plifeOf(int32(f.key.world), f.key.mapID) {
		switch l.Type {
		case "m":
			srv.placeMob(f, l, now)
		case "n":
			if l.Hide == 0 {
				npcs = append(npcs, mapNPC{
					id: l.Life, x: int(l.X), y: int(l.Y), cy: int(l.CY), fh: int(l.FH),
					rx0: int(l.RX0), rx1: int(l.RX1), facesRight: l.F == 1,
				})
			}
		}
	}
	// The Snow Spirit of the holidays. Port of MapFactory.java loadMapFromWz.
	if f.key.mapID == happyville && srv.cfg.game().HolidayPQ {
		npcs = append(npcs, mapNPC{id: snowSpirit, x: 345, y: 151, cy: 154, fh: 16, rx0: 295, rx1: 395})
	}
	return npcs
}

const (
	happyville = 209000000
	snowSpirit = 9105003
)

// placeMob puts a placed monster on a field: for good with a mobtime of -1, else with a
// spawn point. It returns the monster that is there now, or nil.
func (srv *Server) placeMob(f *field, l plife, now time.Time) *mob {
	info, ok := srv.data.Mob(l.Life)
	if !ok {
		srv.log.Error("no such monster", "map", f.key.mapID, "monster", l.Life)
		return nil
	}
	at := placedAt(f, l.X, l.Y)
	var m *mob
	if l.MobTime == mobTimeOnce {
		m = &mob{id: l.Life, info: info, at: standing(at, int(l.FH))}
	} else {
		p := &spawnPoint{life: lifeSpawn(l), info: info, at: at, next: now}
		f.points = append(f.points, p)
		if !p.ready(now) {
			return nil
		}
		m = p.mob(now, f.interval)
	}
	if !f.add(m) {
		return nil
	}
	return m
}

// placedAt is where MapleMap.java addMonsterSpawn puts a spawn point.
func placedAt(f *field, x, y int32) packet.Point {
	at := packet.Point{X: x, Y: y}
	if f.land != nil {
		if below, ok := f.land.CalcPointBelow(data.Point{X: int(x), Y: int(y)}); ok {
			at = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
		}
	}
	return at
}

// placeNPC shows a placed NPC and keeps it, unless it is kept already. srv.mu must be held.
func (srv *Server) placeNPC(f *field, n mapNPC) {
	k := &srv.npcKeepers
	k.mu.Lock()
	there := slices.ContainsFunc(k.guests[f.key], func(o mapNPC) bool { return o.id == n.id && o.x == n.x && o.y == n.y })
	k.mu.Unlock()
	if there {
		return
	}
	f.lastID++
	n.oid = f.lastID
	srv.toField(f, spawnNPC(n))
	srv.addNPC(f.key, n)
}

// loadedFields returns the fields of a map that are there, on every channel of a world.
// srv.mu must be held.
func (srv *Server) loadedFields(worldID int, mapID int32) []*field {
	var fields []*field
	for key, f := range srv.fields {
		if key.world == worldID && key.mapID == mapID && key.instance == 0 {
			fields = append(fields, f)
		}
	}
	return fields
}

// loadEverywhere makes the field of a map on every channel of the world, as Java's getMap
// does.
func (c *cmdCall) loadEverywhere() {
	for _, channel := range c.openChannels() {
		c.srv.loadField(fieldKey{world: c.p.world, channel: channel, mapID: c.p.Map.ID()}, c.p.Map)
	}
}

// place finds the ground below the player, where placed life goes. It reports false where
// there is none.
func (c *cmdCall) place(id int32, kind string) (plife, bool) {
	m := mapData(c.p.Map)
	if m == nil {
		return plife{}, false
	}
	// MapleMap.java getGroundBelow
	below, ok := m.CalcPointBelow(data.Point{X: int(c.p.Position.X), Y: int(c.p.Position.Y) - 14})
	if !ok {
		return plife{}, false
	}
	below.Y--
	foothold := m.FindFootholdBelow(below)
	if foothold == nil {
		return plife{}, false
	}
	x, y := int32(below.X), int32(below.Y)
	return plife{Life: id, Type: kind, FH: int32(foothold.ID), X: x, Y: y, CY: y, RX0: x + 50, RX1: x - 50}, true
}

// Port of PnpcCommand.java.
func (c *cmdCall) pNPC() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !pnpc <npcid>")
		return
	}
	id, ok := c.int(0)
	store, can := c.srv.store.(plifeStore)
	game := c.s.npcTalk().game()
	if !ok || !can || game == nil {
		return
	}
	if slices.ContainsFunc(c.srv.npcsOn(c.p.field(), c.p.Map), func(n mapNPC) bool { return n.id == id }) {
		c.message("This map already contains the specified NPC.")
		return
	}
	l, ok := c.place(id, "n")
	if !ok {
		return
	}
	if game.name(id) == "MISSINGNO" {
		c.message("You have entered an invalid NPC id.")
		return
	}
	l.MobTime = -1
	c.loadEverywhere() // before the row, so that a new field does not have it twice
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := store.AddMapLife(ctx, int32(c.p.world), c.p.Map.ID(), l); err != nil {
		c.s.log.Error("could not store a pNPC", "npc", id, "err", err)
		c.message("Failed to store pNPC in the database.")
		return
	}
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		for _, f := range c.srv.loadedFields(c.p.world, c.p.Map.ID()) {
			c.srv.placeNPC(f, mapNPC{id: id, x: int(l.X), y: int(l.Y), cy: int(l.CY), fh: int(l.FH), rx0: int(l.RX0), rx1: int(l.RX1)})
		}
	}()
	c.yellow("Pnpc created.")
}

// Port of PmobCommand.java. Without a time the monster comes once.
func (c *cmdCall) pMob() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !pmob <mobid> [<mobtime>]")
		return
	}
	id, ok := c.int(0)
	mobTime := int32(-1)
	if ok && len(c.args) > 1 {
		mobTime, ok = c.int(1)
	}
	store, can := c.srv.store.(plifeStore)
	if !ok || !can {
		return
	}
	l, ok := c.place(id, "m")
	if !ok {
		return
	}
	if _, known := c.srv.data.Mob(id); !known {
		c.message("You have entered an invalid mob id.")
		return
	}
	l.MobTime, l.Team = mobTime, -1
	c.loadEverywhere() // before the row, so that a new field does not have it twice
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := store.AddMapLife(ctx, int32(c.p.world), c.p.Map.ID(), l); err != nil {
		c.s.log.Error("could not store a pmob", "monster", id, "err", err)
		c.message("Failed to store pmob in the database.")
		return
	}
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		for _, f := range c.srv.loadedFields(c.p.world, c.p.Map.ID()) {
			if m := c.srv.placeMob(f, l, c.srv.now()); m != nil {
				c.srv.showNewMob(f, m)
			}
		}
	}()
	c.yellow("Pmob created.")
}

// removeLife takes placed life out of the store: of the id that is given, else near.
func (c *cmdCall) removeLife(kind, failed string) []plife {
	id := int32(-1)
	if len(c.args) > 0 {
		n, ok := c.int(0)
		if !ok {
			return nil
		}
		id = n
	}
	store, ok := c.srv.store.(plifeStore)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	gone, err := store.RemoveMapLife(ctx, int32(c.p.world), c.p.Map.ID(), kind, id, c.p.Position)
	if err != nil {
		c.s.log.Error("could not remove placed life", "map", c.p.Map.ID(), "err", err)
		c.message(failed)
	}
	return gone
}

// Port of PnpcRemoveCommand.java: every NPC of those ids goes, also one of the map data.
func (c *cmdCall) pNPCRemove() {
	gone := c.removeLife("n", "Failed to remove pNPC from the database.")
	if len(gone) > 0 {
		for _, channel := range c.openChannels() {
			key := fieldKey{world: c.p.world, channel: channel, mapID: c.p.Map.ID()}
			for _, l := range gone {
				c.srv.destroyNPC(key, c.p.Map, l.Life)
			}
		}
	}
	c.yellow("Cleared " + strconv.Itoa(len(gone)) + " pNPC placements.")
}

// Port of PmobRemoveCommand.java: the spawn points go, the monsters that are there stay.
func (c *cmdCall) pMobRemove() {
	gone := c.removeLife("m", "Failed to remove pmob from the database.")
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		for _, f := range c.srv.loadedFields(c.p.world, c.p.Map.ID()) {
			for _, l := range gone {
				at := placedAt(f, l.X, l.Y)
				f.points = slices.DeleteFunc(f.points, func(p *spawnPoint) bool { return int32(p.life.ID) == l.Life && p.at == at })
			}
		}
	}()
	c.yellow("Cleared " + strconv.Itoa(len(gone)) + " pmob placements.")
}

// lifeSpawn is a placed monster as the map data would have it.
func lifeSpawn(l plife) gamemap.LifeSpawn {
	return gamemap.LifeSpawn{
		ID: int(l.Life), Pos: data.Point{X: int(l.X), Y: int(l.Y)}, Cy: int(l.CY), F: int(l.F), Foothold: int(l.FH),
		Rx0: int(l.RX0), Rx1: int(l.RX1), MobTime: int(l.MobTime), Team: int(l.Team),
	}
}
