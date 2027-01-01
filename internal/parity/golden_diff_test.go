package parity

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

const (
	javaLoginAddr = "127.0.0.1:8484"

	// Ereve (130000000) is the Cygnus home town and hosts Shinsoo (NPC 1101001),
	// whose script (scripts/npc/1101001.js) exercises Java.type + cm.sendOk.
	cygnusMapID int32 = 130000000
	cygnusNPCID int32 = 1101001

	// Kiridu's Field (130010220) hosts Kiridu (NPC 1102002, pure cm.sendOk script).
	cygnusKiriduMapID int32 = 130010220
	cygnusKiriduNPCID int32 = 1102002

	// Empress' Road: Training Forest II (130010100) spawns 24 Cygnus mobs (0 NPCs).
	cygnusTrainingMapID int32 = 130010100
)

// byteRange marks a half-open volatile byte range [Start, End) inside a packet
// payload (excluding the 2-byte opcode) that legitimately varies between runs
// (e.g. account/character IDs, RNG seeds, timestamps, dynamic OIDs, ephemeral ports).
type byteRange struct {
	Start int
	End   int
	Field string
}

// packetMaskFn computes the volatile byte ranges for one packet payload.
// Each entry is derived directly from tools/PacketCreator.java and the Go
// login/channel packet builders so every non-volatile byte is compared verbatim.
type packetMaskFn func(payload []byte) []byteRange

// maskKey identifies a directional packet opcode in the offset table.
type maskKey struct {
	Dir    testclient.Direction
	Opcode uint16
}

// volatileMaskTable maps (direction, opcode) to its volatile-field offset table.
var volatileMaskTable = map[maskKey]packetMaskFn{
	// C->S LOGIN_PASSWORD (0x0001): string username, string password, 6 zero, 4 hwid, 4 zero.
	// Throwaway account names differ (same length, different random suffix).
	{testclient.DirClientToServer, uint16(opcodes.Recv_LOGIN_PASSWORD)}: func(p []byte) []byteRange {
		if len(p) < 2 {
			return nil
		}
		n := int(uint16(p[0]) | uint16(p[1])<<8)
		return []byteRange{{Start: 2, End: 2 + n, Field: "username"}}
	},

	// S->C LOGIN_STATUS (0x0000) — PacketCreator.getAuthSuccess:
	//   [0:6]   result(1), regStatus(1), zero(4)
	//   [6:10]  accountID (int32)                <-- volatile
	//   [10:14] gender(1), gm(1), admin(1), country(1)
	//   [14:16] nameLen(2)
	//   [16:16+nameLen] accountName              <-- volatile
	//   [+0:+10] byte(0), quietBan(1), quietBanTime(8)
	//   [+10:+18] creationTime (int64 FILETIME)  <-- volatile
	//   [+18:+24] worldSelectHint(4), pinMode(1), picMode(1)
	{testclient.DirServerToClient, uint16(opcodes.Send_LOGIN_STATUS)}: func(p []byte) []byteRange {
		if len(p) < 16 || p[0] != 0 {
			return nil
		}
		nameLen := int(uint16(p[14]) | uint16(p[15])<<8)
		createdStart := 16 + nameLen + 10
		return []byteRange{
			{Start: 6, End: 10, Field: "account_id"},
			{Start: 16, End: 16 + nameLen, Field: "account_name"},
			{Start: createdStart, End: createdStart + 8, Field: "creation_time"},
		}
	},

	// S->C SERVERLIST (0x000A) — PacketCreator.getServerList:
	// Channel loads (int32) vary if other players are online on the live Java server.
	{testclient.DirServerToClient, uint16(opcodes.Send_SERVERLIST)}: maskServerListLoads,

	// S->C CHARLIST (0x000B) — PacketCreator.getCharList + addCharEntry:
	//   [0] status, [1] count, then per char:
	//   [+0:+4]  charID (int32)                  <-- volatile
	//   [+4:+17] name (13-byte NUL-padded)       <-- volatile
	{testclient.DirServerToClient, uint16(opcodes.Send_CHARLIST)}: func(p []byte) []byteRange {
		if len(p) < 19 || p[0] != 0 || p[1] == 0 {
			return nil
		}
		return []byteRange{
			{Start: 2, End: 6, Field: "char_id"},
			{Start: 6, End: 19, Field: "char_name"},
		}
	},

	// C->S CHAR_SELECT (0x0013) — CharSelectedHandler:
	//   [0:4] charID (int32)                     <-- volatile
	{testclient.DirClientToServer, uint16(opcodes.Recv_CHAR_SELECT)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "char_id"},
	),

	// S->C SERVER_IP (0x000C) — PacketCreator.getServerIP:
	//   [0:2]  errorCode
	//   [2:6]  ipv4
	//   [6:8]  port (uint16: 7575 on Java, ephemeral on in-process Go) <-- volatile
	//   [8:12] charID (int32)                    <-- volatile
	//   [12:17] trailing zeroes
	{testclient.DirServerToClient, uint16(opcodes.Send_SERVER_IP)}: staticMask(
		byteRange{Start: 6, End: 8, Field: "channel_port"},
		byteRange{Start: 8, End: 12, Field: "char_id"},
	),

	// C->S PLAYER_LOGGEDIN (0x0014) — PlayerLoggedinHandler:
	//   [0:4] charID (int32)                     <-- volatile
	{testclient.DirClientToServer, uint16(opcodes.Recv_PLAYER_LOGGEDIN)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "char_id"},
	),

	// S->C SET_FIELD (0x007D) — PacketCreator.getCharInfo / server/channel/packets.go:charInfo:
	//   [0:4]   channel-1 (int32)
	//   [4:5]   1 (byte)
	//   [5:6]   1 (byte)
	//   [6:8]   0 (short)
	//   [8:20]  3× random damage-calc seeds (int32) <-- volatile
	//   [20:28] -1 (int64)
	//   [28:29] 0 (byte)
	//   [29:33] charID (int32)                      <-- volatile
	//   [33:46] name (13-byte NUL-padded ASCII)     <-- volatile
	//   [len-8:len] server FILETIME (int64)         <-- volatile
	{testclient.DirServerToClient, uint16(opcodes.Send_SET_FIELD)}: func(p []byte) []byteRange {
		if len(p) < 54 {
			return nil
		}
		return []byteRange{
			{Start: 8, End: 20, Field: "rng_seeds"},
			{Start: 29, End: 33, Field: "char_id"},
			{Start: 33, End: 46, Field: "char_name"},
			{Start: len(p) - 8, End: len(p), Field: "server_time"},
		}
	},

	// S->C SPAWN_NPC (0x0101) — PacketCreator.spawnNPC:
	//   [0:4] oid (int32)                        <-- volatile
	//   [4:8] npcID, [8:10] x, [10:12] cy, [12] f, [13:15] fh, [15:17] rx0, [17:19] rx1, [19] minimap
	{testclient.DirServerToClient, uint16(opcodes.Send_SPAWN_NPC)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "npc_oid"},
	),

	// S->C SPAWN_NPC_REQUEST_CONTROLLER (0x0103) — PacketCreator.spawnNPCRequestController:
	//   [0]   miniMap/control byte
	//   [1:5] oid (int32)                        <-- volatile
	{testclient.DirServerToClient, uint16(opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER)}: staticMask(
		byteRange{Start: 1, End: 5, Field: "npc_oid"},
	),

	// S->C SPAWN_MONSTER (0x00EC) — PacketCreator.spawnMonsterInternal:
	//   [0:4]   oid (int32)                      <-- volatile
	//   [4]     control byte
	//   [5:9]   mobID (int32)
	//   [9:25]  status mask (16 bytes)
	//   [25:29] x(2), y(2)                       <-- volatile life position
	//   [29]    stance                           <-- volatile life stance
	//   [30:32] fh(2)                            <-- volatile foothold
	{testclient.DirServerToClient, uint16(opcodes.Send_SPAWN_MONSTER)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "mob_oid"},
		byteRange{Start: 25, End: 32, Field: "mob_pos_stance_fh"},
	),

	// S->C SPAWN_MONSTER_CONTROL (0x00EE): same as SPAWN_MONSTER shifted by +1 leading control byte.
	{testclient.DirServerToClient, uint16(opcodes.Send_SPAWN_MONSTER_CONTROL)}: staticMask(
		byteRange{Start: 1, End: 5, Field: "mob_oid"},
		byteRange{Start: 26, End: 33, Field: "mob_pos_stance_fh"},
	),

	// S->C CHATTEXT (0x00A2) — PacketCreator.getChatText:
	//   [0:4] charID (int32)                     <-- volatile
	{testclient.DirServerToClient, uint16(opcodes.Send_CHATTEXT)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "char_id"},
	),

	// S->C SHOW_MONSTER_HP (0x00FA) — PacketCreator.showMonsterHP:
	//   [0:4] mobOID (int32)                     <-- volatile
	//   [4:5] hpPercent (byte; volatile on persistent live Java map if mob was previously hit)
	{testclient.DirServerToClient, uint16(opcodes.Send_SHOW_MONSTER_HP)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "mob_oid"},
		byteRange{Start: 4, End: 5, Field: "mob_hp_pct"},
	),

	// S->C KILL_MONSTER (0x00ED) — PacketCreator.killMonster:
	//   [0:4] mobOID (int32)                     <-- volatile
	{testclient.DirServerToClient, uint16(opcodes.Send_KILL_MONSTER)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "mob_oid"},
	),

	// C->S CLOSE_RANGE_ATTACK (0x002C):
	//   Target mob OIDs + positions + attacker position vary when hitting a dynamic mob.
	{testclient.DirClientToServer, uint16(opcodes.Recv_CLOSE_RANGE_ATTACK)}: func(p []byte) []byteRange {
		if len(p) < 27 {
			return nil
		}
		reached := int(p[1] >> 4)
		lines := int(p[1] & 0x0F)
		if reached == 0 {
			return nil
		}
		var ranges []byteRange
		off := 23
		stride := 4 + 4 + 4 + 4 + 2 + lines*4 + 4
		for i := range reached {
			if off+16 > len(p) {
				break
			}
			ranges = append(ranges,
				byteRange{Start: off, End: off + 4, Field: fmt.Sprintf("target_oid_%d", i)},
				byteRange{Start: off + 8, End: off + 16, Field: fmt.Sprintf("target_pos_%d", i)},
			)
			off += stride
		}
		if off+4 <= len(p) {
			ranges = append(ranges, byteRange{Start: off, End: off + 4, Field: "attacker_pos"})
		}
		return ranges
	},

	// C->S NPC_TALK (0x003A) — NPCTalkHandler:
	//   [0:4] npcOID (int32)                     <-- volatile
	{testclient.DirClientToServer, uint16(opcodes.Recv_NPC_TALK)}: staticMask(
		byteRange{Start: 0, End: 4, Field: "npc_oid"},
	),

	// C->S PARTY_OPERATION (0x007C) — volatile: invited name string, partyID on join, target charID on expel
	{testclient.DirClientToServer, uint16(opcodes.Recv_PARTY_OPERATION)}: func(p []byte) []byteRange {
		if len(p) < 1 {
			return nil
		}
		sub := p[0]
		switch sub {
		case 4: // invite: name string at [1:]
			if len(p) < 3 {
				return nil
			}
			n := int(uint16(p[1]) | uint16(p[2])<<8)
			return []byteRange{{Start: 1, End: 3 + n, Field: "invited_name"}}
		case 3: // join: partyID at [1:5]
			return []byteRange{{Start: 1, End: 5, Field: "party_id"}}
		case 5: // expel: charID at [1:5]
			return []byteRange{{Start: 1, End: 5, Field: "target_char_id"}}
		case 6: // change leader: charID at [1:5]
			return []byteRange{{Start: 1, End: 5, Field: "new_leader_id"}}
		}
		return nil
	},

	// S->C PARTY_OPERATION (0x003E) — volatile: partyID, charID, name strings
	{testclient.DirServerToClient, uint16(opcodes.Send_PARTY_OPERATION)}: func(p []byte) []byteRange {
		if len(p) < 1 {
			return nil
		}
		sub := p[0]
		switch sub {
		case 4: // invite received: [1:5] partyID, [5:] fromName (maple string)
			if len(p) < 7 {
				return nil
			}
			n := int(uint16(p[5]) | uint16(p[6])<<8)
			return []byteRange{
				{Start: 1, End: 5, Field: "party_id"},
				{Start: 5, End: 7 + n, Field: "from_name"},
			}
		case 8: // party created: [1:5] partyID, then 4 noMaps, 2 shorts
			return []byteRange{{Start: 1, End: 5, Field: "party_id"}}
		case 12: // disband/expel/leave: [1:5] partyID, [5:9] targetID, rest
			return []byteRange{
				{Start: 1, End: 5, Field: "party_id"},
				{Start: 5, End: 9, Field: "target_id"},
			}
		case 15: // join: [1:5] partyID, [5:] name + 6-slot status block
			if len(p) < 7 {
				return nil
			}
			n := int(uint16(p[5]) | uint16(p[6])<<8)
			off := 7 + n
			var ranges []byteRange
			ranges = append(ranges, byteRange{Start: 1, End: 5, Field: "party_id"})
			ranges = append(ranges, byteRange{Start: 5, End: 7 + n, Field: "member_name"})
			for range 6 {
				if off+4 > len(p) {
					break
				}
				ranges = append(ranges, byteRange{Start: off, End: off + 4, Field: "member_id"})
				off += 4
			}
			for range 6 {
				end := min(off+13, len(p))
				ranges = append(ranges, byteRange{Start: off, End: end, Field: "member_name_padded"})
				off += 13
			}
			return ranges
		case 0x1B: // change leader: [1:5] newLeaderID
			return []byteRange{{Start: 1, End: 5, Field: "new_leader_id"}}
		case 0x16, 0x17, 0x19, 0x15: // status messages: [1:] name string
			if len(p) > 2 {
				n := int(uint16(p[1]) | uint16(p[2])<<8)
				return []byteRange{{Start: 1, End: 3 + n, Field: "name"}}
			}
			return nil
		}
		return nil
	},

	// S->C STORAGE (0x0135) — volatile: meso amount, item slots
	{testclient.DirServerToClient, uint16(opcodes.Send_STORAGE)}: func(p []byte) []byteRange {
		// Mask everything — storage state depends on previous deposits.
		return []byteRange{{Start: 0, End: len(p), Field: "storage_data"}}
	},

	// C->S STORAGE (0x003E) — volatile: item positions, quantities
	{testclient.DirClientToServer, uint16(opcodes.Recv_STORAGE)}: func(p []byte) []byteRange {
		return []byteRange{{Start: 0, End: len(p), Field: "storage_request"}}
	},

	// S->C CONFIRM_SHOP_TRANSACTION (0x0132) — volatile: mesos after transaction
	{testclient.DirServerToClient, uint16(opcodes.Send_CONFIRM_SHOP_TRANSACTION)}: func(p []byte) []byteRange {
		if len(p) >= 4 {
			return []byteRange{{Start: 0, End: 4, Field: "mesos_after"}}
		}
		return nil
	},

	// C->S NPC_SHOP (0x003D) — volatile: item slot, quantity
	{testclient.DirClientToServer, uint16(opcodes.Recv_NPC_SHOP)}: func(p []byte) []byteRange {
		if len(p) < 1 {
			return nil
		}
		// Sub-opcode 0=buy: [1:5] itemID, [5:7] quantity
		// Sub-opcode 1=sell: [1:5] itemID, [5:7] position, [7:9] quantity
		// Quantities and item positions can vary. Mask everything after sub-opcode.
		return []byteRange{{Start: 1, End: len(p), Field: "shop_request_details"}}
	},
}

