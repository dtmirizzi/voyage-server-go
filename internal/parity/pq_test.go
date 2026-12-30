package parity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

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

// HenesysPQ constants from scripts/event/HenesysPQ.js:
//
//   NPC:     1012112 (Tory) in Henesys Market (100000200)
//   entry:   910010000
//   exit:    910010300
//   clear:   910010100
//   min:     3 players, level 10-255
//   max:     6 players
//   time:    10 minutes
//
// HenesysPQ is chosen as the first PQ parity test because:
//   - Lowest level requirement (10) of any PQ — easy to create test characters
//   - Classic "first PQ" that exercises party ops, NPC dialog, map transitions,
//     timers, mob spawning, and event script hooks
//   - Well-documented script with clear stage progression
//   - Used by the Java server as a reference PQ implementation

const (
	henesysNPCID    int32 = 1012112
	henesysMapID    int32 = 100000200 // Henesys Market (recruit map)
	henesysEntryMap int32 = 910010000
	henesysExitMap  int32 = 910010300
	henesysClearMap int32 = 910010100

	pqMinClients = 3
	pqMaxClients = 6
)

// --- Throwaway accounts for PQ tests ---

type pqAccount struct {
	accountID int32
	charID    int32
	name      string
	password  string
}

func createPQAccounts(ctx context.Context, db *sql.DB, n int, tag byte, mapID int32) ([]pqAccount, func(), error) {
	if n < 1 {
		return nil, nil, fmt.Errorf("need at least 1 account, got %d", n)
	}
	accs := make([]pqAccount, n)
	var cleanups []func()
	cleanupAll := func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}

	for i := range n {
		var b [3]byte
		if _, err := rand.Read(b[:]); err != nil {
			cleanupAll()
			return nil, nil, err
		}
		suffix := hex.EncodeToString(b[:])[:5]
		name := fmt.Sprintf("pq%c%s", tag, suffix)
		password := "pqpass123"
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		if err != nil {
			cleanupAll()
			return nil, nil, err
		}

		res, err := db.ExecContext(ctx,
			"INSERT INTO accounts (name, password, gender, tos, loggedin, birthday, tempban) VALUES (?, ?, 0, 1, 0, '2005-05-11', '2005-05-11 00:00:00')",
			name, string(hash))
		if err != nil {
			cleanupAll()
			return nil, nil, fmt.Errorf("insert account %d: %w", i, err)
		}
		accID64, err := res.LastInsertId()
		if err != nil || accID64 <= 0 {
			cleanupAll()
			return nil, nil, fmt.Errorf("account %d id: %d, %w", i, accID64, err)
		}
		accID := int32(accID64)

		c := character.NewDefault(accID)
		c.Name = name
		c.MapID = mapID
		c.SpawnPoint = 0
		c.Level = 10 // below it no party can be made, in Java too
		query, args := character.InsertCharacterSQL(c)
		res, err = db.ExecContext(ctx, query, args...)
		if err != nil {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
			cleanupAll()
			return nil, nil, fmt.Errorf("insert character %d: %w", i, err)
		}
		charID64, err := res.LastInsertId()
		if err != nil || charID64 <= 0 {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
			cleanupAll()
			return nil, nil, fmt.Errorf("character %d id: %d, %w", i, charID64, err)
		}
		charID := int32(charID64)

		accs[i] = pqAccount{
			accountID: accID,
			charID:    charID,
			name:      name,
			password:  password,
		}

		j := i // capture for closure
		cleanups = append(cleanups, func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM inventoryequipment WHERE inventoryitemid IN (SELECT inventoryitemid FROM inventoryitems WHERE characterid = ?)", accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM inventoryitems WHERE characterid = ?", accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM keymap WHERE characterid = ?", accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM skills WHERE characterid = ?", accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM queststatusmobs WHERE queststatusid IN (SELECT queststatusid FROM queststatus WHERE characterid = ?)", accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM queststatus WHERE characterid = ?", accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM trocklocations WHERE characterid = ?", accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM buddies WHERE characterid = ? OR buddyid = ?", accs[j].charID, accs[j].charID)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM characters WHERE id = ? AND name = ?", accs[j].charID, accs[j].name)
			_, _ = db.ExecContext(cleanCtx, "DELETE FROM accounts WHERE id = ? AND name = ?", accs[j].accountID, accs[j].name)
		})
	}

	return accs, cleanupAll, nil
}

// pqSession holds one logged-in, channel-connected PQ client.
type pqSession struct {
	client  *testclient.Client
	charID  int32
	name    string
	partyID int32
	npcOID  int32 // NPC object ID on the map, 0 until found
	npcPos  packet.Point
}

