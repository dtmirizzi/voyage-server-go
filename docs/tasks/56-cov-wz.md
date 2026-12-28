# Task 56 — coverage: wz/ reader, writer, types

**You own new files in `wz/` only (`wz/coverage_test.go`).** Do not edit the
existing wz source or other packages except to report bugs in FINDINGS.md.

wz/ has ~315 uncovered statements across reader.go (113), writer.go (91),
types.go (58). Cover: header parsing variants, string-crypt edge cases,
every property type (int/float/double/string/canvas/uol/sound/vector/convex),
PNG format 1/2/3 and 417/517 decode paths, malformed/truncated input error
branches, and writer round-trips for each node type. Use the small real .wz
files in ~/Downloads/wz83-staging and synthetic trees.

Commit as `test: wz coverage`.
