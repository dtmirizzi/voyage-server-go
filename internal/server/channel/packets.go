package channel

import (
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Client times are 100 ns steps since 1601. Port of the constants of
// tools/PacketCreator.java, FT_UT_OFFSET being for a server running in UTC.
const (
	unixEpochAsFileTime = 116444736010800000
	defaultTime         = 150842304000000000 // never
	zeroTime            = 94354848000000000
	permanentTime       = 150841440000000000
)

// fileTime converts Unix milliseconds. -1, -2 and -3 are never, none and permanent.
// Port of tools/PacketCreator.java getTime.
func fileTime(ms int64) int64 {
	switch ms {
	case -1:
		return defaultTime
	case -2:
		return zeroTime
	case -3:
		return permanentTime
	}
	return ms*10000 + unixEpochAsFileTime
}

// writePadded writes a string filled up with zeros. Port of tools/PacketCreator.java's
// use of StringUtil.getRightPaddedStr, for names that fit.
func writePadded(w *packet.Writer, s string, size int) {
	r := []rune(s)
	r = r[:min(len(r), size)]
	w.WriteASCIIString(string(r) + strings.Repeat("\x00", size-len(r)))
}

// writeTerminated is writePadded with at least one zero at the end.
// Port of tools/PacketCreator.java fixedStr.
func writeTerminated(w *packet.Writer, s string, size int) {
	r := []rune(s)
	writePadded(w, string(r[:min(len(r), size-1)]), size)
}

// Port of tools/PacketCreator.java getHello. It is sent unencrypted, without a header.
func hello(sendIV, recvIV [4]byte) *packet.Writer {
	w := packet.NewWriter()
	w.WriteShort(0x0E)
	w.WriteShort(int(crypto.DefaultVersion))
	w.WriteShort(1)
	w.WriteByteInt(49)
	w.WriteBytes(recvIV[:])
	w.WriteBytes(sendIV[:])
	w.WriteByteInt(8)
	return w
}

// Port of tools/PacketCreator.java getPing.
func ping() *packet.Writer { return packet.NewOpcodeWriter(opcodes.Send_PING) }

// Port of tools/PacketCreator.java getAfterLoginError.
func afterLoginError(reason int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SELECT_CHARACTER_BY_VAC)
	w.WriteShort(reason)
	return w
}

// serverMessage is the ticker at the top of the screen.
// Port of tools/PacketCreator.java serverMessage, type 4.
func serverMessage(text string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
	w.WriteByteInt(4)
	w.WriteBool(text != "")
	if text != "" {
		w.WriteMapleString(text)
	}
	return w
}

// ---- the character data

// charInfo is the first SET_FIELD: everything about the character, and its map.
// Port of tools/PacketCreator.java getCharInfo.
func (srv *Server) charInfo(p *Player, channel int, seeds [3]int32, now time.Time) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_FIELD)
	w.WriteInt(int32(channel - 1))
	w.WriteByteInt(1)
	w.WriteByteInt(1)
	w.WriteShort(0)
	for _, s := range seeds {
		w.WriteInt(s)
	}
	srv.addCharacterInfo(w, p, now)
	w.WriteLong(fileTime(now.UnixMilli()))
	return w
}

// Port of tools/PacketCreator.java addCharacterInfo.
func (srv *Server) addCharacterInfo(w *packet.Writer, p *Player, now time.Time) {
	w.WriteLong(-1)
	w.WriteByteInt(0)
	addCharStats(w, p)
	w.WriteByteInt(int(p.Char.BuddyCapacity))
	w.WriteBool(p.LinkedName != "")
	if p.LinkedName != "" {
		w.WriteMapleString(p.LinkedName)
	}
	w.WriteInt(p.Char.Meso)
	srv.addInventoryInfo(w, p)
	addSkillInfo(w, p, now)
	srv.addQuestInfo(w, p)
	w.WriteShort(0) // minigames
	addRingInfo(w, p)
	for _, m := range p.TeleportMaps {
		w.WriteInt(m)
	}
	for _, m := range p.VIPTeleportMaps {
		w.WriteInt(m)
	}
	addMonsterBookInfo(w, p)
	addNewYearInfo(w, p)
	w.WriteShort(len(p.Areas))
	for _, a := range p.Areas {
		w.WriteShort(int(a.Area))
		w.WriteMapleString(a.Info)
	}
	w.WriteShort(0)
}