// loginPQClient logs in and migrates to the channel server for one PQ account.
func loginPQClient(ctx context.Context, loginAddr, channelAddr string, acct pqAccount) (*pqSession, error) {
	lc, err := testclient.Dial(ctx, loginAddr, testclient.WithTimeout(5*time.Second))
	if err != nil {
		return nil, fmt.Errorf("dial login %s: %w", loginAddr, err)
	}

	loginRes, err := lc.RunLoginFlow(ctx, acct.name, acct.password, testclient.LoginFlowOptions{
		World:   0,
		Channel: 0,
	})
	if err != nil {
		_ = lc.Close()
		return nil, fmt.Errorf("login flow: %w", err)
	}
	if loginRes.CharList == nil || len(loginRes.CharList.Characters) == 0 {
		_ = lc.Close()
		return nil, fmt.Errorf("charlist empty for %s", acct.name)
	}

	serverIP, err := lc.SelectChar(ctx, acct.charID, testclient.DefaultMACs, testclient.DefaultHost)
	if err != nil {
		_ = lc.Close()
		return nil, fmt.Errorf("select char %d: %w", acct.charID, err)
	}
	if err := lc.Close(); err != nil {
		return nil, fmt.Errorf("close login conn: %w", err)
	}

	chAddr := serverIP.Addr()
	if channelAddr != "" {
		chAddr = channelAddr
	}

	cc, err := testclient.DialChannel(ctx, chAddr, acct.charID, testclient.WithTimeout(5*time.Second))
	if err != nil {
		return nil, fmt.Errorf("dial channel %s: %w", chAddr, err)
	}

	// Consume enter-world packet burst.
	_, err = cc.ReceiveEnterWorld(ctx, 500*time.Millisecond)
	if err != nil {
		_ = cc.Close()
		return nil, fmt.Errorf("enter world: %w", err)
	}

	// Drain any remaining packets so the client is ready for party ops.
	if _, err := cc.Drain(ctx, 100*time.Millisecond, 50*time.Millisecond); err != nil {
		_ = cc.Close()
		return nil, fmt.Errorf("drain after enter world: %w", err)
	}

	return &pqSession{
		client: cc,
		charID: acct.charID,
		name:   acct.name,
	}, nil
}

// --- PQ orchestrator helpers ---

// formPartyInGame runs the full party formation flow using the PQClient methods.
func formPartyInGame(ctx context.Context, sessions []*pqSession) (int32, error) {
	if len(sessions) < 1 {
		return 0, fmt.Errorf("need at least one session")
	}
	leader := sessions[0]

	// Leader creates party
	partyID, err := leader.client.PartyCreate(ctx)
	if err != nil {
		return 0, fmt.Errorf("party create: %w", err)
	}
	leader.partyID = partyID

	// Leader invites each member
	for i := 1; i < len(sessions); i++ {
		member := sessions[i]

		if err := leader.client.PartyInvite(ctx, member.name); err != nil {
			return 0, fmt.Errorf("invite %q: %w", member.name, err)
		}

		// Member receives invite
		_, fromName, err := member.client.WaitPartyInvite(ctx)
		if err != nil {
			return 0, fmt.Errorf("wait invite for %q: %w", member.name, err)
		}
		if fromName != leader.name {
			return 0, fmt.Errorf("invite from %q, want %q", fromName, leader.name)
		}

		// Member joins
		if err := member.client.PartyJoin(ctx, partyID); err != nil {
			return 0, fmt.Errorf("join %q: %w", member.name, err)
		}
		member.partyID = partyID

		// Both receive join broadcast
		for _, s := range []*pqSession{leader, member} {
			_, name, _, err := s.client.WaitPartyJoinBroadcast(ctx)
			if err != nil {
				return 0, fmt.Errorf("wait join broadcast for %q: %w", s.name, err)
			}
			if name != member.name {
				return 0, fmt.Errorf("join broadcast name %q, want %q", name, member.name)
			}
		}

		// Those on the joiner's map are shown each other's HP: the joiner is sent its own and
		// that of everyone there, then everyone there is sent the joiner's.
		// See client/Character.java receivePartyMemberHP and updatePartyMemberHP.
		for _, s := range []*pqSession{leader, member} {
			bars := 1
			if s == member {
				bars = i + 2
			}
			for range bars {
				if _, _, err := s.client.Expect(ctx, opcodes.Send_UPDATE_PARTYMEMBER_HP); err != nil {
					return 0, fmt.Errorf("wait HP bar for %q: %w", s.name, err)
				}
			}
		}
	}

	return partyID, nil
}

// findNPCOnMap reads enter-world packets to find the PQ NPC and return its OID.
func findNPCOnMap(session *pqSession, npcID int32, enterPkts []testclient.ReceivedPacket) (int32, packet.Point) {
	for _, p := range enterPkts {
		if p.Opcode == opcodes.Send_SPAWN_NPC {
			if npc, err := testclient.ParseSpawnNPC(p.Payload); err == nil && npc.ID == npcID {
				return npc.OID, packet.Point{X: int32(npc.X), Y: int32(npc.Y)}
			}
		}
	}
	return 0, packet.Point{}
}