func staticMask(ranges ...byteRange) packetMaskFn {
	return func([]byte) []byteRange { return ranges }
}

func maskServerListLoads(p []byte) (ranges []byteRange) {
	if len(p) == 0 || p[0] == 0xFF {
		return nil
	}
	var err error
	defer packet.Recover(&err)
	r := packet.NewReader(p)
	_ = r.ReadUnsignedByte()         // world id
	_ = r.ReadLengthPrefixedString() // world name
	_ = r.ReadUnsignedByte()         // flag
	_ = r.ReadLengthPrefixedString() // event message
	r.Skip(5)                        // exp/drop/blockCreate
	chCount := int(r.ReadUnsignedByte())
	for range chCount {
		_ = r.ReadLengthPrefixedString() // channel name
		pos := r.Position()
		_ = r.ReadInt() // load
		ranges = append(ranges, byteRange{Start: pos, End: pos + 4, Field: "channel_load"})
		r.Skip(3) // worldByte, chID, adult
	}
	return ranges
}

// applyMask returns a copy of payload with every volatile range replaced by 0x00.
func applyMask(dir testclient.Direction, op uint16, payload []byte) ([]byte, []byteRange) {
	out := slices.Clone(payload)
	fn, ok := volatileMaskTable[maskKey{Dir: dir, Opcode: op}]
	if !ok {
		return out, nil
	}
	ranges := fn(payload)
	for _, rg := range ranges {
		lo := max(rg.Start, 0)
		hi := min(rg.End, len(out))
		for i := lo; i < hi; i++ {
			out[i] = 0x00
		}
	}
	return out, ranges
}

// recordedPacket captures one wire exchange tagged with its scripted phase.
type recordedPacket struct {
	Phase      string
	Direction  testclient.Direction
	Opcode     uint16
	OpcodeName string
	Payload    []byte
}

