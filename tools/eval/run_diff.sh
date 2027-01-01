#!/bin/bash
# The differential run: every scenario on both servers, then what is needed to read the result:
# which differences two Java servers show too, which the upstream release brought, and what
# Java code the agreeing scenarios ran.
#
# LIMITS caps how many scenarios of a group are run (LIMITS= runs them all, some hours).
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
WORK=$HERE/.work
OUT=$WORK/out
E=$HERE/eval.sh
LIMITS=${LIMITS-quest=150,questscript=100,portal=120,reactor=60,warp=30,npc=150}
# RESUME=1 goes on from the results a stopped run left; STAGES picks which parts to run.
RESUME=${RESUME:-}
STAGES=${STAGES:-main,clean,aa,prev}
stage() { [[ ",$STAGES," == *",$1,"* ]]; }
WORKERS=${WORKERS:-10}

(cd "$ROOT" && go build -o "$WORK/harness" ./tools/eval/harness)
h() { (cd "$ROOT" && "$WORK/harness" -workers "$WORKERS" "$@"); }

if stage main; then
  [ -n "$RESUME" ] || { rm -rf "$WORK/gocov" && mkdir -p "$WORK/gocov"; }
  "$E" restart
  "$E" cov dump boot
  h -per-group "$LIMITS" -out "$OUT/results.jsonl" ${RESUME:+-resume}
  docker stop -t 30 eval-go >/dev/null # a clean exit writes Go's coverage
  (cd "$ROOT" && go tool covdata textfmt -i="$WORK/gocov" -o "$OUT/go.cov")
fi

# RERUN=<regexp> runs those scenarios again into rerun.jsonl, which the report prefers
if stage rerun; then
  "$E" restart
  h -run "${RERUN:?}" -out "$OUT/rerun.jsonl"
fi

# noise and release first: they decide which differences count
if stage aa; then
  "$E" aaup
  "$E" restart
  h -from "$OUT/results.jsonl" -pick differ -confirm=false ${RESUME:+-resume} -glogin 127.0.0.1:38484 -gchan 37575 \
    -gdb 'root@tcp(127.0.0.1:33306)/voyage' -out "$OUT/aa.jsonl"
fi
if stage prev; then
  "$E" prevup
  "$E" restart
  h -from "$OUT/results.jsonl" -pick differ -confirm=false ${RESUME:+-resume} -jlogin 127.0.0.1:48484 -jchan 47575 \
    -jdb 'root@tcp(127.0.0.1:43306)/voyage' -out "$OUT/prev.jsonl"
fi
if stage clean; then
  "$E" restart
  "$E" cov dump boot2
  h -from "$OUT/results.jsonl" -pick clean -mode java-only -alone=false -out "$OUT/clean.jsonl"
  "$E" cov dump clean
  "$E" cov report clean
  # what Java runs for all of it: the clean scenarios and then the differing ones, on their own
  "$E" restart
  "$E" cov dump boot3
  h -from "$OUT/results.jsonl" -pick differ -mode java-only -alone=false -out "$OUT/differ-java.jsonl"
  "$E" cov dump differ
  "$E" cov merge clean differ
  "$E" cov report all
fi