// Port of tools/PacketCreator.java addCharStats and addRemainingSkillInfo.
func addCharStats(w *packet.Writer, p *Player) {
	c := p.Char
	w.WriteInt(c.ID)
	writePadded(w, c.Name, 13)
	w.WriteByteInt(int(c.Gender))
	w.WriteByteInt(int(c.Skin))
	w.WriteInt(c.Face)
	w.WriteInt(c.Hair)
	for _, pet := range p.Pets {
		if pet != nil {
			w.WriteLong(int64(pet.ID))
		} else {
			w.WriteLong(0)
		}
	}
	w.WriteByteInt(int(c.Level))
	w.WriteShort(int(c.Job))
	for _, v := range []int32{c.Str, c.Dex, c.Int, c.Luk, c.HP, c.ClientMaxHP(), c.MP, c.ClientMaxMP(), c.RemainingAP} {
		w.WriteShort(int(v))
	}
	if c.Job.HasSPTable() {
		addRemainingSP(w, c)
	} else {
		w.WriteShort(int(c.JobSP()))
	}
	w.WriteInt(c.Exp)
	w.WriteShort(int(c.Fame))
	w.WriteInt(c.GachaExp)
	w.WriteInt(c.MapID)
	w.WriteByteInt(int(c.SpawnPoint))
	w.WriteInt(0)
}

// Port of tools/PacketCreator.java addInventoryInfo.
func (srv *Server) addInventoryInfo(w *packet.Writer, p *Player) {
	bags := []character.InventoryType{character.InventoryEquip, character.InventoryUse, character.InventorySetup,
		character.InventoryEtc, character.InventoryCash}
	for _, t := range bags {
		w.WriteByteInt(int(p.Char.Inventory(t).SlotLimit()))
	}
	w.WriteLong(fileTime(-2))
	worn := p.Char.Inventory(character.InventoryEquipped).Items()
	for _, it := range worn {
		if it.Position > -100 {
			srv.addItemInfo(w, p, it)
		}
	}
	w.WriteShort(0)
	for _, it := range worn {
		if it.Position <= -100 {
			srv.addItemInfo(w, p, it)
		}
	}
	w.WriteShort(0)
	for i, t := range bags {
		for _, it := range p.Char.Inventory(t).Items() {
			srv.addItemInfo(w, p, it)
		}
		switch i {
		case 0:
			w.WriteInt(0)
		case 1, 2, 3:
			w.WriteByteInt(0)
		}
	}
}

// Port of server/ItemInformationProvider.java isCash.
func (srv *Server) isCash(itemID int32) bool {
	switch itemID / 1000000 {
	case 5:
		return true
	case 1:
		return srv.data.Equip(itemID).Cash
	}
	return false
}

// Port of tools/PacketCreator.java addItemInfo, with zeroPosition false.
func (srv *Server) addItemInfo(w *packet.Writer, p *Player, it *character.Item) {
	if it.Equip != nil {
		pos := it.Position
		if pos < 0 {
			pos = -pos
		}
		if pos > 100 {
			pos -= 100
		}
		w.WriteShort(int(pos))
	} else {
		w.WriteByteInt(int(it.Position))
	}
	srv.addItemDetails(w, p, it)
}

// addItemDetails is the port of tools/PacketCreator.java addItemInfo, with zeroPosition true.
func (srv *Server) addItemDetails(w *packet.Writer, p *Player, it *character.Item) {
	e, cash := it.Equip, srv.isCash(it.ItemID)
	w.WriteByteInt(int(it.ItemType()))
	w.WriteInt(it.ItemID)
	w.WriteBool(cash)
	if cash {
		switch {
		case it.PetID > -1:
			w.WriteLong(int64(it.PetID))
		case e != nil && e.RingID > -1:
			w.WriteLong(int64(e.RingID))
		default:
			w.WriteLong(int64(it.CashID()))
		}
	}
	w.WriteLong(fileTime(it.Expiration))
	if pet := p.PetData[it.PetID]; it.PetID > -1 && pet != nil {
		writePadded(w, pet.Name, 13)
		w.WriteByteInt(int(pet.Level))
		w.WriteShort(int(pet.Tameness))
		w.WriteByteInt(int(pet.Fullness))
		w.WriteLong(fileTime(it.Expiration))
		w.WriteShort(int(pet.Attribute))
		w.WriteShort(0)   // skill
		w.WriteInt(18000) // remaining life
		w.WriteShort(0)   // attribute
		return
	}
	if e == nil {
		w.WriteShort(int(it.Quantity))
		w.WriteMapleString(it.Owner)
		w.WriteShort(int(it.Flag))
		if character.IsRechargeable(it.ItemID) {
			w.WriteInt(2)
			w.WriteBytes([]byte{0x54, 0, 0, 0x34})
		}
		return
	}
	w.WriteByteInt(int(e.UpgradeSlots))
	w.WriteByteInt(int(e.Level))
	for _, v := range []int16{e.Str, e.Dex, e.Int, e.Luk, e.HP, e.MP, e.WAtk, e.MAtk, e.WDef, e.MDef, e.Acc, e.Avoid,
		e.Hands, e.Speed, e.Jump} {
		w.WriteShort(int(v))
	}
	w.WriteMapleString(it.Owner)
	w.WriteShort(int(it.Flag))
	if cash {
		w.WriteZeroBytes(10)
	} else {
		level := int32(e.ItemLevel)
		// the product is an int in Java, and may overflow as one
		exp := character.ExpNeededForLevel(srv.data.Equip(it.ItemID).ReqLevel) * e.ItemExpInt()
		if need := character.EquipExpNeededForLevel(level); need != 0 {
			exp /= need
		}
		w.WriteByteInt(0)
		w.WriteByteInt(int(level))
		w.WriteInt(exp)
		w.WriteInt(int32(e.Vicious))
		w.WriteLong(0)
	}
	w.WriteLong(fileTime(-2))
	w.WriteInt(-1)
}