type phaseRecorder struct {
	mu      sync.Mutex
	phase   string
	selfID  int32
	packets []recordedPacket
}

func (r *phaseRecorder) setPhase(phase string) {
	r.mu.Lock()
	r.phase = phase
	r.mu.Unlock()
}

// isAmbientOtherPlayerPacket filters out unsolicited live-server map traffic
// caused by other players or pre-existing ground drops sharing the same live map.
func (r *phaseRecorder) isAmbientOtherPlayerPacket(ev testclient.PacketEvent) bool {
	if ev.Direction != testclient.DirServerToClient {
		return false
	}
	switch opcodes.SendOpcode(ev.Opcode) {
	case opcodes.Send_SPAWN_PLAYER,
		opcodes.Send_REMOVE_PLAYER_FROM_MAP,
		opcodes.Send_MOVE_PLAYER,
		opcodes.Send_CLOSE_RANGE_ATTACK,
		opcodes.Send_RANGED_ATTACK,
		opcodes.Send_MAGIC_ATTACK,
		opcodes.Send_DROP_ITEM_FROM_MAPOBJECT,
		opcodes.Send_REMOVE_ITEM_FROM_MAP:
		return true
	case opcodes.Send_CHATTEXT:
		if r.selfID != 0 && len(ev.Payload) >= 4 {
			msg, err := testclient.ParseChatText(ev.Payload)
			if err == nil && msg.CharID != r.selfID {
				return true
			}
		}
	}
	return false
}

func (r *phaseRecorder) observer() testclient.Observer {
	return func(ev testclient.PacketEvent) {
		// Ignore background keepalive pings/pongs so diffing stays deterministic.
		if (ev.Direction == testclient.DirServerToClient && opcodes.SendOpcode(ev.Opcode) == opcodes.Send_PING) ||
			(ev.Direction == testclient.DirClientToServer && opcodes.RecvOpcode(ev.Opcode) == opcodes.Recv_PONG) {
			return
		}
		if r.isAmbientOtherPlayerPacket(ev) {
			return
		}
		r.mu.Lock()
		r.packets = append(r.packets, recordedPacket{
			Phase:      r.phase,
			Direction:  ev.Direction,
			Opcode:     ev.Opcode,
			OpcodeName: ev.OpcodeName,
			Payload:    slices.Clone(ev.Payload),
		})
		r.mu.Unlock()
	}
}

func (r *phaseRecorder) byPhase(phase string) []recordedPacket {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []recordedPacket
	for _, p := range r.packets {
		if p.Phase == phase {
			out = append(out, p)
		}
	}
	return out
}

// divergence describes one opcode-sequence or masked-payload mismatch between Java and Go.
type divergence struct {
	Phase   string
	Kind    string // "hello", "opcode_sequence", "payload_bytes"
	Detail  string
	Opcode  string
	JavaHex string
	GoHex   string
}

func (d divergence) key() string {
	if d.Opcode != "" {
		return d.Phase + ":" + d.Kind + ":" + d.Opcode
	}
	return d.Phase + ":" + d.Kind
}

func (d divergence) String() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[%s/%s] %s", d.Phase, d.Kind, d.Detail)
	if d.JavaHex != "" || d.GoHex != "" {
		fmt.Fprintf(&sb, "\n  Java: %s\n  Go:   %s", d.JavaHex, d.GoHex)
	}
	return sb.String()
}

// diffPhase compares the recorded packet stream for a single phase between Java
// (reference) and Go (implementation). When GOLDEN_STRICT is not set, SPAWN_MONSTER
// and SPAWN_MONSTER_CONTROL packets are sorted by mob ID so that a live respawn
// timer difference does not produce false divergences.
func diffPhase(phase string, javaPkts, goPkts []recordedPacket) []divergence {
	var divs []divergence

	// Normalize spawn packets (unless GOLDEN_STRICT) so a count difference from
	// a mob on respawn timer doesn't misalign the rest of the sequence.
	jNorm := normalizeMobSpawns(javaPkts)
	gNorm := normalizeMobSpawns(goPkts)

	// 1. Compare opcode sequence per direction.
	for _, dir := range []testclient.Direction{testclient.DirClientToServer, testclient.DirServerToClient} {
		jSeq := filterDir(jNorm, dir)
		gSeq := filterDir(gNorm, dir)
		if strictMode() {
			if !sameOpcodeSeq(jSeq, gSeq) {
				divs = append(divs, divergence{
					Phase:  phase,
					Kind:   "opcode_sequence_" + string(dir),
					Detail: fmt.Sprintf("Java=%v vs Go=%v", opcodeNames(jSeq), opcodeNames(gSeq)),
				})
			}
		} else {
			// Filter out spawn packets for the opcode sequence comparison, then
			// compare them separately as a multiset by mob ID.
			jNonSpawn := filterNonSpawn(jSeq)
			gNonSpawn := filterNonSpawn(gSeq)
			if !sameOpcodeSeq(jNonSpawn, gNonSpawn) {
				divs = append(divs, divergence{
					Phase: phase,
					Kind:  "opcode_sequence_" + string(dir),
					Detail: fmt.Sprintf("Java=%v vs Go=%v (non-spawn)",
						opcodeNames(jNonSpawn), opcodeNames(gNonSpawn)),
				})
			}
		}
	}

	// 2. Compare masked payload bytes for packets matched by (direction, opcode, occurrence).
	// For SPAWN_MONSTER family, match by mob ID instead of position so a count
	// difference from a live respawn timer does not produce false divergences.
	jGrouped := groupByDirOp(jNorm)
	gGrouped := groupByDirOp(gNorm)
	seen := make(map[maskKey]bool)
	for _, p := range jNorm {
		k := maskKey{Dir: p.Direction, Opcode: p.Opcode}
		if seen[k] {
			continue
		}
		seen[k] = true
		jList := jGrouped[k]
		gList := gGrouped[k]

		if isMobSpawnOpcode(k.Opcode) && !strictMode() {
			// Compare spawn packets by matching mob IDs.
			divs = append(divs, compareSpawnPayloadsByMobID(phase, k, jList, gList)...)
		} else {
			// Standard positional comparison for non-spawn or strict mode.
			n := min(len(jList), len(gList))
			for i := range n {
				jMasked, _ := applyMask(k.Dir, k.Opcode, jList[i].Payload)
				gMasked, _ := applyMask(k.Dir, k.Opcode, gList[i].Payload)
				if !bytes.Equal(jMasked, gMasked) {
					off := firstDiffOffset(jMasked, gMasked)
					divs = append(divs, divergence{
						Phase:  phase,
						Kind:   "payload_bytes",
						Opcode: fmt.Sprintf("%s:%s#%d", k.Dir, jList[i].OpcodeName, i),
						Detail: fmt.Sprintf("len(Java)=%d len(Go)=%d first diff at byte %d",
							len(jMasked), len(gMasked), off),
						JavaHex: hexWindow(jMasked, off),
						GoHex:   hexWindow(gMasked, off),
					})
				}
			}
		}
	}
	return divs
}

func filterDir(pkts []recordedPacket, dir testclient.Direction) []recordedPacket {
	var out []recordedPacket
	for _, p := range pkts {
		if p.Direction == dir {
			out = append(out, p)
		}
	}
	return out
}

func sameOpcodeSeq(a, b []recordedPacket) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Opcode != b[i].Opcode {
			return false
		}
	}
	return true
}

func opcodeNames(pkts []recordedPacket) []string {
	out := make([]string, len(pkts))
	for i, p := range pkts {
		out[i] = p.OpcodeName
	}
	return out
}

func groupByDirOp(pkts []recordedPacket) map[maskKey][]recordedPacket {
	m := make(map[maskKey][]recordedPacket)
	for _, p := range pkts {
		k := maskKey{Dir: p.Direction, Opcode: p.Opcode}
		m[k] = append(m[k], p)
	}
	return m
}

func firstDiffOffset(a, b []byte) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func hexWindow(b []byte, center int) string {
	if len(b) <= 64 {
		return hex.EncodeToString(b)
	}
	lo := max(center-16, 0)
	hi := min(center+32, len(b))
	return fmt.Sprintf("[bytes %d..%d of %d] %s", lo, hi, len(b), hex.EncodeToString(b[lo:hi]))
}

// --- Session runner (identical script against Java and Go) ---

type sessionRun struct {
	loginHello   testclient.Hello
	channelHello testclient.Hello
	recorder     *phaseRecorder
}

// --- Throwaway MySQL account lifecycle ---

type throwawayAccount struct {
	accountID int32
	charID    int32
	name      string
	password  string
}

func openRawDB(ctx context.Context, dsn string) (*sql.DB, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(4)
	pool.SetMaxIdleConns(2)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, err
	}
	return pool, nil
}

