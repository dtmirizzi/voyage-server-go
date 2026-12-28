#!/bin/sh
# Regenerates docs/assets/coverage.json (a shields.io endpoint badge) from a
# fresh coverage run. CI runs this on main so the README badge stays current.
set -eu
cd "$(dirname "$0")/.."
profile=$(mktemp -t cover.XXXXXX)
trap 'rm -f "$profile"' EXIT
go test -count=1 -coverprofile="$profile" ./... >/dev/null 2>&1 || true
pct=$(go run ./scripts/coveragefloor.go "$profile" 0 2>/dev/null | sed -n 's/.*coverage: \([0-9.]*\)%.*/\1/p')
[ -n "$pct" ] || pct=0
# colour by band
awk -v p="$pct" 'BEGIN{ if(p>=90)c="brightgreen"; else if(p>=80)c="green"; else if(p>=70)c="yellowgreen"; else if(p>=60)c="yellow"; else c="orange"; printf "%s", c }' > /tmp/ccolor
color=$(cat /tmp/ccolor)
cat > docs/assets/coverage.json <<EOF
{
  "schemaVersion": 1,
  "label": "coverage",
  "message": "${pct}%",
  "color": "${color}",
  "namedLogo": "go"
}
EOF
echo "docs/assets/coverage.json -> ${pct}% (${color})"