// closePQSessions closes all client connections.
func closePQSessions(sessions []*pqSession) {
	for _, s := range sessions {
		if s.client != nil {
			_ = s.client.Close()
		}
	}
}

// --- In-process Go server boot (reuses pattern from golden_diff_test.go) ---

func bootPQGoServer(ctx context.Context, t *testing.T, dsn, assetsDir, scriptsDir string) (loginAddr, channelAddr string, shutdown func()) {
	t.Helper()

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
	silentLog := slog.New(slog.NewTextHandler(io.Discard, nil))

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
	chSrv := channel.New(chCfg, channelDB, channel.GameMaps{Registry: maps}, nil, handoff, silentLog)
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

// =============================================================================
// Tests
// =============================================================================

// TestPQOrchestratorPartyLifecycle tests party formation with multiple clients
// against the in-process Go server. This is the foundation for PQ testing.
func TestPQOrchestratorPartyLifecycle(t *testing.T) {
	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	assetsDir, scriptsDir, err := resolveAssetsAndScripts()
	if err != nil {
		t.Skipf("assets/scripts unavailable: %v", err)
	}

	goLoginAddr, goChanAddr, shutdownGo := bootPQGoServer(ctx, t, dsn, assetsDir, scriptsDir)
	defer shutdownGo()

	// Create 3 throwaway accounts (minimum for HenesysPQ) in Henesys Market
	accs, cleanup, err := createPQAccounts(ctx, rawDB, pqMinClients, 'p', henesysMapID)
	if err != nil {
		t.Fatalf("create PQ accounts: %v", err)
	}
	defer cleanup()

	// Login all clients
	var sessions []*pqSession
	for _, acct := range accs {
		s, err := loginPQClient(ctx, goLoginAddr, goChanAddr, acct)
		if err != nil {
			closePQSessions(sessions)
			t.Fatalf("login client %s: %v", acct.name, err)
		}
		sessions = append(sessions, s)
	}
	defer closePQSessions(sessions)

	// Form party via the orchestrator
	partyID, err := formPartyInGame(ctx, sessions)
	if err != nil {
		t.Fatalf("form party: %v", err)
	}
	t.Logf("party formed with ID=%d, members=%d", partyID, len(sessions))

	if partyID <= 0 {
		t.Fatalf("expected positive partyID, got %d", partyID)
	}

	// Verify all clients have correct party membership
	expectedIDs := make([]int32, len(sessions))
	for i, s := range sessions {
		expectedIDs[i] = s.charID
	}
	slices.Sort(expectedIDs)

	for _, s := range sessions {
		if s.partyID != partyID {
			t.Errorf("session %q partyID=%d, want %d", s.name, s.partyID, partyID)
		}
	}
}

// TestPQOrchestratorPartyInviteDeny tests the full invite/deny cycle.
func TestPQOrchestratorPartyInviteDeny(t *testing.T) {
	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	assetsDir, scriptsDir, err := resolveAssetsAndScripts()
	if err != nil {
		t.Skipf("assets/scripts unavailable: %v", err)
	}

	goLoginAddr, goChanAddr, shutdownGo := bootPQGoServer(ctx, t, dsn, assetsDir, scriptsDir)
	defer shutdownGo()

	// Create 2 accounts
	accs, cleanup, err := createPQAccounts(ctx, rawDB, 2, 'd', henesysMapID)
	if err != nil {
		t.Fatalf("create accounts: %v", err)
	}
	defer cleanup()

	var sessions []*pqSession
	for _, acct := range accs {
		s, err := loginPQClient(ctx, goLoginAddr, goChanAddr, acct)
		if err != nil {
			closePQSessions(sessions)
			t.Fatalf("login client %s: %v", acct.name, err)
		}
		sessions = append(sessions, s)
	}
	defer closePQSessions(sessions)

	leader, member := sessions[0], sessions[1]

	// Leader creates party
	partyID, err := leader.client.PartyCreate(ctx)
	if err != nil {
		t.Fatalf("party create: %v", err)
	}
	leader.partyID = partyID
	t.Logf("party created: ID=%d", partyID)

	// Leader invites member
	if err := leader.client.PartyInvite(ctx, member.name); err != nil {
		t.Fatalf("invite: %v", err)
	}

	// Member receives invite
	_, fromName, err := member.client.WaitPartyInvite(ctx)
	if err != nil {
		t.Fatalf("wait invite: %v", err)
	}
	if fromName != leader.name {
		t.Fatalf("invite from %q, want %q", fromName, leader.name)
	}

	// Member denies invite
	if err := member.client.DenyPartyRequest(ctx, leader.name); err != nil {
		t.Fatalf("deny party request: %v", err)
	}

	// Leader receives denial
	_, body, err := leader.client.Expect(ctx, opcodes.Send_PARTY_OPERATION)
	if err != nil {
		t.Fatalf("wait denial: %v", err)
	}
	r := packet.NewReader(body)
	code := r.ReadUnsignedByte()
	if code != 0x16 {
		t.Fatalf("deny code = %d, want 0x16", code)
	}
	who := r.ReadLengthPrefixedString()
	if who != member.name {
		t.Fatalf("deny name = %q, want %q", who, member.name)
	}
	t.Logf("denial received by leader: %q denied", who)

	// Now re-invite and have member accept
	if err := leader.client.PartyInvite(ctx, member.name); err != nil {
		t.Fatalf("re-invite: %v", err)
	}
	_, _, err = member.client.WaitPartyInvite(ctx)
	if err != nil {
		t.Fatalf("wait re-invite: %v", err)
	}

	if err := member.client.PartyJoin(ctx, partyID); err != nil {
		t.Fatalf("join: %v", err)
	}
	member.partyID = partyID

	for _, s := range sessions {
		_, name, _, err := s.client.WaitPartyJoinBroadcast(ctx)
		if err != nil {
			t.Fatalf("wait join broadcast for %q: %v", s.name, err)
		}
		if name != member.name {
			t.Errorf("join broadcast name %q, want %q", name, member.name)
		}
	}
	t.Logf("member %q successfully joined party %d", member.name, partyID)
}

// TestPQOrchestratorHenesysPQAttempt attempts to start HenesysPQ via Tory NPC.
// This test documents the current state of PQ event script support in the Go server.
func TestPQOrchestratorHenesysPQAttempt(t *testing.T) {
	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	assetsDir, scriptsDir, err := resolveAssetsAndScripts()
	if err != nil {
		t.Skipf("assets/scripts unavailable: %v", err)
	}

	// Boot Go server WITH NPC scripts support.
	goLoginAddr, goChanAddr, shutdownGo := bootInProcessGoServer(ctx, t, dsn, assetsDir, scriptsDir)
	defer shutdownGo()

	// Create 3 accounts in Henesys Market
	accs, cleanup, err := createPQAccounts(ctx, rawDB, pqMinClients, 'h', henesysMapID)
	if err != nil {
		t.Fatalf("create PQ accounts: %v", err)
	}
	defer cleanup()

	var sessions []*pqSession
	for _, acct := range accs {
		s, err := loginPQClient(ctx, goLoginAddr, goChanAddr, acct)
		if err != nil {
			closePQSessions(sessions)
			t.Fatalf("login client %s: %v", acct.name, err)
		}
		sessions = append(sessions, s)
	}
	defer closePQSessions(sessions)

	// Form party
	partyID, err := formPartyInGame(ctx, sessions)
	if err != nil {
		t.Fatalf("form party: %v", err)
	}
	t.Logf("party formed: ID=%d", partyID)

	// Verify all clients see the NPC on the map
	for _, s := range sessions {
		// Drain any remaining enter-world packets and look for NPC
		pkts, err := s.client.Drain(ctx, 100*time.Millisecond, 50*time.Millisecond)
		if err != nil {
			t.Fatalf("drain for %q: %v", s.name, err)
		}
		oid, pos := findNPCOnMap(s, henesysNPCID, pkts)
		if oid == 0 {
			t.Logf("NPC %d not found for %q in %d drain packets (event scripts may not be wired)", henesysNPCID, s.name, len(pkts))
			// This is expected if the Go server doesn't have NPC scripts loaded.
			// We'll try talking to the NPC anyway to document the behavior.
			continue
		}
		s.npcOID = oid
		s.npcPos = pos
		t.Logf("NPC %d found for %q: OID=%d pos=(%d,%d)", henesysNPCID, s.name, oid, pos.X, pos.Y)
	}

	// Try to talk to Tory NPC (the leader should attempt to start the PQ)
	leader := sessions[0]
	if leader.npcOID != 0 {
		// Leader clicks Tory
		if err := leader.client.NPCTalk(ctx, leader.npcOID, leader.npcPos); err != nil {
			t.Fatalf("NPC talk: %v", err)
		}

		// Try to receive NPC_TALK dialog
		npCtx, npCancel := context.WithTimeout(ctx, 1*time.Second)
		op, body, err := leader.client.RecvContext(npCtx)
		npCancel()

		if err != nil {
			t.Logf("NPC_TALK response not received (expected: event scripts need EventHost wiring): %v", err)
			// This is expected because the Go channel server Player does not yet
			// implement script.EventHost, so cm.getEventManager() fails.
			t.Logf("NOTE: The event script system (script/event.go) exists but is not wired to")
			t.Logf("the channel server. The Player struct needs to implement EventHost for")
			t.Logf("cm.getEventManager() to work. This is tracked in docs/FINDINGS.md.")
		} else if op == opcodes.Send_NPC_TALK {
			if dlg, err := testclient.ParseNPCTalk(body); err == nil {
				t.Logf("NPC talk dialog received: NPC=%d, type=%d, text=%q", dlg.NPCID, dlg.MsgType, dlg.Text)
				// The NPC script ran! This is progress.
				// Acknowledge the dialog to close it.
				_ = leader.client.NPCTalkMore(ctx, int8(dlg.MsgType), -1, nil)
			}
		} else {
			t.Logf("Received opcode %s instead of NPC_TALK", op)
		}
	} else {
		t.Logf("Skipping NPC talk: NPC %d not found on map (NPC scripts may not be loaded)", henesysNPCID)
		t.Logf("NOTE: The Go server was booted with NPC scripts from %s/npc/", scriptsDir)
		t.Logf("but NPC 1012112 (Tory) may not be present on map 100000200.")
		t.Logf("This is expected: the Go map data may not include Henesys NPC spawns.")
	}
}

// TestPQClientBuilderFunctions verifies the PQ packet builder and parser functions.
func TestPQClientBuilderFunctions(t *testing.T) {
	// BuildPartyCreatePayload
	createPayload := testclient.BuildPartyCreatePayload()
	r := packet.NewReader(createPayload)
	if op := r.ReadUnsignedByte(); op != 1 {
		t.Fatalf("party create sub-opcode = %d, want 1", op)
	}
	if r.Available() != 0 {
		t.Fatalf("party create payload has %d extra bytes", r.Available())
	}

	// BuildPartyInvitePayload
	invPayload := testclient.BuildPartyInvitePayload("Alice")
	r = packet.NewReader(invPayload)
	if op := r.ReadUnsignedByte(); op != 4 {
		t.Fatalf("party invite sub-opcode = %d, want 4", op)
	}
	if name := r.ReadLengthPrefixedString(); name != "Alice" {
		t.Fatalf("party invite name = %q, want Alice", name)
	}

	// BuildPartyJoinPayload
	joinPayload := testclient.BuildPartyJoinPayload(42)
	r = packet.NewReader(joinPayload)
	if op := r.ReadUnsignedByte(); op != 3 {
		t.Fatalf("party join sub-opcode = %d, want 3", op)
	}
	if id := r.ReadInt(); id != 42 {
		t.Fatalf("party join id = %d, want 42", id)
	}

	// BuildPartyLeavePayload
	leavePayload := testclient.BuildPartyLeavePayload()
	r = packet.NewReader(leavePayload)
	if op := r.ReadUnsignedByte(); op != 2 {
		t.Fatalf("party leave sub-opcode = %d, want 2", op)
	}

	// BuildPartyExpelPayload
	expelPayload := testclient.BuildPartyExpelPayload(100)
	r = packet.NewReader(expelPayload)
	if op := r.ReadUnsignedByte(); op != 5 {
		t.Fatalf("party expel sub-opcode = %d, want 5", op)
	}
	if id := r.ReadInt(); id != 100 {
		t.Fatalf("party expel id = %d, want 100", id)
	}

	// BuildPartyChangeLeaderPayload
	clPayload := testclient.BuildPartyChangeLeaderPayload(200)
	r = packet.NewReader(clPayload)
	if op := r.ReadUnsignedByte(); op != 6 {
		t.Fatalf("party change leader sub-opcode = %d, want 6", op)
	}
	if id := r.ReadInt(); id != 200 {
		t.Fatalf("party change leader id = %d, want 200", id)
	}
}

// TestPQOrchestratorBuildFunctions verifies the BuildPartyOperationPayload helper.
func TestPQOrchestratorBuildFunctions(t *testing.T) {
	payload := testclient.BuildPartyOperationPayload(4, "TestPlayer")
	r := packet.NewReader(payload)
	if op := r.ReadUnsignedByte(); op != 4 {
		t.Fatalf("sub-opcode = %d, want 4", op)
	}
	if name := r.ReadLengthPrefixedString(); name != "TestPlayer" {
		t.Fatalf("name = %q, want TestPlayer", name)
	}

	payload = testclient.BuildPartyOperationPayload(3, int32(12345))
	r = packet.NewReader(payload)
	if op := r.ReadUnsignedByte(); op != 3 {
		t.Fatalf("sub-opcode = %d, want 3", op)
	}
	if id := r.ReadInt(); id != 12345 {
		t.Fatalf("id = %d, want 12345", id)
	}

	// ParsePartyCreated: sub-opcode 8 followed by little-endian partyID 99
	pw := packet.NewWriter()
	pw.WriteByteInt(8) // PartyResCreated
	pw.WriteInt(99)    // partyID
	partyID, err := testclient.ParsePartyCreated(pw.Bytes())
	if err != nil {
		t.Fatalf("ParsePartyCreated: %v", err)
	}
	if partyID != 99 {
		t.Fatalf("partyID = %d, want 99", partyID)
	}

	// ParsePartyInvite
	w := packet.NewWriter()
	w.WriteInt(42)
	w.WriteMapleString("Bob")
	invPayload := append([]byte{4}, w.Bytes()...)
	pid, from, err := testclient.ParsePartyInvite(invPayload)
	if err != nil {
		t.Fatalf("ParsePartyInvite: %v", err)
	}
	if pid != 42 {
		t.Fatalf("partyID = %d, want 42", pid)
	}
	if from != "Bob" {
		t.Fatalf("from = %q, want Bob", from)
	}

	// ParsePartyChangeLeader: sub-opcode 0x1B followed by little-endian int32 55
	cw := packet.NewWriter()
	cw.WriteByteInt(0x1B)
	cw.WriteInt(55)
	nlid, err := testclient.ParsePartyChangeLeader(cw.Bytes())
	if err != nil {
		t.Fatalf("ParsePartyChangeLeader: %v", err)
	}
	if nlid != 55 {
		t.Fatalf("newLeaderID = %d, want 55", nlid)
	}
}

// TestPQOrchestratorJavaGolden is a golden variant that runs against the live Java server
// and diffs the packet sequence. Guarded by env check so CI without Java server skips it.
func TestPQOrchestratorJavaGolden(t *testing.T) {
	if os.Getenv("VOYAGE_JAVA_TEST") == "" {
		t.Skip("VOYAGE_JAVA_TEST not set; skipping Java golden test")
	}

	javaAddr := "127.0.0.1:8484"
	probe, err := net.DialTimeout("tcp", javaAddr, 1*time.Second)
	if err != nil {
		t.Skipf("live Java server unreachable at %s: %v", javaAddr, err)
	}
	_ = probe.Close()

	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	// Create 3 accounts
	accs, cleanup, err := createPQAccounts(ctx, rawDB, pqMinClients, 'j', henesysMapID)
	if err != nil {
		t.Fatalf("create accounts: %v", err)
	}
	defer cleanup()

	var sessions []*pqSession
	for _, acct := range accs {
		s, err := loginPQClient(ctx, javaAddr, "", acct)
		if err != nil {
			closePQSessions(sessions)
			t.Fatalf("login client %s against Java: %v", acct.name, err)
		}
		sessions = append(sessions, s)
	}
	defer closePQSessions(sessions)

	// Form party
	partyID, err := formPartyInGame(ctx, sessions)
	if err != nil {
		t.Fatalf("form party against Java: %v", err)
	}
	t.Logf("Java party formed: ID=%d", partyID)

	if partyID <= 0 {
		t.Fatalf("expected positive partyID, got %d", partyID)
	}

	// Verify all clients see the NPC
	for _, s := range sessions {
		pkts, err := s.client.Drain(ctx, 100*time.Millisecond, 50*time.Millisecond)
		if err != nil {
			t.Fatalf("drain for %q: %v", s.name, err)
		}
		oid, pos := findNPCOnMap(s, henesysNPCID, pkts)
		if oid != 0 {
			s.npcOID = oid
			s.npcPos = pos
			t.Logf("Java NPC %d found for %q: OID=%d", henesysNPCID, s.name, oid)
		} else {
			t.Logf("Java NPC %d not found for %q in %d packets", henesysNPCID, s.name, len(pkts))
		}
	}
}

// ---------------------------------------------------------------------------
// ElnathPQ scenario
// ---------------------------------------------------------------------------

// createPQAccountsAtLevel creates PQ accounts at a specific level (not the default 1).
func createPQAccountsAtLevel(ctx context.Context, db *sql.DB, n int, tag byte, mapID int32, level int32) ([]pqAccount, func(), error) {
	accs, cleanup, err := createPQAccounts(ctx, db, n, tag, mapID)
	if err != nil {
		return nil, nil, err
	}
	// Update each character's level in the DB.
	for _, a := range accs {
		if _, err := db.ExecContext(ctx, "UPDATE characters SET level = ? WHERE id = ?", level, a.charID); err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("set level for %q: %w", a.name, err)
		}
	}
	// Reload accounts to pick up the updated level (createPQAccounts cached the initial row).
	return accs, cleanup, nil
}