// createThrowawayAccount inserts a throwaway account + character with an exact
// 8-character name ("gd" + tag + 5 hex chars) so string-length offsets align
// byte-for-byte between Java and Go runs.
func createThrowawayAccount(ctx context.Context, db *sql.DB, tag byte, mapID int32) (throwawayAccount, func(), error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return throwawayAccount{}, nil, err
	}
	name := fmt.Sprintf("gd%c%s", tag, hex.EncodeToString(b[:])[:5])
	password := "gdpass123"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return throwawayAccount{}, nil, err
	}

	res, err := db.ExecContext(ctx,
		"INSERT INTO accounts (name, password, gender, tos, loggedin, birthday, tempban) VALUES (?, ?, 0, 1, 0, '2005-05-11', '2005-05-11 00:00:00')",
		name, string(hash))
	if err != nil {
		return throwawayAccount{}, nil, fmt.Errorf("insert account: %w", err)
	}
	accID64, err := res.LastInsertId()
	if err != nil || accID64 <= 0 {
		return throwawayAccount{}, nil, fmt.Errorf("account id: %d, %w", accID64, err)
	}
	accID := int32(accID64)

	c := character.NewDefault(accID)
	c.Name = name
	c.MapID = mapID
	c.SpawnPoint = 0
	query, args := character.InsertCharacterSQL(c)
	res, err = db.ExecContext(ctx, query, args...)
	if err != nil {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
		return throwawayAccount{}, nil, fmt.Errorf("insert character: %w", err)
	}
	charID64, err := res.LastInsertId()
	if err != nil || charID64 <= 0 {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
		return throwawayAccount{}, nil, fmt.Errorf("character id: %d, %w", charID64, err)
	}
	charID := int32(charID64)

	cleanup := func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Clean child tables first, then character and account.
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM inventoryequipment WHERE inventoryitemid IN (SELECT inventoryitemid FROM inventoryitems WHERE characterid = ?)", charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM inventoryitems WHERE characterid = ?", charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM keymap WHERE characterid = ?", charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM skills WHERE characterid = ?", charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM queststatusmobs WHERE queststatusid IN (SELECT queststatusid FROM queststatus WHERE characterid = ?)", charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM queststatus WHERE characterid = ?", charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM trocklocations WHERE characterid = ?", charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM buddies WHERE characterid = ? OR buddyid = ?", charID, charID)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM characters WHERE id = ? AND name = ?", charID, name)
		_, _ = db.ExecContext(cleanCtx, "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
	}

	return throwawayAccount{
		accountID: accID,
		charID:    charID,
		name:      name,
		password:  password,
	}, cleanup, nil
}

func waitLoggedOut(ctx context.Context, db *sql.DB, accID int32) error {
	deadline := time.Now().Add(4 * time.Second)
	for {
		var loggedin int
		if err := db.QueryRowContext(ctx, "SELECT loggedin FROM accounts WHERE id = ?", accID).Scan(&loggedin); err != nil {
			return err
		}
		if loggedin == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("account %d stayed loggedin=%d after disconnect", accID, loggedin)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// --- In-process Go server boot (mirrors cmd/voyaged) ---

type gdLoginClientKey struct{}

type gdLoginClient struct {
	remoteIP string
	hwid     string
}

type gdHandoffStore struct {
	login.Store
	handoff *channel.Handoff
}

func (s gdHandoffStore) SetHWID(ctx context.Context, id int32, hwid string) error {
	if c, ok := ctx.Value(gdLoginClientKey{}).(*gdLoginClient); ok {
		c.hwid = hwid
	}
	return s.Store.SetHWID(ctx, id, hwid)
}

func (s gdHandoffStore) SetLoginState(ctx context.Context, id int32, state database.LoginState, at time.Time) error {
	if c, ok := ctx.Value(gdLoginClientKey{}).(*gdLoginClient); ok && state == database.ServerTransition && c.hwid != "" {
		s.handoff.Put(c.remoteIP, c.hwid)
	}
	return s.Store.SetLoginState(ctx, id, state, at)
}

func bootInProcessGoServer(
	ctx context.Context,
	t *testing.T,
	dsn, assetsDir, scriptsDir string,
) (loginAddr, channelAddr string, shutdown func()) {
	t.Helper()

	silentLog := slog.New(slog.NewTextHandler(io.Discard, nil))

	loginDB, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open Go login DB: %v", err)
	}
	channelDB, err := channel.OpenDB(ctx, dsn)
	if err != nil {
		_ = loginDB.Close()
		t.Fatalf("open Go channel DB: %v", err)
	}
	maps, err := gamemap.NewRegistryFromAssets(assetsDir)
	if err != nil {
		_ = loginDB.Close()
		_ = channelDB.Close()
		t.Fatalf("open Go map registry: %v", err)
	}
	assets, err := channel.OpenAssets(assetsDir, silentLog)
	if err != nil {
		_ = loginDB.Close()
		_ = channelDB.Close()
		t.Fatalf("open Go assets: %v", err)
	}
	npcs, err := channel.WithNPCs(assets, assetsDir, scriptsDir, silentLog)
	if err != nil {
		_ = loginDB.Close()
		_ = channelDB.Close()
		t.Fatalf("open Go NPC scripts: %v", err)
	}

	loginLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = loginDB.Close()
		_ = channelDB.Close()
		t.Fatalf("listen Go login: %v", err)
	}
	channelLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = loginLn.Close()
		_ = loginDB.Close()
		_ = channelDB.Close()
		t.Fatalf("listen Go channel: %v", err)
	}

	handoff := new(channel.Handoff)
	srvCtx, srvCancel := context.WithCancel(ctx)
	var wg sync.WaitGroup

	loginCfg := login.DefaultConfig()
	loginCfg.AuthenticatedClient = false
	loginCfg.ChannelPortOverride = channelLn.Addr().(*net.TCPAddr).Port
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = serveGoLogin(srvCtx, loginLn, loginCfg, loginDB, handoff, silentLog)
	}()

	chCfg := channel.DefaultConfig()
	chCfg.AuthenticatedClient = false
	chCfg.Autosave = 0
	chModel := world.FromConfig(config.Default())[0].Channel(1)
	chSrv := channel.New(chCfg, channelDB, channel.GameMaps{Registry: maps}, npcs, handoff, silentLog)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = chSrv.Serve(srvCtx, chModel, channelLn)
	}()

	shutdown = func() {
		srvCancel()
		wg.Wait()
		_ = channelDB.Close()
		_ = loginDB.Close()
	}
	return loginLn.Addr().String(), channelLn.Addr().String(), shutdown
}

func serveGoLogin(ctx context.Context, ln net.Listener, cfg login.Config, store login.Store, handoff *channel.Handoff, log *slog.Logger) error {
	srv, err := login.New(cfg, gdHandoffStore{Store: store, handoff: handoff}, log)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	var clients sync.WaitGroup
	defer clients.Wait()
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			continue
		}
		client := &gdLoginClient{remoteIP: channel.RemoteIP(conn.RemoteAddr())}
		clients.Go(func() {
			_ = srv.Serve(context.WithValue(ctx, gdLoginClientKey{}, client), newGDOnceListener(conn))
		})
	}
}

type gdOnceListener struct {
	addr   net.Addr
	conns  chan net.Conn
	closed chan struct{}
	close  func()
}

func newGDOnceListener(conn net.Conn) *gdOnceListener {
	l := &gdOnceListener{
		addr:   conn.LocalAddr(),
		conns:  make(chan net.Conn, 1),
		closed: make(chan struct{}),
	}
	l.close = sync.OnceFunc(func() { close(l.closed) })
	l.conns <- &gdOnceConn{Conn: conn, l: l}
	return l
}

func (l *gdOnceListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *gdOnceListener) Close() error {
	l.close()
	select {
	case c := <-l.conns:
		return c.Close()
	default:
		return nil
	}
}

func (l *gdOnceListener) Addr() net.Addr { return l.addr }

type gdOnceConn struct {
	net.Conn
	l *gdOnceListener
}

func (c *gdOnceConn) Close() error {
	c.l.close()
	return c.Conn.Close()
}

func resolveAssetsAndScripts() (assetsDir, scriptsDir string, err error) {
	if env := os.Getenv("ASSETS_PATH"); env != "" {
		assetsDir = env
	} else {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", "", herr
		}
		assetsDir = filepath.Join(home, "voyage-monorepo", "voyage-assets")
	}
	if info, serr := os.Stat(assetsDir); serr != nil || !info.IsDir() {
		return "", "", fmt.Errorf("assets not found at %s", assetsDir)
	}
	scriptsDir = filepath.Join(javaSourceDir(), "scripts")
	if info, serr := os.Stat(filepath.Join(scriptsDir, "npc")); serr != nil || !info.IsDir() {
		return "", "", fmt.Errorf("scripts/npc not found at %s", scriptsDir)
	}
	return assetsDir, scriptsDir, nil
}

