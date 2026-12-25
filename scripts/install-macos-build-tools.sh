#!/bin/bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
    echo 'Usage: scripts/install-macos-build-tools.sh DESTINATION' >&2
    exit 2
fi

destination="$1"
if [[ -e "$destination" || -L "$destination" ]]; then
    echo "Build tool destination already exists: $destination" >&2
    exit 2
fi
mkdir -p "$(dirname "$destination")"
scratch="$(mktemp -d "$(dirname "$destination")/.native-tools.XXXXXXXX")"
trap 'rm -rf "$scratch"' EXIT
mkdir "$scratch/tools"

fetch() {
    local url="$1" digest="$2" output="$3"
    curl --fail --silent --show-error --location --retry 3 "$url" -o "$output"
    printf '%s  %s\n' "$digest" "$output" | shasum -a 256 -c >&2
}

cmake_version=4.5.1
cmake_name="cmake-$cmake_version-macos-universal"
fetch "https://github.com/Kitware/CMake/releases/download/v$cmake_version/$cmake_name.tar.gz" \
    e1fb288543e4eb2a410e385ecebc64323bda51f0205782f2b094ccd5d572ca2d "$scratch/cmake.tar.gz"
tar -xzf "$scratch/cmake.tar.gz" -C "$scratch/tools"

ninja_version=1.13.2
fetch "https://github.com/ninja-build/ninja/releases/download/v$ninja_version/ninja-mac.zip" \
    c99048673aa765960a99cf10c6ddb9f1fad506099ff0a0e137ad8960a88f321b "$scratch/ninja.zip"
unzip -oq "$scratch/ninja.zip" ninja -d "$scratch/tools"
mv "$scratch/tools" "$destination"

printf '%s\n' "$destination/$cmake_name/CMake.app/Contents/bin" "$destination"
