#!/usr/bin/env bash
# Run against a fresh extraction of the release archive, even on runtime cache hits.
set -euo pipefail

source_dir="$(cd "$1" && pwd)"
root="$(cd "$(dirname "$0")/.." && pwd)"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT

if git -C "$source_dir" rev-parse --show-toplevel >/dev/null 2>&1; then
    echo "Expected the extracted archive outside any Git checkout." >&2
    exit 1
fi
go -C "$root" run ./devtools/build-support verify-audacity "$source_dir"

# A rejected source must never get as far as CMake, even without Qt installed.
printf '#!/bin/sh\ntouch "%s/configured"\n' "$scratch" > "$scratch/cmake"
chmod +x "$scratch/cmake"
expect_rejected() {
    if PATH="$scratch:$PATH" "$root/scripts/build-project-worker.sh" "$1" "$scratch/build" "$scratch" \
        > "$scratch/log" 2>&1 || [[ -e "$scratch/configured" ]] || ! grep -Fq "$2" "$scratch/log"; then
        cat "$scratch/log" >&2
        echo "Expected rejection before CMake for $1." >&2
        exit 1
    fi
}

# The MCP repository has a real, different HEAD. A directory within that
# repository must be treated as an archive, without inheriting that HEAD.
expect_rejected "$root" "Expected Audacity $(go -C "$root" run ./devtools/build-support pins audacity-version)"
expect_rejected "$root/native" 'Audacity source SHA-256 mismatch'

recipe="$source_dir/muse_deps/prebuilt.lock"
cp -p "$recipe" "$scratch/original"
trap 'cp -p "$scratch/original" "$recipe"; rm -rf "$scratch"' EXIT
printf '\n' >> "$recipe"
expect_rejected "$source_dir" 'Audacity source SHA-256 mismatch'
