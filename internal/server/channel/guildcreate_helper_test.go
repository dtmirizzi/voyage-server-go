package channel

import (
	"context"
	"testing"
)

// foundAlone gives a character a guild of its own, past the agreement of cofounders that
// TestGuildCreation covers.
func foundAlone(t *testing.T, srv *Server, id int32, name string) {
	t.Helper()
	srv.mu.Lock()
	m := srv.player(0, id)
	srv.mu.Unlock()
	if m == nil {
		t.Fatalf("character %d is not there", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), answerWait)
	defer cancel()
	ok, err := ask(ctx, m.session, func(*Player) bool { return m.session.establishGuild(context.Background(), name) != nil })
	if err != nil || !ok {
		t.Fatalf("no guild %q: %v", name, err)
	}
	g := srv.social()
	g.mu.Lock()
	gid := g.guildByChar[id]
	g.mu.Unlock()
	srv.guildLooksChanged(m.world, gid) // as at the end of foundGuild
}

// movedToGuildHQ makes a character's session think that it is in the Guild Headquarters.
func movedToGuildHQ(t *testing.T, srv *Server, id int32) {
	t.Helper()
	srv.mu.Lock()
	m := srv.player(0, id)
	srv.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), answerWait)
	defer cancel()
	if _, err := ask(ctx, m.session, func(p *Player) bool { p.Map = fakeMap{id: guildHQMap}; return true }); err != nil {
		t.Fatal(err)
	}
}