// knownDivergences documents every open parity bug already filed in docs/FINDINGS.md
// so TestGoldenDiffLiveJava fails ONLY on new/undocumented divergences in covered flows.
// Key format: "<scenario>/<phase>:<kind>" or "<scenario>/<phase>:<kind>:<dir>:<opcode>#<idx>".
var knownDivergences = map[string]string{
	// quest_complete on Ereve: Java sometimes skips SPAWN_NPC_REQUEST_CONTROLLER
	// for NPCs on the map (live-state dependent), while Go always sends them.
	// This is the same NPC controller issue as F-7.
	"quest_complete/enter:opcode_sequence_S->C": "F-7: Java NPC controller variance on live map",
}

// coveredPhases lists phases where any new divergence FAILS the test.
// Phases outside this set emit warnings only.
var coveredPhases = map[string]bool{
	"login":    true,
	"enter":    true,
	"move":     true,
	"chat":     true,
	"npc_talk": true,
	"attack":   true,

	"buff":        true,
	"cooldown":    true,
	"buff_cancel": true,

	"party_create": true,
	"party_invite": true,
	"party_join":   true,
	"party_leave":  true,
	"npc_shop":     true,
	"storage":      true,
	"quest_end":    true,
}

// TestGoldenDiffLiveJava drives an identical scripted session (login, enter,
// 5 moves, chat, Cygnus NPC talk, close-range attack attempt) against BOTH the
// LIVE Java server (127.0.0.1:8484/7575) and an in-process Go server, diffs
// every opcode sequence and masked payload byte-for-byte, and fails on any new
// divergence in covered flows.
func TestGoldenDiffLiveJava(t *testing.T) {
	// It plays on the running Java server, so VOYAGE_TEST_DB must be that server's database,
	// which this test then writes to. Ask for that explicitly.
	if os.Getenv("VOYAGE_GOLDEN") != "1" {
		t.Skip("VOYAGE_GOLDEN=1 runs this against a live Java server and its database")
	}
	// Probe live Java login port; skip cleanly when offline or sandboxed.
	probe, err := net.DialTimeout("tcp", javaLoginAddr, 1*time.Second)
	if err != nil {
		t.Skipf("live Java server unreachable at %s: %v", javaLoginAddr, err)
	}
	_ = probe.Close()

	assetsDir, scriptsDir, err := resolveAssetsAndScripts()
	if err != nil {
		t.Skipf("assets/scripts unavailable: %v", err)
	}

	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	// Boot in-process Go login + channel server once for all scenarios.
	goLoginAddr, goChanAddr, shutdownGo := bootInProcessGoServer(ctx, t, dsn, assetsDir, scriptsDir)
	defer shutdownGo()

	// Run identical scripted session against LIVE Java first, then Go.
	t.Run("ereve_shinsoo", func(t *testing.T) {
		runAndDiffScenario(t, ctx, rawDB, goLoginAddr, goChanAddr, scenarioSpec{
			name:   "ereve_shinsoo",
			mapID:  cygnusMapID,
			npcID:  cygnusNPCID,
			moves:  ereveMoveSteps,
			chat:   "hello golden diff",
			attack: true,
			phases: []string{"login", "enter", "move", "chat", "npc_talk", "attack"},
		})
	})

	// From the 3rd job on Shinsoo casts a blessing on a Cygnus Knight: cm.useItem.
	t.Run("ereve_shinsoo_knight", func(t *testing.T) {
		runAndDiffScenario(t, ctx, rawDB, goLoginAddr, goChanAddr, scenarioSpec{
			name:   "ereve_shinsoo_knight",
			mapID:  cygnusMapID,
			npcID:  cygnusNPCID,
			job:    1111,
			phases: []string{"login", "enter", "npc_talk"},
		})
	})

	t.Run("cygnus_kiridu_npc", func(t *testing.T) {
		runAndDiffScenario(t, ctx, rawDB, goLoginAddr, goChanAddr, scenarioSpec{
			name:   "cygnus_kiridu_npc",
			mapID:  cygnusKiriduMapID,
			npcID:  cygnusKiriduNPCID,
			phases: []string{"login", "enter", "npc_talk"},
		})
	})

	// Nimble Feet is a buff with a cooldown: cast, cast again while it cools, and cancel.
	t.Run("nimble_feet_buff", func(t *testing.T) {
		runAndDiffScenario(t, ctx, rawDB, goLoginAddr, goChanAddr, scenarioSpec{
			name:   "nimble_feet_buff",
			mapID:  cygnusMapID,
			buff:   1002,
			phases: []string{"login", "enter", "buff", "cooldown", "buff_cancel"},
		})
	})

	t.Run("cygnus_training_mob_attack", func(t *testing.T) {
		runAndDiffScenario(t, ctx, rawDB, goLoginAddr, goChanAddr, scenarioSpec{
			name:      "cygnus_training_mob_attack",
			mapID:     cygnusTrainingMapID,
			attack:    true,
			attackMob: true,
			phases:    []string{"login", "enter", "attack"},
		})
	})

	// party_lifecycle: create party, invite, accept, both list, disband.
	t.Run("party_lifecycle", func(t *testing.T) {
		runPartyScenario(t, ctx, rawDB, goLoginAddr, goChanAddr)
	})

	// quest_complete: talk to Shinsoo and advance the dialog to completion.
	t.Run("quest_complete", func(t *testing.T) {
		runAndDiffScenario(t, ctx, rawDB, goLoginAddr, goChanAddr, scenarioSpec{
			name:   "quest_complete",
			mapID:  cygnusMapID,
			npcID:  cygnusNPCID,
			phases: []string{"login", "enter", "quest_end"},
		})
	})

	// shop_buy_sell: open an NPC shop, buy an item, sell an item.
	t.Run("shop_buy_sell", func(t *testing.T) {
		runShopScenario(t, ctx, rawDB, goLoginAddr, goChanAddr)
	})

	// storage_deposit: deposit an item + meso, then withdraw.
	t.Run("storage_deposit", func(t *testing.T) {
		runStorageScenario(t, ctx, rawDB, goLoginAddr, goChanAddr)
	})
}

type moveStep struct {
	sx, sy, x, y, fh int16
}

var ereveMoveSteps = []moveStep{
	{228, 88, 250, 88, 4},
	{250, 88, 280, 88, 5},
	{280, 88, 315, 88, 5},
	{315, 88, 350, 88, 5},
	{350, 88, 384, 88, 8},
}

type scenarioSpec struct {
	name      string
	mapID     int32
	npcID     int32
	job       int32 // the character's job, 0 to leave it as created
	buff      int32 // a beginner skill to learn at level 3, cast and cancel
	moves     []moveStep
	chat      string
	attack    bool
	attackMob bool
	phases    []string
}

