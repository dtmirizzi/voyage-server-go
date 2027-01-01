#!/bin/bash
# Rerunnable gap evaluation of the Go server against the Java server it ports.
#
#   tools/eval/eval.sh all              build, start, run everything, report, remove
#   tools/eval/eval.sh build|up|down    the parts
#   tools/eval/eval.sh diff|static|report
#
# It only ever creates, and removes, containers and a network whose names begin "eval-",
# on ports 13306 16300 17575-17584 18484 23306 27575-27584 28484 33306 36300 37575-37584 38484
# 43306 46300 47575-47584 48484.
#
# SPEC_REPO, SPEC_COMMIT  the Java server's repository and the commit that is the specification
# ASSETS                  the extracted game data
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
WORK=$HERE/.work
SPEC_REPO=${SPEC_REPO:-$HOME/voyage-monorepo}
ASSETS=${ASSETS:-$SPEC_REPO/voyage-assets}
CHANNELS=10
JACOCO=0.8.12

spec_commit() { [ -s "$WORK/spec_commit" ] && cat "$WORK/spec_commit" || git -C "$SPEC_REPO" rev-parse "${SPEC_COMMIT:-HEAD}"; }

snapshot() { # commit, directory
  rm -rf "$2" && mkdir -p "$2"
  git -C "$SPEC_REPO" archive "$1" apps/Voyage-Server | tar -x -C "$2"
}

build() {
  mkdir -p "$WORK/lib" "$WORK/java" "$WORK/gocov" "$WORK/out"
  echo '*' >"$WORK/.gitignore"
  rm -f "$WORK/spec_commit"
  git -C "$SPEC_REPO" rev-parse "${SPEC_COMMIT:-HEAD}" >"$WORK/spec_commit"
  local c; c=$(spec_commit)
  echo "specification: $c"
  snapshot "$c" "$WORK/spec"
  local s=$WORK/spec/apps/Voyage-Server
  DOCKER_BUILDKIT=1 docker build -q --target jar -t eval-java-jar:spec "$s"
  docker rm -f eval-tmp >/dev/null 2>&1 || true
  docker create --name eval-tmp eval-java-jar:spec >/dev/null
  rm -rf "$WORK/java" && mkdir -p "$WORK/java"
  docker cp eval-tmp:/opt/voyage-server/target/voyage-server.jar "$WORK/java/"
  docker cp eval-tmp:/opt/voyage-server/target/classes "$WORK/java/classes"
  docker rm eval-tmp >/dev/null
  cp -R "$s/scripts" "$WORK/java/"
  # ten channels, one to each harness worker
  sed 's/^\( *channels:\) 3$/\1 '$CHANNELS'/' "$s/config.yaml" >"$WORK/java/config.yaml"
  for a in agent/$JACOCO/org.jacoco.agent-$JACOCO-runtime.jar cli/$JACOCO/org.jacoco.cli-$JACOCO-nodeps.jar; do
    [ -f "$WORK/lib/${a##*/}" ] || curl -sSfL -o "$WORK/lib/${a##*/}" "https://repo1.maven.org/maven2/org/jacoco/org.jacoco.$a"
  done
  gobuild
}

gobuild() {
  local arch; arch=$(docker version -f '{{.Server.Arch}}')
  (cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -cover -coverpkg=./... -o "$WORK/voyaged" ./cmd/voyaged)
}

mysqlup() { # name, port
  docker run -d --name "$1" --network eval-net -p "127.0.0.1:$2:3306" \
    -e MYSQL_DATABASE=voyage -e MYSQL_ALLOW_EMPTY_PASSWORD=yes mysql:8.4.0 >/dev/null
  until docker exec "$1" mysql -h127.0.0.1 -uroot voyage -e 'select 1' >/dev/null 2>&1; do sleep 2; done
}

javarun() { # name, database, login port, channel ports, coverage port[, directory, image]
  docker rm -f "$1" >/dev/null 2>&1 || true
  docker run -d --name "$1" --network eval-net -p "127.0.0.1:$3:8484" \
    -p "127.0.0.1:$4:7575-7584" -p "127.0.0.1:$5:6300" \
    -e DB_HOST="$2" -e ASSETS_PATH=/assets \
    -v "$WORK/${6:-java}:/srv" -v "$WORK/lib:/lib2:ro" -v "$ASSETS:/assets:ro" -w /srv "${7:-eval-java-jar:spec}" \
    java -Xmx1000m "-javaagent:/lib2/org.jacoco.agent-$JACOCO-runtime.jar=output=tcpserver,address=*,port=6300" \
    -jar voyage-server.jar >/dev/null
  until docker logs "$1" 2>&1 | grep -q 'is now online'; do
    docker ps -q -f "name=^$1\$" | grep -q . || { docker logs "$1" | tail -30; return 1; }
    sleep 1
  done
}

javaup() { javarun eval-java eval-db-java 18484 17575-17584 16300; }

