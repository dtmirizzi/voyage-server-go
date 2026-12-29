# Task 76 — close the outgoing-packet gap (75 SendOpcodes Java emits, Go never sends)

`go test -run TestSendOpcodeCoverage ./parity/` lists them (`parity/java_send_opcodes.txt`
vs the Go source). Each is a packet a client can never be shown by the Go server.

Work them in the order of how much a player notices, porting the Java packet builder for
each (`tools/PacketCreator.java`) and CALLING it where Java calls it:

1. **Combat/growth**: `NOTIFY_LEVELUP`, `NOTIFY_JOB_CHANGE`, `APPLY_MONSTER_STATUS`,
   `CANCEL_MONSTER_STATUS`, `REMOVE_MIST`, `REMOVE_DRAGON`, `REMOVE_SPECIAL_MAPOBJECT`,
   `REMOVE_NPC` (Java sends these from the monster/summon/buff paths — find the Java
   call sites and port them).
2. **Stats/appearance**: `FORCED_STAT_SET`, `FORCED_MAP_EQUIP`, `GMEVENT_INSTRUCTIONS`.
3. **The rest** (guild boss, pyramid, monster carnival, ariant arena, TV/kite, family,
   fredrick, ox quiz, incubator, weather...): many belong to subsystems another task is
   porting (75-script-apis groups A–D). For each, either port the packet AND its call
   site, or add it to `parity/send_allowlist.txt` with a reason if the feature is not
   being ported.

Rules: `git add` only your files. Re-run `go test -run TestSendOpcodeCoverage ./parity/`
until it is 0 (or every remaining name is allowlisted with a reason). Commit as
`channel: send the packets Java sends`.
