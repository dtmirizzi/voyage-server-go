package main

import (
	"strconv"
	"strings"
)

// Commands that stop or restart a server, or throw other workers' players off it.
var neverRun = map[string]bool{"shutdown": true}

// Commands that change the whole world, run alone at the end.
var worldWide = []string{
	"exprate", "mesorate", "droprate", "bossdroprate", "questrate", "travelrate", "fishrate", "servermessage", "dcall", "saveall",
	"reloadevents", "reloaddrops", "reloadportals", "reloadmap", "reloadshops", "setannouncement", "cleardrops", "forcevac", "dc",
	"ban", "unban", "jail", "unjail", "warpworld", "musicworld", "mutemap", "reload", "startevent", "endevent", "packet",
	"debug", "set", "proitem", "supportgm", "gm", "announce", "notice", "warpmap", "warparea", "killall", "monsterdebug",
}

func commandScenarios() []Scenario {
	args := []string{
		"", "1", "5 10", "-1", "0", "999999999999", "abc", "2000000", "2000000 5", "1302000", "100100", "100100 3",
		"100000000", "9010000", "2001002", "1001004 10", "200", "@peer", "@peer 5", "@peer abc", "@self 1", "henesys",
		"hello world", "100 100 100 100",
	}
	var out []Scenario
	seen := map[string]bool{}
	for _, c := range spec.commands {
		if seen[c.Name] || neverRun[c.Name] {
			continue
		}
		seen[c.Name] = true
		alone := false
		for _, w := range worldWide {
			if strings.HasPrefix(c.Name, w) && (len(w) > 4 || c.Name == w) {
				alone = true
			}
		}
		run := func(prefix string, list []string) func(*Session) {
			return func(s *Session) {
				s.EnterWorld(false)
				for i, a := range list {
					a = strings.ReplaceAll(a, "@self", s.F.Name)
					if s.Peer != nil {
						a = strings.ReplaceAll(a, "@peer", s.Peer.F.Name)
					}
					s.Chat("arg"+strconv.Itoa(i)+":"+list[i], strings.TrimSpace(prefix+c.Name+" "+a))
				}
				s.Chat("after", "done")
			}
		}
		char, peer := gm(quietMap), beginner(quietMap)
		out = append(out, Scenario{ID: "command/" + c.Name + "/gm", Group: "command", Alone: alone, Char: char, Peer: &peer,
			Run: run("!", args)})
		player := beginner(quietMap)
		out = append(out, Scenario{ID: "command/" + c.Name + "/player", Group: "command", Char: player, Peer: &peer,
			Run: run("@", []string{"", "1", "@peer"})})
	}
	return out
}
