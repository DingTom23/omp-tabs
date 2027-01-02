package main

import (
	"os"
	"path/filepath"
	"testing"

	"charm.land/cvt"
)

const testSession = "11111111-1111-4111-8111-111111111111"

func newTestApp(t *testing.T) (*app, *tab, string) {
	t.Helper()
	dir := t.TempDir()
	vt := cvt.NewEmulator(90, 26)
	t.Cleanup(func() { _ = vt.Close() })
	front := &tab{id: testSession, vt: vt, modes: map[int]bool{}, out: make(chan []byte, 64), done: make(chan struct{}), channel: filepath.Join(dir, "1.close"), attached: true}
	s, issues := parseSettings(nil)
	if len(issues) > 0 {
		t.Fatalf("test settings: %v", issues)
	}
	file := filepath.Join(dir, "omp-tabs.yml")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{
		active: front, tabs: []*tab{front}, w: 90, h: 26, events: make(chan event, 4),
		controlDir: dir, settings: s, keys: s.keys, settingsFile: file,
	}
	return a, front, dir
}
