#!/bin/sh
# Regenerates the generated inputs for the parity gates:
#   gocovers.txt       the opcodes the Go servers dispatch (from the Go source)
#   java_handlers.txt  the opcodes the Java PacketProcessor registers, from the
#                      Java source (VOYAGE_JAVA_SRC, or the default local path)
# Run: go generate ./parity
set -eu
cd "$(dirname "$0")/.."
grep -rhoE 'opcodes\.Recv_[A-Z0-9_]+' server/ | sed 's/opcodes\.Recv_//' | sort -u > parity/gocovers.txt
echo "gocovers.txt: $(wc -l < parity/gocovers.txt | tr -d ' ') opcodes"

JAVA="${VOYAGE_JAVA_SRC:-../voyage-monorepo/apps/Voyage-Server}"
PP="$JAVA/src/main/java/net/PacketProcessor.java"
if [ -f "$PP" ]; then
  grep -oE 'registerHandler\(RecvOpcode\.[A-Z0-9_]+, *new +[A-Za-z0-9_]+\(\)' "$PP" \
    | sed -E 's/registerHandler\(RecvOpcode\.([A-Z0-9_]+).*/\1/' | sort -u > parity/java_handlers.txt
  echo "java_handlers.txt: $(wc -l < parity/java_handlers.txt | tr -d ' ') opcodes (from $PP)"
else
  echo "java_handlers.txt: Java source not found at $PP; left unchanged" >&2
fi
