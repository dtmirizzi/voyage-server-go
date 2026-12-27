# Task 17 — wave 2 review pass

You are the quality agent; `docs/QUALITY.md` defines the review checklist.
Review ALL wave-2 commits with `git log -p`:

- `character: port model` (6135642)
- login server series (ef83408, c45894e, 4a1a1e8)
- `data:` provider commits (incl. 21632ac)
- `config:`, `world:` (3745cbf, d4c94cf)
- `testclient` (c04d236)
- `wz:` (d222411)
- `script:` (14cc03d + merge b6e81aa)

For each package: run the toolchain verification (make build test test-race
lint cover fmt), spot-check 3 functions against Java line-by-line, check test
coverage of edge cases, race-safety of exported APIs, dependency hygiene
(approved deps only: mysql driver, x/crypto, goja, yaml.v3), and commit
conventions.

Record the pass in `docs/QUALITY.md` as "Pass 2" with the same rigor as
Pass 1 (which is your earlier work — keep the bar). File concrete findings;
do NOT fix other packages' code yourself. If findings are severe (a parity
bug), notify via a new `docs/FINDINGS.md` entry with reproduction steps.
