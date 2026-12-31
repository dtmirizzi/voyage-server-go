package channel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

const (
	// workTimeout bounds the database work of one packet. It is Hikari's connection
	// timeout in tools/DatabaseConnection.java.
	workTimeout = 30 * time.Second
	// writeTimeout drops a client that stops reading.
	writeTimeout = 30 * time.Second
	// sendQueue is how many packets may wait for a client before it is dropped.
	sendQueue = 4096
)

// session is one connection to a channel. Its state belongs to the goroutine in run. Two
// more goroutines read and write packets, so that any session can send to any other one
// without waiting for its client.
// Port of client/Client.java (Type.CHANNEL) and net/netty/ServerChannelInitializer.java.
type session struct {
	routed bool     // it came by the port that serves every channel, see fleet.go
	npc    *npcTalk // its NPC conversations, nil before the first

	srv            *Server
	ch             *world.Channel
	world, channel int
	conn           net.Conn
	in             *bufio.Reader
	ciphers        *crypto.ClientCiphers
	remoteIP       string // "null" when unknown, as in Java
	hwid           string // of its machine, for the next channel
	log            *slog.Logger
	out            chan []byte // unencrypted packets

	inbox   chan func(*Player) // what others want done with the player, see post
	leaving chan struct{}      // closed when nothing more is done from the inbox
	gone    chan struct{}      // closed when run has ended, with the player saved

	event     atomic.Pointer[script.EventInstance] // the event the player is in
	eventOnce sync.Once
	eventSide *script.Client // see eventClient

	enteredMaps map[int32]bool // maps whose onFirstUserEnter ran this session
	player      *Player        // nil until it entered the world
	moved       bool           // the player went to another channel
	pongs       int            // pong packets received
}

// Port of net/netty/ChannelServerInitializer.java initChannel.
func newSession(srv *Server, ch *world.Channel, conn net.Conn) *session {
	ip := RemoteIP(conn.RemoteAddr())
	return &session{
		srv:      srv,
		ch:       ch,
		world:    ch.WorldID(),
		channel:  ch.ID(),
		conn:     conn,
		in:       bufio.NewReader(conn),
		remoteIP: ip,
		log:      srv.log.With("remote", ip, "channel", ch.ID()),
		out:      make(chan []byte, sendQueue),
		inbox:    make(chan func(*Player), inboxSize),
		leaving:  make(chan struct{}),
		gone:     make(chan struct{}),
	}
}

// RemoteIP formats an address the way Java's getHostAddress does: IPv6 has all 8 groups,
// without padding. It is what a Handoff's machines are known by.
// Port of net/netty/ServerChannelInitializer.java getRemoteAddress.
func RemoteIP(addr net.Addr) string {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return "null"
	}
	if v4 := tcp.IP.To4(); v4 != nil {
		return v4.String()
	}
	ip := tcp.IP.To16()
	if ip == nil {
		return "null"
	}
	s := ""
	for i := 0; i < len(ip); i += 2 {
		if i > 0 {
			s += ":"
		}
		s += fmt.Sprintf("%x", int(ip[i])<<8|int(ip[i+1]))
	}
	return s
}

