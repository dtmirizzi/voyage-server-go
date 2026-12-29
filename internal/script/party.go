package script

// PartyHost is a Player that can be in a party. Without it getParty is not ported.
type PartyHost interface {
	// Party is the player's party, or nil.
	Party() *Party
}

// Party is what scripts see of net/server/world/Party.java, as it is at this moment.
type Party struct {
	ID       int32
	LeaderID int32
	Members  []PartyMember
}

// PartyMember is what scripts see of net/server/world/PartyCharacter.java.
type PartyMember struct {
	ID, Level, JobID, MapID, Channel int32
	Name                             string
	Online                           bool
	// Client is the member's player, or nil if it is offline or on another channel.
	Client *Client
}

// partyRef is the parameter of methods that take a Party.
type partyRef struct{ *Party }

func (m *Manager) partyHandle(p *Party) handle {
	if p == nil {
		return handle{}
	}
	members := []any{func() list { return m.members(p.Members) }}
	member := func(id int32) handle {
		for _, one := range p.Members {
			if one.ID == id {
				return m.member(one)
			}
		}
		return handle{}
	}
	return handle{partyRef{p}, methods{
		"getId":                 {func() int32 { return p.ID }},
		"getLeaderId":           {func() int32 { return p.LeaderID }},
		"getLeader":             {func() handle { return member(p.LeaderID) }},
		"getMemberById":         {member},
		"getMembers":            members,
		"getPartyMembers":       members,
		"getPartyMembersOnline": {func() list { return m.members(p.online()) }},
		"toArray":               {func() list { return m.members(p.Members) }},
	}}
}

func (p *Party) online() []PartyMember {
	var all []PartyMember
	for _, one := range p.Members {
		if one.Online {
			all = append(all, one)
		}
	}
	return all
}

func (m *Manager) members(members []PartyMember) list {
	var all list
	for _, one := range members {
		all = append(all, m.member(one))
	}
	return all
}

type memberRef struct{ PartyMember }

func (m *Manager) member(p PartyMember) handle {
	return handle{memberRef{p}, methods{
		"getId":      {func() int32 { return p.ID }},
		"getName":    {func() string { return p.Name }},
		"getLevel":   {func() int32 { return p.Level }},
		"getJobId":   {func() int32 { return p.JobID }},
		"getJob":     {func() handle { return jobHandle(p.JobID) }},
		"getMapId":   {func() int32 { return p.MapID }},
		"getChannel": {func() int32 { return p.Channel }},
		"isOnline":   {func() bool { return p.Online }},
		"isLeader":   {func() bool { return p.Client != nil && p.Client.Player.IsPartyLeader() }},
		"getPlayer":  {func() handle { return m.character(p.Client) }},
	}}
}

// partyMethods are the methods of AbstractPlayerInteraction.java about the party.
func (i *interaction) partyMethods() methods {
	host, ok := i.player().(PartyHost)
	if !ok {
		return nil
	}
	// Port of warpParty(int, int, int, int): the members on those maps go along.
	warp := func(mapID, portal, from, to int32) {
		party := host.Party()
		if party == nil {
			return
		}
		for _, one := range party.Members {
			if one.Client == nil {
				continue
			}
			if at := one.Client.Player.MapID(); at >= from && at <= to {
				one.Client.Player.ChangeMapToPortal(mapID, portal)
			}
		}
	}
	here := func(mapID, portal int32) {
		at := i.player().MapID()
		warp(mapID, portal, at, at)
	}
	h := methods{
		"getParty": {func() handle { return i.manager.partyHandle(host.Party()) }},
		"warpParty": {
			func(mapID int32) { here(mapID, 0) },
			here,
			func(mapID, from, to int32) { warp(mapID, 0, from, to) },
			warp,
		},
		"removePartyItems": {func(id int32) {
			party := host.Party()
			if party == nil {
				i.removeAll(id)
				return
			}
			for _, one := range party.Members {
				if one.Online && one.Client != nil {
					(&interaction{manager: i.manager, client: one.Client}).removeAll(id)
				}
			}
		}},
	}
	if maps, ok := i.player().(MapHost); ok {
		h["warpParty"] = append(h["warpParty"], func(mapID int32, portal string) {
			id := int32(0)
			if where := maps.WarpMap(mapID); where == nil {
				panic("there is no such map")
			} else if to := where.Portal(portal); to != nil {
				id = to.ID
			}
			here(mapID, id)
		})
	}

	// giveCharacterExp gives exp to a specific character.
	// Port of AbstractPlayerInteraction.java giveCharacterExp.
	h["giveCharacterExp"] = []any{func(amount int32, chr charRef) {
		if chr.Client == nil {
			return
		}
		chr.Player.GainExp(amount)
	}}

	// givePartyExp gives exp to all members of a party.
	// Port of AbstractPlayerInteraction.java givePartyExp.
	h["givePartyExp"] = []any{func(amount int32, party partyRef) {
		if party.Party == nil {
			return
		}
		for _, member := range party.Members {
			if member.Online && member.Client != nil {
				member.Client.Player.GainExp(amount)
			}
		}
	}}

	// givePartyItems gives or removes items from all party members.
	// Port of AbstractPlayerInteraction.java givePartyItems.
	h["givePartyItems"] = []any{func(id int32, quantity int16, party partyRef) {
		if party.Party == nil {
			return
		}
		for _, member := range party.Members {
			if member.Online && member.Client != nil {
				if quantity >= 0 {
					i2 := &interaction{manager: i.manager, client: member.Client}
					i2.gainItem(id, quantity, false, true, -1)
				} else {
					i2 := &interaction{manager: i.manager, client: member.Client}
					i2.removeAll(id)
				}
			}
		}
	}}

	// removeFromParty removes all items of the given ID from all party members.
	// Port of AbstractPlayerInteraction.java removeFromParty.
	h["removeFromParty"] = []any{func(id int32, party partyRef) {
		if party.Party == nil {
			return
		}
		for _, member := range party.Members {
			if member.Online && member.Client != nil {
				(&interaction{manager: i.manager, client: member.Client}).removeAll(id)
			}
		}
	}}

	return h
}
