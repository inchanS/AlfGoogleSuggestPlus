#!/bin/sh
set -eu
cd "$(dirname "$0")"
stage=$(mktemp -d "${TMPDIR:-/tmp}/googlesuggest-build.XXXXXX")
trap 'rm -rf "$stage"' EXIT
for arch in arm64 amd64; do
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "$stage/$arch" ./cmd/googlesuggest
done
lipo -create "$stage/arm64" "$stage/amd64" -output "$stage/googlesuggest"
for arch in arm64 x86_64; do
    xcrun vtool -arch "$arch" -show-build "$stage/googlesuggest" |
        awk '$1 == "platform" { mac = ($2 == "MACOS") }
             $1 == "minos" && mac { found = 1; split($2, v, "."); if (v[1]+0 > 13 || (v[1]+0 == 13 && (v[2]+0 || v[3]+0))) exit 1 }
             END { if (!found) exit 1 }' || { echo "Unsupported macOS deployment target for $arch" >&2; exit 1; }
done
codesign --force --sign - "$stage/googlesuggest"
codesign --verify --all-architectures "$stage/googlesuggest"
mv "$stage/googlesuggest" workflow/googlesuggest
