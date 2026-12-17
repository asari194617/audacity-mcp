#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 3 ]]; then
    echo 'Usage: scripts/package-native-source.sh AUDACITY_SOURCE QT_SOURCE_DIR DESTINATION_DIR' >&2
    exit 2
fi
upstream="$(cd "$1" && pwd)"
mkdir -p "$3"
destination="$(cd "$3" && pwd)"
# The recursive Git file list includes the pinned dependency recipes and excludes
# the checkout metadata, local files and build products.
git -C "$upstream" ls-files --cached --recurse-submodules -z |
    tar --format pax -C "$upstream" --no-recursion --null -T - -czf "$destination/audacity-4.0.2-source.tar.gz"
cp "$2"/qtbase-everywhere-src-6.10.1.tar.xz "$2"/qtdeclarative-everywhere-src-6.10.1.tar.xz "$destination/"
cp "$(dirname "$0")/../LICENSES/NativeRuntime.txt" "$destination/README.txt"
