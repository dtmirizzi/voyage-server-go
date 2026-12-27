package script

import (
	"slices"
	"testing"
)

func TestQuestGaps(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"quest/1.js": `// qm.teachSkill(1)
			/* qm.changeJob(2) */
			function start() { qm.warp(1); qm.gainItem(1); qm.getPlayer().getLevel(); qm.dispose(); }`,
		"quest/2.js": `const Job = Java.type('client.Job');
			function end() { qm.warp(1); qm.teachSkill(1); qm.teachSkill(2); qm.getPlayer().getHp(); qm.getMedalName(); }`,
	}))
	for _, tt := range []struct {
		quest  int16
		cannot []string
		want   []string
	}{
		{1, nil, nil},
		{1, []string{"warp", "getLevel"}, []string{"getPlayer().getLevel", "warp"}},
		{2, nil, []string{"Java.type", "getMedalName", "getPlayer().getHp", "teachSkill"}},
		{3, nil, nil}, // no file
	} {
		if got := g.m.QuestGaps(g.c, tt.quest, tt.cannot...); !slices.Equal(got, tt.want) {
			t.Errorf("%d: %v, want %v", tt.quest, got, tt.want)
		}
	}
}
