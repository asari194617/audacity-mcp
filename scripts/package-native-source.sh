#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 3 ]]; then
    echo 'Usage: scripts/package-native-source.sh AUDACITY_SOURCE QT_SOURCE_DIR DESTINATION_DIR' >&2
    exit 2
fi
upstream="$(cd "$1" && pwd)"
mkdir -p "$3"
destination="$(cd "$3" && pwd)"
root="$(cd "$(dirname "$0")/.." && pwd)"
audacity_version="$(go -C "$root" run ./devtools/build-support pins audacity-version)"
qt_version="$(go -C "$root" run ./devtools/build-support pins qt-version)"
audacity_archive="audacity-$audacity_version-source.tar.gz"
qtbase_archive="qtbase-everywhere-src-$qt_version.tar.xz"
qtdeclarative_archive="qtdeclarative-everywhere-src-$qt_version.tar.xz"
# The recursive Git file list includes the pinned dependency recipes and excludes
# the checkout metadata, local files and build products.
files="$(mktemp)"
trap 'rm -f "$files"' EXIT
go -C "$root" run ./devtools/build-support verify-audacity --packaging "$upstream" > "$files"
COPYFILE_DISABLE=1 tar --format pax -C "$upstream" --no-recursion --null -T "$files" \
    -czf "$destination/$audacity_archive"
cp "$2/$qtbase_archive" "$2/$qtdeclarative_archive" "$destination/"
cp "$root/LICENSES/NativeRuntime.txt" "$destination/README.txt"
(
    cd "$destination"
    shasum -a 256 "$audacity_archive" "$qtbase_archive" \
        "$qtdeclarative_archive" README.txt > NATIVE-SHA256SUMS
)
