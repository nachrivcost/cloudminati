#!/usr/bin/env bash
# Prepare the assets and notes of a GitHub release: release.sh <tag> <output dir>.
set -euo pipefail
tag=$1 out=$2 v=${1#v}
cd "$(dirname "$0")/.."
name=cloudminati-compose-$v
mkdir -p "$out/$name"

cp deploy/compose/compose.yaml deploy/compose/compose.tls.yaml "$out/$name/"
sed "s|^# CLOUDMINATI_IMAGE=.*|CLOUDMINATI_IMAGE=ghcr.io/nachrivcost/cloudminati:$v|" deploy/compose/.env.example > "$out/$name/.env.example"
grep -q "^CLOUDMINATI_IMAGE=.*:$v\$" "$out/$name/.env.example"
tar -C "$out" --owner=0 --group=0 -czf "$out/$name.tar.gz" "$name"
(cd "$out" && sha256sum "$name.tar.gz" > SHA256SUMS)

prev=$(git tag --list 'v*' --merged "$tag" --sort=-v:refname | grep -vx -- "$tag" | head -n1 || true)
# Commits of a type, without the ones that do not change the product and without task ids.
changes() {
  git log --no-merges --format=%s "${prev:+$prev..}$tag" |
    { grep -E "^$1(\([a-z]+\))?!?: " || true; } |
    { grep -vE '^[a-z]+\((site|ci|loadtest)\)' || true; } |
    sed -E 's/^[a-z]+(\([a-z]+\))?!?: /- /; s/ \(T[0-9][^)]*\)//'
}
{
  echo "## Install"
  echo
  echo "- **Docker Compose:** \`$name.tar.gz\` has \`compose.yaml\`, \`compose.tls.yaml\` and an \`.env.example\` pinned to this version."
  echo "- **Kubernetes:** chart \`oci://ghcr.io/nachrivcost/charts/cloudminati\`, version \`$v\`."
  echo "- **Images:** \`ghcr.io/nachrivcost/cloudminati:$v\` and \`ghcr.io/nachrivcost/cloudminati-agent:$v\`, for amd64 and arm64."
  echo
  echo "Images, charts and \`SHA256SUMS\` are signed by this repository's GitHub Actions workflow. Check them with cosign v3:"
  echo
  echo '```sh'
  echo "ID=https://github.com/nachrivcost/cloudminati/.github/workflows/ci.yml@refs/tags/$tag"
  echo "ISSUER=https://token.actions.githubusercontent.com"
  echo "cosign verify --certificate-identity \$ID --certificate-oidc-issuer \$ISSUER ghcr.io/nachrivcost/cloudminati:$v"
  echo "cosign verify-blob --certificate-identity \$ID --certificate-oidc-issuer \$ISSUER --bundle SHA256SUMS.sigstore.json SHA256SUMS && sha256sum -c SHA256SUMS"
  echo '```'
  for s in "feat:New" "fix:Fixed"; do
    list=$(changes "${s%%:*}")
    [ -z "$list" ] || printf '\n## %s\n\n%s\n' "${s#*:}" "$list"
  done
  if [ -n "$prev" ]; then printf '\n**All changes:** https://github.com/nachrivcost/cloudminati/compare/%s...%s\n' "$prev" "$tag"; fi
} > "$out/notes.md"