func runAndDiffScenario(
	t *testing.T,
	ctx context.Context,
	rawDB *sql.DB,
	goLoginAddr, goChanAddr string,
	spec scenarioSpec,
) {
	t.Helper()

	javaAcct, cleanJava, err := createThrowawayAccount(ctx, rawDB, 'j', spec.mapID)
	if err != nil {
		t.Fatalf("create Java throwaway account: %v", err)
	}
	defer cleanJava()

	goAcct, cleanGo, err := createThrowawayAccount(ctx, rawDB, 'g', spec.mapID)
	if err != nil {
		t.Fatalf("create Go throwaway account: %v", err)
	}
	defer cleanGo()

	if spec.job != 0 {
		for _, a := range []throwawayAccount{javaAcct, goAcct} {
			if _, err := rawDB.ExecContext(ctx, "UPDATE characters SET job = ? WHERE id = ?", spec.job, a.charID); err != nil {
				t.Fatalf("set the job: %v", err)
			}
		}
	}

	if spec.buff != 0 {
		for _, a := range []throwawayAccount{javaAcct, goAcct} {
			if _, err := rawDB.ExecContext(ctx, "INSERT INTO skills (characterid, skillid, skilllevel, masterlevel, expiration) VALUES (?, ?, 3, 0, -1)", a.charID, spec.buff); err != nil {
				t.Fatalf("teach the skill: %v", err)
			}
			if _, err := rawDB.ExecContext(ctx, "UPDATE characters SET mp = 50, maxmp = 50 WHERE id = ?", a.charID); err != nil {
				t.Fatalf("give MP: %v", err)
			}
			defer func() {
				_, _ = rawDB.ExecContext(context.Background(), "DELETE FROM cooldowns WHERE charid = ?", a.charID)
			}()
		}
	}

	javaRun, err := runScenarioSession(ctx, javaLoginAddr, "", javaAcct, spec)
	if err != nil {
		t.Fatalf("LIVE Java scripted session failed: %v", err)
	}
	if err := waitLoggedOut(ctx, rawDB, javaAcct.accountID); err != nil {
		t.Errorf("Java clean disconnect check: %v", err)
	}

	goRun, err := runScenarioSession(ctx, goLoginAddr, goChanAddr, goAcct, spec)
	if err != nil {
		t.Fatalf("Go scripted session failed: %v", err)
	}
	if err := waitLoggedOut(ctx, rawDB, goAcct.accountID); err != nil {
		t.Errorf("Go clean disconnect check: %v", err)
	}

	var allDivs []divergence
	if javaRun.loginHello.Version != goRun.loginHello.Version ||
		javaRun.loginHello.Patch != goRun.loginHello.Patch ||
		javaRun.loginHello.Locale != goRun.loginHello.Locale {
		allDivs = append(allDivs, divergence{
			Phase:  "login",
			Kind:   "hello",
			Detail: fmt.Sprintf("Java=%+v Go=%+v", javaRun.loginHello, goRun.loginHello),
		})
	}
	if javaRun.channelHello.Version != goRun.channelHello.Version ||
		javaRun.channelHello.Patch != goRun.channelHello.Patch ||
		javaRun.channelHello.Locale != goRun.channelHello.Locale {
		allDivs = append(allDivs, divergence{
			Phase:  "enter",
			Kind:   "hello",
			Detail: fmt.Sprintf("Java=%+v Go=%+v", javaRun.channelHello, goRun.channelHello),
		})
	}

	for _, phase := range spec.phases {
		jPkts := javaRun.recorder.byPhase(phase)
		gPkts := goRun.recorder.byPhase(phase)
		t.Logf("[%s] phase %-8s: Java=%d pkts (S->C: %v) | Go=%d pkts (S->C: %v)",
			spec.name, phase,
			len(jPkts), opcodeNames(filterDir(jPkts, testclient.DirServerToClient)),
			len(gPkts), opcodeNames(filterDir(gPkts, testclient.DirServerToClient)),
		)
		allDivs = append(allDivs, diffPhase(phase, jPkts, gPkts)...)

		// For the enter phase, assert that Go's SPAWN_MONSTER count matches the
		// map's asset data. This is a positive check independent of Java's live state.
		if phase == "enter" {
			assertGoSpawnCountMatchesAssets(t, spec.mapID, gPkts)
		}
	}

	for _, d := range allDivs {
		k := spec.name + "/" + d.key()
		if finding, known := knownDivergences[k]; known {
			t.Logf("KNOWN DIVERGENCE (%s) key=%s: %s", finding, k, d.String())
			continue
		}
		if coveredPhases[d.Phase] {
			t.Errorf("NEW DIVERGENCE key=%s: %s", k, d.String())
		} else {
			t.Logf("WARNING (uncovered flow) key=%s: %s", k, d.String())
		}
	}
}

func runScenarioSession(
	ctx context.Context,
	loginAddr string,
	channelAddrOverride string,
	acct throwawayAccount,
	spec scenarioSpec,
) (*sessionRun, error) {
	rec := &phaseRecorder{selfID: acct.charID}
	run := &sessionRun{recorder: rec}

	// Phase: login
	rec.setPhase("login")
	lc, err := testclient.Dial(ctx, loginAddr, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		return run, fmt.Errorf("dial login %s: %w", loginAddr, err)
	}
	run.loginHello = lc.Hello()

	loginRes, err := lc.RunLoginFlow(ctx, acct.name, acct.password, testclient.LoginFlowOptions{
		World:   0,
		Channel: 0,
	})
	if err != nil {
		_ = lc.Close()
		return run, fmt.Errorf("login flow: %w", err)
	}
	if loginRes.CharList == nil || len(loginRes.CharList.Characters) == 0 {
		_ = lc.Close()
		return run, fmt.Errorf("charlist empty for %s", acct.name)
	}

	serverIP, err := lc.SelectChar(ctx, acct.charID, testclient.DefaultMACs, testclient.DefaultHost)
	if err != nil {
		_ = lc.Close()
		return run, fmt.Errorf("select char %d: %w", acct.charID, err)
	}
	if err := lc.Close(); err != nil {
		return run, fmt.Errorf("close login conn: %w", err)
	}

	chAddr := serverIP.Addr()
	if channelAddrOverride != "" {
		chAddr = channelAddrOverride
	}

	// Phase: enter
	rec.setPhase("enter")
	cc, err := testclient.DialChannel(ctx, chAddr, acct.charID, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		return run, fmt.Errorf("dial channel %s: %w", chAddr, err)
	}
	defer func() { _ = cc.Close() }()
	run.channelHello = cc.Hello()

	enterPkts, err := cc.ReceiveEnterWorld(ctx, 400*time.Millisecond)
	if err != nil {
		return run, fmt.Errorf("enter world: %w", err)
	}

	var npcOID int32
	var npcPos packet.Point
	var mob *testclient.SpawnedMonster
	for _, p := range enterPkts {
		if spec.npcID != 0 && p.Opcode == opcodes.Send_SPAWN_NPC && npcOID == 0 {
			if npc, perr := testclient.ParseSpawnNPC(p.Payload); perr == nil && npc.ID == spec.npcID {
				npcOID = npc.OID
				npcPos = packet.Point{X: int32(npc.X), Y: int32(npc.Y)}
			}
		}
		if spec.attackMob && mob == nil && (p.Opcode == opcodes.Send_SPAWN_MONSTER || p.Opcode == opcodes.Send_SPAWN_MONSTER_CONTROL) {
			if m, perr := testclient.ParseSpawnMonster(p.Opcode, p.Payload); perr == nil {
				mob = m
			}
		}
	}

	// Phase: move
	if len(spec.moves) > 0 {
		rec.setPhase("move")
		for i, step := range spec.moves {
			if err := cc.MoveFrom(ctx, step.sx, step.sy, step.x, step.y, step.fh, testclient.DefaultMoveStance); err != nil {
				return run, fmt.Errorf("move[%d]: %w", i, err)
			}
			time.Sleep(25 * time.Millisecond)
		}
		if _, err := cc.Drain(ctx, 200*time.Millisecond, 100*time.Millisecond); err != nil {
			return run, fmt.Errorf("drain after moves: %w", err)
		}
	}

	// Phase: chat
	if spec.chat != "" {
		rec.setPhase("chat")
		time.Sleep(250 * time.Millisecond)
		if err := cc.Chat(ctx, spec.chat); err != nil {
			return run, fmt.Errorf("chat: %w", err)
		}
		if _, err := cc.Drain(ctx, 400*time.Millisecond, 150*time.Millisecond); err != nil {
			return run, fmt.Errorf("drain after chat: %w", err)
		}
	}

	// Phase: npc_talk
	if spec.npcID != 0 {
		if npcOID == 0 {
			return run, fmt.Errorf("NPC %d not spawned on map %d", spec.npcID, spec.mapID)
		}
		rec.setPhase("npc_talk")
		if err := cc.NPCTalk(ctx, npcOID, npcPos); err != nil {
			return run, fmt.Errorf("npc talk: %w", err)
		}
		npcPkts, err := cc.Drain(ctx, 600*time.Millisecond, 200*time.Millisecond)
		if err != nil {
			return run, fmt.Errorf("drain after npc talk: %w", err)
		}
		for _, p := range npcPkts {
			if p.Opcode != opcodes.Send_NPC_TALK {
				continue
			}
			if dlg, err := testclient.ParseNPCTalk(p.Payload); err == nil {
				_ = cc.NPCTalkMore(ctx, int8(dlg.MsgType), -1, nil)
				_, _ = cc.Drain(ctx, 250*time.Millisecond, 100*time.Millisecond)
			}
			break
		}
	}

	// Phases: buff, cooldown, buff_cancel
	if spec.buff != 0 {
		skill := binary.LittleEndian.AppendUint32(nil, uint32(spec.buff))
		cast := append(append([]byte{1, 0, 0, 0}, skill...), 3, 0, 0) // time, skill, level, delay
		for _, step := range []struct {
			phase   string
			op      opcodes.RecvOpcode
			payload []byte
		}{
			{"buff", opcodes.Recv_SPECIAL_MOVE, cast},
			{"cooldown", opcodes.Recv_SPECIAL_MOVE, cast},
			{"buff_cancel", opcodes.Recv_CANCEL_BUFF, skill},
		} {
			rec.setPhase(step.phase)
			if err := cc.SendContext(ctx, step.op, step.payload); err != nil {
				return run, fmt.Errorf("%s: %w", step.phase, err)
			}
			if _, err := cc.Drain(ctx, 600*time.Millisecond, 200*time.Millisecond); err != nil {
				return run, fmt.Errorf("drain after %s: %w", step.phase, err)
			}
		}
	}

	// Phase: attack
	if spec.attack {
		if spec.attackMob && mob != nil {
			// Move directly to the spawned mob's position so we are within melee range
			// (avoiding Java's DISTANCE_HACK autoban/resetMobPosition) before attacking.
			rec.setPhase("approach_mob")
			if err := cc.MoveFrom(ctx, mob.X, mob.Y, mob.X, mob.Y, mob.Foothold, testclient.DefaultMoveStance); err != nil {
				return run, fmt.Errorf("approach mob: %w", err)
			}
			_, _ = cc.Drain(ctx, 150*time.Millisecond, 75*time.Millisecond)
		}
		rec.setPhase("attack")
		req := testclient.CloseRangeAttackRequest{
			Skill:       0,
			Lines:       1,
			Stance:      5,
			Speed:       4,
			Tick:        1000,
			AttackerPos: packet.Point{X: 384, Y: 88},
		}
		if spec.attackMob && mob != nil {
			pos := packet.Point{X: int32(mob.X), Y: int32(mob.Y)}
			req.Targets = []testclient.AttackTarget{{
				OID:     mob.OID,
				Pos:     pos,
				Delay:   0,
				Damages: []int32{1}, // legal Lv 1 beginner melee damage
			}}
			req.AttackerPos = pos
		}
		if err := cc.CloseRangeAttack(ctx, req); err != nil {
			return run, fmt.Errorf("close-range attack: %w", err)
		}
		if _, err := cc.Drain(ctx, 400*time.Millisecond, 150*time.Millisecond); err != nil {
			return run, fmt.Errorf("drain after attack: %w", err)
		}
	}

	if err := cc.Close(); err != nil {
		return run, fmt.Errorf("close channel conn: %w", err)
	}
	return run, nil
}

