package login

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/server/coordinator"
)

// loginRequirement is the login state in which a handler takes its packet.
// Port of net/PacketHandler.java validateState.
type loginRequirement int

const (
	loggedInOnly loginRequirement = iota
	loggedOutOnly
	anyState
)

type handler struct {
	state  loginRequirement
	handle func(*session, context.Context, *packet.Reader) error
}

// handlers lists the ported login handlers. Port of PacketProcessor.java
// Port of net/PacketProcessor.java registerCommonHandlers and registerLoginHandlers.
var handlers map[opcodes.RecvOpcode]handler

func init() { // not a plain initializer: dispatch reads it, which would be a cycle
	handlers = map[opcodes.RecvOpcode]handler{
		opcodes.Recv_PONG:                 {anyState, (*session).handlePong},
		opcodes.Recv_CUSTOM_PACKET:        {anyState, (*session).handleCustomPacket},
		opcodes.Recv_LOGIN_PASSWORD:       {loggedOutOnly, (*session).handleLoginPassword},
		opcodes.Recv_ACCEPT_TOS:           {loggedOutOnly, (*session).handleAcceptTOS},
		opcodes.Recv_RELOG:                {loggedOutOnly, (*session).handleRelog},
		opcodes.Recv_SET_GENDER:           {loggedInOnly, (*session).handleSetGender},
		opcodes.Recv_AFTER_LOGIN:          {loggedInOnly, (*session).handleAfterLogin},
		opcodes.Recv_REGISTER_PIN:         {loggedInOnly, (*session).handleRegisterPIN},
		opcodes.Recv_SERVERLIST_REQUEST:   {loggedInOnly, (*session).handleServerList},
		opcodes.Recv_SERVERLIST_REREQUEST: {loggedInOnly, (*session).handleServerList},
		opcodes.Recv_SERVERSTATUS_REQUEST: {loggedInOnly, (*session).handleServerStatus},
		opcodes.Recv_CHARLIST_REQUEST:     {loggedInOnly, (*session).handleCharList},
		opcodes.Recv_CHAR_SELECT:          {loggedInOnly, (*session).handleCharSelected},
		opcodes.Recv_CHAR_SELECT_WITH_PIC: {loggedInOnly, (*session).handleCharSelectedWithPIC},
		opcodes.Recv_REGISTER_PIC:         {loggedInOnly, (*session).handleRegisterPIC},
		opcodes.Recv_GUEST_LOGIN:          {loggedInOnly, (*session).handleGuestLogin},
		opcodes.Recv_DELETE_CHAR:          {loggedInOnly, (*session).handleDeleteChar},
		opcodes.Recv_CHECK_CHAR_NAME:      {loggedInOnly, (*session).handleCheckCharName},
		opcodes.Recv_CREATE_CHAR:          {loggedInOnly, (*session).handleCreateChar},

		opcodes.Recv_VIEW_ALL_CHAR:         {loggedInOnly, (*session).handleViewAllChar},
		opcodes.Recv_PICK_ALL_CHAR:         {loggedInOnly, (*session).handlePickAllChar},
		opcodes.Recv_VIEW_ALL_WITH_PIC:     {loggedInOnly, (*session).handleViewAllWithPIC},
		opcodes.Recv_VIEW_ALL_PIC_REGISTER: {loggedInOnly, (*session).handleViewAllPICRegister},
	}
}

// Port of net/server/handlers/KeepAliveHandler.java.
func (s *session) handlePong(context.Context, *packet.Reader) error {
	s.pongs++
	return nil
}

// Port of net/server/handlers/login/RelogRequestHandler.java.
func (s *session) handleRelog(context.Context, *packet.Reader) error {
	s.send(relogResponse())
	return nil
}

