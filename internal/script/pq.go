package script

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

// Pyramid is what a script sees of server/partyquest/Pyramid.java.
type Pyramid interface {
	// SendScore shows a player the score, and gives the exp for it.
	SendScore(c *Client)
}

// PyramidHost can be in Nett's pyramid.
type PyramidHost interface {
	// StartPyramid is NPCConversationManager.java startPyramid: "", or what is in the way.
	StartPyramid(mode int32, solo bool) string
	// EnterPharaohsTomb is enterPharaohsTomb: false when every tomb is in use.
	EnterPharaohsTomb(mode int32) bool
	// Pyramid is the one the player is in, or nil.
	Pyramid() Pyramid
}

// ArenaHost can start a match in the Ariant Coliseum.
type ArenaHost interface {
	// StartAriantBattle takes the members of e to the arena of the lobby map, and returns
	// why it could not, or "". Port of NPCConversationManager.java startAriantBattle.
	StartAriantBattle(kind string, e *Expedition, lobbyMap int32) string
	// StartAriantBattleWhenFull has a full waiting room go into its arena by itself.
	StartAriantBattleWhenFull(kind string)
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
	// Rank is the place by jewels at the end, from 1.
	Rank(character int32) int32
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
	if host, ok := p.(BeautyHost); ok {
		h["getBeautyVisit"] = []any{func() methods { return beautyMethods(host.BeautyVisit()) }}
	}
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
				"getAriantRank":         {func(c charRef) int32 { return arena.Rank(c.Player.ID()) }},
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

// pqMethods are those of NPCConversationManager.java.
func (cm *Conversation) pqMethods() methods {
	p := cm.player()
	h := methods{}
	if host, ok := p.(PyramidHost); ok {
		h["startPyramid"] = []any{func(mode int32, solo bool) any {
			if why := host.StartPyramid(mode, solo); why != "" {
				return why
			}
			return nil
		}}
		h["enterPharaohsTomb"] = []any{host.EnterPharaohsTomb}
	}
	if host, ok := p.(ArenaHost); ok {
		if expeditions, ok := p.(ExpeditionHost); ok {
			h["startAriantBattleWhenFull"] = []any{func(kind expeditionKind) { host.StartAriantBattleWhenFull(kind.name) }}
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
