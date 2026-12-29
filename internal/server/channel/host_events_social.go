package channel

// The guild and family of the players of an event, asked in their own sessions like the
// rest of host_events_proxy.go. A player host that lacks them says they are not ported.

import "github.com/dtmirizzi/voyage-go/internal/script"

var (
	_ script.Guilded  = (*eventPlayer)(nil)
	_ script.Relative = (*eventPlayer)(nil)
)

// askAs runs f in the player's session with the player's host, if it is a T.
func askAs[T any](e *eventPlayer, f func(T)) {
	missing := false
	e.do(func(t *npcTalk) {
		if host, ok := any(t).(T); ok {
			f(host)
		} else {
			missing = true
		}
	})
	if missing {
		panic("this method is not ported yet")
	}
}

func (e *eventPlayer) Guild() (guild *script.Guild) {
	askAs(e, func(g script.Guilded) { guild = g.Guild() })
	return guild
}

func (e *eventPlayer) GuildRank() (rank int32) {
	askAs(e, func(g script.Guilded) { rank = g.GuildRank() })
	return rank
}

func (e *eventPlayer) GuildRanks() (ranks []script.GuildRanking) {
	askAs(e, func(g script.Guilded) { ranks = g.GuildRanks() })
	return ranks
}

func (e *eventPlayer) Married() (married bool) {
	askAs(e, func(r script.Relative) { married = r.Married() })
	return married
}

func (e *eventPlayer) PartnerID() (partner int32) {
	askAs(e, func(r script.Relative) { partner = r.PartnerID() })
	return partner
}

func (e *eventPlayer) FamilyJuniors() (n int32, inFamily bool) {
	askAs(e, func(r script.Relative) { n, inFamily = r.FamilyJuniors() })
	return n, inFamily
}

func (e *eventPlayer) UnclaimedGifts() (gifts []script.ItemStack) {
	askAs(e, func(r script.Relative) { gifts = r.UnclaimedGifts() })
	return gifts
}