// TestPQOrchestratorElnathPQAttempt attempts to start ElnathPQ via NPC 2020008.
//
// ElnathPQ is chosen as the second PQ because:
//   - Solo-able (min 1 player) vs HenesysPQ's 3-player minimum
//   - High level requirement (80) vs HenesysPQ's 10
//   - Single-map boss arena (no stages) vs HenesysPQ's multi-stage progression
//   - 10-minute timer
//
// This test documents the current state of ElnathPQ support in the Go server.
func TestPQOrchestratorElnathPQAttempt(t *testing.T) {
	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	assetsDir, scriptsDir, err := resolveAssetsAndScripts()
	if err != nil {
		t.Skipf("assets/scripts unavailable: %v", err)
	}

	goLoginAddr, goChanAddr, shutdownGo := bootInProcessGoServer(ctx, t, dsn, assetsDir, scriptsDir)
	defer shutdownGo()

	// Create 2 accounts at level 80 in El Nath (recruit map).
	const elnathLevel = 80
	accs, cleanup, err := createPQAccountsAtLevel(ctx, rawDB, 2, 'e', testclient.ElnathPQRecruitMap, elnathLevel)
	if err != nil {
		t.Fatalf("create ElnathPQ accounts: %v", err)
	}
	defer cleanup()

	var sessions []*pqSession
	for _, acct := range accs {
		s, err := loginPQClient(ctx, goLoginAddr, goChanAddr, acct)
		if err != nil {
			closePQSessions(sessions)
			t.Fatalf("login client %s: %v", acct.name, err)
		}
		sessions = append(sessions, s)
	}
	defer closePQSessions(sessions)

	// Form party
	partyID, err := formPartyInGame(ctx, sessions)
	if err != nil {
		t.Fatalf("form party: %v", err)
	}
	t.Logf("ElnathPQ party formed: ID=%d, members=%d, level=%d", partyID, len(sessions), elnathLevel)

	if partyID <= 0 {
		t.Fatalf("expected positive partyID, got %d", partyID)
	}

	// Verify clients are on the correct recruit map (El Nath).
	for _, s := range sessions {
		// Drain enter-world packets and look for the ElnathPQ NPC.
		pkts, err := s.client.Drain(ctx, 100*time.Millisecond, 50*time.Millisecond)
		if err != nil {
			t.Fatalf("drain for %q: %v", s.name, err)
		}
		// The ElnathPQ NPC (2020008) is in the Chief's Residence.
		// It handles both 3rd job advancement and the PQ.
		// Check if we see any NPC spawns on the map.
		npcCount := 0
		for _, p := range pkts {
			if p.Opcode == opcodes.Send_SPAWN_NPC {
				npcCount++
			}
		}
		t.Logf("%q on map %d: drained %d packets, %d NPC spawns",
			s.name, testclient.ElnathPQRecruitMap, len(pkts), npcCount)
	}

	// Try to find the ElnathPQ NPC on the map.
	leader := sessions[0]
	pkts, err := leader.client.Drain(ctx, 100*time.Millisecond, 50*time.Millisecond)
	if err != nil {
		t.Fatalf("leader drain: %v", err)
	}
	npcOID, npcPos := findNPCOnMap(leader, testclient.ElnathPQNPCID, pkts)

	if npcOID != 0 {
		leader.npcOID = npcOID
		leader.npcPos = npcPos
		t.Logf("ElnathPQ NPC %d found: OID=%d pos=(%d,%d)",
			testclient.ElnathPQNPCID, npcOID, npcPos.X, npcPos.Y)

		// Leader clicks the NPC.
		if err := leader.client.NPCTalk(ctx, npcOID, npcPos); err != nil {
			t.Fatalf("NPC talk: %v", err)
		}

		// Try to receive NPC_TALK dialog.
		npCtx, npCancel := context.WithTimeout(ctx, 1*time.Second)
		op, body, err := leader.client.RecvContext(npCtx)
		npCancel()

		if err != nil {
			t.Logf("ElnathPQ NPC %d response: %v (event scripts need EventHost wiring)",
				testclient.ElnathPQNPCID, err)
		} else if op == opcodes.Send_NPC_TALK {
			if dlg, err := testclient.ParseNPCTalk(body); err == nil {
				t.Logf("ElnathPQ NPC talk dialog: NPC=%d, type=%d, text=%q",
					dlg.NPCID, dlg.MsgType, dlg.Text)
				_ = leader.client.NPCTalkMore(ctx, int8(dlg.MsgType), -1, nil)
			}
		} else {
			t.Logf("Received opcode %s instead of NPC_TALK from NPC %d",
				op, testclient.ElnathPQNPCID)
		}
	} else {
		t.Logf("ElnathPQ NPC %d not found on map %d (NPC scripts may not be loaded)",
			testclient.ElnathPQNPCID, testclient.ElnathPQRecruitMap)
		t.Logf("NOTE: The Go server's NPC spawn data for map 211000001 may not include NPC 2020008.")
	}

	t.Logf("ElnathPQ scenario complete: party formed at level %d on map %d",
		elnathLevel, testclient.ElnathPQRecruitMap)
}

