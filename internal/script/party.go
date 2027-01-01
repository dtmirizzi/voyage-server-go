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
		// Port of client/Character.java getJobType through PartyCharacter.
		"getJobType": {func() int32 { return p.JobID / 1000 }},
		// PartyCharacter.getGuildId asks the character, so someone who is away has none to ask.
		"getGuildId": {func() int32 {
			if p.Client != nil {
				if host, ok := p.Client.Player.(Guilded); ok {
					if g := host.Guild(); g != nil {
						return g.ID
					}
					return 0
				}
			}
			panic("getGuildId is not ported yet")
		}},
		"getPlayer": {func() handle { return m.character(p.Client) }},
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
	// Port of AbstractPlayerInteraction.java removePartyItems.
	removePartyItems := func(id int32) {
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
	}
	h := methods{
		"getParty": {func() handle { return i.manager.partyHandle(host.Party()) }},
		"warpParty": {
			func(mapID int32) { here(mapID, 0) },
			here,
			func(mapID, from, to int32) { warp(mapID, 0, from, to) },
			warp,
		},
		"removePartyItems": {removePartyItems},
		// Port of AbstractPlayerInteraction.java removeHPQItems: the primrose seeds and the
		// Moon Bunny's rice cakes.
		"removeHPQItems": {func() {
			for id := int32(4001095); id <= 4001101; id++ {
				removePartyItems(id)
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

	// Port of AbstractPlayerInteraction.java giveCharacterExp.
	giveExp := func(amount int32, chr *Client) {
		rated, ok := chr.Player.(EventHost)
		if !ok {
			panic("this player has no exp rate")
		}
		chr.Player.GainExp(amount * rated.ExpRate())
	}
	h["giveCharacterExp"] = []any{func(amount int32, chr charRef) {
		if chr.Client != nil {
			giveExp(amount, chr.Client)
		}
	}}
	// Port of AbstractPlayerInteraction.java givePartyExp(int, List<Character>).
	h["givePartyExp"] = []any{func(amount int32, party list) {
		for _, chr := range characters(party) {
			giveExp(amount, chr)
		}
	}}
	// Port of AbstractPlayerInteraction.java givePartyItems.
	h["givePartyItems"] = []any{func(id int32, quantity int16, party list) {
		for _, chr := range characters(party) {
			if quantity >= 0 {
				if !chr.Player.AddItem(ItemStack{id, quantity}, false, -1) {
					continue
				}
			} else {
				chr.Player.RemoveItem(id, -int32(quantity))
			}
			(&interaction{manager: i.manager, client: chr}).send(showItemGain(id, quantity))
		}
	}}
	// Port of AbstractPlayerInteraction.java removeFromParty, which takes the items of the
	// inventory of their type, and not what is worn.
	h["removeFromParty"] = []any{func(id int32, party list) {
		for _, chr := range characters(party) {
			if have := chr.Player.ItemQuantity(id, false); have > 0 {
				chr.Player.RemoveItem(id, have)
				(&interaction{manager: i.manager, client: chr}).send(showItemGain(id, int16(-have)))
			}
		}
	}}
	return h
}

// characters are the players of a List<Character> that a script has.
func characters(all list) []*Client {
	clients := make([]*Client, len(all))
	for i, one := range all {
		h, ok := one.(handle)
		chr, isCharacter := h.host.(charRef)
		if !ok || !isCharacter || chr.Client == nil {
			panic("this is not a list of characters")
		}
		clients[i] = chr.Client
	}
	return clients
}