// Port of net/server/handlers/login/AcceptToSHandler.java.
func (s *session) handleAcceptTOS(ctx context.Context, p *packet.Reader) error {
	if p.Available() == 0 || p.ReadSignedByte() != 1 || s.acceptTOS(ctx) {
		s.disconnect(ctx)
		return nil
	}
	ok, err := s.finishLogin(ctx)
	if err != nil {
		return err
	}
	if !ok {
		s.send(loginFailed(9))
		return nil
	}
	s.sendAuthSuccess(ctx)
	return nil
}

// acceptTOS stores that the terms were accepted and reports whether to disconnect:
// without a login attempt before, or when they already were accepted.
// Port of client/Client.java acceptToS.
func (s *session) acceptTOS(ctx context.Context) bool {
	if s.accountName == "" {
		return true
	}
	already, err := s.srv.store.AcceptTOS(ctx, s.accountID)
	if err != nil {
		s.log.Error("could not store the accepted terms", "account", s.accountID, "err", err)
	}
	return already
}

// Port of net/server/handlers/login/SetGenderHandler.java.
func (s *session) handleSetGender(ctx context.Context, p *packet.Reader) error {
	if s.gender != 10 {
		return nil
	}
	if p.ReadSignedByte() != 1 {
		s.logOut(ctx)
		return nil
	}
	s.gender = p.ReadSignedByte()
	if err := s.srv.store.SetGender(ctx, s.accountID, s.gender); err != nil {
		s.log.Error("could not store the gender", "account", s.accountID, "err", err)
	}
	s.sendAuthSuccess(ctx)
	s.idleSince = time.Now()
	return nil
}

// logOut ends the login but keeps the connection, for the client to log in again.
// Port of what several handlers do: SessionCoordinator.closeSession(c, null), then
// updateLoginState(LOGIN_NOTLOGGEDIN).
func (s *session) logOut(ctx context.Context) {
	s.endSession()
	s.updateLoginState(ctx, database.NotLoggedIn)
}

// Port of net/server/handlers/login/AfterLoginHandler.java.
func (s *session) handleAfterLogin(ctx context.Context, p *packet.Reader) error {
	c2 := p.ReadSignedByte()
	c3 := int8(5)
	if p.Available() > 0 {
		c3 = p.ReadSignedByte()
	}
	switch {
	case c2 == 1 && c3 == 1:
		if s.pin == "" {
			s.send(pinOperation(pinRegister))
		} else {
			s.send(pinOperation(pinRequest))
		}
	case c2 == 1 && c3 == 0:
		s.answerPIN(p.ReadLengthPrefixedString(), pinAccepted)
	case c2 == 2 && c3 == 0:
		s.answerPIN(p.ReadLengthPrefixedString(), pinRegister)
	case c2 == 0 && c3 == 5:
		s.logOut(ctx)
	}
	return nil
}

func (s *session) answerPIN(pin string, right int) {
	if s.checkPIN(pin) {
		s.send(pinOperation(right))
	} else {
		s.send(pinOperation(pinInvalid))
	}
}

// Port of net/server/handlers/login/RegisterPinHandler.java.
func (s *session) handleRegisterPIN(ctx context.Context, p *packet.Reader) error {
	if p.ReadSignedByte() != 0 {
		s.pin = p.ReadLengthPrefixedString()
		if err := s.srv.store.SetPIN(ctx, s.accountID, s.pin); err != nil {
			s.log.Error("could not store the PIN", "account", s.accountID, "err", err)
		}
		s.send(pinRegistered())
	}
	s.logOut(ctx)
	return nil
}

// Port of net/server/handlers/login/ServerlistRequestHandler.java.
func (s *session) handleServerList(context.Context, *packet.Reader) error {
	worlds := s.srv.cfg.worlds()
	for id := range worlds {
		s.send(serverList(id, &worlds[id], func(ch int) int { return s.srv.cfg.channelCapacity(id, ch) }))
	}
	s.send(endOfServerList())
	s.send(selectWorld(0))
	s.send(recommendedWorlds(worlds))
	s.visibleWorlds = len(worlds) // client/Client.java requestedServerlist
	s.serverListAt = time.Now()
	return nil
}

