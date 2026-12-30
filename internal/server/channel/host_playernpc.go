package channel

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Player NPCs: players who reached the highest level and stand as NPCs, in the halls of
// fame or where a script puts them. The rows are read when a channel starts, and a new one
// is stored at once.
//
// Port of server/life/PlayerNPC.java. The commands that remove them are not ported.

var (
	_ script.PlayerNPCSpawner = (*npcTalk)(nil)
	_ script.PlayerNPCSpawner = remoteTalk{}
)

// Port of constants/id/NpcId.java and MapId.java.
const (
	playerNPCBase = 9900000
	npcCustomDev  = 9977777

	hallOfWarriors       = 102000004
	hallOfMagicians      = 101000004
	hallOfBowmen         = 100000204
	hallOfThieves        = 103000008
	nautilusTrainingRoom = 120000105
	knightsChamber       = 130000100
	knightsChamberLarge  = 130000101
	knightsChamber2      = 130000110
	knightsChamber3      = 130000120
	palaceOfTheMaster    = 140010110
)

// playerNPC is a row of playernpcs with its equipment. It is not changed once listed.
type playerNPC struct {
	ID                                        int32 // also its object id on a map
	Name                                      string
	Hair, Face, Skin, Gender                  int32
	X, CY, World, Map, ScriptID               int32
	Dir, FH, RX0, RX1                         int32
	WorldRank, OverallRank, WorldJobRank, Job int32
	Equips                                    map[int16]int32 // item by position
}

// playerNPCArea is a row of playernpcs_field: how crowded a map was found to be.
type playerNPCArea struct{ World, Map, Step, Podium int32 }

// PlayerNPCStore keeps the player NPCs.
type PlayerNPCStore interface {
	PlayerNPCs(ctx context.Context) ([]playerNPC, error)
	PlayerNPCAreas(ctx context.Context) ([]playerNPCArea, error)
	// CreatePlayerNPC stores a new one with its equipment and returns its id.
	CreatePlayerNPC(ctx context.Context, n playerNPC) (int32, error)
	MovePlayerNPC(ctx context.Context, n playerNPC) error
	// SetPlayerNPCArea stores the step or the podium data of a map, in a new row unless
	// there is one with such a value.
	SetPlayerNPCArea(ctx context.Context, podium, exists bool, value, world, mapID int32) error
}

var _ PlayerNPCStore = (*DB)(nil)

type playerNPCKey struct{ world, mapID int32 }

type jobRankKey struct{ world, job int32 }

// playerNPCs are those of all worlds.
type playerNPCs struct {
	// create is held while one is made, which goes to the database. It guards what
	// follows it up to mu.
	create sync.Mutex
	// The ranks that the next one gets, and the script ids that are free, by branch.
	overallRank int32
	worldRank   map[int32]int32
	jobRank     map[jobRankKey]int32
	free        map[int32][]int32
	step        map[playerNPCKey]int32
	podium      map[playerNPCKey]int32

	mu   sync.Mutex // guards maps, and is not held while taking another lock
	maps map[playerNPCKey][]playerNPC
}

