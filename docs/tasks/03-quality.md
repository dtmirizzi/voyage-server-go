# Task 03 — quality: build, lint, CI, and test discipline

**You own:** repo-root quality infra: `Makefile`, `.golangci.yml`, `.github/workflows/`,
`docs/QUALITY.md`. You may NOT write production code in `crypto/` or `net/` — those
belong to other agents. You run review passes on their commits.

**Repo:** `~/voyage-server-go` (module `github.com/dtmirizzi/voyage-go`, Go 1.26).

## Deliverables

1. `Makefile` with targets: `build` (to `bin/voyaged`), `test` (`go test ./...`),
   `test-race` (`go test -race -count=1 ./...`), `cover` (coverage with
   `-coverprofile`, print summary), `lint` (golangci-lint), `fmt` (go fmt + tidy check),
   `clean`.
2. `.golangci.yml` — start conservative: `govet`, `staticcheck`, `errcheck`,
   `ineffassign`, `unused`, `misspell`, `gofumpt`-style formatting via `gci`/`gofmt`.
   Enable `revive` with a small rule set later.
3. `.github/workflows/ci.yml` — on push/PR: checkout, setup-go 1.26 (Go toolchain
   caching), `make lint test test-race cover`. Use `golangci/golangci-lint-action`.
4. `docs/QUALITY.md` — the discipline document:
   - commit message convention (`area: imperative summary`)
   - Definition of Done: tests pass, race clean, vet/lint clean, comments cite Java source
   - review checklist used for the other agents' commits (below)
5. Review pass: once `crypto/` and `net/` have commits, review them with
   `git log -p -- crypto/ net/` against the checklist:
   - semantics match Java (spot-check 3 functions per package against the Java source)
   - test coverage of edge cases (odd lengths, negative values, round-trips)
   - no external deps, no TODOs without issue references, comments cite Java files
   - race-safety of exported API (state, mutation, copy semantics)
   Write findings as `git notes` or review comments in `docs/QUALITY.md` appendix;
   DO NOT commit fixes to their packages yourself — file the findings.

## Acceptance criteria

1. `make build test test-race lint cover` all run green locally (install
   golangci-lint via `brew install golangci-lint` if absent).
2. CI file is valid YAML (lint it with `yamllint` or careful review).
3. First review pass documented in `docs/QUALITY.md` once other agents land commits.

Commit as `quality: add Makefile`, `quality: add CI`, etc.