// run serves the connection until it ends or ctx is done.
// Port of net/netty/ServerChannelInitializer.java initPipeline and setUpHandlers.
func (s *session) run(ctx context.Context) {
	defer close(s.gone)
	defer s.close()
	defer s.srv.ownEvents(s)()
	// closing the connection is what wakes a blocked read or write
	stop := context.AfterFunc(ctx, s.close)
	defer stop()
	// logging out must still reach the database when ctx is done
	work := context.WithoutCancel(ctx)

	keyRequired := s.srv.cfg.AuthenticatedClient
	if keyRequired {
		_ = s.conn.SetReadDeadline(time.Now().Add(s.srv.timing.keyWait))
		if err := checkClientKey(s.in, s.srv.cfg.ClientKey); err != nil {
			s.log.Info("refused a client", "why", err)
			return
		}
		_ = s.conn.SetReadDeadline(time.Time{})
	}

	sendIV, recvIV := crypto.GenerateSendIV(), crypto.GenerateRecvIV()
	s.ciphers = crypto.NewClientCiphers(sendIV, recvIV, crypto.DefaultVersion)
	if !s.write(hello(sendIV, recvIV).Bytes()) {
		return
	}

	packets := make(chan []byte)
	quit := make(chan struct{})
	readerDone, writerDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case b := <-s.out:
				if b == nil { // closeAfterSend: what was sent before it has been written
					s.close()
					return
				}
				if s.srv.cfg.game().UseDebugShowPacket {
					s.traceSent(b)
				}
				if !s.write(s.ciphers.Send.EncodePacket(b)) {
					return
				}
			case <-quit:
				return
			}
		}
	}()
	go func() {
		defer close(readerDone)
		defer close(packets)
		if !keyRequired { // a key sent anyway is taken off
			if _, _, err := readClientKey(s.in); err != nil {
				return
			}
		}
		for {
			payload, err := s.readPacket()
			if err != nil {
				if errors.Is(err, crypto.ErrInvalidHeader) {
					s.log.Info("closing a client", "err", err)
				}
				return
			}
			select {
			case packets <- payload:
			case <-quit:
				return
			}
		}
	}()

	s.loop(work, packets)

	s.within(work, s.leaveWorld)
	close(quit)
	s.close()
	<-readerDone
	<-writerDone
}

// loop handles packets, timers and what others post one at a time until the connection
// ends. Everything that is done with the player is done here, or in leaveWorld after it.
func (s *session) loop(ctx context.Context, packets <-chan []byte) {
	idle := time.NewTimer(s.srv.timing.idle)
	defer idle.Stop()
	var pongCheck <-chan time.Time
	pingedWith := 0
	for {
		select {
		case payload, ok := <-packets:
			if !ok {
				return
			}
			idle.Reset(s.srv.timing.idle)
			s.within(ctx, func(ctx context.Context) { s.dispatch(ctx, payload) })
			s.watchPartyHP()
		case do := <-s.inbox: // only a player in the world is known to anyone
			if s.player != nil { // it may have left for another channel
				do(s.player)
				s.watchPartyHP()
			}
		case <-idle.C:
			// Port of client/Client.java checkIfIdle.
			pingedWith = s.pongs
			s.send(ping())
			pongCheck = time.After(s.srv.timing.pongWait)
			idle.Reset(s.srv.timing.idle)
		case <-pongCheck:
			pongCheck = nil
			if s.pongs == pingedWith {
				s.log.Info("closing an idle client")
				return
			}
		}
	}
}

func (s *session) within(ctx context.Context, work func(context.Context)) {
	ctx, cancel := context.WithTimeout(ctx, workTimeout)
	defer cancel()
	work(ctx)
}

// readPacket reads and decrypts one packet.
// Port of net/encryption/PacketDecoder.java decode.
func (s *session) readPacket() ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(s.in, header[:]); err != nil {
		return nil, err
	}
	length, ok := s.ciphers.Recv.ParseHeader(header)
	if !ok {
		return nil, crypto.ErrInvalidHeader
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(s.in, payload); err != nil {
		return nil, err
	}
	return s.ciphers.Recv.Decrypt(payload), nil
}

// send queues a packet. Any goroutine may call it, and it never blocks: a client that
// does not keep up is dropped. After the connection has ended it does nothing.
// Port of client/Client.java sendPacket.
func (s *session) send(w *packet.Writer) {
	select {
	case s.out <- w.Bytes():
	default:
		s.close()
	}
}

func (s *session) write(data []byte) bool {
	_ = s.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := s.conn.Write(data); err != nil {
		s.close()
		return false
	}
	return true
}

func (s *session) traceSent(b []byte) {
	if len(b) >= 2 {
		op := opcodes.SendOpcode(int(b[0]) | int(b[1])<<8)
		packet.Trace(s.log, "ServerSend", op, b, packet.SentTraceLimit)
	}
}

