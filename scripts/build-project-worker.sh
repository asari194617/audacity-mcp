#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 3 ]]; then
    echo 'Usage: scripts/build-project-worker.sh AUDACITY_SOURCE BUILD_DIR QT_PREFIX' >&2
    exit 2
fi
upstream="$(cd "$1" && pwd)"
mkdir -p "$2"
build="$(cd "$2" && pwd)"
qt="$(cd "$3" && pwd)"
root="$(cd "$(dirname "$0")/.." && pwd)"
go -C "$root" run ./devtools/build-support verify-audacity "$upstream"

configure=(
    -G Ninja
    "-DCMAKE_PREFIX_PATH=$qt"
    "-DAUDACITY_SOURCE_DIR=$upstream"
    -DCMAKE_BUILD_TYPE=Release
)
if [[ "$(uname -s)" == Darwin ]]; then
    configure+=("-DCMAKE_OSX_ARCHITECTURES=$(uname -m)" -DCMAKE_OSX_DEPLOYMENT_TARGET=13.0)
fi
cmake -S "$root/native/project-worker" -B "$build" "${configure[@]}"
cmake --build "$build" --target audacity-project-worker --parallel "${AUDACITY_BUILD_JOBS:-4}"
printf '%s\n' "$build/project-worker/audacity-project-worker"