goup() {
  docker rm -f eval-go >/dev/null 2>&1 || true
  docker run -d --name eval-go --network eval-net -p 127.0.0.1:28484:8484 -p 127.0.0.1:27575-27584:7575-7584 \
    -e DB_HOST=eval-db-go -e ASSETS_PATH=/assets -e VOYAGE_ASSETS=/assets -e VOYAGE_SCRIPTS=/srv/scripts \
    -e VOYAGE_CONFIG=/srv/config.yaml -e VOYAGE_CHANNEL_PORT=7575 -e VOYAGE_LOGIN_PORT=8484 -e GOCOVERDIR=/cov \
    -v "$WORK/java:/srv:ro" -v "$WORK:/work:ro" -v "$WORK/gocov:/cov" -v "$ASSETS:/assets:ro" \
    debian:bookworm-slim /work/voyaged -all >/dev/null
  sleep 8
  docker ps -q -f name=^eval-go$ | grep -q . || { docker logs eval-go | tail -30; return 1; }
}

up() {
  down
  docker network create eval-net >/dev/null
  mysqlup eval-db-java 13306
  mysqlup eval-db-go 23306
  javaup
  # both databases start as the Java server's own migrations leave one
  docker exec eval-db-java mysqldump -uroot --single-transaction --routines --triggers --databases voyage >"$WORK/seed.sql" 2>/dev/null
  docker exec -i eval-db-go mysql -uroot <"$WORK/seed.sql"
  goup
}

# restart gives both servers an empty world again; it keeps the databases.
restart() {
  docker stop -t 30 eval-go >/dev/null 2>&1 || true # a clean exit writes Go's coverage
  javaup
  goup
}

# aaup starts a second Java server on a third database, to measure what differs by itself.
aaup() {
  # the Docker VM has not room for three Java servers at once
  docker rm -f eval-java3 eval-db-prev eval-java2 eval-db-aa >/dev/null 2>&1 || true
  mysqlup eval-db-aa 33306
  docker exec -i eval-db-aa mysql -uroot <"$WORK/seed.sql"
  javarun eval-java2 eval-db-aa 38484 37575-37584 36300
}

# prevup starts the Java server as it was before the upstream release $PREV brought in, on
# its own database, to tell what that release changed from what was different already.
prevup() {
  docker rm -f eval-java2 eval-db-aa >/dev/null 2>&1 || true
  local prev; prev=$(git -C "$SPEC_REPO" rev-parse "${PREV:-e2a6bbea}~1")
  snapshot "$prev" "$WORK/prevspec"
  echo "$prev" >"$WORK/prev_commit"
  local s=$WORK/prevspec/apps/Voyage-Server
  DOCKER_BUILDKIT=1 docker build -q --target jar -t eval-java-jar:prev "$s"
  rm -rf "$WORK/prevjava" && mkdir -p "$WORK/prevjava"
  docker rm -f eval-tmp >/dev/null 2>&1 || true
  docker create --name eval-tmp eval-java-jar:prev >/dev/null
  docker cp eval-tmp:/opt/voyage-server/target/voyage-server.jar "$WORK/prevjava/"
  docker rm eval-tmp >/dev/null
  cp -R "$s/scripts" "$WORK/prevjava/"
  sed 's/^\( *channels:\) 3$/\1 '$CHANNELS'/' "$s/config.yaml" >"$WORK/prevjava/config.yaml"
  docker rm -f eval-java3 eval-db-prev >/dev/null 2>&1 || true
  mysqlup eval-db-prev 43306
  javarun eval-java3 eval-db-prev 48484 47575-47584 46300 prevjava eval-java-jar:prev
}

# cov dump <name> | cov report <name>: JaCoCo's record of what Java ran since the last dump.
cov() {
  local run=(docker run --rm --name eval-cov --network eval-net -v "$WORK/lib:/lib2:ro" -v "$WORK/out:/out" -v "$WORK/java:/jar:ro" eval-java-jar:spec
    java -jar "/lib2/org.jacoco.cli-$JACOCO-nodeps.jar")
  case $1 in
  dump) rm -f "$WORK/out/$2.exec"; "${run[@]}" dump --address eval-java --port 6300 --destfile "/out/$2.exec" --reset --quiet ;;
  merge) "${run[@]}" merge "/out/$2.exec" "/out/$3.exec" --destfile /out/all.exec --quiet ;;
  report) "${run[@]}" report "/out/$2.exec" --classfiles /jar/classes --xml "/out/$2.xml" --quiet ;;
  esac
}

down() {
  docker rm -f eval-java3 eval-db-prev eval-cov >/dev/null 2>&1 || true
  docker rm -f eval-java2 eval-db-aa >/dev/null 2>&1 || true
  docker stop -t 30 eval-go >/dev/null 2>&1 || true
  docker rm -f eval-java eval-go eval-db-java eval-db-go eval-tmp >/dev/null 2>&1 || true
  docker network rm eval-net >/dev/null 2>&1 || true
}

harness() { (cd "$ROOT" && go run ./tools/eval/harness "$@"); }

case "${1:-all}" in
build) build ;;
up) up ;;
restart) restart ;;
prevup) prevup ;;
cov) cov "$2" "$3" ;;
aaup) aaup ;;
down) down ;;
gobuild) gobuild ;;
harness) shift; harness "$@" ;;
diff) bash "$HERE/run_diff.sh" ;;
static) bash "$HERE/run_static.sh" ;;
report) python3 -I "$HERE/report.py" "$WORK" ;;
all) build; up; bash "$HERE/run_static.sh"; bash "$HERE/run_diff.sh"; python3 -I "$HERE/report.py" "$WORK"; down ;;
*) echo "usage: eval.sh all|build|up|restart|down|diff|static|report|harness" >&2; exit 2 ;;
esac