// loadPlayerNPCs reads them, once. Port of PlayerNPC.loadRunningRankData, of
// World.java's loading of playernpcs_field and of MapFactory.java loadMapFromWz.
func (srv *Server) loadPlayerNPCs() {
	store, ok := srv.store.(PlayerNPCStore)
	if !ok {
		return
	}
	all := &srv.playerNPCs
	all.create.Lock()
	defer all.create.Unlock()
	if all.worldRank != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	rows, err := store.PlayerNPCs(ctx)
	if err != nil {
		srv.log.Error("could not load the player NPCs", "err", err)
		return
	}
	areas, err := store.PlayerNPCAreas(ctx)
	if err != nil {
		srv.log.Error("could not load the player NPCs' areas", "err", err)
		return
	}
	all.overallRank, all.worldRank, all.jobRank = 1, map[int32]int32{}, map[jobRankKey]int32{}
	all.free, all.step, all.podium = map[int32][]int32{}, map[playerNPCKey]int32{}, map[playerNPCKey]int32{}
	listed := map[playerNPCKey][]playerNPC{}
	for _, n := range rows {
		all.overallRank = max(all.overallRank, n.OverallRank+1)
		all.worldRank[n.World] = max(all.worldRank[n.World], n.WorldRank+1)
		job := jobRankKey{n.World, n.Job}
		all.jobRank[job] = max(all.jobRank[job], n.WorldJobRank+1)
		key := playerNPCKey{n.World, n.Map}
		listed[key] = append(listed[key], n)
	}
	for _, a := range areas {
		key := playerNPCKey{a.World, a.Map}
		all.step[key], all.podium[key] = a.Step, a.Podium
	}
	all.mu.Lock()
	defer all.mu.Unlock()
	all.maps = listed
}

// playerNPCsOn returns those on a map of a world.
func (srv *Server) playerNPCsOn(world, mapID int32) []playerNPC {
	all := &srv.playerNPCs
	all.mu.Lock()
	defer all.mu.Unlock()
	return all.maps[playerNPCKey{world, mapID}]
}

func (srv *Server) setPlayerNPCs(world, mapID int32, list []playerNPC) {
	all := &srv.playerNPCs
	all.mu.Lock()
	defer all.mu.Unlock()
	if all.maps == nil {
		all.maps = map[playerNPCKey][]playerNPC{}
	}
	all.maps[playerNPCKey{world, mapID}] = list
}

// everyPlayerNPC calls f for each there is.
func (srv *Server) everyPlayerNPC(f func(playerNPC)) {
	all := &srv.playerNPCs
	all.mu.Lock()
	defer all.mu.Unlock()
	for _, list := range all.maps {
		for _, n := range list {
			f(n)
		}
	}
}

// Port of tools/PacketCreator.java spawnPlayerNPC.
func spawnPlayerNPC(n playerNPC) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER)
	w.WriteByteInt(1)
	w.WriteInt(n.ID)
	w.WriteInt(n.ScriptID)
	w.WriteShort(int(n.X))
	w.WriteShort(int(n.CY))
	w.WriteByteInt(int(n.Dir))
	w.WriteShort(int(n.FH))
	w.WriteShort(int(n.RX0))
	w.WriteShort(int(n.RX1))
	w.WriteByteInt(1)
	return w
}

// Port of tools/PacketCreator.java getPlayerNPC.
func playerNPCLooks(n playerNPC) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_IMITATED_NPC_DATA)
	w.WriteByteInt(1)
	w.WriteInt(n.ScriptID)
	w.WriteMapleString(n.Name)
	w.WriteByteInt(int(n.Gender))
	w.WriteByteInt(int(n.Skin))
	w.WriteInt(n.Face)
	w.WriteByteInt(0)
	w.WriteInt(n.Hair)
	worn, masked := map[int16]int32{}, map[int16]int32{}
	positions := make([]int16, 0, len(n.Equips))
	for position := range n.Equips {
		positions = append(positions, position)
	}
	slices.Sort(positions)
	slices.Reverse(positions) // the plain ones before the cash ones over them
	for _, position := range positions {
		item := n.Equips[position]
		pos := int16(int8(-position))
		_, taken := worn[pos]
		switch {
		case pos < 100 && !taken:
			worn[pos] = item
		case pos > 100 && pos != 111 || pos == -128:
			pos -= 100
			if under, ok := worn[pos]; ok {
				masked[pos] = under
			}
			worn[pos] = item
		case taken:
			masked[pos] = item
		}
	}
	for _, list := range []map[int16]int32{worn, masked} {
		keys := make([]int16, 0, len(list))
		for pos := range list {
			keys = append(keys, pos)
		}
		slices.Sort(keys)
		for _, pos := range keys {
			w.WriteByteInt(int(pos))
			w.WriteInt(list[pos])
		}
		w.WriteByteInt(0xFF)
	}
	// Java looks the cash weapon up with a byte among shorts, and so finds none.
	for range 4 {
		w.WriteInt(0)
	}
	return w
}

