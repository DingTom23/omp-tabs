#!/bin/sh
# Native and cross builds on Linux and macOS.
set -eu
cd "$(dirname "$0")/.."
os=$(go env GOOS)
arch=$(go env GOARCH)
case "$os-$arch" in
  linux-amd64|linux-arm64|darwin-amd64|darwin-arm64) ;;
  *) echo "Unsupported target: $os-$arch" >&2; exit 1 ;;
esac
version=$(sed -n 's/^const version = "\([0-9.]*\)"$/\1/p' cmd/omp-tabs/main.go)
test -n "$version"
name="omp-tabs-v$version-$os-$arch.tar.gz"
mkdir -p dist
stage=$(mktemp -d "$PWD/dist/package.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
out="$stage/omp-tabs"
mkdir -p "$out/sounds" "$out/docs"
CGO_ENABLED=0 go build -trimpath -buildvcs=false -mod=readonly -ldflags="-s -w" -o "$out/omp-tabs" ./cmd/omp-tabs
chmod 755 "$out" "$out/omp-tabs" "$out/sounds" "$out/docs"
install -m 644 extension/omp-tabs.yml extension/omp-tabs-host.ts extension/omp-tabs-folds.ts \
  extension/omp-tabs-progress.ts extension/omp-tabs-writes.ts extension/omp-tabs-admin.ts extension/omp-tabs-library.ts extension/omp-tabs-look.ts extension/omp-tabs-views.ts extension/omp-tabs-terminals.ts extension/omp-tabs-subsessions.ts extension/omp-tabs-child.ts extension/omp-tabs-voice.ts extension/omp-tabs-irc.ts \
  README.md README.zh-CN.md LICENSE licenses/LICENSE-OpenCode.txt licenses/THIRD_PARTY_NOTICES.txt "$out/"
install -m 644 docs/configuration.md docs/configuration.zh-CN.md "$out/docs/"
install -m 644 sounds/ask.wav sounds/complete.wav sounds/error.wav "$out/sounds/"
COPYFILE_DISABLE=1 tar -czf "$stage/$name" -C "$stage" omp-tabs
mv "$stage/$name" "dist/$name"
cd dist
if command -v sha256sum >/dev/null; then
  sha256sum "$name" > "$name.sha256"
else
  shasum -a 256 "$name" > "$name.sha256"
fi
cat "$name.sha256"