// Port of tools/PacketCreator.java addSkillInfo.
func addSkillInfo(w *packet.Writer, p *Player, now time.Time) {
	w.WriteByteInt(0)
	var shown []int32
	for _, id := range p.Char.Skills.IDs() {
		if !character.IsHiddenSkill(id) {
			shown = append(shown, id)
		}
	}
	w.WriteShort(len(shown))
	for _, id := range shown {
		s, _ := p.Char.Skills.Get(id)
		w.WriteInt(id)
		w.WriteInt(int32(s.Level))
		w.WriteLong(fileTime(s.Expiration))
		if hasMasterLevel(id) {
			w.WriteInt(s.MasterLevel)
		}
	}
	w.WriteShort(len(p.Cooldowns))
	for _, c := range p.Cooldowns {
		w.WriteInt(c.SkillID)
		w.WriteShort(int(int32(c.Length+c.Start-now.UnixMilli()) / 1000))
	}
}

// Port of tools/PacketCreator.java hasMasterLevel.
func hasMasterLevel(skillID int32) bool {
	job := skillID / 10000
	if job/100 == 22 || job == 2001 {
		return job == 2217 || job == 2218
	}
	return job%100 != 0 && job%10 == 2
}

// Port of tools/PacketCreator.java addQuestInfo.
func (srv *Server) addQuestInfo(w *packet.Writer, p *Player) {
	type entry struct {
		id       int16
		progress string
	}
	var started []entry
	var completed []*Quest
	for _, q := range p.Quests {
		switch q.Status {
		case questStarted:
			started = append(started, entry{q.ID, q.ProgressData()})
			if n := srv.data.Quest(q.ID).InfoNumber; n > 0 {
				progress := ""
				if info := p.quest(n); info != nil {
					progress = info.ProgressData()
				}
				started = append(started, entry{n, progress})
			}
		case questCompleted:
			completed = append(completed, q)
		}
	}
	w.WriteShort(len(started))
	for _, e := range started {
		w.WriteShort(int(e.id))
		w.WriteMapleString(e.progress)
	}
	w.WriteShort(len(completed))
	for _, q := range completed {
		w.WriteShort(int(q.ID))
		w.WriteLong(fileTime(q.CompletedAt))
	}
}

// Port of tools/PacketCreator.java addRingInfo.
func addRingInfo(w *packet.Writer, p *Player) {
	write := func(rings []Ring, withItem bool) {
		w.WriteShort(len(rings))
		for _, r := range rings {
			w.WriteInt(r.PartnerID)
			writePadded(w, r.PartnerName, 13)
			w.WriteLong(int64(r.ID))
			w.WriteLong(int64(r.PartnerRingID))
			if withItem {
				w.WriteInt(r.ItemID)
			}
		}
	}
	write(p.CrushRings, false)
	write(p.FriendshipRings, true)

	c := p.Char
	if c.PartnerID <= 0 {
		w.WriteShort(0)
		return
	}
	groom, bride, groomName, brideName := c.ID, c.PartnerID, c.Name, p.PartnerName
	if c.Gender != 0 {
		groom, bride, groomName, brideName = bride, groom, brideName, groomName
	}
	status, item := 1, int32(weddingRingMoonstone) // engaged, whatever the ring
	if p.MarriageRing != nil {
		status, item = 3, p.MarriageRing.ItemID
	}
	w.WriteShort(1)
	w.WriteInt(p.RelationshipID)
	w.WriteInt(groom)
	w.WriteInt(bride)
	w.WriteShort(status)
	w.WriteInt(item)
	w.WriteInt(item)
	writePadded(w, groomName, 13)
	writePadded(w, brideName, 13)
}

// Port of tools/PacketCreator.java addMonsterBookInfo.
func addMonsterBookInfo(w *packet.Writer, p *Player) {
	w.WriteInt(p.Char.MonsterBookCover)
	w.WriteByteInt(0)
	w.WriteShort(len(p.Cards))
	for _, c := range p.Cards {
		w.WriteShort(int(c.ID % 10000))
		w.WriteByteInt(int(c.Level))
	}
}

func receivedCards(p *Player) []NewYearCard {
	var cards []NewYearCard
	for _, c := range p.NewYearCards {
		if c.Received {
			cards = append(cards, c)
		}
	}
	return cards
}