// Port of tools/PacketCreator.java removeNPCController.
func removeNPCController(oid int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER)
	w.WriteByteInt(0)
	w.WriteInt(oid)
	return w
}

// Port of tools/PacketCreator.java removePlayerNPC.
func removePlayerNPC(oid int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_IMITATED_NPC_DATA)
	w.WriteByteInt(0)
	w.WriteInt(oid)
	return w
}

// showPlayerNPCs shows the client the player NPCs on its map, as it enters it.
// Port of server/life/PlayerNPC.java sendSpawnData.
func (s *session) showPlayerNPCs() {
	if s.player.instance != 0 {
		return // MapFactory.java gives the maps of events none
	}
	for _, n := range s.srv.playerNPCsOn(int32(s.player.world), s.player.Map.ID()) {
		s.send(spawnPlayerNPC(n))
		s.send(playerNPCLooks(n))
	}
}

// toPlayerNPCMap sends to everyone on a map of a world, on every channel.
func (srv *Server) toPlayerNPCMap(world, mapID int32, packets ...*packet.Writer) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if v := m.now.Load(); m.world == int(world) && v.mapID == mapID && v.instance == 0 {
			for _, w := range packets {
				m.send(w)
			}
		}
	}
}

// Port of constants/game/GameConstants.java isHallOfFameMap.
func isHallOfFameMap(mapID int32) bool {
	switch mapID {
	case knightsChamber, knightsChamberLarge, knightsChamber2, knightsChamber3, palaceOfTheMaster:
		return true
	}
	return isPodiumHallOfFameMap(mapID)
}

// Port of constants/game/GameConstants.java isPodiumHallOfFameMap.
func isPodiumHallOfFameMap(mapID int32) bool {
	switch mapID {
	case hallOfWarriors, hallOfMagicians, hallOfBowmen, hallOfThieves, nautilusTrainingRoom:
		return true
	}
	return false
}

// hallOfFameBranch is the block of script ids that a job takes on a map. Port of
// constants/game/GameConstants.java getHallOfFameBranch.
func hallOfFameBranch(job character.Job, mapID int32) int32 {
	if !isHallOfFameMap(mapID) {
		return 26 + 4*(mapID/100000000) // custom, 400 ids per continent
	}
	for i, base := range []character.Job{
		character.Warrior, character.Magician, character.Bowman, character.Thief, character.Pirate,
		character.DawnWarrior1, character.BlazeWizard1, character.WindArcher1, character.NightWalker1, character.ThunderBreaker1,
		character.Aran1, character.Evan1, character.Beginner, character.Noblesse, character.Legend,
	} {
		if job.IsA(base) {
			return int32(10 + i)
		}
	}
	return 25
}

// hallOfFameMap is where a job's player NPCs are put when they are made by themselves.
// Port of constants/game/GameConstants.java getHallOfFameMapid.
func hallOfFameMap(job character.Job) int32 {
	switch {
	case job/1000 == 1:
		return knightsChamber
	case job == 2000 || job >= 2100 && job <= 2112:
		return palaceOfTheMaster
	case job.IsA(character.Warrior):
		return hallOfWarriors
	case job.IsA(character.Magician):
		return hallOfMagicians
	case job.IsA(character.Bowman):
		return hallOfBowmen
	case job.IsA(character.Thief):
		return hallOfThieves
	case job.IsA(character.Pirate):
		return nautilusTrainingRoom
	}
	return knightsChamber2
}

// hasPlayerNPCOn is the opposite of PlayerNPC.java canSpawnPlayerNpc: a character of that
// name stands on the map already, in whichever world.
func (srv *Server) hasPlayerNPCOn(name string, mapID int32) (has bool) {
	srv.everyPlayerNPC(func(n playerNPC) {
		has = has || n.Map == mapID && strings.EqualFold(n.Name, name)
	})
	return has
}

