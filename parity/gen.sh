#!/bin/sh
# Regenerates gocovers.txt: the opcodes the Go servers dispatch, in the Java
# naming (Recv_<X> -> X), from the Go source. Run: go generate ./parity
cd "$(dirname "$0")/.."
grep -rhoE 'opcodes\.Recv_[A-Z0-9_]+' server/ | sed 's/opcodes\.Recv_//' | sort -u > parity/gocovers.txt
