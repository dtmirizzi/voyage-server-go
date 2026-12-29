package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

func (t *npcTalk) tell(kind chat.NoticeType, text string) { t.s.send(chat.ServerNotice(kind, text)) }

// progress returns a part of a quest's own progress.
func (t *npcTalk) progress(quest int16, id int32) string {
	if q := t.p.quest(quest); q != nil {
		for _, p := range q.progress {
			if p.id == id {
				return p.text
			}
		}
	}
	return ""
}

// Port of server/quest/Quest.java canStart and canStartQuestByStatus.
func (t *npcTalk) canStart(q *questDef, npc int32) bool {
	status := t.QuestStatus(int32(q.id))
	if status != script.QuestNotStarted && (status != script.QuestCompleted || !q.repeatable) {
		return false
	}
	return t.meets(q, atStart, npc)
}

// Port of server/quest/Quest.java canComplete.
func (t *npcTalk) canComplete(q *questDef, npc int32) bool {
	return t.QuestStatus(int32(q.id)) == script.QuestStarted && t.meets(q, atEnd, npc)
}

func (t *npcTalk) meets(q *questDef, part int, npc int32) bool {
	for _, r := range q.requirements[part] {
		if !r.met(t, npc) {
			return false
		}
	}
	// Port of server/quest/Quest.java canQuestByInfoProgress.
	number, texts := q.infoFor(int32(t.QuestStatus(int32(q.id))))
	if number <= 0 {
		number = q.id
	}
	for i, text := range texts {
		if t.QuestProgress(int32(number), int32(i)) != text {
			return false
		}
	}
	return true
}

// Port of server/quest/Quest.java start, after canStart.
func (t *npcTalk) start(q *questDef, npc int32) {
	if t.checkActions(q, atStart, -1) {
		for _, a := range q.actions[atStart] {
			a.run(t, -1)
		}
		t.forceStart(q.id, npc)
	}
}

// Port of server/quest/Quest.java complete, after canComplete.
func (t *npcTalk) complete(q *questDef, npc, selection int32) {
	if !t.checkActions(q, atEnd, selection) {
		return
	}
	t.forceComplete(q.id, npc)
	for _, a := range q.actions[atEnd] {
		a.run(t, selection)
	}
	if !q.hasNext {
		t.announce(func() { t.s.send(questDone(q.id, t.p.questNPC(q.id), 0)) })
	}
}

func (t *npcTalk) checkActions(q *questDef, part int, selection int32) bool {
	for _, a := range q.actions[part] {
		if a.check != nil && !a.check(t, selection) {
			return false
		}
	}
	return true
}

// newQuest makes the state of a quest. Port of the constructor of client/QuestStatus.java.
func (t *npcTalk) newQuest(id int16, status, npc int32) *Quest {
	q := &Quest{ID: id, Status: status, NPC: npc, CompletedAt: t.s.srv.now().UnixMilli()}
	if status == questStarted {
		for _, mob := range t.game().book.def(id).mobs {
			q.SetProgress(mob, "000")
		}
	}
	return q
}

// Port of server/quest/Quest.java forceStart, without TOT_MOB_QUEST_REQUIREMENT, which is
// off in config.yaml.
func (t *npcTalk) forceStart(id int16, npc int32) {
	def, q := t.game().book.def(id), t.newQuest(id, questStarted, npc)
	if old := t.p.quest(id); old != nil {
		for _, p := range old.progress {
			q.SetProgress(p.id, p.text)
		}
		q.Forfeited, q.Completed = old.Forfeited, old.Completed
	}
	now := t.s.srv.now().UnixMilli()
	if def.timeLimit > 0 {
		left := int64(def.timeLimit) * 1000
		q.ExpiresAt = now + left
		t.s.send(questTimeLimit(id, int32(left)))
	}
	if def.timeLimit2 > 0 {
		q.ExpiresAt = now + def.timeLimit2
	}
	t.updateQuest(q)
	t.watchQuest(q)
}

// Port of server/quest/Quest.java forceComplete.
func (t *npcTalk) forceComplete(id int16, npc int32) {
	if t.game().book.def(id).timeLimit > 0 {
		t.s.send(questTimeLimitOver(id))
	}
	q := t.newQuest(id, questCompleted, npc)
	if old := t.p.quest(id); old != nil {
		q.Forfeited, q.Completed = old.Forfeited, old.Completed
	}
	t.updateQuest(q)
	t.s.send(showEffect(effectQuestDone))
	t.showOthers(effectQuestDone)
}

// forfeit gives up a started quest. Its progress is gone.
// Port of server/quest/Quest.java forfeit.
func (t *npcTalk) forfeit(def *questDef) bool {
	old := t.p.quest(def.id)
	if old == nil || old.Status != questStarted {
		return false
	}
	if def.timeLimit > 0 {
		t.s.send(questTimeLimitOver(def.id))
	}
	q := t.newQuest(def.id, 0, 0)
	q.Forfeited = old.Forfeited + 1
	t.updateQuest(q)
	return true
}

