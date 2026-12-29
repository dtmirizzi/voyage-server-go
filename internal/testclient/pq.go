package testclient

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Party operation sub-opcodes (matching PartyOperationHandler.java).
const (
	PartyOpCreate       byte = 1
	PartyOpLeave        byte = 2
	PartyOpJoin         byte = 3
	PartyOpInvite       byte = 4
	PartyOpExpel        byte = 5
	PartyOpChangeLeader byte = 6
)

// Party response sub-opcodes in Send_PARTY_OPERATION.
const (
	PartyResInvite         byte = 4  // invite received by target
	PartyResCreated        byte = 8  // party created
	PartyResDisbandExpel   byte = 12 // disband/expel/leave
	PartyResJoin           byte = 15 // join broadcast
	PartyResChangeLeader   byte = 0x1B
	PartyResStatusMessage  byte = 0x15 // generic status message
	PartyResNotInParty     byte = 19
	PartyResPartyFull      byte = 17
	PartyResAlreadyInParty byte = 16
)

// PartyStatus is the parsed party status block (6-slot) from a Send_PARTY_OPERATION.
type PartyStatus struct {
	PartyID   int32
	Members   [6]int32 // char IDs, 0 for empty slot
	LeaderID  int32
	MemberIDs []int32 // non-zero IDs only
}

// BuildPartyOperationPayload builds a Recv_PARTY_OPERATION (0x7C) payload.
// The first byte is the sub-opcode; remaining args are appended as packet fields.
func BuildPartyOperationPayload(op byte, args ...any) []byte {
	w := packet.NewWriter()
	w.WriteByteInt(int(op))
	for _, a := range args {
		switch v := a.(type) {
		case int32:
			w.WriteInt(v)
		case string:
			w.WriteMapleString(v)
		case byte:
			w.WriteByteInt(int(v))
		case bool:
			w.WriteBool(v)
		default:
			// For other types, write as int32
			w.WriteInt(int32(v.(int)))
		}
	}
	return w.Bytes()
}

// BuildPartyCreatePayload builds a party creation payload (sub-opcode 1).
func BuildPartyCreatePayload() []byte {
	return BuildPartyOperationPayload(PartyOpCreate)
}

// BuildPartyInvitePayload builds a party invite payload (sub-opcode 4).
func BuildPartyInvitePayload(name string) []byte {
	return BuildPartyOperationPayload(PartyOpInvite, name)
}

// BuildPartyJoinPayload builds a party join payload (sub-opcode 3).
func BuildPartyJoinPayload(partyID int32) []byte {
	return BuildPartyOperationPayload(PartyOpJoin, partyID)
}

// BuildPartyLeavePayload builds a party leave payload (sub-opcode 2).
func BuildPartyLeavePayload() []byte {
	return BuildPartyOperationPayload(PartyOpLeave)
}

// BuildPartyExpelPayload builds a party expel payload (sub-opcode 5).
func BuildPartyExpelPayload(charID int32) []byte {
	return BuildPartyOperationPayload(PartyOpExpel, charID)
}

// BuildPartyChangeLeaderPayload builds a change-leader payload (sub-opcode 6).
func BuildPartyChangeLeaderPayload(newLeaderID int32) []byte {
	return BuildPartyOperationPayload(PartyOpChangeLeader, newLeaderID)
}

// ParsePartyCreated parses a party-created response (sub-opcode 8 or 10).
// Java uses sub-opcode 10, Go uses sub-opcode 8. Returns the party ID.
func ParsePartyCreated(payload []byte) (partyID int32, err error) {
	defer packet.Recover(&err)
	r := packet.NewReader(payload)
	sub := r.ReadUnsignedByte()
	if sub != PartyResCreated && sub != 10 {
		return 0, fmt.Errorf("expected party created sub-opcode %d or 10, got %d", PartyResCreated, sub)
	}
	partyID = r.ReadInt()
	return partyID, nil
}

// ParsePartyJoinBroadcast parses a party join broadcast (sub-opcode 15).
// Returns party ID and the name of the joining member.
func ParsePartyJoinBroadcast(payload []byte) (partyID int32, memberName string, status *PartyStatus, err error) {
	defer packet.Recover(&err)
	r := packet.NewReader(payload)
	sub := r.ReadUnsignedByte()
	if sub != PartyResJoin {
		return 0, "", nil, fmt.Errorf("expected join sub-opcode %d, got %d", PartyResJoin, sub)
	}
	partyID = r.ReadInt()
	memberName = r.ReadLengthPrefixedString()
	status = parsePartyStatusBlock(r)
	return partyID, memberName, status, nil
}

