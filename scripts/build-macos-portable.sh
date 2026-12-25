#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
if [[ $# -eq 4 ]]; then
    scripts/package-macos-runtime.sh "$1" "$2" "$3" "$scratch"
    runtime="$scratch"
    output="$4"
elif [[ $# -eq 3 && $1 == "--runtime" ]]; then
    runtime="$(cd "$2" && pwd)"
    output="$3"
else
    echo 'Usage: scripts/build-macos-portable.sh WORKER QT_PREFIX QT_SOURCE_DIR OUTPUT' >&2
    echo '       scripts/build-macos-portable.sh --runtime PAYLOAD_DIR OUTPUT' >&2
    exit 2
fi

go run ./devtools/native-runtime overlay "$runtime" "$scratch/overlay.json"

mkdir -p "$(dirname "$output")"
scripts/build-launcher.sh -tags projectruntime -overlay "$scratch/overlay.json" -o "$scratch/audacity-cli"
codesign --force --sign - "$scratch/audacity-cli"
codesign --verify --strict "$scratch/audacity-cli"
mv "$scratch/audacity-cli" "$output"

if [[ "$(basename "$output")" == audacity-cli ]]; then
    ln -sfn audacity-cli "$(dirname "$output")/audacity-mcp"
fi
