package channel

import (
	"context"
	"strconv"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

// weddingEvent is a made up wedding: what the real ones set up of one, without the maps.
const weddingEvent = `
function init() {}
function getMaxLobbies() { return 1; }
function setup(level, lobby) {
	var eim = em.newMarriage("Wedding0");
	eim.setProperty("weddingStage", "0");
	eim.setProperty("guestBlessings", "0");
	eim.setProperty("groomId", "0");
	eim.setProperty("brideId", "0");
	eim.setProperty("groomWishlist", "");
	eim.setProperty("brideWishlist", "");
	eim.initializeGiftItems();
	return eim;
}
function afterSetup(eim) {}
function playerEntry(eim, player) {
	eim.setProperty("giftedItemG" + player.getId(), "0");
	eim.setProperty("giftedItemB" + player.getId(), "0");
}
function dispose(eim) {}
`

// withWeddingEvent gives a game the made up wedding.
func withWeddingEvent(t *testing.T, game *NPCs) *NPCs {
	t.Helper()
	dir := writeScripts(t, map[string]string{"event/Wedding.js": weddingEvent, "npc/none.js": ""})
	game.scripts = script.NewManager(script.Loader{ScriptsDir: dir}, game.book, discard)
	return game
}

// startWedding starts the made up wedding of two characters, who need not be there, and
// puts the guests into it.
func (p *duo) startWedding(t *testing.T, groom, bride int32, players ...int32) *script.EventInstance {
	t.Helper()
	ce := p.eventsOf(0, 1)
	em := ce.events.Manager("Wedding")
	// who starts it leads it, and is in it
	if !onSession(t, p.testServer, players[0], func(s *session) bool {
		return em.Start(script.EventStart{Lobby: -1, Player: ce.Adopt(s.npcTalk().client)})
	}) {
		t.Fatal("the wedding did not start")
	}
	in := em.Instance("Wedding0")
	if in == nil {
		t.Fatal("no wedding")
	}
	in.SetProperty("groomId", strconv.Itoa(int(groom)))
	in.SetProperty("brideId", strconv.Itoa(int(bride)))
	for _, id := range players {
		onSession(t, p.testServer, id, func(s *session) bool {
			in.Register(ce.Adopt(s.npcTalk().client))
			return true
		})
	}
	return in
}

// The fake store's marriages: none, unless a test says who is married.
func (s *fakeStore) MarriageOf(_ context.Context, characterID int32) (int32, error) {
	for id, couple := range auditOf(s).marriages {
		if couple[0] == characterID || couple[1] == characterID {
			return id, nil
		}
	}
	return -1, nil
}

func (s *fakeStore) Couple(_ context.Context, marriageID int32) (groom, bride int32, err error) {
	couple := auditOf(s).marriages[marriageID]
	return couple[0], couple[1], nil
}
