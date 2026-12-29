package script

import (
	"strconv"
	"strings"
)

// The Mu Lung Dojo, the Monster Carnival, the Ariant Coliseum and Nett's pyramid.

// DojoKeeper is a Player on a channel that keeps the progress and the time of its dojos.
type DojoKeeper interface {
	// ResetDojo forgets how far a dojo was cleared. Port of Channel.java resetDojo.
	ResetDojo(mapID int32)
	// DismissDojoSchedule stops the clock of a dojo and gives it back. Port of
	// Channel.java dismissDojoSchedule.
	DismissDojoSchedule(mapID int32, party *Party)
	// SetDojoProgress reports whether that stage had not been reached. Port of
	// Channel.java setDojoProgress.
	SetDojoProgress(mapID int32) bool
}

// DojoStudent has what a character remembers of the dojo. Port of client/Character.java.
type DojoStudent interface {
	DojoStage() int32
	VanquisherStage() int32
	SetVanquisherStage(int32)
	VanquisherKills() int32
	SetVanquisherKills(int32)
	FinishedDojoTutorial() bool
	SetFinishedDojoTutorial()
	// ShowDojoClock shows the time left in the dojo of a boss's room.
	ShowDojoClock()
}

// ScriptMemory is which map scripts the player has seen. Port of client/Character.java
// enteredScript, hasEntered and resetEnteredScript.
type ScriptMemory interface {
	EnteredScript(script string, mapID int32)
	HasEntered(script string) bool
	HasEnteredMap(script string, mapID int32) bool
	// ResetEnteredScript forgets the one of the map the player is on.
	ResetEnteredScript()
}

// DojoArena is a Map on which the dojo's boss can appear.
type DojoArena interface {
	// SpawnDojoMonster is MapleMap.java spawnDojoMonster. With boss false it has no bar of
	// a boss.
	SpawnDojoMonster(mobID int32, boss bool)
}

// CarnivalHost is a Player on a channel that has the Monster Carnival. cpq2 is for the
// second one, of Masteria.
type CarnivalHost interface {
	// FieldTaken is NPCConversationManager.java fieldTaken or fieldTaken2.
	FieldTaken(cpq2 bool, field int32) bool
	// FieldLobbied tells whether a party waits in the field's lobby.
	FieldLobbied(cpq2 bool, field int32) bool
	// CPQLobby takes the player's party to the lobby of a field.
	CPQLobby(cpq2 bool, field int32)
	// StartCPQ has the party of challenger join the player's in its lobby, and the match
	// start a while later.
	StartCPQ(cpq2 bool, challenger *Client, field int32)
	// ChallengeParty asks the party that waits in a field for a match, and returns what to
	// tell the player, or "".
	ChallengeParty(cpq2 bool, field int32) string
	FestivalPoints() int32
}

// Pyramid is what a script sees of server/partyquest/Pyramid.java.
type Pyramid interface {
	// SendScore shows a player the score, and gives the exp for it.
	SendScore(c *Client)
}

// PyramidHost can be in Nett's pyramid.
type PyramidHost interface {
	// CreatePyramid is NPCConversationManager.java createPyramid. mode is a PyramidMode.
	CreatePyramid(mode string, party bool) bool
	// Pyramid is the one the player is in, or nil.
	Pyramid() Pyramid
}

// ArenaHost can start a match in the Ariant Coliseum.
type ArenaHost interface {
	// StartAriantBattle takes the members of e to the arena of the lobby map, and returns
	// why it could not, or "". Port of NPCConversationManager.java startAriantBattle.
	StartAriantBattle(kind string, e *Expedition, lobbyMap int32) string
}

// ArenaFighter scores in the Ariant Coliseum.
type ArenaFighter interface {
	AriantPoints() int32
	GainAriantPoints(int32)
	// Arena is the match the player is or was in, or nil.
	Arena() Arena
}

