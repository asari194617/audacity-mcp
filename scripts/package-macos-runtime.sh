#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ $# -ne 4 ]]; then
    echo 'Usage: scripts/package-macos-runtime.sh WORKER QT_PREFIX QT_SOURCE_DIR PAYLOAD_DIR' >&2
    exit 2
fi

scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
mkdir -p "$4"
scripts/fetch-qt-source.sh "$3" "$scratch/qt-licenses"
python3 scripts/package-project-runtime.py "$1" "$2" "$4/runtime.tar.gz" \
    "$4/runtime-notices.txt" --qt-licenses "$scratch/qt-licenses"
