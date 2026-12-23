#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

# Keep Go's version tag, pseudo-version and VCS stamps for checkouts. A
# source archive may have been unpacked inside an unrelated Git repository.
flags=(-trimpath)
ldflags='-s -w -extldflags "-Wl,-sectcreate,__TEXT,__info_plist,cmd/audacity-desktop-mcp/Info.plist"'
if [[ -f SOURCE_REVISION ]]; then
    revision="$(cat SOURCE_REVISION)"
    if [[ ! "$revision" =~ ^[0-9a-f]{40}$ ]]; then
        echo 'Invalid SOURCE_REVISION in the source archive.' >&2
        exit 1
    fi
    flags+=(-buildvcs=false)
    ldflags+=" -X github.com/asari194617/audacity-mcp/internal/command.archiveRevision=$revision"
fi
CGO_ENABLED=1 GOOS=darwin MACOSX_DEPLOYMENT_TARGET=13.0 \
    go build "${flags[@]}" -ldflags="$ldflags" "$@" ./cmd/audacity-desktop-mcp
