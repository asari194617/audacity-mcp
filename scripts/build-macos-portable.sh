#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ $# -ne 4 ]]; then
    echo 'Usage: scripts/build-macos-portable.sh WORKER QT_PREFIX QT_SOURCE_DIR OUTPUT' >&2
    exit 2
fi

scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
scripts/fetch-qt-source.sh "$3" "$scratch/qt-licenses"
python3 scripts/package-project-runtime.py "$1" "$2" "$scratch/runtime.tar.gz" \
    "$scratch/runtime-notices.txt" --qt-licenses "$scratch/qt-licenses"

python3 - "$scratch" <<'PY'
import json
from pathlib import Path
import sys

assets = Path(sys.argv[1]).resolve()
mapping = {str((Path("internal/projects") / name).resolve()): str(assets / name)
           for name in ("runtime.tar.gz", "runtime-notices.txt")}
(assets / "overlay.json").write_text(json.dumps({"Replace": mapping}), encoding="utf-8")
PY

mkdir -p "$(dirname "$4")"
CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0 go build -trimpath -ldflags="-s -w" \
    -tags projectruntime -overlay "$scratch/overlay.json" -o "$scratch/audacity-desktop-mcp" \
    ./cmd/audacity-desktop-mcp
codesign --force --sign - "$scratch/audacity-desktop-mcp"
codesign --verify --strict "$scratch/audacity-desktop-mcp"
mv "$scratch/audacity-desktop-mcp" "$4"
