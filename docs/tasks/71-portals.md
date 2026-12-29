# Task 71 — scripted portals (tutorquest and friends)

**You own:** `server/channel/changemap.go`, `server/channel/scriptchanges.go`
(BlockPortal/UnblockPortal and helpers), and new file
`server/channel/portals_test.go`. Do NOT touch `npchandler.go`'s structure beyond
adding a small helper method if needed (no other agent is there), and never touch
`server/login/` or `parity/`.

**Bug (user-visible):** scripted portals do nothing. `enterPortal` in
`server/channel/changemap.go` (~line 183) logs `"portal scripts are not supported yet"`
and drops the request. On Maple Island every tutorial portal is scripted
(`tutorquest` etc.) — `scripts/portal/tutorquest.js` is:
    if (pi.getPlayer().getMapId() == 130030002) {
        if (pi.isQuestCompleted(20011)) {
            pi.playPortalSound();
            pi.warp(130030003, 0);
            return true;
        } else {
            pi.message("Please complete the required quest before proceeding.");
        }
    }
    ...
    return false;

**What already exists in Go — use it, do not rebuild:**
- `script.Manager.EnterPortal(c *script.Client, portal script.Portal) bool`
  (`script/manager.go:427`) — already runs `enter(pi)` with `pi` bound via
  `portalMethods` and returns whether the script returned `true` (the script
  itself calls `pi.warp` → `ChangeMapToPortal`).
- Look at `server/channel/npchandler.go` and `server/channel/questaction.go` for
  how the channel builds a `*script.Client` for the player (`npcTalk` / session)
  with `s.game().scripts` (the `scripts *script.Manager` field on `NPCs`, reached
  via `t.game()` or `s.srv.data`). Check `server/channel/assets.go` too — the
  channel's `GameData` may wrap `*NPCs`; find the clean way to get the
  `*script.Manager` (add a tiny interface or helper method in a new file
  `server/channel/portalscript.go` so `npchandler.go` barely changes).
- `script.Portal` struct — read its definition in `script/` and fill from
  `gamemap.Portal` (ID, Name, TargetName/TargetMap, ScriptName).

**Java semantics (GenericPortal.java enterPortal, lines 130-164 — read it):**
    if (portal has script name) { changed = executePortalScript(portal, c); }
    else if (targetMap != NONE) { normal portal warp -> changed = true }
    if (!changed) { c.sendPacket(PacketCreator.enableActions()); }
So:
- Scripted portal → run `EnterPortal` through the script manager (guard `defer recover()` so a script `t.refuse()` panic does NOT kill the connection — catch it, log, treat as changed=false). If the script warped the player it returns true (and `pi.warp` already did the warp — do NOT warp a second time). If it returns false (or panics) and did not warp, send `enableActions()` (`chat.EnableActions()`, used elsewhere in channel) so the client unlocks movement and sees `pi.message` notices. Check `pi.message` on `npcTalk` sends the right notice packet (verify it uses dropMessage pink text like Java `PortalPlayerInteraction.message` — if `message` currently calls something weird, fix only the binding if needed).
- Plain portal → keep the existing working plain-portal behavior, plus `enableActions()` on refusal (chalkboard message path).
- Also check `script.Portal` `PortalName` etc. fields so `tutorquest` and plain portals both get correct script names (note Java passes `portal.getScriptName()` — on some maps portal.Name IS the script name? Read `gamemap/portal.go` for what fields exist: `Name`, `TargetName`, `TargetMap`, `Script`. In Java `MapFactory` sets `scriptName` from the WZ portal's `script` field and also `pn` — read `MapFactory.java` portal loading to confirm `script` attribute is what becomes `portal.Script`, which `changemap.go` already logs as `script=tutorquest` — yes, it logged `script=tutorquest`, so `portal.Script` is right).

**Tests** (`server/channel/portals_test.go`) with fake sessions on map 130030002:
- Player WITHOUT quest 20011 completed → step on `west00` (`tutorquest`): stays on 130030002, receives the "Please complete the required quest" notice (or pink text) and `ENABLE_ACTIONS` (the exact opcode name in `net/opcodes` — check chat.EnableActions).
- Player WITH quest 20011 completed (set via quest start/complete helper or store seed) → `west00` warps them to map **130030003** with a SET_FIELD / map-change packet.
- Plain portal still works.

Live verify afterwards: report what you tested. Commit as
`channel: scripted portals (tutorquest)` — explicit git add of your files only.