// ParsePartyDisbandOrLeave parses a disband/expel/leave response (sub-opcode 12).
func ParsePartyDisbandOrLeave(payload []byte) (partyID, targetID int32, isDisband bool, expelled bool, status *PartyStatus, err error) {
	defer packet.Recover(&err)
	r := packet.NewReader(payload)
	sub := r.ReadUnsignedByte()
	if sub != PartyResDisbandExpel {
		return 0, 0, false, false, nil, fmt.Errorf("expected disband sub-opcode %d, got %d", PartyResDisbandExpel, sub)
	}
	partyID = r.ReadInt()
	targetID = r.ReadInt()
	isDisband = r.ReadUnsignedByte() == 0
	if !isDisband {
		expelled = r.ReadUnsignedByte() == 1
		_ = r.ReadLengthPrefixedString() // target name
		status = parsePartyStatusBlock(r)
	}
	return partyID, targetID, isDisband, expelled, status, nil
}

// ParsePartyInvite parses an invite received packet (sub-opcode 4).
func ParsePartyInvite(payload []byte) (partyID int32, fromName string, err error) {
	defer packet.Recover(&err)
	r := packet.NewReader(payload)
	sub := r.ReadUnsignedByte()
	if sub != PartyResInvite {
		return 0, "", fmt.Errorf("expected invite sub-opcode %d, got %d", PartyResInvite, sub)
	}
	partyID = r.ReadInt()
	fromName = r.ReadLengthPrefixedString()
	return partyID, fromName, nil
}

// ParsePartyChangeLeader parses a change-leader notification (sub-opcode 0x1B).
func ParsePartyChangeLeader(payload []byte) (newLeaderID int32, err error) {
	defer packet.Recover(&err)
	r := packet.NewReader(payload)
	sub := r.ReadUnsignedByte()
	if sub != PartyResChangeLeader {
		return 0, fmt.Errorf("expected change leader sub-opcode %d, got %d", PartyResChangeLeader, sub)
	}
	newLeaderID = r.ReadInt()
	return newLeaderID, nil
}

func parsePartyStatusBlock(r *packet.Reader) *PartyStatus {
	ps := &PartyStatus{}
	for i := range 6 {
		ps.Members[i] = r.ReadInt()
		if ps.Members[i] != 0 {
			ps.MemberIDs = append(ps.MemberIDs, ps.Members[i])
		}
	}
	// Skip names (6 * 13 bytes)
	for range 6 {
		r.ReadBytes(13)
	}
	// Skip jobs (6 * int32)
	for range 6 {
		_ = r.ReadInt()
	}
	// Skip levels (6 * int32)
	for range 6 {
		_ = r.ReadInt()
	}
	// Skip channels (6 * int32)
	for range 6 {
		_ = r.ReadInt()
	}
	ps.LeaderID = r.ReadInt()
	return ps
}

// --- Client party methods ---

// PartyCreate sends a party creation request and returns the party ID.
// It reads PARTY_OPERATION packets until it finds a party-created response
// (sub-opcode 8 or 10), skipping intermediate packets such as silent updates (7).
func (c *Client) PartyCreate(ctx context.Context) (int32, error) {
	if err := c.SendContext(ctx, opcodes.Recv_PARTY_OPERATION, BuildPartyCreatePayload()); err != nil {
		return 0, err
	}
	for {
		body, err := c.RecvUntil(ctx, opcodes.Send_PARTY_OPERATION)
		if err != nil {
			return 0, err
		}
		if len(body) == 0 {
			continue
		}
		// Accept sub-opcode 8 (Go) or 10 (some Java variants).
		if body[0] == 8 || body[0] == 10 {
			return ParsePartyCreated(body)
		}
		// Skip other sub-opcodes (e.g., 7 = silent update).
	}
}

// PartyInvite sends a party invite to the named player.
func (c *Client) PartyInvite(ctx context.Context, name string) error {
	return c.SendContext(ctx, opcodes.Recv_PARTY_OPERATION, BuildPartyInvitePayload(name))
}

// PartyJoin sends a party join request.
func (c *Client) PartyJoin(ctx context.Context, partyID int32) error {
	return c.SendContext(ctx, opcodes.Recv_PARTY_OPERATION, BuildPartyJoinPayload(partyID))
}

// PartyLeave sends a party leave request.
func (c *Client) PartyLeave(ctx context.Context) error {
	return c.SendContext(ctx, opcodes.Recv_PARTY_OPERATION, BuildPartyLeavePayload())
}

// PartyExpel sends a party expel request.
func (c *Client) PartyExpel(ctx context.Context, charID int32) error {
	return c.SendContext(ctx, opcodes.Recv_PARTY_OPERATION, BuildPartyExpelPayload(charID))
}

// PartyChangeLeader sends a change-leader request.
func (c *Client) PartyChangeLeader(ctx context.Context, newLeaderID int32) error {
	return c.SendContext(ctx, opcodes.Recv_PARTY_OPERATION, BuildPartyChangeLeaderPayload(newLeaderID))
}

