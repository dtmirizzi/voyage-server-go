package script

// What the scripts of upstream's later release call on a player.

// HPAdder is client/Character.java addHP.
type HPAdder interface{ AddHP(delta int32) }

// StatCanceller is client/Character.java cancelBuffStats: the buffs that give a stat end.
type StatCanceller interface{ CancelBuffStats(stat int64) }

// FestivalHost is Character.java's points and length of the last Monster Carnival match.
type FestivalHost interface {
	FestivalPoints() int32
	SetFestivalPoints(points int32)
	FestivalSeconds() int32
	SetFestivalSeconds(seconds int32)
}

// upstreamPlayerMethods are the methods of client/Character.java for the above.
func (i *interaction) upstreamPlayerMethods() methods {
	p := i.player()
	h := methods{}
	if host, ok := p.(HPAdder); ok {
		h["addHP"] = []any{host.AddHP}
	}
	if host, ok := p.(StatCanceller); ok {
		h["cancelBuffStats"] = []any{func(stat buffStatRef) { host.CancelBuffStats(stat.bit) }}
	}
	if host, ok := p.(FestivalHost); ok {
		h["getFestivalPoints"] = []any{host.FestivalPoints}
		h["setFestivalPoints"] = []any{host.SetFestivalPoints}
		h["getFestivalSeconds"] = []any{host.FestivalSeconds}
		h["setFestivalSeconds"] = []any{host.SetFestivalSeconds}
	}
	if host, ok := p.(PartyHost); ok {
		// Port of getPartyMembersOnline and getPartyMembersOnSameMap.
		members := func(wanted func(PartyMember) bool) list {
			var all list
			if party := host.Party(); party != nil {
				for _, one := range party.Members {
					if one.Client != nil && wanted(one) {
						all = append(all, i.manager.character(one.Client))
					}
				}
			}
			return all
		}
		h["getPartyMembersOnline"] = []any{func() list {
			return members(func(PartyMember) bool { return true })
		}}
		h["getPartyMembersOnSameMap"] = []any{func() list {
			here := p.MapID()
			return members(func(one PartyMember) bool { return one.MapID == here })
		}}
	}
	return h
}

// GuildBossMap is a Map with the healer of the guild quest over its boss:
// server/maps/GuildBoss.java start.
type GuildBossMap interface {
	HasGuildBoss() bool
	StartGuildBoss(oid int32)
}