// nextScriptID takes a free script id of a branch, or -1.
// Port of PlayerNPC.java getNextScriptId and fetchAvailableScriptIdsFromDb.
func (srv *Server) nextScriptID(branch int32) int32 {
	all := &srv.playerNPCs
	if len(all.free[branch]) == 0 {
		length := int32(100)
		if branch >= 26 {
			length = 400
		}
		used := map[int32]bool{}
		srv.everyPlayerNPC(func(n playerNPC) { used[n.ScriptID] = true })
		exists := srv.book().npcExists
		var found []int32
		first := playerNPCBase + branch*100
		for id := first; id < first+length && len(found) < 20; id++ {
			if used[id] {
				continue
			}
			if exists == nil || !exists(id) {
				break // after this point no more script ids are expected
			}
			found = append(found, id)
		}
		slices.Reverse(found)
		all.free[branch] = found
	}
	free := all.free[branch]
	if len(free) == 0 {
		return -1
	}
	all.free[branch] = free[:len(free)-1]
	return free[len(free)-1]
}

// playerNPCSeed is what a player NPC is made from.
type playerNPCSeed struct {
	name                     string
	hair, face, skin, gender int32
	world                    int32
	job                      character.Job
	equips                   map[int16]int32
}

// wornInLook reports whether what is worn in a slot shows in a look.
func wornInLook(slot int16) bool {
	position := max(slot, -slot)
	return position < 12 && position > 0 || position > 100 && position < 112
}

func (p *Player) playerNPCSeed() playerNPCSeed {
	c := p.Char
	seed := playerNPCSeed{name: c.Name, hair: c.Hair, face: c.Face, skin: int32(c.Skin), gender: int32(c.Gender),
		world: int32(p.world), job: c.Job, equips: map[int16]int32{}}
	for _, it := range c.Inventory(character.InventoryEquipped).Items() {
		if wornInLook(it.Position) {
			seed.equips[it.Position] = it.ItemID
		}
	}
	return seed
}

// spawnPlayerNPC makes a player NPC on a map, and reports whether it could.
// Port of PlayerNPC.java spawnPlayerNPC and createPlayerNPCInternal.
func (srv *Server) spawnPlayerNPC(mapID int32, seed playerNPCSeed) bool {
	return srv.spawnPlayerNPCAt(mapID, seed, nil)
}

// spawnPlayerNPCAt puts it where !playernpc says, or without a place where the positioner
// does.
func (srv *Server) spawnPlayerNPCAt(mapID int32, seed playerNPCSeed, where *data.Point) bool {
	store, ok := srv.store.(PlayerNPCStore)
	book := srv.book()
	if !ok || book == nil {
		return false
	}
	srv.loadPlayerNPCs()
	all := &srv.playerNPCs
	all.create.Lock()
	defer all.create.Unlock()
	if all.worldRank == nil || srv.hasPlayerNPCOn(seed.name, mapID) {
		return false
	}
	handle, err := srv.maps.Map(mapID)
	if err != nil || handle == nil || mapData(handle) == nil {
		srv.log.Error("no map for a player NPC", "map", mapID, "err", err)
		return false
	}
	scriptID := srv.nextScriptID(hallOfFameBranch(seed.job, mapID))
	if scriptID == -1 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	var at data.Point
	if where != nil {
		at = *where
	} else {
		if at, ok, err = srv.nextPlayerNPCPosition(ctx, store, seed.world, mapData(handle)); err != nil {
			srv.log.Error("could not place a player NPC", "map", mapID, "err", err)
			return false
		} else if !ok {
			return false
		}
	}
	taken := false
	srv.everyPlayerNPC(func(n playerNPC) { taken = taken || n.ScriptID == scriptID })
	if taken {
		return false
	}
	job := int32(seed.job) / 100 * 100
	ranks := jobRankKey{seed.world, job}
	n := playerNPC{
		Name: seed.name, Hair: seed.hair, Face: seed.face, Skin: seed.skin, Gender: seed.gender, Equips: seed.equips,
		World: seed.world, Map: mapID, ScriptID: scriptID, Dir: 1, Job: job,
		WorldRank: max(all.worldRank[seed.world], 1), OverallRank: all.overallRank, WorldJobRank: max(all.jobRank[ranks], 1),
	}
	n.moveTo(mapData(handle), at)
	if n.ID, err = store.CreatePlayerNPC(ctx, n); err != nil {
		srv.log.Error("could not store a player NPC", "character", seed.name, "err", err)
		return false
	}
	all.worldRank[seed.world], all.overallRank, all.jobRank[ranks] = n.WorldRank+1, n.OverallRank+1, n.WorldJobRank+1
	srv.setPlayerNPCs(seed.world, mapID, append(slices.Clip(srv.playerNPCsOn(seed.world, mapID)), n))
	srv.toPlayerNPCMap(seed.world, mapID, spawnPlayerNPC(n), playerNPCLooks(n))
	return true
}

