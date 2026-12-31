#!/bin/sh
# Railway entrypoint: pull the game-data pack from the bucket once, into the volume
# mounted at $ASSETS_PATH, then start the server. On later boots the volume already
# has Map/ and nothing is downloaded.
set -eu

: "${ASSETS_PATH:=/assets}"
export ASSETS_PATH

if [ ! -d "$ASSETS_PATH/Map" ] && [ -n "${PACK_KEY:-}" ]; then
  : "${AWS_S3_BUCKET_NAME:?set AWS_S3_BUCKET_NAME (bucket -> Credentials -> Add to Service)}"
  : "${AWS_ENDPOINT_URL:?set AWS_ENDPOINT_URL}"
  echo "railway: fetching game data s3://$AWS_S3_BUCKET_NAME/$PACK_KEY"
  mkdir -p "$ASSETS_PATH"
  s5cmd --endpoint-url "$AWS_ENDPOINT_URL" cp \
    "s3://$AWS_S3_BUCKET_NAME/$PACK_KEY" /tmp/pack.tgz
  tar -xzf /tmp/pack.tgz -C "$ASSETS_PATH"
  rm -f /tmp/pack.tgz
  echo "railway: game data ready ($(du -sh "$ASSETS_PATH" | cut -f1))"
elif [ ! -d "$ASSETS_PATH/Map" ]; then
  echo "railway: WARNING $ASSETS_PATH has no Map/ and PACK_KEY is unset — the server will fail to start" >&2
fi

exec /voyaged "$@"
