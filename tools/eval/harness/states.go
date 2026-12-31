package main

// The starting states scenarios begin from.

const quietMap = 910000000 // the free market's entrance: no monsters, no exploration

func beginner(mapID int) Char {
	return Char{Cols: map[string]any{"map": mapID}, Items: []Item{
		{ID: 1040002, Inv: -1, Pos: -5}, {ID: 1060002, Inv: -1, Pos: -6}, {ID: 1302000, Inv: -1, Pos: -11},
		{ID: 2000000, Inv: 2, Pos: 1, Qty: 50}, {ID: 4000000, Inv: 4, Pos: 1, Qty: 20},
	}}
}

// rich is a fourth job character with something in every bag.
func rich(mapID, job int) Char {
	c := Char{Cols: map[string]any{
		"map": mapID, "level": 160, "job": job, "str": 500, "dex": 500, "int": 500, "luk": 500, "hp": 20000, "mp": 20000,
		"maxhp": 30000, "maxmp": 30000, "meso": 50_000_000, "ap": 20, "sp": "20,0,0,0,0,0,0,0,0,0", "fame": 10,
		"equipslots": 48, "useslots": 48, "setupslots": 48, "etcslots": 48,
	}}
	c.Items = []Item{
		{ID: 1040002, Inv: -1, Pos: -5}, {ID: 1060002, Inv: -1, Pos: -6}, {ID: 1302000, Inv: -1, Pos: -11},
		{ID: 1002140, Inv: 1, Pos: 1}, {ID: 1302000, Inv: 1, Pos: 2}, {ID: 1472000, Inv: 1, Pos: 3}, {ID: 1452002, Inv: 1, Pos: 4},
		{ID: 2000000, Inv: 2, Pos: 1, Qty: 100}, {ID: 2000006, Inv: 2, Pos: 2, Qty: 100}, {ID: 2030000, Inv: 2, Pos: 3, Qty: 10},
		{ID: 2040000, Inv: 2, Pos: 4, Qty: 10}, {ID: 2070000, Inv: 2, Pos: 5, Qty: 500}, {ID: 2060000, Inv: 2, Pos: 6, Qty: 500},
		{ID: 2100000, Inv: 2, Pos: 7, Qty: 5}, {ID: 2050000, Inv: 2, Pos: 8, Qty: 10}, {ID: 2290000, Inv: 2, Pos: 9, Qty: 2},
		{ID: 3010000, Inv: 3, Pos: 1},
		{ID: 4000000, Inv: 4, Pos: 1, Qty: 200}, {ID: 4006000, Inv: 4, Pos: 2, Qty: 100}, {ID: 4006001, Inv: 4, Pos: 3, Qty: 100},
		{ID: 4001017, Inv: 4, Pos: 4, Qty: 5},
		{ID: 5072000, Inv: 5, Pos: 1, Qty: 5}, {ID: 5050000, Inv: 5, Pos: 2, Qty: 5}, {ID: 5040000, Inv: 5, Pos: 3, Qty: 5},
		{ID: 5090000, Inv: 5, Pos: 4, Qty: 5}, {ID: 5140000, Inv: 5, Pos: 5, Qty: 1}, {ID: 5370000, Inv: 5, Pos: 6, Qty: 2},
	}
	return c
}

func gm(mapID int) Char {
	c := rich(mapID, 900)
	c.Cols["gm"] = 6
	c.Cols["level"] = 200
	return c
}