// SpawnPlayerNPC is the port of server/life/PlayerNPC.java spawnPlayerNPC.
func (t *npcTalk) SpawnPlayerNPC(mapID int32) bool {
	return t.s.srv.spawnPlayerNPC(mapID, t.p.playerNPCSeed())
}

func (r remoteTalk) SpawnPlayerNPC(mapID int32) (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.SpawnPlayerNPC(mapID) })
	return ok
}

// PlayerNPC returns the one on the player's map with that script id, or nil.
// Port of scripting/npc/NPCConversationManager.java getPlayerNPCByScriptid.
func (t *npcTalk) PlayerNPC(scriptID int32) *script.PlayerNPC {
	if t.p.instance != 0 {
		return nil
	}
	for _, n := range t.s.srv.playerNPCsOn(int32(t.p.world), t.p.Map.ID()) {
		if n.ScriptID == scriptID {
			return &script.PlayerNPC{Name: n.Name, JobID: n.Job, WorldRank: n.WorldRank, WorldJobRank: n.WorldJobRank,
				OverallRank: n.OverallRank, OverallJobRank: overallJobRank(n.ScriptID)}
		}
	}
	return nil
}

// Port of constants/game/GameConstants.java getOverallJobRankByScriptId.
func overallJobRank(scriptID int32) int32 {
	if scriptID/100%100 < 26 {
		return scriptID%100 + 1
	}
	return (scriptID-2600)%400 + 1
}

// HasPlayerNPC tells whether the player stands as an NPC on a map.
func (t *npcTalk) HasPlayerNPC(mapID int32) bool {
	return t.s.srv.hasPlayerNPCOn(t.p.Char.Name, mapID)
}

// talkToPlayerNPC starts the conversation of a player NPC, and reports whether there is one
// of that object id on the player's map.
// Port of the PlayerNPC part of net/server/channel/handlers/NPCTalkHandler.java.
func (s *session) talkToPlayerNPC(game *NPCs, oid int32) bool {
	if s.player.instance != 0 {
		return false
	}
	list := s.srv.playerNPCsOn(int32(s.player.world), s.player.Map.ID())
	at := slices.IndexFunc(list, func(n playerNPC) bool { return n.ID == oid })
	if at < 0 {
		return false
	}
	client, id := s.npcTalk().client, list[at].ScriptID
	// its own script, or else the one that tells the rank
	if !game.scripts.StartNPC(client, id, -1, "") && (id >= npcCustomDev || !game.scripts.StartNPC(client, id, -1, "rank_user")) {
		s.send(chat.EnableActions())
	}
	return true
}

// ---- database ----