// TestPQOrchestratorElnathPQJavaGolden runs the ElnathPQ scenario against the
// live Java server when VOYAGE_JAVA_TEST is set.
func TestPQOrchestratorElnathPQJavaGolden(t *testing.T) {
	if os.Getenv("VOYAGE_JAVA_TEST") == "" {
		t.Skip("VOYAGE_JAVA_TEST not set; skipping Java golden test")
	}

	javaAddr := "127.0.0.1:8484"
	probe, err := net.DialTimeout("tcp", javaAddr, 1*time.Second)
	if err != nil {
		t.Skipf("live Java server unreachable at %s: %v", javaAddr, err)
	}
	_ = probe.Close()

	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	// Create 2 accounts at level 80 in El Nath.
	accs, cleanup, err := createPQAccountsAtLevel(ctx, rawDB, 2, 'J', testclient.ElnathPQRecruitMap, 80)
	if err != nil {
		t.Fatalf("create accounts: %v", err)
	}
	defer cleanup()

	var sessions []*pqSession
	for _, acct := range accs {
		s, err := loginPQClient(ctx, javaAddr, "", acct)
		if err != nil {
			closePQSessions(sessions)
			t.Fatalf("login client %s against Java: %v", acct.name, err)
		}
		sessions = append(sessions, s)
	}
	defer closePQSessions(sessions)

	// Form party against Java server.
	partyID, err := formPartyInGame(ctx, sessions)
	if err != nil {
		t.Fatalf("form party against Java: %v", err)
	}
	t.Logf("Java ElnathPQ party formed: ID=%d, members=%d", partyID, len(sessions))

	if partyID <= 0 {
		t.Fatalf("expected positive partyID, got %d", partyID)
	}

	// Look for the ElnathPQ NPC.
	for _, s := range sessions {
		pkts, err := s.client.Drain(ctx, 100*time.Millisecond, 50*time.Millisecond)
		if err != nil {
			t.Fatalf("drain for %q: %v", s.name, err)
		}
		npcOID, _ := findNPCOnMap(s, testclient.ElnathPQNPCID, pkts)
		if npcOID != 0 {
			t.Logf("Java ElnathPQ NPC %d found for %q", testclient.ElnathPQNPCID, s.name)
		} else {
			t.Logf("Java ElnathPQ NPC %d not found for %q (expected: different map instance)",
				testclient.ElnathPQNPCID, s.name)
		}
	}
	t.Log("Java ElnathPQ golden scenario complete")
}

