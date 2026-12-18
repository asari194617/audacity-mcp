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
files="$(mktemp)"
trap 'rm -f "$files"' EXIT
python3 "$(dirname "$0")/audacity_source.py" --packaging "$upstream" > "$files"
COPYFILE_DISABLE=1 tar --format pax -C "$upstream" --no-recursion --null -T "$files" \
    -czf "$destination/audacity-4.0.2-source.tar.gz"
cp "$2"/qtbase-everywhere-src-6.10.1.tar.xz "$2"/qtdeclarative-everywhere-src-6.10.1.tar.xz "$destination/"
cp "$(dirname "$0")/../LICENSES/NativeRuntime.txt" "$destination/README.txt"
(
    cd "$destination"
    shasum -a 256 audacity-4.0.2-source.tar.gz qtbase-everywhere-src-6.10.1.tar.xz \
        qtdeclarative-everywhere-src-6.10.1.tar.xz README.txt > NATIVE-SHA256SUMS
)
