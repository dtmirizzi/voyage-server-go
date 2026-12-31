package channel

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// What a pet's own data says of it. Port of client/inventory/PetDataFactory.java.

// petEvolution is what a pet turns into: from which level, with which item (0: it hatches by
// itself when it is called out), and into which pets, each with its share of the chances.
type petEvolution struct {
	level, item   int32
	into, chances []int32
}

// evolution returns what a pet turns into, or nil when it doesn't.
func (b *questBook) evolution(itemID int32) *petEvolution {
	if b == nil {
		return nil
	}
	n := b.item(itemID)
	if n == nil || data.GetIntConvertPath("info/evol", n, 0) != 1 {
		return nil
	}
	get := func(path string) int32 { return int32(data.GetIntConvertPath(path, n, 0)) }
	e := &petEvolution{level: get("info/evolReqPetLvl"), item: get("info/evolReqItemID")}
	for i := range get("info/evolNo") {
		at := strconv.Itoa(int(i) + 1)
		if id, chance := get("info/evol"+at), get("info/evolProb"+at); id > 0 && chance > 0 {
			e.into, e.chances = append(e.into, id), append(e.chances, chance)
		}
	}
	if len(e.into) == 0 {
		return nil
	}
	return e
}

// pickEvolution is one of the pets it turns into, by their chances; -1 when it turns into
// none that is there.
func (srv *Server) pickEvolution(itemID int32) int32 {
	book := srv.book()
	e := book.evolution(itemID)
	if e == nil {
		return -1
	}
	there := func(id int32) bool { return book.item(id) != nil }
	all := int32(0)
	for i, id := range e.into {
		if there(id) {
			all += e.chances[i]
		}
	}
	at := int32(0)
	if all > 0 {
		at = srv.random(all)
	}
	for i, id := range e.into {
		if there(id) {
			if at -= e.chances[i]; at < 0 {
				return id
			}
		}
	}
	return -1
}

// canRevive reports whether the Water of Life brings a pet back once it is a doll.
func (b *questBook) canRevive(itemID int32) bool {
	n := b.item(itemID)
	return n != nil && data.GetIntConvertPath("info/noRevive", n, 0) != 1
}

// petLife is how long a pet handed out now lasts: the days of its data (info/life), or 90.
func (b *questBook) petLife(itemID int32) time.Duration {
	days := 0
	if n := b.item(itemID); n != nil {
		days = data.GetIntConvertPath("info/life", n, 90)
	}
	if days <= 0 {
		days = 90
	}
	return time.Duration(days) * 24 * time.Hour
}

// firstPetName is what a new pet is called: its item's name, of which a pet's has room for
// 13 letters. Port of client/inventory/Pet.java firstName.
func firstPetName(name string) string {
	if r := []rune(name); len(r) > 13 {
		return strings.TrimSpace(string(r[:13]))
	}
	return name
}

// EvolvingPet is AbstractPlayerInteraction.java evolvingPet: which of the pets that are out
// the quest is about and can evolve, or -1. The first grown enough goes before one that
// isn't.
func (t *npcTalk) EvolvingPet(quest int32) int32 {
	book := t.s.srv.book()
	found := int32(-1)
	for i, pet := range t.p.Pets {
		if pet == nil || book.evolution(pet.ItemID) == nil || !slices.Contains(book.def(int16(quest)).completionPets, pet.ItemID) {
			continue
		}
		if int32(pet.Level) >= t.LevelToEvolve(int32(i)) {
			return int32(i)
		}
		if found == -1 {
			found = int32(i)
		}
	}
	return found
}

// LevelToEvolve is levelToEvolve: the level the pet in that place evolves from.
func (t *npcTalk) LevelToEvolve(slot int32) int32 {
	if e := t.s.srv.book().evolution(t.p.Pets[slot].ItemID); e != nil {
		return e.level
	}
	return 0
}

// EvolutionOf is evolutionOf: what the pet in that place evolves into this time, or -1.
func (t *npcTalk) EvolutionOf(slot int32) int32 {
	return t.s.srv.pickEvolution(t.p.Pets[slot].ItemID)
}
