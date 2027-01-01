package login

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"runtime/debug"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	// workTimeout bounds the database work of one packet. It is Hikari's connection
	// timeout in tools/DatabaseConnection.java.
	workTimeout = 30 * time.Second
	// writeTimeout drops a client that stops reading.
	writeTimeout = 30 * time.Second
)

// session is one connection to the login server. Its state belongs to the goroutine in
// run; a second goroutine only reads and decrypts packets.
// Port of client/Client.java (Type.LOGIN) and net/netty/ServerChannelInitializer.java.
type session struct {
	srv      *Server
	conn     net.Conn
	in       *bufio.Reader
	ciphers  *crypto.ClientCiphers
	remoteIP string // "null" when unknown, as in Java
	log      *slog.Logger

	kick chan chan struct{} // another session wants this one logged out; it closes the inner channel
	done chan struct{}      // closed when run has ended

	closed bool // the connection was closed from this side

	gmLevel          int
	accountID        int32
	accountName      string
	loggedIn         bool
	serverTransition bool // the account is moving to a channel server
	inTransition     bool // and this connection's end must not log it out
	disconnecting    bool // disconnect ran; it runs once
	cleared          bool // disconnect dropped the client's data

	world, channel  int
	characterWorlds map[int32]int8
	slots           int8
	visibleWorlds   int       // the worlds in the last server list sent
	serverListAt    time.Time // when it was sent
	gender          int8
	pin, pic        string
	hwid            string // "" when unknown
	macs            []string

	loginAttempts, pinAttempts, picAttempts int8

	idleSince  time.Time // when the login idle time began, zero if it isn't running
	pongs      int       // pong packets received
	pingedWith int       // pongs at the time of the last ping
}

// Port of net/netty/LoginServerInitializer.java initChannel and the field defaults of
// client/Client.java.
func newSession(srv *Server, conn net.Conn) *session {
	ip := remoteIP(conn.RemoteAddr())
	return &session{
		srv:       srv,
		conn:      conn,
		in:        bufio.NewReader(conn),
		remoteIP:  ip,
		log:       srv.log.With("remote", ip),
		kick:      make(chan chan struct{}),
		done:      make(chan struct{}),
		accountID: -4,
		world:     -1,
		channel:   -1,
		slots:     3,
		gender:    -1,
	}
}

// remoteIP formats an address the way Java's getHostAddress does, since IP bans are
// matched as text: IPv6 has all 8 groups, without padding.
// Port of net/netty/ServerChannelInitializer.java getRemoteAddress.
func remoteIP(addr net.Addr) string {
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
	defer close(s.done)
	defer func() { _ = s.conn.Close() }()
	// closing the connection is what wakes a blocked read or write
	stop := context.AfterFunc(ctx, func() { _ = s.conn.Close() })
	defer stop()
	// logging out must still reach the database when ctx is done
	work := context.WithoutCancel(ctx)
	if !s.srv.cfg.Coordinator.CanStartLogin(s.remoteIP) { // LoginServerInitializer.java
		return
	}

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
	s.write(hello(sendIV, recvIV).Bytes())

	packets := make(chan []byte)
	quit := make(chan struct{})
	readerDone := make(chan struct{})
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

	close(quit)
	_ = s.conn.Close()
	<-readerDone
	s.within(work, s.connectionEnded)
}