// Arena is what a script sees of server/partyquest/AriantColiseum.java.
type Arena interface {
	Score(character int32) int32
	RewardTier(character int32) int32
	ClearScore(character int32)
	ClearRewardTier(character int32)
}

// GuardianReactor is the Reactor of a guardian of the Monster Carnival.
type GuardianReactor interface {
	// DispelAllMonsters is ReactorActionManager.java dispelAllMonsters: the team loses
	// the guardian of that number.
	DispelAllMonsters(num, team int32)
}

func (m *Manager) dojoKeeperMethods(c *Client) methods {
	host, ok := c.Player.(DojoKeeper)
	if !ok {
		return nil
	}
	return methods{
		"resetDojo":           {host.ResetDojo},
		"dismissDojoSchedule": {func(mapID int32, party partyRef) { host.DismissDojoSchedule(mapID, party.Party) }},
		"setDojoProgress":     {host.SetDojoProgress},
	}
}

// pqPlayerMethods are the methods of client/Character.java about these.
func (i *interaction) pqPlayerMethods() methods {
	p := i.player()
	h := methods{}
	if host, ok := p.(DojoStudent); ok {
		h.extend(methods{
			"getDojoStage":            {host.DojoStage},
			"getVanquisherStage":      {host.VanquisherStage},
			"setVanquisherStage":      {host.SetVanquisherStage},
			"getVanquisherKills":      {host.VanquisherKills},
			"setVanquisherKills":      {host.SetVanquisherKills},
			"getFinishedDojoTutorial": {host.FinishedDojoTutorial},
			"setFinishedDojoTutorial": {host.SetFinishedDojoTutorial},
			"showDojoClock":           {host.ShowDojoClock},
		})
	}
	if host, ok := p.(ScriptMemory); ok {
		h.extend(methods{
			"enteredScript":      {host.EnteredScript},
			"hasEntered":         {host.HasEntered, host.HasEnteredMap},
			"resetEnteredScript": {host.ResetEnteredScript},
		})
	}
	if host, ok := p.(CarnivalHost); ok {
		h["getFestivalPoints"] = []any{host.FestivalPoints}
	}
	if host, ok := p.(ArenaFighter); ok {
		h["getAriantPoints"], h["gainAriantPoints"] = []any{host.AriantPoints}, []any{host.GainAriantPoints}
		h["getAriantColiseum"] = []any{func() methods {
			arena := host.Arena()
			if arena == nil {
				return nil
			}
			return methods{
				"getAriantScore":        {func(c charRef) int32 { return arena.Score(c.Player.ID()) }},
				"clearAriantScore":      {func(c charRef) { arena.ClearScore(c.Player.ID()) }},
				"getAriantRewardTier":   {func(c charRef) int32 { return arena.RewardTier(c.Player.ID()) }},
				"clearAriantRewardTier": {func(c charRef) { arena.ClearRewardTier(c.Player.ID()) }},
			}
		}}
	}
	return h
}

// pqMethods are those of AbstractPlayerInteraction.java.
func (i *interaction) pqMethods() methods {
	host, ok := i.player().(PyramidHost)
	if !ok {
		return nil
	}
	return methods{
		"getPyramid": {func() methods {
			pyramid := host.Pyramid()
			if pyramid == nil {
				return nil
			}
			return methods{"sendScore": {func(c charRef) { pyramid.SendScore(c.Client) }}}
		}},
	}
}

// The text of CPQPickRoom in constants/string/LanguageConstants.java, in English.
const cpqPickRoom = "Sign up for the Monster Festival!\r\n"