// Port of net/server/handlers/login/ServerStatusRequestHandler.java.
func (s *session) handleServerStatus(_ context.Context, p *packet.Reader) error {
	s.send(serverStatus(s.srv.cfg.worldStatus(int(int8(p.ReadShort())))))
	return nil
}

// Port of net/server/handlers/login/CharlistRequestHandler.java and client/Client.java
// sendCharList.
func (s *session) handleCharList(ctx context.Context, p *packet.Reader) error {
	p.ReadSignedByte()
	world := int(p.ReadSignedByte())
	w := s.srv.cfg.world(world)
	if w == nil || s.srv.cfg.worldStatus(world) == 2 {
		s.send(serverStatus(2))
		return nil
	}
	channel := int(p.ReadSignedByte()) + 1
	if channel < 1 || channel > w.Channels {
		s.send(serverStatus(2))
		return nil
	}
	s.world = world
	s.channel = channel

	chars, err := s.srv.store.Characters(ctx, s.accountID, world)
	if err != nil { // Java prints it and sends an empty list
		s.log.Error("could not load characters", "account", s.accountID, "err", err)
	}
	for _, c := range chars {
		if c.GM > s.gmLevel {
			s.gmLevel = c.GM
		}
	}
	if len(chars) > 0 { // loading a character refreshes its account's slots
		if slots, err := s.srv.store.CharacterSlots(ctx, s.accountID); err != nil {
			s.log.Error("could not load character slots", "account", s.accountID, "err", err)
		} else {
			s.slots = slots
		}
	}
	slots := int(s.slots)
	if s.srv.cfg.CollectiveCharSlot {
		slots = len(chars) + max(0, slots-s.accountCharacters(ctx))
	}
	s.send(charList(chars, s.picMode(), int8(min(slots, math.MaxInt8))))
	return nil
}

// hostString is a MAC address and a hardware id.
// Port of net/server/coordinator/session/Hwid.java VALID_HOST_STRING_PATTERN.
var hostString = regexp.MustCompile(`^[0-9A-F]{12}_([0-9A-F]{8})\z`)

// readMachine reads and stores the client's MAC addresses and hardware id. It answers
// and returns false when the host string is malformed.
// Port of the shared start of CharSelectedHandler.java, CharSelectedWithPicHandler.java
// and RegisterPicHandler.java; of Hwid.java fromHostString; and of client/Client.java
// updateHwid.
func (s *session) readMachine(ctx context.Context, p *packet.Reader) bool {
	macs := p.ReadLengthPrefixedString()
	host := p.ReadLengthPrefixedString()
	m := hostString.FindStringSubmatch(host)
	if m == nil {
		s.log.Warn("invalid host string", "host", host)
		s.send(afterLoginError(17))
		return false
	}
	s.updateMACs(ctx, macs)
	s.hwid = m[1]
	if err := s.srv.store.SetHWID(ctx, s.accountID, s.hwid); err != nil {
		s.log.Error("could not store the hardware id", "account", s.accountID, "err", err)
	}
	return true
}

// updateMACs adds to the known MAC addresses and stores them all.
// Port of client/Client.java updateMacs, whose split drops empty strings at the end.
func (s *session) updateMACs(ctx context.Context, macs string) {
	split := []string{macs}
	if strings.Contains(macs, ", ") {
		split = strings.Split(macs, ", ")
		for len(split) > 0 && split[len(split)-1] == "" {
			split = split[:len(split)-1]
		}
	}
	for _, mac := range split {
		if !slices.Contains(s.macs, mac) {
			s.macs = append(s.macs, mac)
		}
	}
	if err := s.srv.store.SetMACs(ctx, s.accountID, strings.Join(s.macs, ", ")); err != nil {
		s.log.Error("could not store the MAC addresses", "account", s.accountID, "err", err)
	}
}

