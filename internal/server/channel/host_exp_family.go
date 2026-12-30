package channel

// familyRepReward is Monster.java giveFamilyRep for one who shares a kill, once the lock is free.
func (srv *Server) familyRepReward(o *member, level int32, gain int) reward {
	if gain == 0 {
		return reward{}
	}
	return reward{after: func() {
		hub := srv.social()
		hub.mu.Lock()
		var notes []familyNote
		if e := hub.familyByChar[o.id]; e != nil {
			e.level = level
			notes = hub.giveReputationToSenior(e, int32(gain), true)
		}
		hub.mu.Unlock()
		srv.sendFamilyNotes(notes)
	}}
}
