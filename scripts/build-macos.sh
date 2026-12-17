#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

mkdir -p dist
temp_dir="$(mktemp -d)"
trap 'rm -f "$temp_dir/arm64" "$temp_dir/amd64"; rmdir "$temp_dir"' EXIT

for arch in arm64 amd64; do
    CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" MACOSX_DEPLOYMENT_TARGET=13.0 \
        go build -trimpath -ldflags="-s -w" -o "$temp_dir/$arch" ./cmd/audacity-desktop-mcp
done
xcrun lipo -create "$temp_dir/arm64" "$temp_dir/amd64" -output dist/audacity-desktop-mcp
codesign --force --sign - dist/audacity-desktop-mcp
architectures="$(xcrun lipo -archs dist/audacity-desktop-mcp)"
for arch in arm64 x86_64; do
    case " $architectures " in
        *" $arch "*) ;;
        *) printf 'Missing macOS slice: %s\n' "$arch" >&2; exit 1 ;;
    esac
done
codesign --verify --all-architectures --strict dist/audacity-desktop-mcp
otool -L dist/audacity-desktop-mcp
dist/audacity-desktop-mcp effects >/dev/null

{
    printf 'Audacity Desktop MCP source: https://github.com/asari194617/audacity-mcp/tree/%s\n\n' "$(git rev-parse HEAD)"
    cat LICENSE LICENSES/Audacity.txt
    go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Dir}}{{end}}{{end}}' \
        ./cmd/audacity-desktop-mcp | LC_ALL=C sort -u | while IFS=' ' read -r dependency directory; do
        [ -n "$dependency" ] || continue
        for notice in "$directory"/LICENSE* "$directory"/NOTICE* "$directory"/COPYING*; do
            [ -f "$notice" ] || continue
            printf '\n\n%s/%s\n\n' "$dependency" "$(basename "$notice")"
            cat "$notice"
        done
    done
} > dist/LICENSES.txt
