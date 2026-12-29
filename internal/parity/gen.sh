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

JAVA="${VOYAGE_JAVA_SRC:-../../../voyage-monorepo/apps/Voyage-Server}"
PP="$JAVA/src/main/java/net/PacketProcessor.java"

if [ ! -f "$PP" ]; then
  echo "java_handlers.txt: Java source not found at $PP; left unchanged" >&2
  exit 0
fi

# Generate both lists using a small Go helper that shares the test's parser logic.
go run gen.go "$PP"
# java_script_api.txt: every public method of the Java script wrapper classes (the
# script API surface). java_send_opcodes.txt: every SendOpcode the Java server emits.
if [ -f "$PP" ]; then
  JSRC="$JAVA/src/main/java"
  : > parity/java_script_api.txt
  for f in scripting/AbstractPlayerInteraction.java scripting/npc/NPCConversationManager.java \
           scripting/quest/QuestActionManager.java scripting/map/MapScriptMethods.java \
           scripting/portal/PortalPlayerInteraction.java scripting/reactor/ReactorActionManager.java \
           scripting/event/EventInstanceManager.java scripting/event/EventManager.java; do
    [ -f "$JSRC/$f" ] || continue
    cls=$(basename "$f" .java)
    grep -oE 'public +(static +)?(final +)?[A-Za-z0-9_<>\[\],\.\? ]+ +([A-Za-z0-9_]+)\(' "$JSRC/$f" \
      | sed -E 's/.* +([A-Za-z0-9_]+)\($/\1/' | grep -vx "$cls"
  done | sort -u > parity/java_script_api.txt
  grep -rhoE 'SendOpcode\.[A-Z0-9_]+' "$JSRC" | sed 's/SendOpcode\.//' | sort -u > parity/java_send_opcodes.txt
  echo "api lists: $(wc -l < parity/java_script_api.txt | tr -d ' ') script methods, $(wc -l < parity/java_send_opcodes.txt | tr -d ' ') send opcodes"
fi
