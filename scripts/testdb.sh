#!/bin/sh
# Loads the schema and seed of the database tests into an EMPTY database, through the client
# command given as arguments, for example:
#   sh scripts/testdb.sh mariadb -h 127.0.0.1 -P 3399 -u root voyage
# Then: VOYAGE_TEST_DB='root@tcp(127.0.0.1:3399)/voyage?parseTime=true' go test ./...
# Database tests write. Never point them at a server that people play on.
set -eu
cd "$(dirname "$0")/../internal/database/testdata"
for f in schema/*.sql seed.sql; do
	# Some files end without a semicolon.
	{ cat "$f"; printf '\n;\n'; } | "$@" 2>&1 | grep -v '^ERROR 1065' || true
done
"$@" -e 'SELECT 1 FROM reactordrops LIMIT 1' >/dev/null
