# Task 35 — quest scripts: the QM path (start/complete quest dialogs)

**You own:** `server/channel/questaction.go` (new) + the QuestScripts wiring
replacing `noQuestScripts` in npchandler.go + the Recv_QUEST_ACTION case in
session.go + quest DB writes via a small Store extension in your own file
(coordinate: the Store interface is shared — ADD methods, do not change
existing ones).

**User-visible bug:** talking to Kizan (1102005) on map 130030002 with quest
20011 in progress stalls — the quest-dialog continuation never comes, because
the QM (quest conversation) path is stubbed (noQuestScripts).

**Java reference:**
- `net/server/channel/handlers/NPCTalkHandler.java` + `NPCMoreTalkHandler.java`
  (the QM-vs-CM routing you must complete: lastMsg 5/6 text answers, action
  0 = end chat, selection reads)
- `scripting/quest/QuestScriptManager.java` (212 lines — start/end flow,
  script loading from scripts/quest/<id>.js, the isStart/isEnd conversation
  state on the client)
- `scripting/quest/QuestActionManager.java` (89 lines — the `qm` API: sendNext
  variants, forceCompleteQuest, forceStartQuest, dispose)
- `net/server/channel/handlers/QuestActionHandler.java` (QUEST_ACTION 0x6B:
  quest book clicks — forfeit/info)
- DB: queststatus/questprogress/questrequirements tables (001 + 006 SQL) —
  port the insert/update semantics from Character.java quest save paths.

**Scope:**
1. Replace `noQuestScripts` with a real QuestScripts implementation backed by
   the landed `script/` manager: quest start/end detection for an NPC talk
   (the Java's quest state machine: NPC clicked → which quest can start/end
   there → run scripts/quest/<questid>.js as start() or end()).
2. The QM conversation: same packet-driven action(mode,type,selection) flow
   as NPC dialogs, but the conversation's end runs quest state changes:
   forceStartQuest/forceCompleteQuest write queststatus (status 1/2, time,
   completed) + clear progress; forfeit resets.
3. The user's actual case must work end-to-end: quest 20010 (complete) and
   20011 (start/progress) via Kizan — write a test with the real script
   files driving the exact packet sequence and asserting the queststatus
   rows (throwaway character in the test DB).
4. QuestActionHandler (0x6B): port forfeit + info actions on the quest book.
Commit as `channel: quest scripts (QM path)` + `channel: QUEST_ACTION`.
