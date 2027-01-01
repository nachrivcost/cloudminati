#!/usr/bin/env bash
# Build the site and publish it.
set -euo pipefail
cd "$(dirname "$0")"
export AWS_PROFILE="${AWS_PROFILE:-default}"
BUCKET=$(terraform -chdir=infra output -raw bucket)
DIST=$(terraform -chdir=infra output -raw distribution_id)

npm ci --silent
npx astro build

aws s3 sync dist/_astro "s3://$BUCKET/_astro" --cache-control "public, max-age=31536000, immutable"
aws s3 sync dist/fonts "s3://$BUCKET/fonts" --cache-control "public, max-age=31536000, immutable"
# media/ holds the videos, which are uploaded by media.sh and are not in the repo.
aws s3 sync dist "s3://$BUCKET" --delete --cache-control "public, max-age=0, must-revalidate" \
  --exclude "_astro/*" --exclude "fonts/*" --exclude "media/*"
aws cloudfront create-invalidation --distribution-id "$DIST" --paths "/*" --query Invalidation.Id --output text
