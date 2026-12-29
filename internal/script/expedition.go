package script

import "strings"

// ExpeditionHost is a Player on a channel that has expeditions: the groups that register
// with an NPC to fight a boss. Without it the methods about them are not ported.
type ExpeditionHost interface {
	// Expedition is the channel's expedition of that ExpeditionType, such as "ZAKUM", or
	// nil. Port of net/server/channel/Channel.java getExpedition.
	Expedition(kind string) *Expedition
	// CreateExpedition has the player lead a new one, and returns 0, or 1 if the player has
	// no attempts left, or -1 if there is one already. A size of 0 is that of the type.
	// Port of scripting/AbstractPlayerInteraction.java createExpedition.
	CreateExpedition(kind string, silent bool, minPlayers, maxPlayers int32) int32
	// EndExpedition disbands it.
	EndExpedition(e *Expedition)
}

// Expedition is what scripts see of server/expeditions/Expedition.java, as it is at this
// moment.
type Expedition struct {
	Leader *Client
	// Members are those registered, the leader first.
	Members     []ExpeditionMember
	Registering bool
	// Add is addMember: it registers a player and returns what to tell them.
	Add func(c *Client) string
	// Ban removes a member for good.
	Ban func(id int32)
	// Start ends the registration: server/expeditions/Expedition.java start. It may be nil.
	Start func()
}

// ExpeditionMember is an entry of the members of an expedition.
type ExpeditionMember struct {
	ID   int32
	Name string
}

// expeditionRef and memberEntryRef are the parameters of methods that take an Expedition
// or an entry of its member list.
type (
	expeditionRef  struct{ *Expedition }
	memberEntryRef struct{ ExpeditionMember }
)

func (m *Manager) expeditionHandle(e *Expedition) handle {
	if e == nil {
		return handle{}
	}
	isLeader := func(c *Client) bool { return c != nil && e.Leader.Player.ID() == c.Player.ID() }
	h := notPorted([]string{
		"addMemberInt", "getActiveMembers", "getMembers", "getProperty", "setProperty", "start",
		"warpExpeditionTeam",
	}).extend(methods{
		"getLeader":     {func() handle { return m.character(e.Leader) }},
		"isLeader":      {func(c charRef) bool { return isLeader(c.Client) }},
		"isRegistering": {func() bool { return e.Registering }},
		"isInProgress":  {func() bool { return !e.Registering }},
		"contains": {func(c charRef) bool {
			for _, one := range e.Members {
				if one.ID == c.Player.ID() {
					return true
				}
			}
			return isLeader(c.Client)
		}},
		"addMember": {func(c charRef) string { return e.Add(c.Client) }},
		"ban":       {func(entry memberEntryRef) { e.Ban(entry.ID) }},
		// a List of the entries of a Map, so with getKey and getValue
		"getMemberList": {func() list {
			var all list
			for _, one := range e.Members {
				all = append(all, handle{memberEntryRef{one}, methods{
					"getKey":   {func() int32 { return one.ID }},
					"getValue": {func() string { return one.Name }},
				}})
			}
			return all
		}},
	})
	return handle{expeditionRef{e}, h}
}

// expeditionMethods are the methods of AbstractPlayerInteraction.java about expeditions.
func (i *interaction) expeditionMethods() methods {
	host, ok := i.player().(ExpeditionHost)
	if !ok {
		return nil
	}
	// A method on an expedition that there is not is a NullPointerException in Java.
	existing := func(kind expeditionKind) *Expedition {
		if e := host.Expedition(kind.name); e != nil {
			return e
		}
		panic("there is no such expedition")
	}
	return methods{
		"getExpedition": {func(kind expeditionKind) handle {
			return i.manager.expeditionHandle(host.Expedition(kind.name))
		}},
		"createExpedition": {
			func(kind expeditionKind) int32 { return host.CreateExpedition(kind.name, false, 0, 0) },
			func(kind expeditionKind, silent bool, minPlayers, maxPlayers int32) int32 {
				return host.CreateExpedition(kind.name, silent, minPlayers, maxPlayers)
			},
		},
		"endExpedition": {func(e expeditionRef) { host.EndExpedition(e.Expedition) }},
		"getExpeditionMemberNames": {func(kind expeditionKind) string {
			var names strings.Builder
			for _, one := range existing(kind).Members {
				names.WriteString(one.Name + ", ")
			}
			return names.String()
		}},
		"isLeaderExpedition": {func(kind expeditionKind) bool {
			return existing(kind).Leader.Player.ID() == i.player().ID()
		}},
	}
}