// Port of tools/PacketCreator.java addNewYearInfo and encodeNewYearCard.
func addNewYearInfo(w *packet.Writer, p *Player) {
	at := func(ms int64) int64 {
		if ms == 0 {
			return 0
		}
		return fileTime(ms)
	}
	cards := receivedCards(p)
	w.WriteShort(len(cards))
	for _, c := range cards {
		w.WriteInt(c.ID)
		w.WriteInt(c.SenderID)
		w.WriteMapleString(c.SenderName)
		w.WriteBool(c.SenderDiscarded)
		w.WriteLong(at(c.SentAt))
		w.WriteInt(c.ReceiverID)
		w.WriteMapleString(c.ReceiverName)
		w.WriteBool(c.ReceiverDiscarded)
		w.WriteBool(c.Received)
		w.WriteLong(at(c.ReceivedAt))
		w.WriteMapleString(c.Message)
	}
}

// ---- settings

const mappedKeys = 90

// Port of tools/PacketCreator.java getKeymap.
func keymap(keys map[int32]KeyBinding) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_KEYMAP)
	w.WriteByteInt(0)
	for k := range int32(mappedKeys) {
		b := keys[k]
		w.WriteByteInt(int(b.Type))
		w.WriteInt(b.Action)
	}
	return w
}

// Port of tools/PacketCreator.java QuickslotMappedInit and
// client/keybind/QuickslotBinding.java encode, where a key is a signed byte.
func quickslots(keys [8]byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_QUICKSLOT_INIT)
	w.WriteBool(keys != defaultQuickslots)
	if keys != defaultQuickslots {
		for _, k := range keys {
			w.WriteInt(int32(int8(k)))
		}
	}
	return w
}

// Port of tools/PacketCreator.java getMacros.
func macros(all [character.MaxSkillMacros]*character.SkillMacro) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MACRO_SYS_DATA_INIT)
	n := 0
	for _, m := range all {
		if m != nil {
			n++
		}
	}
	w.WriteByteInt(n)
	for _, m := range all {
		if m != nil {
			w.WriteMapleString(m.Name)
			w.WriteByteInt(int(m.Shout))
			w.WriteInt(m.Skill1)
			w.WriteInt(m.Skill2)
			w.WriteInt(m.Skill3)
		}
	}
	return w
}

// autoPot tells which potion a pet uses. Port of tools/PacketCreator.java sendAutoHpPot
// and sendAutoMpPot.
func autoPot(op opcodes.SendOpcode, itemID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(op)
	w.WriteInt(itemID)
	return w
}

// Port of tools/PacketCreator.java updateGender.
func gender(g int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_GENDER)
	w.WriteByteInt(int(g))
	return w
}

// Port of tools/PacketCreator.java enableReport.
func enableReport() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CLAIM_STATUS_CHANGED)
	w.WriteByteInt(1)
	return w
}

// Port of tools/PacketCreator.java updateSkill.
func updateSkill(id int32, s character.Skill) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_SKILLS)
	w.WriteByteInt(1)
	w.WriteShort(1)
	w.WriteInt(id)
	w.WriteInt(int32(s.Level))
	w.WriteInt(s.MasterLevel)
	w.WriteLong(fileTime(s.Expiration))
	w.WriteByteInt(4)
	return w
}

// Port of tools/PacketCreator.java updateMount.
func updateMount(characterID int32, m character.Mount, levelUp bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_TAMING_MOB_INFO)
	w.WriteInt(characterID)
	w.WriteInt(m.Level)
	w.WriteInt(m.Exp)
	w.WriteInt(m.Tiredness)
	w.WriteBool(levelUp)
	return w
}

// Port of tools/PacketCreator.java addQuestTimeLimit.
func questTimeLimit(quest int16, ms int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_QUEST_INFO)
	w.WriteByteInt(6)
	w.WriteShort(1)
	w.WriteShort(int(quest))
	w.WriteInt(ms)
	return w
}

// ScriptedNPC is an NPC whose talk comes from the server's scripts.
type ScriptedNPC struct {
	ID   int32
	Name string
}

// Port of tools/PacketCreator.java setNPCScriptable.
func npcScriptable(npcs []ScriptedNPC) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_NPC_SCRIPTABLE)
	w.WriteByteInt(len(npcs))
	for _, n := range npcs {
		w.WriteInt(n.ID)
		w.WriteMapleString(n.Name)
		w.WriteInt(0)         // from
		w.WriteInt(1<<31 - 1) // until
	}
	return w
}

// Port of tools/PacketCreator.java earnTitleMessage.
func titleMessage(text string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SCRIPT_PROGRESS_MESSAGE)
	w.WriteMapleString(text)
	return w
}

// Port of tools/PacketCreator.java sendDueyParcelNotification.
func parcelNotice(quick bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PARCEL)
	w.WriteByteInt(0x1B)
	w.WriteBool(quick)
	return w
}

// Port of net/packet/out/ShowNotesPacket.java.
func showNotes(notes []Note) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MEMO_RESULT)
	w.WriteByteInt(3)
	w.WriteByteInt(len(notes))
	for _, n := range notes {
		w.WriteInt(n.ID)
		w.WriteMapleString(n.From + " ")
		w.WriteMapleString(n.Message)
		w.WriteLong(fileTime(n.SentAt))
		w.WriteByteInt(int(n.Fame))
	}
	return w
}

