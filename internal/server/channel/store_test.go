package channel

import (
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// What a Store outside this package sees of a save is what DB runs.
func TestCharacterUpdateAccessors(t *testing.T) {
	c := seedEvan().Char
	query, args := character.UpdateCharacterSQL(c)
	u := CharacterUpdate{id: c.ID, query: query, args: args}
	gotQuery, gotArgs := u.Statement()
	if u.CharacterID() != c.ID || gotQuery != query || !slices.Equal(gotArgs, args) {
		t.Errorf("character %d, %q, %v", u.CharacterID(), gotQuery, gotArgs)
	}
}
