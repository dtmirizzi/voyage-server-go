#!/bin/sh
# Fails when PRODUCT code coverage drops below the floor. Product code excludes
# the test/wiring packages: cmd/, testclient/, loadgen/, parity/, script/corpus.go.
set -eu
FLOOR=${1:-82}
profile=$(mktemp -t cover.XXXXXX)
trap 'rm -f "$profile"' EXIT
go test -count=1 -coverprofile="$profile" ./... >/dev/null 2>&1 || true
go run ./scripts/coveragefloor.go "$profile" "$FLOOR"