// Port of tools/packets/WeddingPackets.java OnNotifyWeddingPartnerTransfer.
func partnerMoved(partnerID, mapID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NOTIFY_MARRIED_PARTNER_MAP_TRANSFER)
	w.WriteInt(mapID)
	w.WriteInt(partnerID)
	return w
}

// ---- buddies and family

// Port of tools/PacketCreator.java updateBuddylist.
func buddyList(buddies []*Buddy) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_BUDDYLIST)
	w.WriteByteInt(7)
	w.WriteByteInt(len(buddies))
	for _, b := range buddies {
		w.WriteInt(b.ID)
		writeTerminated(w, b.Name, 13)
		w.WriteByteInt(0)
		w.WriteInt(int32(b.Channel - 1))
		writeTerminated(w, b.Group, 17)
	}
	for range buddies {
		w.WriteInt(0)
	}
	return w
}

// buddyRequest shows who wants to be a buddy. channel is where they are, -1 if offline.
// Port of tools/PacketCreator.java requestBuddylistAdd.
func buddyRequest(r BuddyRequest, channel int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_BUDDYLIST)
	w.WriteByteInt(9)
	w.WriteInt(r.ID)
	w.WriteMapleString(r.Name)
	w.WriteInt(r.ID)
	writeTerminated(w, r.Name, 13)
	w.WriteByteInt(1)
	if channel > 0 {
		w.WriteInt(int32(channel - 1))
	} else {
		w.WriteInt(-1)
	}
	writeTerminated(w, "Default Group", 17)
	w.WriteByteInt(0)
	return w
}

// buddyChannel tells that a buddy came online or, with channel -1, left. channel counts
// from 0. Port of tools/PacketCreator.java updateBuddyChannel.
func buddyChannel(id int32, channel int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_BUDDYLIST)
	w.WriteByteInt(0x14)
	w.WriteInt(id)
	w.WriteByteInt(0)
	w.WriteInt(int32(channel))
	return w
}

// familyEntitlements lists what family reputation buys. The line breaks are for the
// client to make. Port of client/FamilyEntitlement.java.
var familyEntitlements = []struct {
	usageLimit, cost  int32
	name, description string
}{
	{1, 300, "Family Reunion", "[Target] Me\\n[Effect] Teleport directly to the Family member of your choice."},
	{1, 500, "Summon Family", "[Target] 1 Family member\\n[Effect] Summon a Family member of choice to the map you're in."},
	{1, 700, "My Drop Rate 1.5x (15 min)", "[Target] Me\\n[Time] 15 min.\\n[Effect] Monster drop rate will be increased #c1.5x#.\\n*  If the Drop Rate event is in progress, this will be nullified."},
	{1, 800, "My EXP 1.5x (15 min)", "[Target] Me\\n[Time] 15 min.\\n[Effect] EXP earned from hunting will be increased #c1.5x#.\\n* If the EXP event is in progress, this will be nullified."},
	{1, 1000, "Family Bonding (30 min)", "[Target] At least 6 Family members online that are below me in the Pedigree\\n[Time] 30 min.\\n[Effect] Monster drop rate and EXP earned will be increased #c2x#. \\n* If the EXP event is in progress, this will be nullified."},
	{1, 1200, "My Drop Rate 2x (15 min)", "[Target] Me\\n[Time] 15 min.\\n[Effect] Monster drop rate will be increased #c2x#.\\n* If the Drop Rate event is in progress, this will be nullified."},
	{1, 1500, "My EXP 2x (15 min)", "[Target] Me\\n[Time] 15 min.\\n[Effect] EXP earned from hunting will be increased #c2x#.\\n* If the EXP event is in progress, this will be nullified."},
	{1, 2000, "My Drop Rate 2x (30 min)", "[Target] Me\\n[Time] 30 min.\\n[Effect] Monster drop rate will be increased #c2x#.\\n* If the Drop Rate event is in progress, this will be nullified."},
	{1, 2500, "My EXP 2x (30 min)", "[Target] Me\\n[Time] 30 min.\\n[Effect] EXP earned from hunting will be increased #c2x#. \\n* If the EXP event is in progress, this will be nullified."},
	{1, 4000, "My Party Drop Rate 2x (30 min)", "[Target] My party\\n[Time] 30 min.\\n[Effect] Monster drop rate will be increased #c2x#.\\n* If the Drop Rate event is in progress, this will be nullified."},
	{1, 5000, "My Party EXP 2x (30 min)", "[Target] My party\\n[Time] 30 min.\\n[Effect] EXP earned from hunting will be increased #c2x#.\\n* If the EXP event is in progress, this will be nullified."},
}