// updateQuest puts a quest's new state in place of the old one and tells the client.
// Port of client/Character.java updateQuestStatus, without quest points, which are off in
// config.yaml.
func (t *npcTalk) updateQuest(q *Quest) {
	if i := slices.IndexFunc(t.p.Quests, func(o *Quest) bool { return o.ID == q.ID }); i >= 0 {
		t.p.Quests[i] = q
	} else {
		t.p.Quests = append(t.p.Quests, q)
	}
	t.p.unsaved = true
	if q.Status == questCompleted {
		q.Completed++
	}
	t.announceQuest(q)
	if q.Status == questStarted {
		t.announce(func() { t.s.send(questDone(q.ID, q.NPC, 0)) })
	}
}

// announceQuest tells the client a quest's state and, unless it is completed, that of the
// quest that holds its progress.
func (t *npcTalk) announceQuest(q *Quest) {
	t.announce(func() { t.s.send(questRecord(q)) })
	if q.Status == questCompleted {
		return
	}
	if number, _ := t.game().book.def(q.ID).infoFor(q.Status); number > 0 {
		t.announce(func() {
			text := ""
			if info := t.p.quest(number); info != nil {
				text = info.ProgressData()
			}
			t.s.send(questProgressRecord(number, text))
		})
	}
}

// announce sends something about quests, once no conversation is open.
// Port of client/Character.java announceUpdateQuest.
func (t *npcTalk) announce(send func()) {
	game := t.game()
	if game.scripts.QuestConversation(t.client) != nil || game.scripts.NPCConversation(t.client) != nil {
		t.delayed = append(t.delayed, send)
		return
	}
	send()
}

// setProgress is the port of client/Character.java setQuestProgress.
func (t *npcTalk) setProgress(quest, infoNumber int32, text string) {
	find := func(id int16) *Quest {
		q := t.p.quest(id)
		if q == nil {
			q = t.newQuest(id, 0, 0)
			t.p.Quests = append(t.p.Quests, q)
		}
		return q
	}
	q := find(int16(quest))
	if number, _ := t.game().book.def(q.ID).infoFor(q.Status); infoNumber > 0 && int32(number) == infoNumber {
		find(number).SetProgress(0, text)
	} else {
		q.SetProgress(infoNumber, text)
	}
	t.p.unsaved = true
	// Java sends a completed quest's time here too
	t.announceQuest(q)
}

// questNPC returns the NPC a quest was last started or completed at, 0 if unknown.
func (p *Player) questNPC(id int16) int32 {
	if q := p.quest(id); q != nil {
		return q.NPC
	}
	return 0
}

// watchQuests ends the quests whose time is up, now or later. It is for a player that has
// just entered the world. Port of client/Character.java reloadQuestExpirations, but for the
// packets, which entering the world sends.
func (s *session) watchQuests() {
	t := s.npcTalk()
	if t.game() == nil {
		return
	}
	for _, q := range slices.Clone(t.p.Quests) {
		t.watchQuest(q)
	}
}

// watchQuest ends a started quest when its time is up. Java looks every ten seconds.
// Port of client/Character.java registerQuestExpire.
func (t *npcTalk) watchQuest(q *Quest) {
	if q.Status != questStarted || q.ExpiresAt <= 0 {
		return
	}
	left := time.Duration(q.ExpiresAt-t.s.srv.now().UnixMilli()) * time.Millisecond
	if left <= 0 {
		t.expireQuest(q.ID)
		return
	}
	t.timers = append(t.timers, time.AfterFunc(left, func() {
		t.s.post(func(*Player) { t.expireQuest(q.ID) })
	}))
}

// expireQuest is the port of client/Character.java expireQuest. It does nothing if the
// quest was started again since.
func (t *npcTalk) expireQuest(id int16) {
	q := t.p.quest(id)
	if q == nil || q.Status != questStarted || q.ExpiresAt <= 0 || q.ExpiresAt > t.s.srv.now().UnixMilli() {
		return
	}
	if t.forfeit(t.game().book.def(id)) {
		t.s.send(questExpired(id))
	}
}

// The packets of quests.

// questRecord is the port of tools/PacketCreator.java updateQuest, with infoUpdate false,
// and completeQuest.
func questRecord(q *Quest) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(1)
	w.WriteShort(int(q.ID))
	w.WriteByteInt(int(q.Status))
	switch q.Status {
	case questStarted:
		w.WriteMapleString(q.ProgressData())
	case questCompleted:
		w.WriteLong(fileTime(q.CompletedAt))
	}
	return w
}

// questProgressRecord is the port of tools/PacketCreator.java updateQuest, with infoUpdate
// true.
func questProgressRecord(infoNumber int16, progress string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(1)
	w.WriteShort(int(infoNumber))
	w.WriteByteInt(1)
	w.WriteMapleString(progress)
	return w
}

// questDone tells the client that a quest was started or completed, and which one the NPC
// offers next. Port of tools/PacketCreator.java updateQuestInfo and updateQuestFinish.
func questDone(quest int16, npc int32, next int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_QUEST_INFO)
	w.WriteByteInt(8)
	w.WriteShort(int(quest))
	w.WriteInt(npc)
	w.WriteShort(int(next))
	return w
}

// Port of tools/PacketCreator.java removeQuestTimeLimit.
func questTimeLimitOver(quest int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_QUEST_INFO)
	w.WriteByteInt(7)
	w.WriteShort(1)
	w.WriteShort(int(quest))
	return w
}

// Port of tools/PacketCreator.java questExpire.
func questExpired(quest int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_QUEST_INFO)
	w.WriteByteInt(0x0F)
	w.WriteShort(int(quest))
	return w
}