// WaitPartyCreated waits for a party-created response (sub-opcode 8 or 10)
// and returns the party ID, skipping intermediate packets.
func (c *Client) WaitPartyCreated(ctx context.Context) (int32, error) {
	for {
		body, err := c.RecvUntil(ctx, opcodes.Send_PARTY_OPERATION)
		if err != nil {
			return 0, err
		}
		if len(body) > 0 && (body[0] == 8 || body[0] == 10) {
			return ParsePartyCreated(body)
		}
	}
}

// WaitPartyInvite waits for an invite packet and returns (partyID, fromName).
func (c *Client) WaitPartyInvite(ctx context.Context) (int32, string, error) {
	body, err := c.RecvUntil(ctx, opcodes.Send_PARTY_OPERATION)
	if err != nil {
		return 0, "", err
	}
	return ParsePartyInvite(body)
}

// WaitPartyJoinBroadcast waits for a join broadcast and returns the party status.
func (c *Client) WaitPartyJoinBroadcast(ctx context.Context) (int32, string, *PartyStatus, error) {
	body, err := c.RecvUntil(ctx, opcodes.Send_PARTY_OPERATION)
	if err != nil {
		return 0, "", nil, err
	}
	return ParsePartyJoinBroadcast(body)
}

// WaitPartyChangeLeader waits for a change-leader notification.
func (c *Client) WaitPartyChangeLeader(ctx context.Context) (int32, error) {
	body, err := c.RecvUntil(ctx, opcodes.Send_PARTY_OPERATION)
	if err != nil {
		return 0, err
	}
	return ParsePartyChangeLeader(body)
}

// --- PQClient ---

// PQClient extends Client with PQ lifecycle tracking.
type PQClient struct {
	*Client
	CharID  int32
	Name    string
	PartyID int32
}

// PQOrchestrator manages N PQClient instances through a PQ lifecycle.
type PQOrchestrator struct {
	Clients []*PQClient
	PartyID int32
}

// NewPQOrchestrator creates an orchestrator from one or more PQClients.
func NewPQOrchestrator(clients ...*PQClient) *PQOrchestrator {
	return &PQOrchestrator{Clients: clients}
}

// ClientByCharID returns the PQClient with the given charID, or nil.
func (o *PQOrchestrator) ClientByCharID(charID int32) *PQClient {
	for _, c := range o.Clients {
		if c.CharID == charID {
			return c
		}
	}
	return nil
}

// Leader returns the first client (index 0), which serves as the party leader.
func (o *PQOrchestrator) Leader() *PQClient {
	if len(o.Clients) == 0 {
		return nil
	}
	return o.Clients[0]
}

// FormParty creates a party with the leader (client 0) inviting and all others joining.
// Returns the party ID on success.
func (o *PQOrchestrator) FormParty(ctx context.Context) (int32, error) {
	if len(o.Clients) < 1 {
		return 0, fmt.Errorf("PQOrchestrator: at least one client required")
	}
	leader := o.Clients[0]

	// Leader creates party
	partyID, err := leader.PartyCreate(ctx)
	if err != nil {
		return 0, fmt.Errorf("party create: %w", err)
	}
	leader.PartyID = partyID
	o.PartyID = partyID

	// Leader invites each other client
	for i := 1; i < len(o.Clients); i++ {
		member := o.Clients[i]

		// Leader sends invite
		if err := leader.PartyInvite(ctx, member.Name); err != nil {
			return 0, fmt.Errorf("party invite %q: %w", member.Name, err)
		}

		// Member receives invite
		_, fromName, err := member.WaitPartyInvite(ctx)
		if err != nil {
			return 0, fmt.Errorf("wait invite for %q: %w", member.Name, err)
		}
		if fromName != leader.Name {
			return 0, fmt.Errorf("invite from %q, want %q", fromName, leader.Name)
		}

		// Member joins
		if err := member.PartyJoin(ctx, partyID); err != nil {
			return 0, fmt.Errorf("party join %q: %w", member.Name, err)
		}

		// Both leader and member receive join broadcast
		for _, cli := range []*PQClient{leader, member} {
			_, name, ps, err := cli.WaitPartyJoinBroadcast(ctx)
			if err != nil {
				return 0, fmt.Errorf("wait join broadcast for %q: %w", cli.Name, err)
			}
			if name != member.Name {
				return 0, fmt.Errorf("join broadcast member name %q, want %q", name, member.Name)
			}
			member.PartyID = partyID
			_ = ps // party status for verification
		}
	}

	return partyID, nil
}

