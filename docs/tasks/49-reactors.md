# Task 49 — reactors & doors (the 292 reactor scripts' engine)

**You own:** `server/channel/reactors.go` (new) + ONE dispatch hunk.

Port: TOUCHING_REACTOR + DAMAGE_REACTOR (Java: TouchingReactorHandler,
DamageReactorHandler, server/maps/MapleReactor.java + reactor loading in
MapFactory from the map's life data) and USE_DOOR (DoorHandler — GM/map
doors: warp-through logic).
The reactor state machine: reactor states from Reactor.wz, hit → advance
state → the script trigger (scripts/reactor/<id>.js — the landed script
bridge's reactor env `pi`/rhino naming per Java ReactorScriptManager).
Tests: a real reactor from the assets (find one on a Maple Island map),
touch it, state advances, the script runs, golden packet bytes.
Update the coverage count. Commit as `channel: reactors + doors`.