// mayPlay closes the connection of a banned machine, or of a client choosing a character
// that isn't its account's. Port of the checks CharSelectedHandler.java,
// CharSelectedWithPicHandler.java and RegisterPicHandler.java share.
func (s *session) mayPlay(ctx context.Context, characterID int32) bool {
	_, own := s.characterWorlds[characterID]
	if s.macBanned(ctx) || s.hwidBanned(ctx) || !own {
		s.endSession()
		s.close()
		return false
	}
	return true
}

// enterChannel sends the client to its channel server.
// Port of the shared end of CharSelectedHandler.java, CharSelectedWithPicHandler.java and
// RegisterPicHandler.java, and of client/Client.java setCharacterOnSessionTransitionState.
func (s *session) enterChannel(ctx context.Context, characterID int32) error {
	s.world = int(s.characterWorlds[characterID])
	w := s.srv.cfg.world(s.world)
	if w == nil || s.srv.cfg.worldStatus(s.world) == 2 {
		s.send(afterLoginError(10))
		return nil
	}
	ip, port, err := s.srv.cfg.ChannelAddr(s.remoteIP, s.world, s.channel)
	if err != nil {
		return err
	}
	switch s.srv.cfg.Coordinator.AttemptGame(ctx, s.remoteIP, s.accountID, s.hwid) {
	case coordinator.Success:
	case coordinator.RemoteLoggedIn:
		s.send(afterLoginError(7))
		return nil
	default:
		s.send(afterLoginError(9))
		return nil
	}
	s.idleSince = time.Time{}
	s.srv.cfg.Coordinator.SetTransition(s.remoteIP, characterID)
	s.updateLoginState(ctx, database.ServerTransition)
	s.inTransition = true
	if s.srv.cfg.Routed != nil {
		s.srv.cfg.Routed(characterID, s.world, s.channel)
	}
	s.send(serverIP(ip, port, characterID))
	return nil
}

// handleCharSelected does not ask for a PIC even if the account has one, as in Java.
// Port of net/server/handlers/login/CharSelectedHandler.java.
func (s *session) handleCharSelected(ctx context.Context, p *packet.Reader) error {
	characterID := p.ReadInt()
	if !s.readMachine(ctx, p) || !s.mayPlay(ctx, characterID) {
		return nil
	}
	return s.enterChannel(ctx, characterID)
}

// Port of net/server/handlers/login/CharSelectedWithPicHandler.java.
func (s *session) handleCharSelectedWithPIC(ctx context.Context, p *packet.Reader) error {
	pic := p.ReadLengthPrefixedString()
	characterID := p.ReadInt()
	if !s.readMachine(ctx, p) || !s.mayPlay(ctx, characterID) {
		return nil
	}
	if !s.checkPIC(pic) {
		s.send(wrongPIC())
		return nil
	}
	return s.enterChannel(ctx, characterID)
}

// Port of net/server/handlers/login/RegisterPicHandler.java.
func (s *session) handleRegisterPIC(ctx context.Context, p *packet.Reader) error {
	p.ReadSignedByte()
	characterID := p.ReadInt()
	if !s.readMachine(ctx, p) || !s.mayPlay(ctx, characterID) {
		return nil
	}
	pic := p.ReadLengthPrefixedString()
	if s.pic != "" {
		s.endSession()
		s.close()
		return nil
	}
	s.pic = pic
	if err := s.srv.store.SetPIC(ctx, s.accountID, pic); err != nil {
		s.log.Error("could not store the PIC", "account", s.accountID, "err", err)
	}
	return s.enterChannel(ctx, characterID)
}

// sendAuthSuccess loads which characters the account has, and tells the client it is in.
// Port of tools/PacketCreator.java getAuthSuccess and net/server/Server.java
// loadAccountCharacters. Java keeps that list from its start and updates it as characters
// are made; reading it at every login gives the same.
func (s *session) sendAuthSuccess(ctx context.Context) {
	worlds, err := s.srv.store.CharacterWorlds(ctx, s.accountID)
	if err != nil {
		s.log.Error("could not load the account's characters", "account", s.accountID, "err", err)
	}
	for id, world := range worlds {
		if int(world) >= len(s.srv.cfg.worlds()) {
			delete(worlds, id)
		}
	}
	s.characterWorlds = worlds
	pinMode := 1 // off
	if s.pinRequired() {
		pinMode = 0
	}
	s.send(authSuccess(s.accountID, s.gender, s.accountName, s.flies(ctx), pinMode, s.picMode()))
}

