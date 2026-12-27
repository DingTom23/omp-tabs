//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DingTom23/omp-tabs/internal/sound"
)

func TestUnixWorkspaceAndLanguage(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)
	a, err := workspaceDir(filepath.Join(root, "Client"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := workspaceDir(filepath.Join(root, "client"))
	if err != nil || a == b || filepath.Dir(a) != filepath.Join(root, "omp-tabs", "workspaces") {
		t.Fatal("case-sensitive project state", a, b, err)
	}
	t.Setenv("OMP_TABS_LANG", "")
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "zh_CN.UTF-8")
	if language() != "zh" {
		t.Fatal("LC_MESSAGES ignored")
	}
	t.Setenv("LC_ALL", "C")
	if language() != "en" {
		t.Fatal("LC_ALL ignored")
	}
	t.Setenv("OMP_TABS_LANG", "zh")
	if language() != "zh" {
		t.Fatal("explicit override ignored")
	}
}

func TestUnixResolveRequiresExecutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "omp")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_TABS_OMP", path)
	if _, err := resolveOMP(t.TempDir()); err == nil {
		t.Fatal("accepted a non-executable file")
	}
}

func TestLinuxDesktopHelpers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux helper selection")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("RECORD", filepath.Join(dir, "record"))
	if copyUnicode("text") == nil || sound.PlayWAV("missing.wav") {
		t.Fatal("headless state reported success")
	}
	for _, helper := range []string{"wl-copy", "xclip", "paplay"} {
		script := "#!/bin/sh\nprintf '%s|%s|' \"$0\" \"$*\" > \"$RECORD\"\n/bin/cat >> \"$RECORD\"\n"
		if err := os.WriteFile(filepath.Join(dir, helper), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(os.Getenv("RECORD"))
		if err != nil || string(got) != filepath.Join(dir, name)+"|"+want {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
	t.Setenv("DISPLAY", ":1")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if err := copyUnicode("中文\r\n$HOME"); err != nil {
		t.Fatal(err)
	}
	check("wl-copy", "|中文\n$HOME")
	t.Setenv("WAYLAND_DISPLAY", "")
	if err := copyUnicode("abc"); err != nil {
		t.Fatal(err)
	}
	check("xclip", "-selection clipboard|abc")
	if !sound.PlayWAV("with spaces.wav") {
		t.Fatal("PulseAudio fallback failed")
	}
	check("paplay", "with spaces.wav|")
}
