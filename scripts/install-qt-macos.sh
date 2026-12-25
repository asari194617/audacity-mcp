#!/bin/bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
    echo 'Usage: scripts/install-qt-macos.sh QT_VERSION QT_PREFIX' >&2
    exit 2
fi

version="$1"
prefix="$2"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "Invalid Qt version: $version" >&2
    exit 2
fi
if [[ -e "$prefix" || -L "$prefix" ]]; then
    echo "Qt destination already exists: $prefix" >&2
    exit 2
fi
mkdir -p "$(dirname "$prefix")"
scratch="$(mktemp -d "$(dirname "$prefix")/.qt-macos.XXXXXXXX")"
trap 'rm -rf "$scratch"' EXIT
mkdir "$scratch/sdk"

series="qt6_${version//./}"
base="https://download.qt.io/online/qtsdkrepository/mac_x64/desktop/$series/$series"
curl --fail --silent --show-error --location --retry 3 "$base/Updates.xml" -o "$scratch/Updates.xml"

package="qt.qt6.${version//./}.clang_64"
query="/Updates/PackageUpdate[Name='$package']"
release="$(xmllint --nonet --xpath "string($query/Version)" "$scratch/Updates.xml")"
archives="$(xmllint --nonet --xpath "string($query/DownloadableArchives)" "$scratch/Updates.xml")"
archive="$(tr ',' '\n' <<< "$archives" | awk '$1 ~ /^qtbase-/ {print $1}')"
if [[ ! "$release" =~ ^[0-9]+\.[0-9]+\.[0-9]+-[0-9]+-[0-9]+$ ||
      ! "$archive" =~ ^qtbase-[a-zA-Z0-9._-]+-X86_64-ARM64\.7z$ ]]; then
    echo "Expected a universal Qt Base archive for Qt $version" >&2
    exit 1
fi

url="$base/$package/$release$archive"
digest="$(curl --fail --silent --show-error --location --retry 3 "$url.sha256")"
digest="${digest%%[[:space:]]*}"
if [[ ! "$digest" =~ ^[a-fA-F0-9]{64}$ ]]; then
    echo "Invalid SHA-256 for $archive" >&2
    exit 1
fi
curl --fail --silent --show-error --location --retry 3 "$url" -o "$scratch/$archive"
printf '%s  %s\n' "$digest" "$scratch/$archive" | shasum -a 256 -c
/usr/bin/tar -xf "$scratch/$archive" -C "$scratch/sdk"

# The online installer normally sets a Qt prefix after extracting the archives.
printf '[Paths]\nPrefix=..\n' > "$scratch/sdk/bin/qt.conf"
mv "$scratch/sdk" "$prefix"