// loop handles packets, timers and kicks one at a time until the connection ends.
func (s *session) loop(ctx context.Context, packets <-chan []byte) {
	idle := time.NewTimer(s.srv.timing.idle)
	defer idle.Stop()
	loginIdle := time.NewTicker(s.srv.timing.idleCheck)
	defer loginIdle.Stop()
	var pongCheck <-chan time.Time

	for !s.closed {
		select {
		case payload, ok := <-packets:
			if !ok {
				return
			}
			idle.Reset(s.srv.timing.idle)
			s.within(ctx, func(ctx context.Context) { s.dispatch(ctx, payload) })
		case <-idle.C:
			// Port of client/Client.java checkIfIdle.
			s.pingedWith = s.pongs
			s.send(ping())
			pongCheck = time.After(s.srv.timing.pongWait)
			idle.Reset(s.srv.timing.idle)
		case <-pongCheck:
			pongCheck = nil
			if s.pongs == s.pingedWith {
				s.log.Info("closing an idle client")
				s.within(ctx, func(ctx context.Context) { s.updateLoginState(ctx, database.NotLoggedIn) })
				s.close()
			}
		case <-loginIdle.C:
			s.within(ctx, s.checkLoginIdle)
		case ack := <-s.kick:
			s.within(ctx, s.disconnect)
			close(ack)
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

// send encrypts and writes a packet. After the connection has ended it does nothing.
// Port of client/Client.java sendPacket.
func (s *session) send(w *packet.Writer) {
	if b := w.Bytes(); s.srv.cfg.ShowPackets && len(b) >= 2 {
		packet.Trace(s.log, "ServerSend", opcodes.SendOpcode(int(b[0])|int(b[1])<<8), b, packet.SentTraceLimit)
	}
	s.write(s.ciphers.Send.EncodePacket(w.Bytes()))
}

func (s *session) write(data []byte) {
	if s.closed {
		return
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := s.conn.Write(data); err != nil {
		s.close()
	}
}

// close closes the connection; run then ends. Port of client/Client.java closeSession.
func (s *session) close() {
	s.closed = true
	_ = s.conn.Close()
}

// dispatch hands a packet to its handler, if it has one and the login state allows it.
// A handler that fails has its packet dropped, as in Java, which catches everything
// there. The log leaves the packet's bytes out: they may hold a password.
// Port of client/Client.java channelRead.
func (s *session) dispatch(ctx context.Context, payload []byte) {
	p := packet.NewReader(payload)
	if p.Available() < 2 {
		return
	}
	op := opcodes.RecvOpcode(p.ReadShort())
	if s.srv.cfg.ShowPackets {
		// Java shows the bytes too; here they are left out, as they may hold a password
		s.log.Info("ClientSend:"+op.String(), "length", len(payload))
	}
	h, ok := handlers[op]
	if !ok {
		s.log.Debug("no handler for packet", "opcode", op)
		return
	}
	if h.state == loggedInOnly && !s.loggedIn || h.state == loggedOutOnly && s.loggedIn {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("panic in packet handler", "opcode", op, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	err := func() (err error) {
		defer packet.Recover(&err)
		return h.handle(s, ctx, p)
	}()
	if err != nil {
		s.log.Warn("packet handler failed", "opcode", op, "account", s.accountName, "err", err)
	}
}

// updateLoginState stores the account's login state and follows it here. A failed
// store is only logged. Port of client/Client.java updateLoginState.
func (s *session) updateLoginState(ctx context.Context, state database.LoginState) {
	if state == database.LoggedIn {
		s.srv.online.replace(s.accountID, s)
	}
	if err := s.srv.store.SetLoginState(ctx, s.accountID, state, time.Now()); err != nil {
		s.log.Error("could not store the login state", "account", s.accountID, "state", int(state), "err", err)
	}
	if state == database.NotLoggedIn {
		s.loggedIn = false
		s.serverTransition = false
		s.accountID = 0
		return
	}
	s.serverTransition = state == database.ServerTransition
	s.loggedIn = !s.serverTransition
}

// transitionTimeout is how long an account may take to reach a channel server.
const transitionTimeout = 30 * time.Second

// loginState reads the account's login state. An account seen moving to a channel server
// is set to logged out, though still reported as moving: the next attempt gets in.
// Port of client/Client.java getLoginState.
func (s *session) loginState(ctx context.Context) (database.LoginState, error) {
	state, last, err := s.srv.store.AccountLoginState(ctx, s.accountID)
	if err != nil {
		s.loggedIn = false
		return 0, fmt.Errorf("login state of account %d: %w", s.accountID, err)
	}
	if state == database.ServerTransition {
		if !last.Valid {
			return 0, fmt.Errorf("account %d is in transition without a lastlogin", s.accountID)
		}
		if time.Since(last.Time) > transitionTimeout {
			id := s.accountID
			state = database.NotLoggedIn
			s.updateLoginState(ctx, state)
			s.accountID = id
		}
	}
	switch state {
	case database.LoggedIn:
		s.loggedIn = true
	case database.ServerTransition:
		if err := s.srv.store.ClearLoginState(ctx, s.accountID); err != nil {
			s.loggedIn = false
			return 0, fmt.Errorf("login state of account %d: %w", s.accountID, err)
		}
	default:
		s.loggedIn = false
	}
	return state, nil
}

// finishLogin logs the account in unless it already is.
// Port of client/Client.java finishLogin.
func (s *session) finishLogin(ctx context.Context) (bool, error) {
	state, err := s.loginState(ctx)
	if err != nil {
		return false, err
	}
	if state > database.NotLoggedIn {
		s.loggedIn = false
		return false, nil
	}
	s.updateLoginState(ctx, database.LoggedIn)
	return true, nil
}

// endSession takes the client offline in the coordinator, keeping the connection.
// Port of net/server/coordinator/session/SessionCoordinator.java closeSession, where
// immediately also closes the connection.
func (s *session) endSession() {
	only := s
	if s.hwid != "" {
		only = nil
		s.srv.cfg.Coordinator.CloseGame(s.hwid)
	}
	s.hwid = ""
	s.srv.online.remove(s.accountID, only)
}

// disconnect logs the account out. It runs once per connection and leaves the connection
// open, so a client that logs in again afterwards is not logged out when it leaves; Java
// has the same flaw. Port of client/Client.java disconnect and disconnectInternal, for a
// client without a player.
func (s *session) disconnect(ctx context.Context) {
	if s.disconnecting {
		return
	}
	s.disconnecting = true
	s.endSession()
	if !s.serverTransition && s.loggedIn {
		s.updateLoginState(ctx, database.NotLoggedIn)
		s.idleSince = time.Time{}
		s.accountName = ""
		s.macs = nil
		s.cleared = true
	}
}

// forceDisconnect makes another session run disconnect and waits for it, so that its
// logout is stored before the caller's login. Port of client/Client.java forceDisconnect.
func (s *session) forceDisconnect() {
	timeout := time.After(kickWait)
	ack := make(chan struct{})
	select {
	case s.kick <- ack:
	case <-s.done:
		return
	case <-timeout:
		return
	}
	select {
	case <-ack:
	case <-timeout:
	}
}

// connectionEnded logs the account out unless it is moving to a channel server.
// Port of client/Client.java closeMapleSession and SessionCoordinator.java closeLoginSession.
func (s *session) connectionEnded(ctx context.Context) {
	s.srv.cfg.Coordinator.CloseLogin(s.remoteIP, s.hwid)
	if s.hwid != "" {
		s.srv.online.remove(s.accountID, s)
	}
	s.hwid = ""
	if !s.inTransition {
		s.disconnect(ctx)
	}
}

// checkLoginIdle ends a client that has been logged in too long without choosing a
// character. Port of net/server/Server.java disconnectIdlesOnLoginState.
func (s *session) checkLoginIdle(ctx context.Context) {
	if s.idleSince.IsZero() || time.Since(s.idleSince) <= s.srv.timing.loginIdle {
		return
	}
	s.idleSince = time.Time{}
	if s.loggedIn {
		s.disconnect(ctx)
	} else {
		s.endSession()
		s.close()
	}
}