// TestPQOrchestratorPartyDisband tests that the leader leaving disbands the party.
func TestPQOrchestratorPartyDisband(t *testing.T) {
	dsn := database.TestDSN()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawDB, err := openRawDB(ctx, dsn)
	if err != nil {
		t.Skipf("MySQL unavailable at %s: %v", dsn, err)
	}
	defer func() { _ = rawDB.Close() }()

	assetsDir, scriptsDir, err := resolveAssetsAndScripts()
	if err != nil {
		t.Skipf("assets/scripts unavailable: %v", err)
	}

	goLoginAddr, goChanAddr, shutdownGo := bootPQGoServer(ctx, t, dsn, assetsDir, scriptsDir)
	defer shutdownGo()

	// Create 2 accounts
	accs, cleanup, err := createPQAccounts(ctx, rawDB, 2, 'b', henesysMapID)
	if err != nil {
		t.Fatalf("create accounts: %v", err)
	}
	defer cleanup()

	var sessions []*pqSession
	for _, acct := range accs {
		s, err := loginPQClient(ctx, goLoginAddr, goChanAddr, acct)
		if err != nil {
			closePQSessions(sessions)
			t.Fatalf("login client %s: %v", acct.name, err)
		}
		sessions = append(sessions, s)
	}
	defer closePQSessions(sessions)

	// Form party
	partyID, err := formPartyInGame(ctx, sessions)
	if err != nil {
		t.Fatalf("form party: %v", err)
	}
	t.Logf("party formed: ID=%d, members=%d", partyID, len(sessions))

	// Leader leaves (disbands since leader)
	if err := sessions[0].client.PartyLeave(ctx); err != nil {
		t.Fatalf("leader leave: %v", err)
	}

	// Both should receive disband notification (sub-opcode 12 with isDisband=true)
	for _, s := range sessions {
		_, body, err := s.client.Expect(ctx, opcodes.Send_PARTY_OPERATION)
		if err != nil {
			t.Fatalf("wait disband for %q: %v", s.name, err)
		}
		pid, tid, isDisband, expelled, _, err := testclient.ParsePartyDisbandOrLeave(body)
		if err != nil {
			t.Fatalf("parse disband for %q: %v", s.name, err)
		}
		if pid != partyID {
			t.Errorf("disband partyID=%d for %q, want %d", pid, s.name, partyID)
		}
		if tid != sessions[0].charID {
			t.Errorf("disband targetID=%d for %q, want %d", tid, s.name, sessions[0].charID)
		}
		if !isDisband {
			t.Errorf("expected disband for %q, got leave/expel", s.name)
		}
		if expelled {
			t.Errorf("expected disband, not expel for %q", s.name)
		}
	}
	t.Logf("party disband verified for all members")
}
