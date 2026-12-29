#!/bin/sh
# Regenerates the committed Java handler lists for the parity gate:
#   java_login_handlers.txt    opcodes from registerLoginHandlers + registerCommonHandlers
#   java_channel_handlers.txt  opcodes from registerChannelHandlers + registerCommonHandlers
#
# The Go side is read live from the source (handlers map keys in login, case labels in channel),
# so no gocovers.txt is needed anymore.
#
# Run: go generate ./parity
set -eu
cd "$(dirname "$0")"

JAVA="${VOYAGE_JAVA_SRC:-../../voyage-monorepo/apps/Voyage-Server}"
PP="$JAVA/src/main/java/net/PacketProcessor.java"

if [ ! -f "$PP" ]; then
  echo "java_handlers.txt: Java source not found at $PP; left unchanged" >&2
  exit 0
fi

# Generate both lists using a small Go helper that shares the test's parser logic.
go run gen.go "$PP"