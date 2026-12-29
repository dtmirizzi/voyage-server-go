#!/bin/sh
# Fails when PRODUCT code coverage drops below the floor. Product code excludes
# the test/wiring packages: cmd/, internal/{testclient,loadgen,parity}/, internal/script/corpus.go, tools/.
#
# Reuses ./coverage.out when it exists (CI runs `make cover` first), so it does
# not repeat the test run. FORCE=1 regenerates it.
set -eu
FLOOR=${1:-86}
profile=coverage.out
if [ "${FORCE:-0}" = "1" ] || [ ! -s "$profile" ]; then
  profile=$(mktemp -t cover.XXXXXX)
  trap 'rm -f "$profile"' EXIT
  go test -count=1 -coverprofile="$profile" ./... >/dev/null 2>&1 || true
fi
go run ./scripts/coveragefloor.go "$profile" "$FLOOR"