// close closes the connection; run then ends. Port of client/Client.java closeSession.
func (s *session) close() { _ = s.conn.Close() }

// dispatch handles a packet. Until its player is in the world a client can only bring
// it there. A handler that fails has its packet dropped, as in Java, which catches
// everything there. Port of client/Client.java channelRead.
func (s *session) dispatch(ctx context.Context, payload []byte) {
	p := packet.NewReader(payload)
	if p.Available() < 2 {
		return
	}
	op := opcodes.RecvOpcode(p.ReadShort())
	s.logPacket(op, payload)
	if s.srv.cfg.game().UseDebugShowPacket {
		packet.Trace(s.log, "ClientSend", op, payload, packet.ReceivedTraceLimit)
	}
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("panic in packet handler", "opcode", op, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	err := func() (err error) {
		defer packet.Recover(&err)
		if s.player != nil && s.switchedOff(op) {
			return nil
		}
		switch op {
		case opcodes.Recv_PONG:
			s.pongs++
		case opcodes.Recv_PLAYER_LOGGEDIN:
			if s.player == nil && !s.moved {
				if err := s.handleLoggedIn(ctx, p); err != nil {
					return err
				}
				if s.player != nil {
					s.watchQuests()
				}
			}
		case opcodes.Recv_NPC_TALK:
			if s.player != nil {
				s.handleNPCTalk(p)
			}
		case opcodes.Recv_NPC_TALK_MORE:
			if s.player != nil {
				s.handleNPCTalkMore(p)
			}
		case opcodes.Recv_QUEST_ACTION:
			if s.player != nil {
				s.handleQuestAction(p)
			}
		case opcodes.Recv_GENERAL_CHAT:
			if s.player != nil {
				return s.handleChat(p)
			}
		case opcodes.Recv_CLOSE_CHALKBOARD:
			if s.player != nil {
				s.handleCloseChalkboard()
			}
		case opcodes.Recv_ADMIN_CHAT:
			if s.player != nil {
				return s.handleAdminChat(p)
			}
		case opcodes.Recv_MULTI_CHAT:
			if s.player != nil {
				return s.handleMultiChat(p)
			}
		case opcodes.Recv_WHISPER:
			if s.player != nil {
				return s.handleWhisper(p)
			}
		case opcodes.Recv_SPOUSE_CHAT:
			if s.player != nil {
				return s.handleSpouseChat(p)
			}
		case opcodes.Recv_MOVE_PLAYER:
			if s.player != nil {
				return s.handleMovePlayer(p)
			}
		case opcodes.Recv_MOVE_LIFE:
			if s.player != nil {
				return s.handleMoveMob(p)
			}
		case opcodes.Recv_TAKE_DAMAGE:
			if s.player != nil {
				return s.handleTakeDamage(p)
			}
		case opcodes.Recv_CLOSE_RANGE_ATTACK:
			if s.player != nil {
				return s.handleAttack(p, attackClose)
			}
		case opcodes.Recv_RANGED_ATTACK:
			if s.player != nil {
				return s.handleAttack(p, attackRanged)
			}
		case opcodes.Recv_MAGIC_ATTACK:
			if s.player != nil {
				return s.handleAttack(p, attackMagic)
			}
		case opcodes.Recv_TOUCH_MONSTER_ATTACK:
			return s.handleTouchAttack(p)
		case opcodes.Recv_SPECIAL_MOVE:
			if s.player != nil {
				return s.handleSpecialMove(p)
			}
		case opcodes.Recv_CANCEL_BUFF:
			if s.player != nil {
				s.handleCancelBuff(p)
			}
		case opcodes.Recv_CANCEL_ITEM_EFFECT:
			if s.player != nil {
				s.handleCancelItemEffect(p)
			}
		case opcodes.Recv_CHANGE_MAP:
			if s.player != nil {
				return s.handleChangeMap(ctx, p)
			}
		case opcodes.Recv_PLAYER_MAP_TRANSFER:
			if s.player != nil {
				s.handleMapLoaded()
			}
		case opcodes.Recv_PARTY_OPERATION:
			if s.player != nil {
				return s.handlePartyOperation(p)
			}
		case opcodes.Recv_DENY_PARTY_REQUEST:
			if s.player != nil {
				return s.handleDenyPartyRequest(p)
			}
		case opcodes.Recv_GUILD_OPERATION:
			if s.player != nil {
				return s.handleGuildOperation(ctx, p)
			}
		case opcodes.Recv_DENY_GUILD_REQUEST:
			if s.player != nil {
				return s.handleDenyGuildRequest(p)
			}
		case opcodes.Recv_ALLIANCE_OPERATION:
			if s.player != nil {
				return s.handleAllianceOperation(ctx, p)
			}
		case opcodes.Recv_DENY_ALLIANCE_REQUEST:
			if s.player != nil {
				return s.handleDenyAllianceRequest(p)
			}
		case opcodes.Recv_BUDDYLIST_MODIFY:
			if s.player != nil {
				return s.handleBuddylistModify(ctx, p)
			}
		case opcodes.Recv_MESSENGER:
			if s.player != nil {
				return s.handleMessenger(p)
			}
		case opcodes.Recv_OPEN_FAMILY_PEDIGREE:
			if s.player != nil {
				s.handleOpenFamilyPedigree(p)
			}
		case opcodes.Recv_OPEN_FAMILY:
			if s.player != nil {
				s.handleOpenFamily()
			}
		case opcodes.Recv_ADD_FAMILY:
			if s.player != nil {
				s.handleAddFamily(ctx, p)
			}
		case opcodes.Recv_SEPARATE_FAMILY_BY_SENIOR, opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR:
			if s.player != nil {
				s.handleSeparateFamily(p)
			}
		case opcodes.Recv_ACCEPT_FAMILY:
			if s.player != nil {
				s.handleAcceptFamily(ctx, p)
			}
		case opcodes.Recv_USE_FAMILY:
			if s.player != nil {
				return s.handleUseFamily(p)
			}
		case opcodes.Recv_CHANGE_FAMILY_MESSAGE:
			if s.player != nil {
				s.handleChangeFamilyMessage(p)
			}
		case opcodes.Recv_FAMILY_SUMMON_RESPONSE:
			if s.player != nil {
				return s.handleFamilySummonResponse(p)
			}
		case opcodes.Recv_ITEM_MOVE:
			if s.player != nil {
				s.handleItemMove(p)
			}
		case opcodes.Recv_ITEM_SORT:
			if s.player != nil {
				s.handleItemMerge(p)
			}
		case opcodes.Recv_ITEM_SORT2:
			if s.player != nil {
				s.handleItemSort(p)
			}
		case opcodes.Recv_USE_ITEM, opcodes.Recv_USE_RETURN_SCROLL:
			if s.player != nil {
				s.handleUseItem(p)
			}
		case opcodes.Recv_USE_UPGRADE_SCROLL:
			if s.player != nil {
				s.handleScroll(p)
			}
		case opcodes.Recv_USE_SKILL_BOOK:
			if s.player != nil {
				s.handleSkillBook(p)
			}
		case opcodes.Recv_USE_CATCH_ITEM:
			if s.player != nil {
				s.handleCatchItem(p)
			}
		case opcodes.Recv_USE_MOUNT_FOOD:
			if s.player != nil {
				s.handleMountFood(p)
			}
		case opcodes.Recv_PET_FOOD:
			if s.player != nil {
				s.handlePetFood(p)
			}
		case opcodes.Recv_USE_CASH_ITEM:
			if s.player != nil {
				s.handleCashItem(p)
			}
		case opcodes.Recv_MESO_DROP:
			if s.player != nil {
				s.handleMesoDrop(p)
			}
		case opcodes.Recv_ITEM_PICKUP:
			if s.player != nil {
				s.handlePickup(p)
			}
		case opcodes.Recv_NPC_SHOP:
			if s.player != nil {
				s.handleShop(p)
			}
		case opcodes.Recv_ENTER_CASHSHOP:
			if s.player != nil {
				return s.handleEnterCashShop(ctx)
			}
		case opcodes.Recv_HIRED_MERCHANT_REQUEST:
			if s.player != nil {
				return s.handleHiredMerchantRequest(ctx)
			}
		case opcodes.Recv_FREDRICK_ACTION:
			if s.player != nil {
				return s.handleFredrickAction(ctx, p)
			}
		case opcodes.Recv_PLAYER_INTERACTION:
			if s.player != nil {
				return s.handlePlayerInteraction(ctx, p)
			}
		case opcodes.Recv_ENTER_MTS:
			if s.player != nil {
				return s.handleEnterMTS(ctx)
			}
		case opcodes.Recv_CHECK_CASH:
			if s.player != nil {
				return s.handleCheckCash(ctx)
			}
		case opcodes.Recv_CASHSHOP_OPERATION:
			if s.player != nil {
				return s.handleCashOperation(ctx, p)
			}
		case opcodes.Recv_COUPON_CODE:
			if s.player != nil {
				return s.handleCouponCode(ctx, p)
			}
		case opcodes.Recv_MTS_CHARGE:
			if s.player != nil {
				s.handleMTSCharge()
			}
		case opcodes.Recv_MTS_CHECK_CASH:
			if s.player != nil {
				return s.handleMTSCheckCash(ctx)
			}
		case opcodes.Recv_MTS_OPERATION:
			if s.player != nil {
				return s.handleMTSOperation(ctx, p)
			}
		case opcodes.Recv_DAMAGE_REACTOR:
			if s.player != nil {
				s.handleReactorHit(p)
			}
		case opcodes.Recv_TOUCHING_REACTOR:
			if s.player != nil {
				s.handleReactorTouch(p)
			}
		case opcodes.Recv_USE_DOOR:
			if s.player != nil {
				return s.handleUseDoor(p)
			}
		case opcodes.Recv_PET_AUTO_POT, opcodes.Recv_PET_LOOT, opcodes.Recv_STORAGE, opcodes.Recv_DUEY_ACTION,
			opcodes.Recv_BBS_OPERATION, opcodes.Recv_PARTY_SEARCH_START, opcodes.Recv_PARTY_SEARCH_UPDATE,
			opcodes.Recv_OWL_ACTION, opcodes.Recv_OWL_WARP, opcodes.Recv_ADMIN_SHOP, opcodes.Recv_MAKER_SKILL,
			opcodes.Recv_CASHSHOP_SURPRISE, opcodes.Recv_FIELD_DAMAGE_MOB, opcodes.Recv_COCONUT,
			opcodes.Recv_SNOWBALL, opcodes.Recv_WEDDING_ACTION, opcodes.Recv_WEDDING_TALK_MORE:
			if s.player != nil {
				return s.handleMisc2(ctx, op, p)
			}
		case opcodes.Recv_NAME_TRANSFER:
			if s.player != nil {
				return s.handleNameTransfer(ctx, p)
			}
		case opcodes.Recv_WORLD_TRANSFER:
			if s.player != nil {
				return s.handleWorldTransfer(ctx, p)
			}
		case opcodes.Recv_NOTE_ACTION:
			if s.player != nil {
				return s.handleNoteAction(ctx, p)
			}
		case opcodes.Recv_RING_ACTION:
			if s.player != nil {
				return s.handleRingAction(ctx, p)
			}
		case opcodes.Recv_STRANGE_DATA:
			// LoginRequiringNoOpHandler: nothing to do.
		case opcodes.Recv_REMOTE_STORE:
			if s.player != nil {
				return s.handleRemoteStore(ctx, p)
			}
		default:
			if s.player != nil {
				return s.handleMisc(ctx, op, p)
			}
			s.log.Debug("no handler for packet", "opcode", op)
		}
		return nil
	}()
	if err != nil {
		s.log.Warn("packet handler failed", "opcode", op, "err", err)
	}
}

// leaveWorld takes the player out of the world, saves it and logs its account out. It runs
// however the connection ended. There is no player unless all of it was loaded.
//
// Port of client/Client.java disconnectInternal and removePlayer, of net/server/world/
// World.java loggedOff, and of server/maps/MapleMap.java removePlayer.
func (s *session) leaveWorld(ctx context.Context) { s.leaveAs(ctx, database.NotLoggedIn) }

// leaveAs is leaveWorld for an account that ends up in the given state.
func (s *session) leaveAs(ctx context.Context, state database.LoginState) {
	p := s.player
	if p == nil {
		return
	}
	// Port of client/Character.java closePlayerInteractions: shops, rooms and trades end,
	// and what was in them comes back before the character is saved.
	if err := s.piHandleExit(ctx, economyOf(s.srv)); err != nil {
		s.log.Warn("closing the player's rooms", "err", err)
	}
	s.leaveMessenger()
	s.handlePartySearchStop()
	s.dropIncomingInvites()
	s.eventLeft(state != database.NotLoggedIn)
	s.leaveArena(state == database.NotLoggedIn) // before endNPCTalk, which forgets it
	if state == database.NotLoggedIn && s.npcTalk().arena == nil && isAriantLobby(p.Map.ID()) {
		s.leaveWaitingRoom()
	}
	if in := p.misc.carnival; in != nil && state == database.NotLoggedIn { // before the player is gone
		s.carnivalLeave(in.match, false)
	}
	s.unregisterChairBuff() // before the buffs are kept
	s.endNPCTalk()
	s.srv.closeDoor(p)
	// in the shop they were kept on the way there
	if state == database.ServerTransition && !p.chat.inCashShop {
		s.srv.keepBuffs(p)
	}
	p.resumeFromShop(s.srv.now())
	if state == database.NotLoggedIn { // not for a change of channel
		s.groupsLeft()
	}
	s.player = nil
	close(s.leaving)
	func() {
		s.srv.mu.Lock()
		defer s.srv.mu.Unlock()
		for i, o := range s.srv.players {
			if o == p.member {
				s.srv.players = append(s.srv.players[:i:i], s.srv.players[i+1:]...)
				break
			}
		}
		if partner := s.srv.partner(p); partner != nil {
			partner.send(partnerMoved(p.Char.ID, -1))
		}
		s.srv.othersOnMap(p, func(o *member, _ *view) {
			o.send(removePlayer(p.Char.ID))
			if p.hasDragon() {
				o.send(removeDragon(p.Char.ID))
			}
		})
		s.srv.releaseMobs(p.field(), p.member)
		s.srv.leaveDungeon(p, p.field())
		s.srv.tellBuddies(p, -1)
	}()
	if state == database.NotLoggedIn && isDojo(p.Map.ID()) {
		s.srv.freeDojoIfEmpty(channelKey{p.world, p.channel}, p.Map.ID())
	}
	if state == database.NotLoggedIn { // not for a change of channel
		s.srv.pq.dismiss(p.Char.ID)
	}
	s.srv.pq.setLobbyTimer(p.Char.ID, nil)
	s.srv.pq.setChallenged(p.Char.ID, false)
	s.ch.RemovePlayer()
	if state == database.NotLoggedIn {
		s.srv.cfg.Coordinator.CloseGame(s.hwid)
	}
	// before the account is logged out: the next login must find what is saved here
	if err := s.srv.saveLast(ctx, p); err != nil {
		s.log.Error("could not save the character", "character", p.Char.ID, "name", p.Char.Name, "err", err)
	}
	if err := s.srv.store.SetLastLogout(ctx, p.Char.ID, s.srv.now()); err != nil {
		s.log.Error("could not store the last logout", "character", p.Char.ID, "err", err)
	}
	s.setLoginState(ctx, p.Char.AccountID, state)
	s.log.Info("player left", "character", p.Char.ID, "name", p.Char.Name)
}
