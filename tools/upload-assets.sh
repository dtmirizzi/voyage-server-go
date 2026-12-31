#!/usr/bin/env bash
# Packages the Voyage assets and uploads them to a Railway Storage Bucket (or any
# S3-compatible store).
#
#   AWS_ACCESS_KEY_ID=...  AWS_SECRET_ACCESS_KEY=... \
#   AWS_ENDPOINT_URL=https://t3.storageapi.dev  AWS_S3_BUCKET_NAME=my-assets-abc123 \
#     tools/upload-assets.sh
#
# Two packs come out:
#   packs/voyage-server-assets.tgz   JSON only (~197 MB -> ~45 MB)   the game servers read this
#   packs/voyage-client-assets.tgz   JSON + PNG (~2.19 GB -> ~2.0 GB) the web client serves this
#
# The file lists are built with find, not tar --exclude: bsdtar and GNU tar disagree
# on whether '*' in an exclude pattern crosses '/', which silently leaves PNGs in
# the server pack on one of them.
#
# Flags:  --server-only   --client-only   --skip-upload   --out DIR
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ASSETS_DIR="${ASSETS_DIR:-$REPO_ROOT/../voyage-monorepo/voyage-assets}"
OUT_DIR="${OUT_DIR:-$REPO_ROOT/.packs}"
PACK_PREFIX="${PACK_PREFIX:-packs}"

SERVER_ONLY=0 CLIENT_ONLY=0 UPLOAD=1
while [ $# -gt 0 ]; do
  case "$1" in
    --server-only) SERVER_ONLY=1 ;;
    --client-only) CLIENT_ONLY=1 ;;
    --skip-upload) UPLOAD=0 ;;
    --out) shift; OUT_DIR="${1:?--out needs a directory}" ;;
    -h|--help) sed -n '2,20p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "unknown flag: $1" >&2; exit 2 ;;
  esac
  shift
done

die() { echo "error: $*" >&2; exit 1; }

[ -d "$ASSETS_DIR" ] || die "assets folder not found: $ASSETS_DIR (set ASSETS_DIR)"
[ -f "$ASSETS_DIR/Map/000000000.img.json" ] ||
  echo "warning: $ASSETS_DIR/Map/000000000.img.json is missing — is this the extracted assets?" >&2
mkdir -p "$OUT_DIR"

if [ "$UPLOAD" = 1 ]; then
  for v in AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_ENDPOINT_URL AWS_S3_BUCKET_NAME; do
    [ -n "${!v:-}" ] || die "$v is not set (bucket -> Credentials -> Add to Service)"
  done
  command -v aws >/dev/null || die "the AWS CLI is needed: brew install awscli"
fi

pack() { # pack <outfile> <find expression...>
  local out="$1"; shift
  echo "-> $(basename "$out")"
  ( cd "$ASSETS_DIR" && find . "$@" -print0 | tar --null -czf "$out" -T - )
  printf '   %s  %s\n' "$(du -h "$out" | cut -f1)" "$out"
}

upload() {
  local file="$1" key="$PACK_PREFIX/$(basename "$1")"
  if [ "$UPLOAD" = 0 ]; then
    echo "   wrote $file (not uploaded; key would be $key)"; return
  fi
  echo "   uploading s3://$AWS_S3_BUCKET_NAME/$key"
  aws --endpoint-url "$AWS_ENDPOINT_URL" s3 cp "$file" "s3://$AWS_S3_BUCKET_NAME/$key" --no-progress
}

if [ "$CLIENT_ONLY" = 0 ]; then
  # JSON only: this is all the game servers read. (.img folders are skipped by the provider.)
  pack "$OUT_DIR/voyage-server-assets.tgz" -type f -name '*.json'
  upload "$OUT_DIR/voyage-server-assets.tgz"
fi

if [ "$SERVER_ONLY" = 0 ]; then
  # Everything the browser needs: JSON + PNG. Audio is unused by the client.
  pack "$OUT_DIR/voyage-client-assets.tgz" -type f ! -name '*.mp3' ! -name '*.wav' ! -name '*.ogg'
  upload "$OUT_DIR/voyage-client-assets.tgz"
fi

cat <<'EOF'

On each service (Railway -> Variables), then mount a volume and let the entrypoint
fetch the pack once on first boot:

  Go / Java : ASSETS_PATH=/assets   PACK_KEY=packs/voyage-server-assets.tgz
  Client    : ASSETS_DIR=/voyage-assets  PACK_KEY=packs/voyage-client-assets.tgz

All four need: AWS_ENDPOINT_URL, AWS_S3_BUCKET_NAME, AWS_ACCESS_KEY_ID,
AWS_SECRET_ACCESS_KEY (read-only credentials are enough for every service).
EOF