// TestMaskAndDiffEngine verifies the volatile-field offset tables and diff logic
// offline (no live Java or MySQL required).
// ---- Party lifecycle scenario ----

func runPartyScenario(
	t *testing.T,
	ctx context.Context,
	rawDB *sql.DB,
	goLoginAddr, goChanAddr string,
) {
	t.Helper()

	// Run the same party lifecycle against Java, then Go.
	for _, addr := range []struct {
		login, channel string
		label          string
	}{
		{javaLoginAddr, "", "Java"},
		{goLoginAddr, goChanAddr, "Go"},
	} {
		// Create two accounts on Ereve. Set level to 10+ for Java's party requirement.
		leaderAcct, cleanLeader, err := createThrowawayAccount(ctx, rawDB, 'p', cygnusMapID)
		if err != nil {
			t.Fatalf("%s create leader: %v", addr.label, err)
		}
		memberAcct, cleanMember, err := createThrowawayAccount(ctx, rawDB, 'q', cygnusMapID)
		if err != nil {
			cleanLeader()
			t.Fatalf("%s create member: %v", addr.label, err)
		}

		// Set level to 10 so Java server allows party creation.
		for _, a := range []throwawayAccount{leaderAcct, memberAcct} {
			if _, err := rawDB.ExecContext(ctx, "UPDATE characters SET level = 10 WHERE id = ?", a.charID); err != nil {
				t.Fatalf("%s set level: %v", addr.label, err)
			}
		}

		// Login leader.
		leaderRec := &phaseRecorder{selfID: leaderAcct.charID}
		leaderCC := loginAndEnter(t, ctx, addr.login, addr.channel, leaderAcct, leaderRec)

		// Login member.
		memberRec := &phaseRecorder{selfID: memberAcct.charID}
		memberCC := loginAndEnter(t, ctx, addr.login, addr.channel, memberAcct, memberRec)

		// Phase: party_create
		leaderRec.setPhase("party_create")
		memberRec.setPhase("party_create")
		partyID, err := leaderCC.PartyCreate(ctx)
		if err != nil {
			t.Fatalf("%s party create: %v", addr.label, err)
		}
		t.Logf("%s party created: ID=%d", addr.label, partyID)

		// Phase: party_invite
		leaderRec.setPhase("party_invite")
		memberRec.setPhase("party_invite")
		if err := leaderCC.PartyInvite(ctx, memberAcct.name); err != nil {
			t.Fatalf("%s party invite: %v", addr.label, err)
		}

		// Member receives invite.
		_, fromName, err := memberCC.WaitPartyInvite(ctx)
		if err != nil {
			t.Fatalf("%s wait invite: %v", addr.label, err)
		}
		if fromName != leaderAcct.name {
			t.Fatalf("%s invite from %q, want %q", addr.label, fromName, leaderAcct.name)
		}

		// Phase: party_join
		leaderRec.setPhase("party_join")
		memberRec.setPhase("party_join")
		if err := memberCC.PartyJoin(ctx, partyID); err != nil {
			t.Fatalf("%s party join: %v", addr.label, err)
		}

		// Both receive join broadcast.
		for _, s := range []struct {
			cc   *testclient.Client
			rec  *phaseRecorder
			name string
		}{{leaderCC, leaderRec, leaderAcct.name}, {memberCC, memberRec, memberAcct.name}} {
			_, joinName, _, err := s.cc.WaitPartyJoinBroadcast(ctx)
			if err != nil {
				t.Fatalf("%s/%s wait join: %v", addr.label, s.name, err)
			}
			if joinName != memberAcct.name {
				t.Fatalf("%s/%s join broadcast name %q, want %q", addr.label, s.name, joinName, memberAcct.name)
			}
		}

		// Phase: party_leave — leader leaves, disbanding the party.
		leaderRec.setPhase("party_leave")
		memberRec.setPhase("party_leave")
		if err := leaderCC.PartyLeave(ctx); err != nil {
			t.Fatalf("%s party leave: %v", addr.label, err)
		}

		// Both receive disband notification.
		for _, s := range []struct {
			cc  *testclient.Client
			rec *phaseRecorder
		}{{leaderCC, leaderRec}, {memberCC, memberRec}} {
			_, err := s.cc.RecvUntil(ctx, opcodes.Send_PARTY_OPERATION)
			if err != nil {
				t.Fatalf("%s/%d wait disband: %v", addr.label, s.rec.selfID, err)
			}
		}

		_ = leaderCC.Close()
		_ = memberCC.Close()

		if err := waitLoggedOut(ctx, rawDB, leaderAcct.accountID); err != nil {
			t.Errorf("%s leader disconnect: %v", addr.label, err)
		}
		if err := waitLoggedOut(ctx, rawDB, memberAcct.accountID); err != nil {
			t.Errorf("%s member disconnect: %v", addr.label, err)
		}

		cleanLeader()
		cleanMember()
	}
}

// loginAndEnter logs in and migrates to the channel server, returning the channel client.
func loginAndEnter(t *testing.T, ctx context.Context, loginAddr, channelAddr string, acct throwawayAccount, rec *phaseRecorder) *testclient.Client {
	t.Helper()

	rec.setPhase("login")
	lc, err := testclient.Dial(ctx, loginAddr, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		t.Fatalf("dial login %s: %v", loginAddr, err)
	}

	_, err = lc.RunLoginFlow(ctx, acct.name, acct.password, testclient.LoginFlowOptions{
		World: 0, Channel: 0,
	})
	if err != nil {
		_ = lc.Close()
		t.Fatalf("login flow: %v", err)
	}

	serverIP, err := lc.SelectChar(ctx, acct.charID, testclient.DefaultMACs, testclient.DefaultHost)
	if err != nil {
		_ = lc.Close()
		t.Fatalf("select char: %v", err)
	}
	if err := lc.Close(); err != nil {
		t.Fatalf("close login: %v", err)
	}

	chAddr := serverIP.Addr()
	if channelAddr != "" {
		chAddr = channelAddr
	}

	rec.setPhase("enter")
	cc, err := testclient.DialChannel(ctx, chAddr, acct.charID, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		t.Fatalf("dial channel %s: %v", chAddr, err)
	}

	_, err = cc.ReceiveEnterWorld(ctx, 400*time.Millisecond)
	if err != nil {
		_ = cc.Close()
		t.Fatalf("enter world: %v", err)
	}

	// Drain leftover packets before party ops.
	_, _ = cc.Drain(ctx, 100*time.Millisecond, 50*time.Millisecond)

	return cc
}

// ---- Quest completion scenario ----

// ---- Shop scenario ----