// Port of tools/PacketCreator.java loadFamily.
func familyPrivileges() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_PRIVILEGE_LIST)
	w.WriteInt(int32(len(familyEntitlements)))
	for i, e := range familyEntitlements {
		kind := 2
		if i <= 1 {
			kind = 1
		}
		w.WriteByteInt(kind)
		w.WriteInt(e.cost)
		w.WriteInt(e.usageLimit)
		w.WriteMapleString(e.name)
		w.WriteMapleString(e.description)
	}
	return w
}

// ---- combat / growth

// Port of tools/PacketCreator.java levelUpMessage.
func levelUpMessage(kind int, level int32, charname string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NOTIFY_LEVELUP)
	w.WriteByteInt(kind)
	w.WriteInt(level)
	w.WriteMapleString(charname)
	return w
}

// Port of tools/PacketCreator.java jobMessage.
func jobMessage(kind int, job int32, charname string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NOTIFY_JOB_CHANGE)
	w.WriteByteInt(kind)
	w.WriteInt(job)
	w.WriteMapleString("> " + charname)
	return w
}

// Port of tools/PacketCreator.java removeSummon.
func removeSummon(ownerID, summonOID int32, animated bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_REMOVE_SPECIAL_MAPOBJECT)
	w.WriteInt(ownerID)
	w.WriteInt(summonOID)
	if animated {
		w.WriteByteInt(4)
	} else {
		w.WriteByteInt(1)
	}
	return w
}

// Port of tools/PacketCreator.java removeMist.
func removeMist(objID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_REMOVE_MIST)
	w.WriteInt(objID)
	return w
}

// Port of tools/PacketCreator.java removeDragon.
func removeDragon(chrID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_REMOVE_DRAGON)
	w.WriteInt(chrID)
	return w
}

// Port of tools/PacketCreator.java removeNPC.
func removeNPC(objID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_REMOVE_NPC)
	w.WriteInt(objID)
	return w
}

// Port of tools/PacketCreator.java showForcedEquip.
func showForcedEquip(team int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FORCED_MAP_EQUIP)
	if team > -1 {
		w.WriteByteInt(int(team))
	}
	return w
}

// Port of tools/PacketCreator.java aranGodlyStats.
func aranGodlyStats() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FORCED_STAT_SET)
	w.WriteBytes([]byte{
		0x1F, 0x0F, 0, 0,
		0xE7, 3, 0xE7, 3,
		0xE7, 3, 0xE7, 3,
		0xFF, 0, 0xE7, 3,
		0xE7, 3, 0x78, 0x8C,
	})
	return w
}

// Port of tools/PacketCreator.java showEventInstructions.
func showEventInstructions() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GMEVENT_INSTRUCTIONS)
	w.WriteByteInt(0)
	return w
}

// ---- script-originated packets (also defined in script/packets.go)

// Port of tools/PacketCreator.java showIntro.
func showIntro(path string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(0x12)
	w.WriteMapleString(path)
	return w
}

// Port of tools/PacketCreator.java environmentChange.
func environmentChange(env string, mode int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_EFFECT)
	w.WriteByteInt(int(mode))
	w.WriteMapleString(env)
	return w
}

// Port of tools/PacketCreator.java showInfo.
func showInfo(path string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(0x17)
	w.WriteMapleString(path)
	w.WriteInt(1)
	return w
}

// Port of tools/PacketCreator.java getShowQuestCompletion.
func showQuestCompletion(questID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_QUEST_CLEAR)
	w.WriteShort(int(questID))
	return w
}

// Port of tools/PacketCreator.java getClock.
func showClock(seconds int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CLOCK)
	w.WriteByteInt(2)
	w.WriteInt(seconds)
	return w
}

// Port of tools/PacketCreator.java dojoWarpUp.
func dojoWarpUp() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DOJO_WARP_UP)
	w.WriteByteInt(0)
	w.WriteByteInt(6)
	return w
}

// Port of tools/PacketCreator.java openUI.
func openUI(ui int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_OPEN_UI)
	w.WriteByteInt(int(ui))
	return w
}

// Port of tools/PacketCreator.java sendHint.
func sendHint(text string, width, height int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_HINT)
	w.WriteMapleString(text)
	w.WriteShort(int(width))
	w.WriteShort(int(height))
	w.WriteByteInt(1)
	return w
}

// Port of tools/PacketCreator.java spawnGuide.
func spawnGuide(spawn bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_GUIDE)
	w.WriteBool(spawn)
	return w
}

// Port of tools/PacketCreator.java talkGuide.
func talkGuide(talk string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_TALK_GUIDE)
	w.WriteByteInt(0)
	w.WriteMapleString(talk)
	w.WriteInt(200)
	w.WriteInt(4000)
	return w
}

// Port of tools/PacketCreator.java guideHint.
func guideHint(hint int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_TALK_GUIDE)
	w.WriteByteInt(1)
	w.WriteInt(hint)
	w.WriteInt(7000)
	return w
}

