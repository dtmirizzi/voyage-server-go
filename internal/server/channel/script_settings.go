package channel

// applyScriptSettings gives the scripts what config.yaml says of the things they ask about.
func (c *Config) applyScriptSettings(data GameData) {
	npcs, ok := data.(*NPCs)
	if !ok {
		return
	}
	game, set := c.game(), &npcs.scripts.Settings
	set.AutoAssignStartersAP = game.AutoAssignStartersAP
	set.OldPartyQuestNPCs = game.OldPartyQuestNPCs
	set.PlayerNPCAutoDeploy = game.PlayerNPCAutoDeploy
	set.UseCPQ = game.UseCPQ
	set.SoloExpeditions = game.SoloExpeditions
	set.FastDojoUpgrade = game.FastDojoUpgrade
	set.FullAranSkillset = game.FullAranSkillset
	set.WeddingBlessExp = game.WeddingBlessExp
	set.WeddingBlesserShowFX = game.WeddingBlesserShowFX
	set.WeddingInterval = game.WeddingReservationInterval
	set.GuildExpandBase = game.ExpandGuildBaseCost
	set.GuildExpandTier = game.ExpandGuildTierCost
	set.GuildExpandMax = game.ExpandGuildMaxCost
}
