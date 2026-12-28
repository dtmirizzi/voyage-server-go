# Task 60 — Go benchmarks for the hot paths

**You own:** new `*_bench_test.go` files only, in these packages: `net/packet`,
`crypto`, `movement`, `wz`, `data`. No production-code edits, no other test files.

Add `testing.B` benchmarks (with `b.ReportAllocs()`) for the code that runs per
packet / per login:
- `net/packet`: Build a representative packet (opcodes + mixed fields), then
  BenchmarkWriter (build) and BenchmarkReader (parse). Also a
  `WriteMapleString`/`ReadLengthPrefixedString` bench.
- `crypto`: BenchmarkEncodeDecode (full Shanda+AES on 64B/256B/1KB payloads),
  BenchmarkCrypt.
- `movement`: BenchmarkParse of a typical 8-step move path.
- `wz`: BenchmarkRead of a small real `.wz` (~/Downloads/wz83-staging/Base.wz or
  TmpTamingMob) and BenchmarkWrite of a synthetic tree.
- `data`: BenchmarkGetInt/GetString path lookups on a real asset JSON.

Style: table-driven over payload sizes where it fits; `b.ResetTimer()` after
setup. Verify with `go test -run=^$ -bench=. -benchtime=1x` then a real run.
Add a `make bench` target if absent (`go test -run=^$ -bench=. -benchmem ./...`).
Commit as `bench: hot-path microbenchmarks`.
