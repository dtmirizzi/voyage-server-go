# Task 54 — coverage: social.go (party / guild / alliance / buddy)

**You own ONE new file: `server/channel/coverage_social_test.go`.** No other edits.

social.go has 422 uncovered statements. Drive party, guild, alliance, buddy and
messenger lifecycle through the multi-session harness (`newDuo`, `testServer`,
`arrive`, using two or three clients on one map). Read the existing social tests
(server/channel/social*_test.go if present) and fake_test.go first.

Cover: create/invite/accept/leave/expel for party; guild create/join/rank;
alliance ops; buddy add/accept/remove; messenger create/leave. Assert exact
packet sequences (repo style) and resulting state.

Report before/after economy-of-coverage per file in the commit. Commit as
`test: social coverage`.
