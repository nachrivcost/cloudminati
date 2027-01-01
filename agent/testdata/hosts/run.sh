#!/bin/sh
# Builds the three test hosts and runs the agent image on each, mounted read-only at /host, with
# and without CAP_DAC_READ_SEARCH. Needs Docker 28+ (image mounts) and the agent image.
set -eu
cd "$(dirname "$0")"
AGENT=${AGENT:-cloudminati-agent:dev}
OUT=${OUT:-$(mktemp -d)}
F="--rm --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges --security-opt label=disable"
for h in debian rhel alpine; do
  docker build -q --build-arg BASE=$h -t cm-host-$h . >/dev/null
  docker run --rm --entrypoint cat cm-host-$h /truth/os.txt > "$OUT/$h-os.txt"
  M="--mount type=image,source=cm-host-$h,target=/host"
  echo "## $h"
  docker run $F --cap-add DAC_READ_SEARCH $M "$AGENT" --dry-run > "$OUT/$h.json"
  python3 -I compare.py "$OUT/$h.json" "$OUT/$h-os.txt"
  echo "## $h, restricted (no CAP_DAC_READ_SEARCH)"
  docker run $F $M "$AGENT" --dry-run > "$OUT/$h-restricted.json" 2>/dev/null
  python3 -I compare.py "$OUT/$h-restricted.json" "$OUT/$h-os.txt" | grep -v "^runtimes"
done
echo "reports in $OUT"
