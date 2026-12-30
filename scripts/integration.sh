#!/bin/sh
# Run the packaged launcher with standalone OMP and a local model fixture.
set -eu
if [ "$#" -ne 2 ]; then
  echo "Usage: $0 /path/to/omp archive.tar.gz" >&2
  exit 1
fi
omp=$(command -v "$1")
case "$omp" in
  /*) test -x "$omp" ;;
  *) echo "Pass the absolute path to standalone omp" >&2; exit 1 ;;
esac
lab=$(mktemp -d)
trap 'rm -rf "$lab"' EXIT
tar -xzf "$2" -C "$lab"
"$lab/omp-tabs/omp-tabs" --version
cd "$(dirname "$0")/.."
OMP_TABS_TEST_EXE="$lab/omp-tabs/omp-tabs" OMP_TABS_TEST_OMP="$omp" \
  go test -race -count=1 -timeout 180s -run '^Test(ReopenProject|DoubleEscRewind|NativeKeys|RoleAndPromptLibrary|LiveLook|PromptInspector|WatchSession|ToolsInOMP|VoiceFixtureIntegration|VoiceSettingsFixtureIntegration|CreateSessionExplicitModel)$' ./cmd/omp-tabs