// PlayerNPCs reads them all, with their equipment.
// Port of the constructor PlayerNPC(ResultSet).
func (d *DB) PlayerNPCs(ctx context.Context) (list []playerNPC, err error) {
	at := map[int32]int{}
	err = d.each(ctx, func(row character.Row) error {
		n := playerNPC{Equips: map[int16]int32{}}
		err := row.Scan(&n.ID, &n.Name, &n.Hair, &n.Face, &n.Skin, &n.Gender, &n.X, &n.CY, &n.World, &n.Map, &n.ScriptID,
			&n.Dir, &n.FH, &n.RX0, &n.RX1, &n.WorldRank, &n.OverallRank, &n.WorldJobRank, &n.Job)
		at[n.ID] = len(list)
		list = append(list, n)
		return err
	}, "SELECT id, name, hair, face, skin, gender, x, cy, world, map, scriptid, dir, fh, rx0, rx1, worldrank, overallrank, worldjobrank, job FROM playernpcs")
	if err != nil {
		return nil, err
	}
	err = d.each(ctx, func(row character.Row) error {
		var id, item int32
		var position int16
		if err := row.Scan(&id, &position, &item); err != nil {
			return err
		}
		if i, ok := at[id]; ok {
			list[i].Equips[position] = item
		}
		return nil
	}, "SELECT npcid, equippos, equipid FROM playernpcs_equip")
	return list, err
}

// PlayerNPCAreas reads playernpcs_field.
func (d *DB) PlayerNPCAreas(ctx context.Context) (areas []playerNPCArea, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var a playerNPCArea
		err := row.Scan(&a.World, &a.Map, &a.Step, &a.Podium)
		areas = append(areas, a)
		return err
	}, "SELECT world, map, step, podium FROM playernpcs_field")
	return areas, err
}

// CreatePlayerNPC is the inserting of PlayerNPC.java createPlayerNPCInternal.
func (d *DB) CreatePlayerNPC(ctx context.Context, n playerNPC) (id int32, err error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after Commit
	res, err := tx.ExecContext(ctx, "INSERT INTO playernpcs (name, hair, face, skin, gender, x, cy, world, map, scriptid, dir, fh, rx0, rx1, worldrank, overallrank, worldjobrank, job) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		n.Name, n.Hair, n.Face, n.Skin, n.Gender, n.X, n.CY, n.World, n.Map, n.ScriptID, n.Dir, n.FH, n.RX0, n.RX1,
		n.WorldRank, n.OverallRank, n.WorldJobRank, n.Job)
	if err != nil {
		return 0, fmt.Errorf("player NPC %s: %w", n.Name, err)
	}
	row, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for position, item := range n.Equips {
		if _, err := tx.ExecContext(ctx, "INSERT INTO playernpcs_equip (npcid, equipid, equippos) VALUES (?, ?, ?)", row, item, position); err != nil {
			return 0, fmt.Errorf("player NPC %s: item %s: %w", n.Name, strconv.Itoa(int(item)), err)
		}
	}
	return int32(row), tx.Commit()
}

// MovePlayerNPC is the statement of PlayerNPC.java updatePlayerNPCPosition.
func (d *DB) MovePlayerNPC(ctx context.Context, n playerNPC) error {
	_, err := d.sql.ExecContext(ctx, "UPDATE playernpcs SET x = ?, cy = ?, fh = ?, rx0 = ?, rx1 = ? WHERE id = ?",
		n.X, n.CY, n.FH, n.RX0, n.RX1, n.ID)
	return err
}

// SetPlayerNPCArea is the port of World.java executePlayerNpcMapDataUpdate.
func (d *DB) SetPlayerNPCArea(ctx context.Context, podium, exists bool, value, world, mapID int32) error {
	column := "step"
	if podium {
		column = "podium"
	}
	query := "INSERT INTO playernpcs_field (" + column + ", world, map) VALUES (?, ?, ?)"
	if exists {
		query = "UPDATE playernpcs_field SET " + column + " = ? WHERE world = ? AND map = ?"
	}
	_, err := d.sql.ExecContext(ctx, query, value, world, mapID)
	return err
}
