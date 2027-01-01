#!/bin/bash
# The static surface: enumerate the Java server with javac, the Go server with go/types, and join them.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
WORK=$HERE/.work
mkdir -p "$WORK/out"
docker run --rm --name eval-static -v "$WORK/spec/apps/Voyage-Server:/spec:ro" -v "$HERE/static:/tool:ro" -v "$WORK/out:/out" \
  -v "$WORK/java:/jar:ro" eval-java-jar:spec java -Xmx4g /tool/JavaSurface.java /spec/src/main/java /jar/voyage-server.jar /out/java.json
(cd "$HERE/static/gosurface" && GOWORK=off go run . "$HERE/../.." "$WORK/out/go.json")
python3 -I "$HERE/static/surface.py" "$WORK"

echo "script methods Go has only as panicking stubs:"
(cd "$ROOT" && python3 -I tools/eval/static/stubs.py "$WORK/spec/apps/Voyage-Server/scripts") | tee "$WORK/out/stubs.txt"