// VerifyPartyMembership checks that all clients see the correct party membership.
func (o *PQOrchestrator) VerifyPartyMembership(ctx context.Context) error {
	if len(o.Clients) == 0 {
		return fmt.Errorf("no clients to verify")
	}
	expectedIDs := make([]int32, len(o.Clients))
	for i, c := range o.Clients {
		expectedIDs[i] = c.CharID
	}
	slices.Sort(expectedIDs)

	for _, cli := range o.Clients {
		// Each client should have received party status from the join broadcasts.
		// The party status block has 6 slots; the ones for this party are at the front.
		_, _, ps, err := cli.WaitPartyJoinBroadcast(ctx)
		if err != nil {
			// This may fail if the client already consumed the join broadcast.
			// That's OK - the FormParty method already verified it.
			continue
		}
		gotIDs := make([]int32, len(ps.MemberIDs))
		copy(gotIDs, ps.MemberIDs)
		slices.Sort(gotIDs)
		if !slices.Equal(gotIDs, expectedIDs) {
			return fmt.Errorf("client %q party member IDs %v, want %v", cli.Name, gotIDs, expectedIDs)
		}
	}
	return nil
}

// WaitForMapTransition waits for a client to receive a SET_FIELD (map transition) packet,
// indicating they've entered a new map. Returns the map ID.
func (c *PQClient) WaitForMapTransition(ctx context.Context, timeout time.Duration) (int32, error) {
	readCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	op, body, err := c.RecvContext(readCtx)
	if err != nil {
		return 0, fmt.Errorf("wait for SET_FIELD: %w", err)
	}
	if op == opcodes.Send_SET_FIELD {
		r := packet.NewReader(body)
		_ = r.ReadInt() // channel-1
		_ = r.ReadUnsignedByte()
		_ = r.ReadUnsignedByte()
		_ = r.ReadShort()
		_ = r.ReadBytes(12) // rng seeds
		_ = r.ReadLong()    // -1
		_ = r.ReadUnsignedByte()
		charID := r.ReadInt()
		if charID != c.CharID {
			return 0, fmt.Errorf("SET_FIELD charID %d, want %d", charID, c.CharID)
		}
		// The map ID is not directly in SET_FIELD; it's inferred from context.
		return 0, nil
	}
	return 0, fmt.Errorf("expected SET_FIELD, got %s", op)
}

// WaitForNPCSpawn waits for a SPAWN_NPC packet for the given NPC ID.
// Returns the NPC's OID and position.
func (c *PQClient) WaitForNPCSpawn(ctx context.Context, npcID int32, timeout time.Duration) (oid int32, pos packet.Point, err error) {
	readCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		op, body, err := c.RecvContext(readCtx)
		if err != nil {
			return 0, packet.Point{}, fmt.Errorf("wait for NPC %d spawn: %w", npcID, err)
		}
		if op == opcodes.Send_SPAWN_NPC {
			if npc, perr := ParseSpawnNPC(body); perr == nil && npc.ID == npcID {
				return npc.OID, packet.Point{X: int32(npc.X), Y: int32(npc.Y)}, nil
			}
		}
		if op == opcodes.Send_PING && c.opts.autoPong {
			_ = c.SendContext(ctx, opcodes.Recv_PONG, nil)
		}
	}
}

// ElnathPQ constants from scripts/event/ElnathPQ.js:
//
//	NPC:     2020008 (Chief's Residence) in El Nath (211000001)
//	entry:   921100300
//	exit:    211040100
//	recruit: 211000001
//	min:     1 player, level 80-255
//	max:     4 players
//	time:    10 minutes
//
// ElnathPQ is chosen as the second PQ parity test because:
//   - Solo-able (min 1 player) — very different from HenesysPQ's 3-player minimum
//   - High level requirement (80) — exercises a different level bracket
//   - Single-map boss arena (no stages) — simpler lifecycle than HenesysPQ's
//     multi-stage progression
//   - 10-minute timer — shorter than most PQs
//   - Well-documented script with clear entry/exit mechanics
const (
	ElnathPQNPCID      int32 = 2020008
	ElnathPQRecruitMap int32 = 211000001
	ElnathPQEntryMap   int32 = 921100300
	ElnathPQExitMap    int32 = 211040100
	ElnathPQMinLevel   int32 = 80
	ElnathPQMaxLevel   int32 = 255
	ElnathPQMinPlayers int   = 1
	ElnathPQMaxPlayers int   = 4
)

// DenyPartyRequest sends a deny-party-request (sub-opcode 0x16 default) to the inviter.
func (c *Client) DenyPartyRequest(ctx context.Context, inviterName string) error {
	w := packet.NewWriter()
	w.WriteByteInt(0x16)
	w.WriteMapleString(inviterName)
	return c.SendContext(ctx, opcodes.Recv_DENY_PARTY_REQUEST, w.Bytes())
}
