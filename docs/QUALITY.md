# Voyage-Go Quality Discipline

This document defines the build, test, linting, commit, and code-review standards for
`github.com/dtmirizzi/voyage-go`.

## 1. Local Quality Commands

All checks are wired into the root [Makefile](../Makefile):

| Command | Purpose |
|---|---|
| `make build` | Compile `cmd/voyaged` into `bin/voyaged` |
| `make test` | Run unit tests (`go test ./...`) |
| `make test-race` | Run tests with the race detector (`go test -race -count=1 ./...`) |
| `make cover` | Generate `coverage.out` and print per-function coverage summary |
| `make lint` | Run `golangci-lint run ./...` against [`.golangci.yml`](../.golangci.yml) |
| `make fmt` | Run `go fmt ./...` and verify `go.mod`/`go.sum` tidiness (`go mod tidy -diff`) |
| `make clean` | Remove build artifacts and coverage files |

Install `golangci-lint` locally if absent (`brew install golangci-lint`).

## 2. Commit Message Convention

Use a short, lowercase area prefix followed by an imperative summary:

```text
<area>: <imperative summary>
```

Examples:
- `crypto: port MapleAESOFB`
- `crypto: port Shanda`
- `net/packet: port codec`
- `net/opcodes: port tables`
- `quality: add Makefile`
- `quality: add CI`

Rules:
- Imperative mood ("port", "add", "fix", not "ported", "added", "fixed").
- No trailing period.
- Keep the subject line under 72 characters.
- Keep commits scoped to a single package or concern.

## 3. Definition of Done

Every commit landing on `master` (or opened in a PR) must satisfy all of the following:

1. **Tests pass:** `make test` passes with zero failures.
2. **Race clean:** `make test-race` passes with zero data races (`-race -count=1`).
3. **Vet and lint clean:** `go vet ./...` and `make lint` report zero issues.
4. **Formatted and tidy:** `make fmt` produces no diffs and `go.mod` contains no
   unauthorized external dependencies (stdlib first per `README.md`).
5. **Java parity citations:** Every ported type, constant table, and non-trivial
   function carries a comment citing the reference Java file and method/class in
   `~/voyage-monorepo/apps/Voyage-Server` (e.g., `// Port of net/encryption/MapleAESOFB.java: crypt`).
6. **Parity over elegance:** Java quirks (unsigned shorts, byte order, IV advancement,
   off-by-one lengths, null terminators) are faithfully preserved and documented.
7. **Package ownership respected:** Changes stay inside the author's assigned package.

## 4. Code Review Checklist

Use this checklist when reviewing commits landed in `crypto/`, `net/`, and subsequent
packages (`git log -p -- <pkg>/`):

- [ ] **Java semantic parity:** Spot-check at least 3 functions per package line-by-line
      against the Java source in `~/voyage-monorepo/apps/Voyage-Server`. Verify bit
      widths, signedness, endianness, IV/cursor mutation, and boundary handling.
- [ ] **Edge-case test coverage:** Verify tests exercise round-trips, empty inputs,
      odd/unaligned lengths, boundary & negative values (signed vs unsigned), and
      stateful progression (e.g., multi-packet IV advancement, reader cursor/bounds).
- [ ] **Dependency & hygiene discipline:**
  - Zero external dependencies in `go.mod` (unless explicitly approved by the task spec).
  - No bare `TODO`/`FIXME` comments without an issue or phase reference.
  - Comments cite the exact Java source file and method/symbol.
- [ ] **Race-safety & API semantics:** Check exported types and functions for hidden
      shared mutable state, slice aliasing/mutation hazards (in-place vs copy semantics
      clearly documented and safe), and goroutine safety expectations.
- [ ] **Toolchain verification:** `make build test test-race lint cover` all pass green.

## Appendix: Review Log

Review passes are recorded below chronologically. The quality owner files findings here
(and optionally via `git notes`) without directly modifying other packages.

*(Pending first commits in `crypto/` and `net/`.)*
