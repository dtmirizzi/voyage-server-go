package login

import (
	"math/rand/v2"
	"net"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Client times are 100 ns steps since 1601. Port of tools/PacketCreator.java
// FT_UT_OFFSET (for a server running in UTC) and DEFAULT_TIME.
const (
	unixEpochAsFileTime = 116444736010800000
	defaultTime         = 150842304000000000
)

// Port of tools/PacketCreator.java getTime, for a real timestamp.
func fileTime(t time.Time) int64 {
	return t.UnixMilli()*10000 + unixEpochAsFileTime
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
func ping() *packet.Writer {
	return packet.NewOpcodeWriter(opcodes.Send_PING)
}

// Port of tools/PacketCreator.java getLoginFailed.
func loginFailed(reason int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_LOGIN_STATUS)
	w.WriteByteInt(reason)
	w.WriteByteInt(0)
	w.WriteInt(0)
	return w
}

// Port of tools/PacketCreator.java getAfterLoginError.
func afterLoginError(reason int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SELECT_CHARACTER_BY_VAC)
	w.WriteShort(reason)
	return w
}

// Port of tools/PacketCreator.java getPermBan and getTempBan, which differ in the time.
func banned(reason int8, until int64) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_LOGIN_STATUS)
	w.WriteByteInt(2)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteByteInt(int(reason))
	w.WriteLong(until)
	return w
}

// authSuccess leaves out the GM flags, which are 0 with USE_ENFORCE_ADMIN_ACCOUNT off:
// the other way to get them, the fly command, needs a channel server.
// Port of tools/PacketCreator.java getAuthSuccess.
func authSuccess(accountID int32, gender int8, accountName string, pinMode, picMode int, admin bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_LOGIN_STATUS)
	w.WriteInt(0)
	w.WriteShort(0)
	w.WriteInt(accountID)
	w.WriteByteInt(int(gender))
	w.WriteBool(admin) // GM account
	if admin {
		w.WriteByteInt(0x80) // admin byte
	} else {
		w.WriteByteInt(0)
	}
	w.WriteByteInt(0) // country code
	w.WriteMapleString(accountName)
	w.WriteByteInt(0)
	w.WriteByteInt(0) // quiet ban
	w.WriteLong(0)    // quiet ban time
	w.WriteLong(0)    // creation time
	w.WriteInt(1)     // no "select the world you want to play in"
	w.WriteByteInt(pinMode)
	w.WriteByteInt(picMode)
	return w
}

// The modes of pinOperation.
const (
	pinAccepted = 0
	pinRegister = 1
	pinInvalid  = 2
	pinRequest  = 4
)

// Port of tools/PacketCreator.java pinOperation.
func pinOperation(mode int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CHECK_PINCODE)
	w.WriteByteInt(mode)
	return w
}

// Port of tools/PacketCreator.java pinRegistered.
func pinRegistered() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_PINCODE)
	w.WriteByteInt(0)
	return w
}

// Port of tools/PacketCreator.java wrongPic.
func wrongPIC() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CHECK_SPW_RESULT)
	w.WriteByteInt(0)
	return w
}

// Port of tools/PacketCreator.java getServerList. A channel's load is 0, as in
// World.capacityStatus.
func serverList(id int, world *World, capacity func(channel int) int) *packet.Writer {
	name := worldNames[id]
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERLIST)
	w.WriteByteInt(id)
	w.WriteMapleString(name)
	w.WriteByteInt(world.Flag)
	w.WriteMapleString(world.EventMessage)
	w.WriteByteInt(100) // rate modifier
	w.WriteByteInt(0)   // event exp
	w.WriteByteInt(100) // rate modifier
	w.WriteByteInt(0)   // drop rate
	w.WriteByteInt(0)
	w.WriteByteInt(world.Channels)
	for ch := 1; ch <= world.Channels; ch++ {
		w.WriteMapleString(name + "-" + strconv.Itoa(ch))
		w.WriteInt(int32(capacity(ch)))
		w.WriteByteInt(1)
		w.WriteByteInt(ch - 1)
		w.WriteBool(false) // adult channel
	}
	w.WriteShort(0)
	return w
}

