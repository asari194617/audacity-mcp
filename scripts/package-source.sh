#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

revision="$(git rev-parse --verify "${1:-HEAD}^{commit}")"
archive="${2:-dist/audacity-tools-source.tar.gz}"
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

source_dir="$staging/audacity-tools-source"
mkdir "$source_dir"
git archive "$revision" | tar -xf - -C "$source_dir"
printf '%s\n' "$revision" > "$source_dir/SOURCE_REVISION"
(cd "$source_dir" && GOWORK=off go mod vendor)

mkdir -p "$(dirname "$archive")"
tar -czf "$staging/source.tar.gz" -C "$staging" audacity-tools-source
mv "$staging/source.tar.gz" "$archive"
