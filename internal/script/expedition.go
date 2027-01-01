package script

import (
	"slices"
	"strings"
)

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
// moment. Refresh, which may be nil, reads it again.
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
	// The rest may be nil on a channel that does not have it.

	Refresh func() *Expedition

	// Active are the members who are online.
	Active []*Client
	// AddInt is addMemberInt: 0 if the player is registered, 1 if registration has closed,
	// 2 if the player is banned and 3 if it is full.
	AddInt func(c *Client) int32
	// Property and SetProperty keep what a script notes about it.
	Property    func(key string) (string, bool)
	SetProperty func(key, value string)
	// BossKilled is monsterKilled, for its log.
	BossKilled func(mobID int32)
	// Dispose is dispose and removeChannelExpedition, when its event is over.
	Dispose func(cleared bool)
	// FinishRegistration is finishRegistration: it closes the registration and no more.
	FinishRegistration func()
	// Remove is removeMember. It reports whether the player was one.
	Remove func(id int32) bool
	// Withdraw is removeChannelExpedition: the channel forgets the expedition.
	Withdraw func()
	// Banned may not register again, until Unban.
	Banned []ExpeditionMember
	Unban  func(id int32)
	// Drop is removeMember(int cid).
	Drop func(id int32)
	// ShowClock shows the time left to register once more.
	ShowClock func(c *Client)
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
	// a script keeps the one it got, and reads what it is like by then
	now := func() *Expedition {
		if e.Refresh != nil {
			return e.Refresh()
		}
		return e
	}
	isLeader := func(c *Client) bool { return c != nil && e.Leader.Player.ID() == c.Player.ID() }
	h := notPorted([]string{
		"addMemberInt", "getProperty", "setProperty", "start",
	}).extend(methods{
		"getActiveMembers": {func() list {
			var all list
			for _, c := range now().Active {
				all = append(all, m.character(c))
			}
			return all
		}},
		// only its size is asked for, and it is a Map
		"getMembers": {func() methods {
			return methods{"size": {func() int32 { return int32(len(now().Members)) }}}
		}},
		"warpExpeditionTeam": {
			func(to int32) {
				for _, c := range now().Active {
					c.Player.ChangeMap(to)
				}
			},
			func(from, to int32) {
				for _, c := range now().Active {
					if c.Player.MapID() == from {
						c.Player.ChangeMap(to)
					}
				}
			},
		},
		"getLeader":     {func() handle { return m.character(e.Leader) }},
		"isLeader":      {func(c charRef) bool { return isLeader(c.Client) }},
		"isRegistering": {func() bool { return now().Registering }},
		"isInProgress":  {func() bool { return !now().Registering }},
		"contains": {func(c charRef) bool {
			for _, one := range now().Members {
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
			for _, one := range now().Members {
				all = append(all, handle{memberEntryRef{one}, methods{
					"getKey":   {func() int32 { return one.ID }},
					"getValue": {func() string { return one.Name }},
				}})
			}
			return all
		}},
	})
	entry := func(one ExpeditionMember) handle {
		return handle{memberEntryRef{one}, methods{
			"getKey":   {func() int32 { return one.ID }},
			"getValue": {func() string { return one.Name }},
		}}
	}
	h["isBanned"] = []any{func(c charRef) bool {
		return slices.ContainsFunc(now().Banned, func(one ExpeditionMember) bool { return one.ID == c.Player.ID() })
	}}
	h["getBannedList"] = []any{func() list {
		var all list
		for _, one := range now().Banned {
			all = append(all, entry(one))
		}
		return all
	}}
	if e.Unban != nil && e.Drop != nil && e.Remove != nil {
		h["unban"] = []any{e.Unban}
		h["removeMember"] = []any{
			func(id int32) { e.Drop(id) },
			func(c charRef) { e.Remove(c.Player.ID()) },
		}
	}
	if e.ShowClock != nil {
		h["showClock"] = []any{func(c charRef) { e.ShowClock(c.Client) }}
	}
	if e.AddInt != nil {
		h["addMemberInt"] = []any{func(c charRef) int32 { return e.AddInt(c.Client) }}
	}
	if e.Property != nil && e.SetProperty != nil {
		h["getProperty"] = []any{func(key string) any {
			if value, ok := e.Property(key); ok {
				return value
			}
			return nil
		}}
		h["setProperty"] = []any{e.SetProperty}
	}
	if e.Start != nil {
		h["start"] = []any{e.Start}
	}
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