// Port of tools/PacketCreator.java getEmptyFamilyInfo.
func noFamily() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_INFO_RESULT)
	w.WriteInt(0) // reputation left
	w.WriteInt(0) // total reputation
	w.WriteInt(0) // today's reputation
	w.WriteShort(0)
	w.WriteShort(2) // juniors allowed
	w.WriteShort(0)
	w.WriteInt(0) // leader
	w.WriteMapleString("")
	w.WriteMapleString("")
	w.WriteInt(0)
	return w
}

// ---- on the map

// Port of tools/PacketCreator.java loadExceptionList.
func petExclusions(characterID int32, index int, e PetExclusion) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PET_EXCEPTION_LIST)
	w.WriteInt(characterID)
	w.WriteByteInt(index)
	w.WriteLong(int64(e.PetID))
	w.WriteByteInt(len(e.Items))
	for _, id := range e.Items {
		w.WriteInt(id)
	}
	return w
}

// Port of tools/PacketCreator.java showPet, with remove false.
func showPet(p *Player, index int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_PET)
	w.WriteInt(p.Char.ID)
	w.WriteByteInt(index)
	addPetInfo(w, p, index, true)
	return w
}

// The slots of the rings that give each pet a name tag and a chat balloon.
// Port of tools/PacketCreator.java PET_LABEL_SLOTS and PET_QUOTE_SLOTS.
var (
	petLabelSlots = [3]int16{-121, -131, -139}
	petQuoteSlots = [3]int16{-129, -132, -140}
)

// Port of tools/PacketCreator.java addPetInfo.
func addPetInfo(w *packet.Writer, p *Player, index int, show bool) {
	pet := p.Pets[index]
	worn := p.Char.Inventory(character.InventoryEquipped)
	w.WriteByteInt(1)
	if show {
		w.WriteByteInt(0)
	}
	w.WriteInt(pet.ItemID)
	w.WriteMapleString(pet.Name)
	w.WriteLong(int64(pet.ID))
	w.WritePos(pet.Position)
	w.WriteByteInt(0) // stance
	w.WriteShort(0)   // foothold
	w.WriteBool(worn.Item(petLabelSlots[index]) != nil)
	w.WriteBool(worn.Item(petQuoteSlots[index]) != nil)
}

// Port of tools/PacketCreator.java resetForcedStats.
func resetForcedStats() *packet.Writer { return packet.NewOpcodeWriter(opcodes.Send_FORCED_STAT_RESET) }

// Port of tools/PacketCreator.java spawnDragon, for an Evan's dragon at its feet.
func spawnDragon(p *Player) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_DRAGON)
	w.WriteInt(p.Char.ID)
	w.WriteInt(int32(p.Position.X))
	w.WriteInt(int32(p.Position.Y))
	w.WriteByteInt(0) // stance
	w.WriteShort(int(p.Char.Job))
	return w
}

// Port of tools/PacketCreator.java removePlayerFromMap.
func removePlayer(characterID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_REMOVE_PLAYER_FROM_MAP)
	w.WriteInt(characterID)
	return w
}

// spawnPlayer shows a player to another one: dropping in from above if entering, or else the
// way its last move left it. look is from member.look. There is nothing yet that could give a
// player buffs, a shop, a chalkboard and so on, so they are all written as absent,
// and so is the guild.
// Port of tools/PacketCreator.java spawnPlayerMapObject.
func spawnPlayer(viewer *view, m *member, v *view, look []byte, entering bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_PLAYER)
	w.WriteBytes(look)
	at, stance, foothold := v.position, v.stance, v.foothold
	if entering {
		at.Y -= 42
		stance, foothold = 6, 0
	}
	w.WritePos(at)
	w.WriteByteInt(int(stance))
	w.WriteShort(int(foothold))
	w.WriteBytes(v.looks.rest)
	addMarriageRingLook(w, viewer, m.id, v.looks.ring)
	w.WriteBytes(v.looks.end)
	return w
}

// spawnStart is what spawnPlayer writes up to the position, with these items worn.
func spawnStart(p *Player, worn []*character.Item) []byte {
	c := p.Char
	w := packet.NewWriter()
	w.WriteInt(c.ID)
	w.WriteByteInt(int(c.Level))
	w.WriteMapleString(c.Name)
	w.WriteMapleString("") // guild
	w.WriteZeroBytes(6)
	addForeignBuffs(w)
	w.WriteShort(int(c.Job))
	addCharLook(w, p, worn)
	w.WriteInt(int32(c.Inventory(character.InventoryCash).CountByID(heartShapedChocolate)))
	w.WriteInt(p.misc.itemEffect)
	w.WriteInt(p.shownChair())
	return w.Bytes()
}

// spawnRest is what spawnPlayer writes between the foothold and the marriage ring.
func spawnRest(p *Player) []byte {
	c := p.Char
	w := packet.NewWriter()
	w.WriteByteInt(0)
	for i, pet := range p.Pets {
		if pet != nil {
			addPetInfo(w, p, i, false)
		}
	}
	w.WriteByteInt(0)
	w.WriteInt(c.Mount.Level)
	w.WriteInt(c.Mount.Exp)
	w.WriteInt(c.Mount.Tiredness)
	w.WriteByteInt(0) // shop or minigame
	w.WriteByteInt(0) // chalkboard
	addRingLook(w, p.CrushRings)
	addRingLook(w, p.FriendshipRings)
	return w.Bytes()
}

