#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

revision="$(git rev-parse --verify HEAD)"
binary=dist/audacity-desktop-mcp
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

# Read the build metadata from both slices of the final signed executable.
{
    printf 'Project source revision: %s\n' "$revision"
    printf 'Vendored Audacity filter source\n'
    cat internal/filters/UPSTREAM.md
    for arch in arm64 x86_64; do
        printf '\nmacOS %s executable build metadata\n' "$arch"
        xcrun lipo "$binary" -thin "$arch" -output "$staging/$arch"
        go version -m "$staging/$arch" > "$staging/build-info"
        if ! grep -Fqx "$(printf '\tbuild\tvcs.revision=%s' "$revision")" "$staging/build-info" ||
            ! grep -Fqx "$(printf '\tbuild\tvcs.modified=false')" "$staging/build-info"; then
            printf '%s launcher must be built from clean source at %s.\n' "$arch" "$revision" >&2
            cat "$staging/build-info" >&2
            exit 1
        fi
        # Replace the temporary slice path on the first line with the release executable name.
        sed "1s|^[^:]*:|audacity-desktop-mcp:|" "$staging/build-info"
    done
} > "$staging/dependency-inventory.txt"

tar -czf dist/audacity-mcp-macos-universal.tar.gz -C dist audacity-desktop-mcp LICENSES.txt
tar -xzf dist/audacity-mcp-macos-universal.tar.gz -C "$staging"
checks=(--cli "$staging/audacity-desktop-mcp" --revision "$revision")
if [[ "${GITHUB_ACTIONS:-}" == true ]]; then
    checks+=(--portable)
fi
if [[ "${GITHUB_REF_TYPE:-}" == tag ]]; then
    checks+=(--tag "$GITHUB_REF_NAME")
fi
python3 scripts/test-quick-start.py "${checks[@]}"
scripts/package-source.sh "$revision"
mv "$staging/dependency-inventory.txt" dist/dependency-inventory.txt
(
    cd dist
    shasum -a 256 audacity-mcp-macos-universal.tar.gz audacity-mcp-source.tar.gz dependency-inventory.txt > SHA256SUMS
    shasum -a 256 -c SHA256SUMS
)
