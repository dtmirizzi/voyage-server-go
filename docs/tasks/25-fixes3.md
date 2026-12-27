# Task 25 — fix F-3 and F-4 (enterworld parity + lock scope)

**You own:** `server/channel/enterworld.go` edits ONLY (another agent works in
save.go/session.go — stay out of those).

1. **F-3** (docs/FINDINGS.md): `spawnPlayer` hardcodes stance 0 / foothold 0 for
   already-present players. Port the Java spawn data (find what stance/fh the
   Java MapleMap broadcast uses for an existing player —
   server/maps/MapleMap.java broadcastSpawnPlayer + PacketCreator.spawnPlayerOnMap)
   and use the player's real values. Regression test: enter two players, second
   one's spawn packet carries the first's actual stance/fh.
2. **F-4**: `enterWorld` does blocking disk I/O + JSON parsing while holding
   global Server.mu. Restructure: load map/character data BEFORE taking the lock;
   take the lock only for the players-map mutation + broadcasts. Keep behavior
   identical (test: existing enterworld tests stay green).
Mark both findings fixed (commit hashes) in docs/FINDINGS.md.
Commit as `channel: fix F-3 spawn parity`, `channel: fix F-4 lock scope`.