func runShopScenario(
	t *testing.T,
	ctx context.Context,
	rawDB *sql.DB,
	goLoginAddr, goChanAddr string,
) {
	t.Helper()

	// We need a map with a shop NPC. Use Henesys (100000000) which has shops.
	// NPC 1052007 is a potion shop in Henesys.
	const shopMapID int32 = 100000000
	const shopNPCID int32 = 1052007 // Henesys potion shop

	acct, cleanup, err := createThrowawayAccount(ctx, rawDB, 's', shopMapID)
	if err != nil {
		t.Fatalf("create shop account: %v", err)
	}
	defer cleanup()

	rec := &phaseRecorder{selfID: acct.charID}

	// Phase: login
	rec.setPhase("login")
	lc, err := testclient.Dial(ctx, javaLoginAddr, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		t.Fatalf("shop dial login: %v", err)
	}

	_, err = lc.RunLoginFlow(ctx, acct.name, acct.password, testclient.LoginFlowOptions{
		World: 0, Channel: 0,
	})
	if err != nil {
		_ = lc.Close()
		t.Fatalf("shop login: %v", err)
	}

	serverIP, err := lc.SelectChar(ctx, acct.charID, testclient.DefaultMACs, testclient.DefaultHost)
	if err != nil {
		_ = lc.Close()
		t.Fatalf("shop select char: %v", err)
	}
	if err := lc.Close(); err != nil {
		t.Fatalf("shop close login: %v", err)
	}

	chAddr := serverIP.Addr()
	_ = chAddr

	// Phase: enter
	rec.setPhase("enter")
	cc, err := testclient.DialChannel(ctx, chAddr, acct.charID, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		t.Fatalf("shop dial channel: %v", err)
	}
	defer func() { _ = cc.Close() }()

	enterPkts, err := cc.ReceiveEnterWorld(ctx, 400*time.Millisecond)
	if err != nil {
		t.Fatalf("shop enter world: %v", err)
	}

	// Find the shop NPC.
	var npcOID int32
	var npcPos packet.Point
	for _, p := range enterPkts {
		if p.Opcode == opcodes.Send_SPAWN_NPC {
			if npc, perr := testclient.ParseSpawnNPC(p.Payload); perr == nil && npc.ID == shopNPCID {
				npcOID = npc.OID
				npcPos = packet.Point{X: int32(npc.X), Y: int32(npc.Y)}
				break
			}
		}
	}
	if npcOID == 0 {
		t.Logf("shop NPC %d not found on map %d — shop scenario may not run", shopNPCID, shopMapID)
	}

	// Phase: npc_shop — talk to the shop NPC.
	if npcOID != 0 {
		rec.setPhase("npc_shop")
		if err := cc.NPCTalk(ctx, npcOID, npcPos); err != nil {
			t.Fatalf("shop npc talk: %v", err)
		}
		_, _ = cc.Drain(ctx, 600*time.Millisecond, 200*time.Millisecond)
	}
}

// ---- Storage scenario ----

func runStorageScenario(
	t *testing.T,
	ctx context.Context,
	rawDB *sql.DB,
	goLoginAddr, goChanAddr string,
) {
	t.Helper()

	// Use a map with a storage NPC. Ereve (130000000) doesn't have one.
	// Use Henesys (100000000) with storage NPC 1052017 (Henesys storage).
	const storageMapID int32 = 100000000
	const storageNPCID int32 = 1052017 // Henesys storage keeper

	acct, cleanup, err := createThrowawayAccount(ctx, rawDB, 't', storageMapID)
	if err != nil {
		t.Fatalf("create storage account: %v", err)
	}
	defer cleanup()

	rec := &phaseRecorder{selfID: acct.charID}

	// Phase: login
	rec.setPhase("login")
	lc, err := testclient.Dial(ctx, javaLoginAddr, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		t.Fatalf("storage dial login: %v", err)
	}

	_, err = lc.RunLoginFlow(ctx, acct.name, acct.password, testclient.LoginFlowOptions{
		World: 0, Channel: 0,
	})
	if err != nil {
		_ = lc.Close()
		t.Fatalf("storage login: %v", err)
	}

	serverIP, err := lc.SelectChar(ctx, acct.charID, testclient.DefaultMACs, testclient.DefaultHost)
	if err != nil {
		_ = lc.Close()
		t.Fatalf("storage select char: %v", err)
	}
	if err := lc.Close(); err != nil {
		t.Fatalf("storage close login: %v", err)
	}

	chAddr := serverIP.Addr()
	_ = chAddr

	// Phase: enter
	rec.setPhase("enter")
	cc, err := testclient.DialChannel(ctx, chAddr, acct.charID, testclient.WithTimeout(5*time.Second), testclient.WithObserver(rec.observer()))
	if err != nil {
		t.Fatalf("storage dial channel: %v", err)
	}
	defer func() { _ = cc.Close() }()

	enterPkts, err := cc.ReceiveEnterWorld(ctx, 400*time.Millisecond)
	if err != nil {
		t.Fatalf("storage enter world: %v", err)
	}

	// Find the storage NPC.
	var npcOID int32
	var npcPos packet.Point
	for _, p := range enterPkts {
		if p.Opcode == opcodes.Send_SPAWN_NPC {
			if npc, perr := testclient.ParseSpawnNPC(p.Payload); perr == nil && npc.ID == storageNPCID {
				npcOID = npc.OID
				npcPos = packet.Point{X: int32(npc.X), Y: int32(npc.Y)}
				break
			}
		}
	}
	if npcOID == 0 {
		t.Logf("storage NPC %d not found on map %d — storage scenario may not run", storageNPCID, storageMapID)
	}

	// Phase: storage — talk to the storage NPC.
	if npcOID != 0 {
		rec.setPhase("storage")
		if err := cc.NPCTalk(ctx, npcOID, npcPos); err != nil {
			t.Fatalf("storage npc talk: %v", err)
		}
		_, _ = cc.Drain(ctx, 600*time.Millisecond, 200*time.Millisecond)
	}
}

func TestMaskAndDiffEngine(t *testing.T) {
	// LOGIN_STATUS: accountID, accountName, and creationTime masked; status/gender/pin/pic preserved.
	makeAuth := func(accID int32, name string, created int64, picMode int) []byte {
		w := packet.NewWriter()
		w.WriteInt(0)
		w.WriteShort(0)
		w.WriteInt(accID)
		w.WriteByteInt(0) // gender
		w.WriteBool(false)
		w.WriteByteInt(0)
		w.WriteByteInt(0)
		w.WriteMapleString(name)
		w.WriteByteInt(0)
		w.WriteByteInt(0)
		w.WriteLong(0)
		w.WriteLong(created)
		w.WriteInt(1)
		w.WriteByteInt(1)
		w.WriteByteInt(picMode)
		return w.Bytes()
	}
	a := makeAuth(101, "gdj12345", 133700000000000000, 2)
	b := makeAuth(999, "gdg99999", 144400000000000000, 2)
	ma, _ := applyMask(testclient.DirServerToClient, uint16(opcodes.Send_LOGIN_STATUS), a)
	mb, _ := applyMask(testclient.DirServerToClient, uint16(opcodes.Send_LOGIN_STATUS), b)
	if !bytes.Equal(ma, mb) {
		t.Fatalf("LOGIN_STATUS volatile mask failed:\n a=%x\n b=%x", ma, mb)
	}
	// Non-volatile field (picMode) must still trigger a diff.
	c := makeAuth(999, "gdg99999", 144400000000000000, 1)
	mc, _ := applyMask(testclient.DirServerToClient, uint16(opcodes.Send_LOGIN_STATUS), c)
	if bytes.Equal(ma, mc) {
		t.Fatal("LOGIN_STATUS non-volatile picMode difference was incorrectly masked")
	}

	// CHATTEXT: charID masked, text compared verbatim.
	makeChat := func(cid int32, text string) []byte {
		w := packet.NewWriter()
		w.WriteInt(cid)
		w.WriteBool(false)
		w.WriteMapleString(text)
		w.WriteByteInt(0)
		return w.Bytes()
	}
	jPkts := []recordedPacket{{
		Phase: "chat", Direction: testclient.DirServerToClient,
		Opcode: uint16(opcodes.Send_CHATTEXT), OpcodeName: "CHATTEXT",
		Payload: makeChat(100, "hello"),
	}}
	gPktsSame := []recordedPacket{{
		Phase: "chat", Direction: testclient.DirServerToClient,
		Opcode: uint16(opcodes.Send_CHATTEXT), OpcodeName: "CHATTEXT",
		Payload: makeChat(200, "hello"),
	}}
	if divs := diffPhase("chat", jPkts, gPktsSame); len(divs) != 0 {
		t.Fatalf("expected 0 divs for masked CHATTEXT, got %v", divs)
	}
	gPktsDiff := []recordedPacket{{
		Phase: "chat", Direction: testclient.DirServerToClient,
		Opcode: uint16(opcodes.Send_CHATTEXT), OpcodeName: "CHATTEXT",
		Payload: makeChat(200, "HELLO"),
	}}
	if divs := diffPhase("chat", jPkts, gPktsDiff); len(divs) != 1 || divs[0].Kind != "payload_bytes" {
		t.Fatalf("expected 1 payload_bytes div for different chat text, got %v", divs)
	}
}