// pqMethods are those of NPCConversationManager.java.
func (cm *Conversation) pqMethods() methods {
	p := cm.player()
	h := methods{}
	if host, ok := p.(PyramidHost); ok {
		h["createPyramid"] = []any{func(mode string, party bool) bool {
			if !host.CreatePyramid(mode, party) {
				return false
			}
			cm.Dispose()
			return true
		}}
	}
	if host, ok := p.(ArenaHost); ok {
		if expeditions, ok := p.(ExpeditionHost); ok {
			h["startAriantBattle"] = []any{func(kind expeditionKind, lobbyMap int32) string {
				return host.StartAriantBattle(kind.name, expeditions.Expedition(kind.name), lobbyMap)
			}}
		}
	}
	if host, ok := p.(CarnivalHost); ok {
		h.extend(cm.carnivalMethods(host))
	}
	return h
}

func (cm *Conversation) carnivalMethods(host CarnivalHost) methods {
	one := carnivalGame{cm, host, false, 6, 4, 980000100, 100}
	two := carnivalGame{cm, host, true, 3, 2, 980031000, 1000}
	return methods{
		"fieldTaken":       {one.taken},
		"fieldTaken2":      {two.taken},
		"fieldLobbied":     {one.lobbied},
		"fieldLobbied2":    {two.lobbied},
		"cpqLobby":         {one.enter},
		"cpqLobby2":        {two.enter},
		"startCPQ":         {one.start},
		"startCPQ2":        {two.start},
		"challengeParty":   {one.challenge},
		"challengeParty2":  {two.challenge},
		"sendCPQMapLists":  {one.list},
		"sendCPQMapLists2": {two.list},
	}
}

// carnivalGame is one of the two Monster Carnivals, as a script's conversation has it.
type carnivalGame struct {
	cm                *Conversation
	host              CarnivalHost
	cpq2              bool
	rooms, smallRooms int32
	lobbyMap, step    int32
}

func (g carnivalGame) taken(field int32) bool          { return g.host.FieldTaken(g.cpq2, field) }
func (g carnivalGame) lobbied(field int32) bool        { return g.host.FieldLobbied(g.cpq2, field) }
func (g carnivalGame) enter(field int32)               { g.host.CPQLobby(g.cpq2, field) }
func (g carnivalGame) start(them charRef, field int32) { g.host.StartCPQ(g.cpq2, them.Client, field) }

func (g carnivalGame) challenge(field int32) {
	if say := g.host.ChallengeParty(g.cpq2, field); say != "" {
		g.cm.send(npcTalk(g.cm.npc, talkSay, say, buttonsOk, 0))
	}
}

// list is sendCPQMapLists and sendCPQMapLists2. A field that is taken and has nobody in its
// lobby is left out.
func (g carnivalGame) list() bool {
	msg := cpqPickRoom
	for i := range g.rooms {
		room := "#b#L" + strconv.Itoa(int(i)) + "#Carnival Field " + strconv.Itoa(int(i+1))
		switch {
		case !g.host.FieldTaken(g.cpq2, i):
			size := " (2x2) #l\r\n"
			if i >= g.smallRooms {
				size = " (3x3) #l\r\n"
			}
			msg += room + size
		case g.host.FieldLobbied(g.cpq2, i):
			level, players := g.cm.lobby(g.lobbyMap + i*g.step)
			n := strconv.Itoa(players)
			msg += room + " (Level: " + strconv.Itoa(int(level)) + " / " + n + "x" + n + ")  #l\r\n"
		}
	}
	if strings.TrimPrefix(msg, cpqPickRoom) == "" {
		return false
	}
	g.cm.send(npcTalk(g.cm.npc, talkSimple, msg, nil, 0))
	return true
}

// lobby is the average level of the players on a map, and how many they are.
func (cm *Conversation) lobby(mapID int32) (level int32, players int) {
	host, ok := cm.player().(MapHost)
	if !ok {
		panic("this method is not ported yet")
	}
	where := cm.warpMap(host)(mapID)
	if where == nil {
		panic("there is no such map")
	}
	sum := int32(0)
	for _, c := range where.Players() {
		sum += c.Player.Level()
		players++
	}
	if players > 0 {
		level = sum / int32(players)
	}
	return level, players
}