// flies says whether the client is told that it is a game master's, which lets it fly. Java
// does so for an account with such a character that turned !fly on, or for every such
// account with USE_ENFORCE_ADMIN_ACCOUNT.
// Port of tools/PacketCreator.java getAuthSuccess.
func (s *session) flies(ctx context.Context) bool {
	if !s.srv.cfg.EnforceAdminAccount && !s.srv.bypass.CanFly(s.accountID) {
		return false
	}
	for _, world := range s.characterWorlds {
		chars, err := s.srv.store.Characters(ctx, s.accountID, int(world))
		if err != nil {
			s.log.Error("could not load characters", "account", s.accountID, "err", err)
			continue
		}
		for _, c := range chars {
			if c.GM > 1 {
				return true
			}
		}
	}
	return false
}

func (s *session) pinRequired() bool {
	return s.srv.cfg.EnablePIN && !s.srv.bypass.allowed(s.hwid, s.accountID, false)
}

func (s *session) picRequired() bool {
	return s.srv.cfg.EnablePIC && !s.srv.bypass.allowed(s.hwid, s.accountID, true)
}

// picMode tells the client to register a PIC (0), ask for it (1) or neither (2).
// Port of the expression in tools/PacketCreator.java getAuthSuccess and getCharList.
func (s *session) picMode() int {
	switch {
	case !s.picRequired():
		return 2
	case s.pic == "":
		return 0
	}
	return 1
}

// maxCodeAttempts is how many wrong PINs or PICs in a row leave the client online.
const maxCodeAttempts = 5

// Port of client/Client.java checkPin.
func (s *session) checkPIN(pin string) bool {
	if !s.pinRequired() {
		return true
	}
	return s.checkCode(pin, s.pin, &s.pinAttempts, false, s.srv.cfg.BypassPIN)
}

// Port of client/Client.java checkPic.
func (s *session) checkPIC(pic string) bool {
	if !s.picRequired() {
		return true
	}
	return s.checkCode(pic, s.pic, &s.picAttempts, true, s.srv.cfg.BypassPIC)
}

func (s *session) checkCode(got, want string, attempts *int8, pic bool, bypass time.Duration) bool {
	*attempts++
	if *attempts > maxCodeAttempts {
		s.endSession()
	}
	if got != want {
		return false
	}
	*attempts = 0
	s.srv.bypass.register(s.hwid, s.accountID, pic, bypass)
	return true
}

// The ban checks count a failed query as not banned, as in Java.

// Port of client/Client.java hasBannedIP.
func (s *session) ipBanned(ctx context.Context) bool {
	return s.logBanError(s.srv.store.IPBanned(ctx, s.remoteIP))
}

// Port of client/Client.java hasBannedMac.
func (s *session) macBanned(ctx context.Context) bool {
	return s.logBanError(s.srv.store.MACBanned(ctx, s.macs))
}

// Port of client/Client.java hasBannedHWID.
func (s *session) hwidBanned(ctx context.Context) bool {
	return s.hwid != "" && s.logBanError(s.srv.store.HWIDBanned(ctx, s.hwid))
}

func (s *session) logBanError(banned bool, err error) bool {
	if err != nil {
		s.log.Error("ban check failed", "err", fmt.Errorf("account %d: %w", s.accountID, err))
	}
	return banned && err == nil
}

// accountCharacters counts the account's characters in all worlds.
func (s *session) accountCharacters(ctx context.Context) int {
	all, err := s.srv.store.CharacterWorlds(ctx, s.accountID)
	if err != nil {
		s.log.Error("could not count the account's characters", "account", s.accountID, "err", err)
	}
	return len(all)
}