// spawnEnd is what spawnPlayer writes after the marriage ring.
func spawnEnd(p *Player) []byte {
	w := packet.NewWriter()
	cards := receivedCards(p)
	w.WriteBool(len(cards) > 0)
	if len(cards) > 0 {
		w.WriteInt(int32(len(cards)))
		for _, card := range cards {
			w.WriteInt(card.ID)
		}
	}
	w.WriteBool(false) // berserk
	w.WriteByteInt(0)
	w.WriteByteInt(0) // team
	return w.Bytes()
}

// heartShapedChocolate shows how many a character has. Port of constants/id/ItemId.java.
const heartShapedChocolate = 5110000

// addForeignBuffs writes a player without any buff.
// Port of tools/PacketCreator.java writeForeignBuffs and twoState.
func addForeignBuffs(w *packet.Writer) {
	w.WriteInt(0)
	w.WriteInt(0x01FC0000) // the states that are always written
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteShort(0)
	const state = 4 + 4 + 1 + 4
	w.WriteZeroBytes(state + 2)         // Energy Charge
	w.WriteZeroBytes(state + 2)         // Dash, speed
	w.WriteZeroBytes(state + 2)         // Dash, jump
	w.WriteZeroBytes(state)             // riding
	w.WriteZeroBytes(state + 1 + 4 + 2) // Speed Infusion
	w.WriteZeroBytes(state + 4)         // Homing Beacon
	w.WriteZeroBytes(state + 2)
}

// Port of tools/PacketCreator.java addCharLook, with mega false.
func addCharLook(w *packet.Writer, p *Player, worn []*character.Item) {
	c := p.Char
	w.WriteByteInt(int(c.Gender))
	w.WriteByteInt(int(c.Skin))
	w.WriteInt(c.Face)
	w.WriteBool(true)
	w.WriteInt(c.Hair)
	addCharEquips(w, p, worn)
}

// lookSlots maps a body slot to an item id and keeps the order of insertion.
type lookSlots struct {
	order []int16
	items map[int16]int32
}

func (l *lookSlots) put(slot int16, item int32) {
	if _, ok := l.items[slot]; !ok {
		l.order = append(l.order, slot)
	}
	if l.items == nil {
		l.items = make(map[int16]int32)
	}
	l.items[slot] = item
}

func (l *lookSlots) write(w *packet.Writer) {
	for _, slot := range l.order {
		w.WriteByteInt(int(slot))
		w.WriteInt(l.items[slot])
	}
	w.WriteByteInt(0xFF)
}

// addCharEquips writes the visible ones of the worn items, then the ones that cash items cover.
// Port of tools/PacketCreator.java addCharEquips.
func addCharEquips(w *packet.Writer, p *Player, worn []*character.Item) {
	const cashWeapon = 111
	var shown, covered lookSlots
	for _, it := range worn {
		slot := int16(int8(-it.Position))
		_, taken := shown.items[slot]
		switch {
		case slot < 100 && !taken:
			shown.put(slot, it.ItemID)
		case slot > 100 && slot != cashWeapon:
			slot -= 100
			if under, ok := shown.items[slot]; ok {
				covered.put(slot, under)
			}
			shown.put(slot, it.ItemID)
		case taken:
			covered.put(slot, it.ItemID)
		}
	}
	shown.write(w)
	covered.write(w)
	if it := p.Char.Inventory(character.InventoryEquipped).Item(-cashWeapon); it != nil {
		w.WriteInt(it.ItemID)
	} else {
		w.WriteInt(0)
	}
	for _, pet := range p.Pets {
		if pet != nil {
			w.WriteInt(pet.ItemID)
		} else {
			w.WriteInt(0)
		}
	}
}

// addRingLook writes the first ring that is worn.
// Port of tools/PacketCreator.java addRingLook.
func addRingLook(w *packet.Writer, rings []Ring) {
	for _, r := range rings {
		if r.Worn {
			w.WriteByteInt(1)
			w.WriteLong(int64(r.ID))
			w.WriteLong(int64(r.PartnerRingID))
			w.WriteInt(r.ItemID)
			return
		}
	}
	w.WriteByteInt(0)
}

// addMarriageRingLook writes the worn ring of the character id, or none if it is nil.
// Port of tools/PacketCreator.java addMarriageRingLook.
func addMarriageRingLook(w *packet.Writer, viewer *view, id int32, r *Ring) {
	if r == nil {
		w.WriteByteInt(0)
		return
	}
	w.WriteByteInt(1)
	if viewer.partnerID == id {
		w.WriteInt(0)
		w.WriteInt(0)
	} else {
		w.WriteInt(id)
		w.WriteInt(r.PartnerID)
	}
	w.WriteInt(r.ItemID)
}
