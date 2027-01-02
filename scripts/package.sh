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
install -m 644 extension/omp-tabs.yml extension/src/omp-tabs-host.ts extension/src/omp-tabs-folds.ts \
  extension/src/omp-tabs-progress.ts extension/src/omp-tabs-writes.ts extension/src/omp-tabs-admin.ts extension/src/omp-tabs-library.ts extension/src/omp-tabs-look.ts extension/src/omp-tabs-views.ts extension/src/omp-tabs-terminals.ts extension/src/omp-tabs-subsessions.ts extension/src/omp-tabs-child.ts extension/src/omp-tabs-irc.ts extension/src/omp-tabs-tree.ts extension/src/omp-tabs-mesh.ts extension/src/omp-tabs-buddy.ts extension/src/omp-tabs-buddy-observe.ts extension/src/omp-tabs-buddy-search.ts extension/src/omp-tabs-buddy-memory.ts extension/src/omp-tabs-buddy-relay.ts extension/src/omp-tabs-buddy-proactive.ts extension/src/omp-tabs-buddy-triggers.ts extension/src/omp-tabs-buddy-compact.ts extension/src/omp-tabs-memory.ts extension/src/omp-tabs-mcp.ts extension/src/omp-tabs-workflow.ts extension/src/omp-tabs-ultra.ts extension/src/omp-tabs-waste.ts extension/src/omp-tabs-theme.ts extension/src/omp-tabs-thinking.ts extension/src/omp-tabs-statusline.ts extension/src/omp-tabs-girl.ts extension/src/omp-tabs-girl-art.ts extension/src/omp-tabs-girl-pet.ts extension/src/omp-tabs-girl-pet-art.ts \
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
