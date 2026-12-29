package channel

import (
	"context"
	"reflect"
	"testing"
)

// A recipe is what the two tables of the database say, and is looked up once.
func TestMakerRecipeRows(t *testing.T) {
	db := openTestDB(t)
	const id = 1_999_999_901
	clean := func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM makercreatedata WHERE itemid = ?", id)
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM makerrecipedata WHERE itemid = ?", id)
	}
	clean()
	t.Cleanup(clean)
	for _, q := range []string{
		"INSERT INTO makercreatedata (id, itemid, req_level, req_maker_level, req_meso, req_item, req_equip, catalyst, quantity, tuc) VALUES (1, ?, 30, 2, 500, 0, 0, 4130000, 3, 0)",
		"INSERT INTO makerrecipedata (itemid, req_item, count) VALUES (?, 4000000, 7)",
	} {
		if _, err := db.sql.ExecContext(t.Context(), q, id); err != nil {
			t.Fatal(err)
		}
	}
	hub := &misc2Hub{db: db.sql, recipes: map[int32]makerRecipe{}}
	got, err := hub.recipe(t.Context(), id)
	want := makerRecipe{level: 30, makerLevel: 2, cost: 500, stimulant: 4130000, gain: []itemCount{{id, 3}}, need: []itemCount{{4000000, 7}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, %v", got, err)
	}
	clean()
	if again, err := hub.recipe(t.Context(), id); err != nil || !reflect.DeepEqual(again, want) {
		t.Errorf("not kept: %+v, %v", again, err)
	}
	if none, err := hub.recipe(t.Context(), id+1); err != nil || none.level != -1 {
		t.Errorf("no recipe: %+v, %v", none, err)
	}
}
