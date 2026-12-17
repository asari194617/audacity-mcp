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

python3 - "$runtime" "$scratch" <<'PY_OVERLAY'
import json
from pathlib import Path
import sys

assets = Path(sys.argv[1]).resolve()
mapping = {str((Path("internal/projects") / name).resolve()): str(assets / name)
           for name in ("runtime.tar.gz", "runtime-notices.txt")}
(Path(sys.argv[2]) / "overlay.json").write_text(json.dumps({"Replace": mapping}), encoding="utf-8")
PY_OVERLAY

mkdir -p "$(dirname "$output")"
CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 go build -trimpath -ldflags="-s -w" \
    -tags projectruntime -overlay "$scratch/overlay.json" -o "$scratch/audacity-desktop-mcp" \
    ./cmd/audacity-desktop-mcp
codesign --force --sign - "$scratch/audacity-desktop-mcp"
codesign --verify --strict "$scratch/audacity-desktop-mcp"
mv "$scratch/audacity-desktop-mcp" "$output"
