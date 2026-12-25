#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
    echo 'Usage: scripts/fetch-qt-source.sh QT_SOURCE_DIR QT_LICENSE_DIR' >&2
    exit 2
fi

root="$(cd "$(dirname "$0")/.." && pwd)"
version="$(go -C "$root" run ./devtools/build-support pins qt-version)"
base="$(go -C "$root" run ./devtools/build-support pins qt-source-url)"
checksums="$(go -C "$root" run ./devtools/build-support pins qt-checksums)"
mkdir -p "$1" "$2"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
while read -r module checksum; do
    prefix="$module-everywhere-src-$version"
    archive="$1/$prefix.tar.xz"
    if [[ ! -f "$archive" ]]; then
        curl --fail --location --silent --show-error --retry 3 --output "$scratch/download" "$base/$prefix.tar.xz"
        printf '%s  %s\n' "$checksum" "$scratch/download" | shasum -a 256 -c -
        mv "$scratch/download" "$archive"
    fi
    printf '%s  %s\n' "$checksum" "$archive" | shasum -a 256 -c -
    tar -xJf "$archive" -C "$scratch" "$prefix/LICENSES"
    for license in "$scratch/$prefix"/LICENSES/*; do
        [[ -f "$license" ]] && cp "$license" "$2/$module-$(basename "$license")"
    done
done <<< "$checksums"
