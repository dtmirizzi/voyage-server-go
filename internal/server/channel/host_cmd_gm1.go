package channel

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
)

// Port of client/command/commands/gm1.

var gm1Commands = map[string]cmdFunc{
	"whatdropsfrom": (*cmdCall).whatDropsFrom,
	"whodrops":      (*cmdCall).whoDrops,
	"buffme":        (*cmdCall).buffMe,
	"goto":          (*cmdCall).gotoMap,
}

// Port of BuffMeCommand.java.
func (c *cmdCall) buffMe() {
	for _, id := range []int32{4101004, 2311003, 1301007, 2301004, 1005} {
		c.cast(id, false)
	}
	c.s.healPools()
}

// gotoList is GOTO_TOWNS_INFO and GOTO_AREAS_INFO of GotoCommand.java.
func (c *cmdCall) gotoList(places map[string]int32) string {
	names := make([]string, 0, len(places))
	for name := range places {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(places[a], places[b]), cmp.Compare(a, b)) })
	var text strings.Builder
	for _, name := range names {
		text.WriteString("'" + name + "' - #b" + c.srv.mapName(places[name]) + "#k\r\n")
	}
	return text.String()
}

// Port of GotoCommand.java.
func (c *cmdCall) gotoMap() {
	gm := chat.IsGM(int(c.p.Char.GMLevel))
	areas := func() string {
		if !gm {
			return ""
		}
		return "\r\n#rAreas:#k\r\n" + c.gotoList(gotoAreas)
	}
	if len(c.args) < 1 {
		c.talk(npcSpinel, "Syntax: #b@goto <map name>#k. Available areas:\r\n\r\n#rTowns:#k\r\n"+c.gotoList(gotoTowns)+areas())
		return
	}
	if c.p.Char.HP <= 0 {
		c.drop(chat.NoticePopup, "This command cannot be used when you're dead.")
		return
	}
	if !gm {
		_, dungeon := dungeonBase(c.p.Map.ID())
		m := mapData(c.p.Map)
		if c.s.eventInstance() != nil || dungeon || m != nil && m.HasFieldLimit(gamemap.FieldLimitCannotMigrate) {
			c.drop(chat.NoticePopup, "This command can not be used in this map.")
			return
		}
	}
	id, ok := gotoTowns[c.args[0]]
	if !ok && gm {
		id, ok = gotoAreas[c.args[0]]
	}
	if !ok {
		c.talk(npcSpinel, "Area '#r"+c.args[0]+"#k' is not available. Available areas:\r\n\r\n#rTowns:#k"+c.gotoList(gotoTowns)+areas())
		return
	}
	c.warp(id, randomSpawnPoint)
}

// warp is saveLocationOnWarp and changeMap.
func (c *cmdCall) warp(mapID int32, portal func(*gamemap.Map) *gamemap.Portal) {
	c.p.rememberOnWarp()
	if err := c.s.changeMap(mapID, portal); err != nil {
		c.s.log.Warn("could not change map", "map", mapID, "err", err)
	}
}

// forceWarp is saveLocationOnWarp and forceChangeMap.
func (c *cmdCall) forceWarp(mapID, instance int32, portal func(*gamemap.Map) *gamemap.Portal) {
	c.p.rememberOnWarp()
	if err := c.s.forceChangeMap(mapID, instance, portal); err != nil {
		c.s.log.Warn("could not change map", "map", mapID, "err", err)
	}
}

// mobStrings is String/Mob.img, nil without game data.
func (c *cmdCall) mobStrings() *data.Node {
	if game, ok := c.srv.data.(*NPCs); ok {
		return game.mobs()
	}
	return nil
}

type named struct {
	id   int32
	name string
}

// matching returns those of a list whose names contain a text, whatever the case.
func matching(list []named, search string) []named {
	search = strings.ToLower(search)
	return slices.DeleteFunc(list, func(e named) bool { return !strings.Contains(strings.ToLower(e.name), search) })
}

// namesOf lists the entries of a node of a String file.
func namesOf(node *data.Node) []named {
	if node == nil {
		return nil
	}
	var all []named
	for _, child := range node.Children() {
		if id, err := strconv.ParseInt(child.Name(), 10, 32); err == nil {
			all = append(all, named{int32(id), data.GetStringPathDefault("name", child, "NO-NAME")})
		}
	}
	return all
}

// allItems is ItemInformationProvider.getAllItems.
func (b *questBook) allItems() []named {
	var all []named
	of := func(file string) *data.Node { return b.stringsOf(file) }
	all = append(all, namesOf(of("Cash.img"))...)
	all = append(all, namesOf(of("Consume.img"))...)
	if root := of("Eqp.img"); root != nil {
		if eqp := root.Child("Eqp"); eqp != nil {
			for _, kind := range eqp.Children() {
				all = append(all, namesOf(kind)...)
			}
		}
	}
	if root := of("Etc.img"); root != nil {
		all = append(all, namesOf(root.Child("Etc"))...)
	}
	all = append(all, namesOf(of("Ins.img"))...)
	return append(all, namesOf(of("Pet.img"))...)
}

// Port of WhatDropsFromCommand.java.
func (c *cmdCall) whatDropsFrom() {
	if len(c.args) < 1 {
		c.message("Please do @whatdropsfrom <monster name>")
		return
	}
	book := c.srv.book()
	if book == nil {
		return
	}
	var out strings.Builder
	found := matching(namesOf(c.mobStrings()), c.last())
	rates := c.a.Rates()
	for _, mob := range found[:min(len(found), 3)] {
		out.WriteString(mob.name + " drops the following items:\r\n\r\n")
		rate := rates.EffectiveDropRate
		if info, ok := c.srv.data.Mob(mob.id); ok && info.Boss {
			rate = rates.EffectiveBossDropRate
		}
		for _, d := range c.srv.mobDropTable(mob.id) {
			name, ok := book.ItemName(d.ItemID)
			if !ok || name == "null" || d.Chance == 0 {
				continue
			}
			chance := max(1000000/int(d.Chance)/max(rate, 1), 1)
			out.WriteString("- " + name + " (1/" + strconv.Itoa(chance) + ")\r\n")
		}
		out.WriteString("\r\n")
	}
	c.talk(npcMapleAdministrator, out.String())
}

// Port of WhoDropsCommand.java.
func (c *cmdCall) whoDrops() {
	if len(c.args) < 1 {
		c.message("Please do @whodrops <item name>")
		return
	}
	book := c.srv.book()
	if book == nil {
		return
	}
	found := matching(book.allItems(), c.last())
	if len(found) == 0 {
		c.message("The item you searched for doesn't exist.")
		return
	}
	store, ok := c.srv.store.(SkillbookStore)
	if !ok {
		return
	}
	mobs := c.mobStrings()
	var out strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	for _, item := range found[:min(len(found), 3)] {
		out.WriteString("#b" + item.name + "#k is dropped by:\r\n")
		droppers, err := store.Droppers(ctx, item.id)
		if err != nil {
			c.drop(chat.NoticeLightBlue, "There was a problem retrieving the required data. Please try again.")
			c.s.log.Error("could not read who drops an item", "item", item.id, "err", err)
			return
		}
		for _, id := range droppers {
			name := ""
			if mobs != nil {
				name = data.GetStringPathDefault(strconv.Itoa(int(id))+"/name", mobs, "")
			}
			out.WriteString(name + ", ")
		}
		out.WriteString("\r\n\r\n")
	}
	c.talk(npcMapleAdministrator, out.String())
}
