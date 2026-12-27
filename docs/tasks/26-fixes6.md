# Task 26 — fix F-6 (Store interface leak)

**You own:** `server/channel/store.go` and call sites in files OTHER than
session.go/save.go (enterworld.go call sites are fine — coordinate: the enterworld
agent edits enterworld.go for F-3/F-4; if you must touch enterworld.go, limit to
the Store call lines).

F-6: exported `channel.Store` interface leaks the unexported `characterUpdate`
type in its method signature. Restructure so the interface is exported-clean
(unexport the interface, or export the param type, or take plain fields — pick
the cleanest, cite the finding). Update call sites; tests stay green.
Mark fixed in docs/FINDINGS.md. Commit as `channel: fix F-6 store interface`.
