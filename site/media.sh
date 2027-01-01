#!/usr/bin/env bash
# Encode a film for the web and upload it: ./media.sh <film.mp4> <name>, e.g. film-en-v1
# The name goes in `film.file` of src/i18n.ts. Files are cached for a year, so a new cut needs a new name.
set -euo pipefail
SRC=$(realpath "$1") NAME=$2
cd "$(dirname "$0")"
export AWS_PROFILE="${AWS_PROFILE:-default}"
FFMPEG=${FFMPEG:-ffmpeg}
OUT=${OUT:-$(mktemp -d)}
BUCKET=$(terraform -chdir=infra output -raw bucket)

encode() {
  [ -f "$OUT/$NAME-$1.mp4" ] || "$FFMPEG" -v error -i "$SRC" -vf "scale=-2:$1" -c:v libx264 -crf "$2" -preset slow \
    -pix_fmt yuv420p -c:a aac -b:a 128k -movflags +faststart "$OUT/$NAME-$1.mp4"
  aws s3 cp "$OUT/$NAME-$1.mp4" "s3://$BUCKET/media/$NAME-$1.mp4" --content-type video/mp4 \
    --cache-control "public, max-age=31536000, immutable" --no-progress
}
encode 1080 26
encode 720 24
