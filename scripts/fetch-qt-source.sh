#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
    echo 'Usage: scripts/fetch-qt-source.sh QT_SOURCE_DIR QT_LICENSE_DIR' >&2
    exit 2
fi

version=6.10.1
base="https://download.qt.io/archive/qt/6.10/$version/submodules"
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
done <<'PINS'
qtbase 5a6226f7e23db51fdc3223121eba53f3f5447cf0cc4d6cb82a3a2df7a65d265d
qtdeclarative 4fb4efb894e0b96288543505d69794d684bcfbe4940ce181d3e6817bda54843e
PINS