// Port of tools/PacketCreator.java getEndOfServerList.
func endOfServerList() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERLIST)
	w.WriteByteInt(0xFF)
	return w
}

// Port of tools/PacketCreator.java selectWorld.
func selectWorld(world int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_LAST_CONNECTED_WORLD)
	w.WriteInt(world)
	return w
}

// Port of tools/PacketCreator.java sendRecommended.
func recommendedWorlds(worlds []World) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_RECOMMENDED_WORLD_MESSAGE)
	w.WriteByteInt(len(worlds))
	for id, world := range worlds {
		w.WriteInt(int32(id))
		w.WriteMapleString(world.Recommended)
	}
	return w
}

// Port of tools/PacketCreator.java getServerStatus.
func serverStatus(status int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERSTATUS)
	w.WriteShort(status)
	return w
}

// Port of tools/PacketCreator.java getServerIP.
func serverIP(ip net.IP, port int, characterID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SERVER_IP)
	w.WriteShort(0)
	w.WriteBytes(ip)
	w.WriteShort(port)
	w.WriteInt(characterID)
	w.WriteZeroBytes(5)
	return w
}

// Port of tools/PacketCreator.java getRelogResponse.
func relogResponse() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_RELOG_RESPONSE)
	w.WriteByteInt(1)
	return w
}

// Port of tools/PacketCreator.java getCharList.
func charList(chars []database.Character, picMode int, slots int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CHARLIST)
	w.WriteByteInt(0) // status
	w.WriteByteInt(len(chars))
	for i := range chars {
		addCharEntry(w, &chars[i], false)
	}
	w.WriteByteInt(picMode)
	w.WriteInt(int32(slots))
	return w
}

// Port of tools/PacketCreator.java addCharEntry.
func addCharEntry(w *packet.Writer, c *database.Character, viewAll bool) {
	addCharStats(w, c)
	addCharLook(w, c)
	if !viewAll {
		w.WriteBool(c.FamilyID > 0)
	}
	niche := c.Job / 100 % 10 // client/Job.java getJobNiche
	if c.GM > 1 || niche == 8 || niche == 9 {
		w.WriteByteInt(0) // no ranking
		return
	}
	w.WriteByteInt(1)
	w.WriteInt(c.Rank)
	w.WriteInt(c.RankMove)
	w.WriteInt(c.JobRank)
	w.WriteInt(c.JobRankMove)
}

// maxShownHPMP is the most HP or MP the client is told of.
// Port of client/AbstractCharacterObject.java setMaxHp and setMaxMp.
const maxShownHPMP = 30000

// Port of tools/PacketCreator.java addCharStats. Pets are always 0: at login the Java
// server loads worn items only, and a pet isn't one.
func addCharStats(w *packet.Writer, c *database.Character) {
	w.WriteInt(c.ID)
	w.WriteASCIIString(c.Name)
	w.WriteZeroBytes(max(0, 13-len([]rune(c.Name))))
	w.WriteByteInt(c.Gender)
	w.WriteByteInt(c.SkinColor)
	w.WriteInt(c.Face)
	w.WriteInt(c.Hair)
	for range 3 {
		w.WriteLong(0) // pet
	}
	w.WriteByteInt(c.Level)
	w.WriteShort(c.Job)
	w.WriteShort(c.Str)
	w.WriteShort(c.Dex)
	w.WriteShort(c.Int)
	w.WriteShort(c.Luk)
	w.WriteShort(c.HP)
	w.WriteShort(min(maxShownHPMP, c.MaxHP))
	w.WriteShort(c.MP)
	w.WriteShort(min(maxShownHPMP, c.MaxMP))
	w.WriteShort(c.AP)
	if character.Job(c.Job).HasSPTable() {
		addSPTable(w, c.SP)
	} else {
		w.WriteShort(c.SP[0])
	}
	w.WriteInt(c.Exp)
	w.WriteShort(c.Fame)
	w.WriteInt(c.GachaExp)
	w.WriteInt(c.Map)
	w.WriteByteInt(c.SpawnPoint)
	w.WriteInt(0)
}

