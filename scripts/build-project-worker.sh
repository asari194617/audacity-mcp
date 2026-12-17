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
pin=7472497768314bcd4c641ef6dc91e366d92b2fcc
if [[ "$(git -C "$upstream" rev-parse HEAD)" != "$pin" ]]; then
    echo "Expected Audacity 4.0.2 at $pin." >&2
    exit 2
fi

configure=(
    -G Ninja
    "-DCMAKE_PREFIX_PATH=$qt"
    "-DCMAKE_PROJECT_TOP_LEVEL_INCLUDES=$root/native/project-worker/inject.cmake"
    "-DAUDACITY_PROJECT_WORKER_DIR=$root/native/project-worker"
    -DCMAKE_BUILD_TYPE=Release
    -DAU4_BUILD_MODE=release
    -DAU_RUN_LRELEASE=OFF
    -DAU_BUILD_CLOUD_AUDIOCOM=OFF
    -DAU_MODULE_EFFECTS_AUDIO_UNIT=OFF
    -DAU_MODULE_EFFECTS_LV2=OFF
    -DAU_MODULE_EFFECTS_NYQUIST=OFF
    -DAU_MODULE_EFFECTS_VST=OFF
    -DMUSE_ENABLE_UNIT_TESTS=OFF
    -DMUSE_MODULE_DIAGNOSTICS_CRASHPAD_CLIENT=OFF
    -DMUSE_COMPILE_USE_CCACHE=OFF
)
if [[ "$(uname -s)" == Darwin ]]; then
    configure+=("-DCMAKE_OSX_ARCHITECTURES=$(uname -m)" -DCMAKE_OSX_DEPLOYMENT_TARGET=13.0)
fi
cmake -S "$upstream" -B "$build" "${configure[@]}"
cmake --build "$build" --target audacity-project-worker --parallel "${AUDACITY_BUILD_JOBS:-4}"
printf '%s\n' "$build/project-worker/audacity-project-worker"
