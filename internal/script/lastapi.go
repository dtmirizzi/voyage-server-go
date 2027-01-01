package script

// The last of the script API: methods of AbstractPlayerInteraction.java,
// NPCConversationManager.java, EventInstanceManager.java and EventManager.java.

// RemovalHolder can tell whether rewards fit after other items have been taken away.
type RemovalHolder interface {
	// CanHoldAllAfterRemoving is AbstractPlayerInteraction.java canHoldAllAfterRemoving.
	CanHoldAllAfterRemoving(add, remove []ItemStack) bool
}

// QuestRecorder keeps the free text that scripts write on a quest: the custom data of
// client/QuestStatus.java. It is not stored with the character.
type QuestRecorder interface {
	// RecordQuest is client/Character.java getQuestNAdd: a quest the player has no status
	// of gets one that is not started.
	RecordQuest(quest int32)
	// QuestCustomData is nil if nothing was written.
	QuestCustomData(quest int32) *string
	SetQuestCustomData(quest int32, data *string)
}

// SkillBookSource says how a skill book can be come by: SkillBookEntry of
// server/quest/SkillbookInformationProvider.java.
type SkillBookSource int

// The sources, in the order of SkillBookEntry.
const (
	SkillBookUnavailable SkillBookSource = iota
	SkillBookQuest
	SkillBookQuestBook
	SkillBookQuestReward
	SkillBookReactor
	SkillBookScript
)

// describe is the text of getSkillBookInfo of NPCConversationManager.java.
func (s SkillBookSource) describe() string {
	switch s {
	case SkillBookUnavailable:
		return ""
	case SkillBookReactor:
		return "    Obtainable through #rexploring#k (loot boxes)."
	case SkillBookScript:
		return "    Obtainable through #rexploring#k (field interaction)."
	case SkillBookQuestBook:
		return "    Obtainable through #rquestline#k (collecting book)."
	case SkillBookQuestReward:
		return "    Obtainable through #rquestline#k (quest reward)."
	}
	return "    Obtainable through #rquestline#k."
}

// SkillBookStudent can be told about the books that teach skills.
type SkillBookStudent interface {
	// AvailableSkillBooks is getAvailableSkillBooks: the ids of the books the player can
	// use, and below 0 the ids of the skills that quests can teach it.
	AvailableSkillBooks() []int32
	// SkillBookSource is getSkillbookAvailability.
	SkillBookSource(id int32) SkillBookSource
	// DroppersOf names the monsters that drop an item.
	// Port of server/ItemInformationProvider.java getWhoDrops.
	DroppersOf(item int32) []string
}

// AdminShopper can be shown the shop that the customs folder gives an NPC.
type AdminShopper interface {
	// OpenAdminShop is server/AdminShop.java open.
	OpenAdminShop(npc int32)
}

// ItemEffects can have the effect of an item on it: server/StatEffect.java.
type ItemEffects interface {
	// HasItemEffect reports whether there is such an item.
	HasItemEffect(item int32) bool
	// ApplyItemEffect is applyTo. It reports false if it could not be applied.
	ApplyItemEffect(item int32) bool
}

// SkillEffects can have the effect of a skill on it, whether or not it has learned it.
type SkillEffects interface {
	// ApplySkillEffect applies a skill at a level, at most the highest one it has.
	// Port of SkillFactory.getSkill, Skill.getEffect and StatEffect.applyTo.
	ApplySkillEffect(skill, level int32)
}

// lastMethods are the methods of AbstractPlayerInteraction.java.
func (i *interaction) lastMethods() methods {
	h := methods{}
	p := i.player()
	if host, ok := p.(RemovalHolder); ok {
		h["canHoldAllAfterRemoving"] = []any{func(addIDs, addQuantities, removeIDs, removeQuantities []int32) bool {
			// Java zips each pair of lists to the shorter one.
			zip := func(ids, quantities []int32) []ItemStack {
				items := make([]ItemStack, min(len(ids), len(quantities)))
				for n := range items {
					items[n] = ItemStack{ID: ids[n], Quantity: int16(quantities[n])}
				}
				return items
			}
			return host.CanHoldAllAfterRemoving(zip(addIDs, addQuantities), zip(removeIDs, removeQuantities))
		}}
	}
	if host, ok := p.(QuestRecorder); ok {
		h["getQuestRecord"] = []any{func(id int32) methods {
			host.RecordQuest(id)
			return methods{
				"getQuestID":    {func() int32 { return id }},
				"getCustomData": {func() *string { return host.QuestCustomData(id) }},
				"setCustomData": {
					func(data string) { host.SetQuestCustomData(id, &data) },
					func(data *string) { host.SetQuestCustomData(id, data) },
				},
			}
		}}
	}
	return h
}

// lastMethods are the methods of NPCConversationManager.java.
func (cm *Conversation) lastMethods() methods {
	h := methods{}
	p := cm.player()
	if host, ok := p.(SkillBookStudent); ok {
		h["getAvailableSkillBooks"] = []any{func() array {
			var all array
			for _, id := range host.AvailableSkillBooks() {
				all = append(all, id)
			}
			return all
		}}
		h["getNamesWhoDropsItem"] = []any{func(item int32) array {
			var all array
			for _, name := range host.DroppersOf(item) {
				all = append(all, name)
			}
			return all
		}}
		h["getSkillBookInfo"] = []any{func(id int32) string { return host.SkillBookSource(id).describe() }}
	}
	if host, ok := p.(AdminShopper); ok {
		h["openAdminShop"] = []any{
			func() { host.OpenAdminShop(cm.npc) },
			host.OpenAdminShop,
		}
	}
	if host, ok := p.(ItemEffects); ok {
		// Of StatEffect scripts get applyTo.
		h["getItemEffect"] = []any{func(item int32) methods {
			if !host.HasItemEffect(item) {
				return nil
			}
			return methods{"applyTo": {func(c charRef) bool {
				target, ok := c.Player.(ItemEffects)
				return ok && target.ApplyItemEffect(item)
			}}}
		}}
	}
	return h
}

// ApplyEventPlayersSkillBuff applies a skill's effect to all event players.
// Port of EventInstanceManager.java applyEventPlayersSkillBuff.
func (in *EventInstance) ApplyEventPlayersSkillBuff(skill, level int32) {
	for _, c := range in.Players() {
		if host, ok := c.Player.(SkillEffects); ok {
			host.ApplySkillEffect(skill, level)
		}
	}
}

// invocable is what scripts get of EventManager.java getIv: the event's script, whose
// functions they call. The functions there take nothing or the event instance.
func (m *Manager) invocable(es *eventScript) handle {
	call := func(function string, in *EventInstance) any {
		if es == nil {
			panic("the event has no script")
		}
		unlock := es.ev.world.Lock()
		defer unlock()
		var args []any
		if in != nil {
			args = append(args, m.eventHandle(in))
		}
		result, err := es.call(function, args...)
		if err != nil {
			panic(err)
		}
		return result.Export()
	}
	return handle{methods: methods{"invokeFunction": {
		func(function string) any { return call(function, nil) },
		func(function string, in eventRef) any { return call(function, in.EventInstance) },
	}}}
}
