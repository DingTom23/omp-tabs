package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Every extension source must ship in the launcher, both package scripts and
// the integration lab. A new module that misses one of them breaks packaged
// sessions or leaves the Windows PTY pass importing a file that isn't there.
func TestAssetManifestsMatchExtensionSources(t *testing.T) {
	root := filepath.Join("..", "..")
	entries, err := os.ReadDir(filepath.Join(root, "extension", "src"))
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".ts") {
			sources = append(sources, entry.Name())
		}
	}
	slices.Sort(sources)
	if len(sources) == 0 {
		t.Fatal("no extension sources found")
	}
	expected := append(slices.Clone(sources), "omp-tabs.yml")
	slices.Sort(expected)

	launcher := slices.Clone(launcherAssets)
	slices.Sort(launcher)
	if !slices.Equal(launcher, expected) {
		t.Fatalf("launcherAssets mismatch\n got: %v\nwant: %v", launcherAssets, expected)
	}
	for _, name := range expected {
		path := filepath.Join(root, "extension", "src", name)
		if name == "omp-tabs.yml" {
			path = filepath.Join(root, "extension", "omp-tabs.yml")
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("manifest lists missing asset %s: %v", name, err)
		}
	}

	token := regexp.MustCompile(`omp-tabs(?:-[a-z0-9-]+)?\.(?:ts|yml)`)
	for _, script := range []string{
		filepath.Join("..", "..", "scripts", "package.ps1"),
		filepath.Join("..", "..", "scripts", "package.sh"),
		filepath.Join("..", "..", "scripts", "integration.ps1"),
	} {
		data, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		found := token.FindAllString(string(data), -1)
		unique := slices.Compact(slices.Sorted(slices.Values(found)))
		if missing := difference(expected, unique); len(missing) > 0 {
			t.Errorf("%s is missing assets: %v", script, missing)
		}
		if extra := difference(unique, expected); len(extra) > 0 {
			t.Errorf("%s lists unknown assets: %v", script, extra)
		}
	}
}

func TestReleaseScriptsDisableCGOAndCIExcludesBuildOutputs(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, script := range []string{"scripts/package.ps1", "scripts/package.sh"} {
		if !strings.Contains(read(script), "CGO_ENABLED") {
			t.Errorf("%s does not force CGO_ENABLED=0", script)
		}
	}
	win := read(filepath.Join(".github", "workflows", "windows.yml"))
	if strings.Contains(win, "gofmt -l .") || !strings.Contains(win, "gofmt -l cmd internal") {
		t.Error("Windows CI gofmt must only scan Go source directories, not dist/")
	}
	if !strings.Contains(win, "omp-tabs-host.ts") {
		t.Error("Windows CI package smoke should import the packaged extension")
	}
}

func difference(a, b []string) []string {
	var out []string
	for _, item := range a {
		if !slices.Contains(b, item) {
			out = append(out, item)
		}
	}
	return out
}
