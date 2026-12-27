# Task 33 — roadmap: the remaining gameplay gap

**You own:** `docs/ROADMAP.md` (new).

Write the precise gap analysis for everything NOT yet ported, so future
sessions can pick up any item cold. For each area: what exists in Go, what the
Java reference is (files + LOC counts via `wc -l`), the parity risks, and the
suggested task decomposition. Cover: inventory ops (use/arrange/sort/drop/pickup
handlers), attacks & damage (AbstractDealDamageHandler 964 lines + mob damage
calc), buffs/skills in-channel, quests in-channel (queststatus writes), party/
guild/messenger, MTS/cash shop, the remaining login handlers, the remaining
~135 GM commands, goja script bridge coverage gaps (the 235 Java.type scripts),
and the Java-vs-Go full load comparison. Be honest about size: this is the
"80% done, 80% to go" map.
Commit as `docs: roadmap of remaining gameplay`.