// Port of tools/PacketCreator.java addRemainingSkillInfo.
func addSPTable(w *packet.Writer, sp []int) {
	books := 0
	for _, n := range sp {
		if n > 0 {
			books++
		}
	}
	w.WriteByteInt(books)
	for i, n := range sp {
		if n > 0 {
			w.WriteByteInt(i + 1)
			w.WriteByteInt(n)
		}
	}
}

// Port of tools/PacketCreator.java addCharLook (mega false).
func addCharLook(w *packet.Writer, c *database.Character) {
	w.WriteByteInt(c.Gender)
	w.WriteByteInt(c.SkinColor)
	w.WriteInt(c.Face)
	w.WriteBool(true)
	w.WriteInt(c.Hair)
	addCharEquips(w, c.Equips)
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

// addCharEquips writes the visible items, then the ones that cash items cover.
//
// Java first drops items the character no longer meets the requirements of
// (ItemInformationProvider.canWearEquipment). That needs the item data of phase 5, so
// until then such an item still shows here.
//
// Port of tools/PacketCreator.java addCharEquips.
func addCharEquips(w *packet.Writer, equips []database.Equip) {
	const cashWeapon = 111
	var shown, covered lookSlots
	var cashWeaponID int32
	for _, e := range equips {
		if e.Position == -cashWeapon {
			cashWeaponID = e.ItemID
		}
		slot := int16(int8(-e.Position))
		_, taken := shown.items[slot]
		switch {
		case slot < 100 && !taken:
			shown.put(slot, e.ItemID)
		case slot > 100 && slot != cashWeapon:
			slot -= 100
			if under, ok := shown.items[slot]; ok {
				covered.put(slot, under)
			}
			shown.put(slot, e.ItemID)
		case taken:
			covered.put(slot, e.ItemID)
		}
	}
	shown.write(w)
	covered.write(w)
	w.WriteInt(cashWeaponID)
	for range 3 {
		w.WriteInt(0) // pet
	}
}

// Port of tools/PacketCreator.java showAllCharacter.
func viewAllCount(worlds, chars int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_VIEW_ALL_CHAR)
	if chars > 0 {
		w.WriteByteInt(1)
	} else {
		w.WriteByteInt(5) // cannot find any
	}
	w.WriteInt(int32(worlds))
	w.WriteInt(int32(chars))
	return w
}

// Port of tools/PacketCreator.java showAllCharacterInfo.
func viewAllWorld(world int, chars []database.Character, usePIC bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_VIEW_ALL_CHAR)
	w.WriteByteInt(0)
	w.WriteByteInt(world)
	w.WriteByteInt(len(chars))
	for i := range chars {
		addCharEntry(w, &chars[i], true)
	}
	if usePIC {
		w.WriteByteInt(1)
	} else {
		w.WriteByteInt(2)
	}
	return w
}

// Port of tools/PacketCreator.java deleteCharResponse.
func deleteCharResponse(characterID int32, result int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DELETE_CHAR_RESPONSE)
	w.WriteInt(characterID)
	w.WriteByteInt(result)
	return w
}

// zeroTime is tools/PacketCreator.java ZERO_TIME, what getTime(-2) gives.
const zeroTime = 94354848000000000

// Port of tools/PacketCreator.java sendGuestTOS.
func guestTOS() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUEST_ID_LOGIN)
	w.WriteShort(0x100)
	w.WriteInt(rand.Int32N(999999))
	w.WriteZeroBytes(3)
	w.WriteMapleString("")
	w.WriteZeroBytes(2)
	w.WriteLong(zeroTime)
	w.WriteLong(fileTime(time.Now()))
	w.WriteInt(0)
	w.WriteMapleString("http://maplesolaxia.com")
	return w
}
