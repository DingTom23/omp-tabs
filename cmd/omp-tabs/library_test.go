package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The library groups by folder with roles first and uncategorized entries
// last, and drops entries the launcher can't act on.
func TestLibraryRows(t *testing.T) {
	a := &app{}
	a.side.view = viewLibrary
	a.readLibrary([]byte(`[
		{"kind":"prompt","name":"plain","category":"","location":"user"},
		{"kind":"prompt","name":"review","category":"审查","location":"user","description":"Check a diff"},
		{"kind":"role","name":"审查员","key":"审查/reviewer","category":"审查","location":"project","model":"a/b:high"},
		{"kind":"role","name":"writer","key":"写作/writer","category":"写作","location":"user"},
		{"kind":"role","name":"flag","key":"x","category":"","location":"user","model":"--system-prompt"},
		{"kind":"role","name":"nokey","key":"","category":"","location":"user"},
		{"kind":"tool","name":"other","category":"","location":"user"},
		{"kind":"prompt","name":"bad name","category":"","location":"user"},
		{"kind":"prompt","name":"where","category":"","location":"elsewhere"}
	]`))
	var got []string
	for _, r := range a.panelRows() {
		text := ansi.Strip(r.name)
		if r.section {
			text = "## " + text
		} else {
			text = r.icon + " " + text
		}
		got = append(got, text)
	}
	want := []string{
		"## 写作", "◆ writer",
		"## 审查", "◆ 审查员 · 项目", "/ review  Check a diff",
		"## 未分类", "/ plain",
	}
	if uiLanguage != "zh" {
		want = []string{
			"## 写作", "◆ writer",
			"## 审查", "◆ 审查员 · project", "/ review  Check a diff",
			"## Uncategorized", "/ plain",
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows %q", got)
	}
	a.readLibrary([]byte(`not json`))
	if !a.side.libFailed || len(a.side.library) != 4 {
		t.Fatal("a bad reply must keep the last list and say it failed")
	}
	a.side.library = nil
	if rows := a.panelRows(); len(rows) == 0 || !rows[0].note {
		t.Fatal("an empty library explains where files go")
	}
}

func TestRoleDisplayNames(t *testing.T) {
	long := strings.Repeat("审", 60)
	items := validLibrary([]libraryItem{
		{Kind: "role", Name: "Code Reviewer", Key: "review", Location: "user"},
		{Kind: "role", Name: long, Key: long, Location: "project"},
		{Kind: "role", Name: "bad\nname", Key: "bad", Location: "user"},
		{Kind: "prompt", Name: "bad name", Location: "user"},
	})
	if len(items) != 2 || items[0].Name != "Code Reviewer" || items[1].Name != long {
		t.Fatalf("unexpected entries: %+v", items)
	}
}

// A prompt goes to the active tab's composer, and a role tab passes its role
// and model to its first start only.
func TestUseLibrary(t *testing.T) {
	dir := t.TempDir()
	active := &tab{id: newID(), channel: filepath.Join(dir, "1.close")}
	a := &app{tabs: []*tab{active}, active: active, controlDir: dir, exe: filepath.Join(dir, "missing-omp")}
	if err := a.useLibrary(&libraryItem{Kind: "prompt", Name: "review"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(active.channel + ".insert"); string(b) != "review" {
		t.Fatalf("insert request %q", b)
	}
	if err := a.useLibrary(&libraryItem{Kind: "role", Name: "审查员", Key: "审查/reviewer", Location: "user", Model: "a/b"}); err == nil || len(a.tabs) != 1 {
		t.Fatal("a role tab whose OMP can't start must not be added")
	}
	rt := &tab{id: "id", launchRole: "user\t审查/reviewer", launchModel: "a/b:high"}
	args, env := rt.launchExtras()
	if !reflect.DeepEqual(args, []string{"--model", "a/b:high"}) || !reflect.DeepEqual(env, []string{"OMP_TABS_ROLE=id\tuser\t审查/reviewer"}) {
		t.Fatalf("args %q env %q", args, env)
	}
	if args, env := (&tab{id: "id"}).launchExtras(); args != nil || env != nil {
		t.Fatal("a plain tab has no role or model")
	}
	// An ordinary no-role tab still passes its explicit --model; the role env
	// is omitted instead of suppressing the model flag.
	pm := &tab{id: "id", launchModel: "local-fixture/worker"}
	if args, env := pm.launchExtras(); !reflect.DeepEqual(args, []string{"--model", "local-fixture/worker"}) || env != nil {
		t.Fatalf("plain model launch args %q env %q", args, env)
	}
	// An explicit thinking effort is passed as --thinking after --model for
	// roleless tabs too, without changing the role environment.
	pe := &tab{id: "id", launchModel: "local-fixture/worker", launchEffort: "max"}
	if args, env := pe.launchExtras(); !reflect.DeepEqual(args, []string{"--model", "local-fixture/worker", "--thinking", "max"}) || env != nil {
		t.Fatalf("plain model+effort launch args %q env %q", args, env)
	}
}

// ←/→ walk all sessions, open tabs and the library, and the chips fill the row.
func TestLibraryView(t *testing.T) {
	dir := t.TempDir()
	active := &tab{id: newID(), channel: filepath.Join(dir, "1.close")}
	a := &app{tabs: []*tab{active}, active: active, controlDir: dir, h: 20, total: 120}
	a.side.open, a.side.focus, a.side.width = true, true, 30
	a.panelKey("\x1b[C")
	a.panelKey("\x1b[C")
	a.panelKey("\x1b[C")
	if a.side.view != viewLibrary || !a.side.libLoading {
		t.Fatalf("view %d loading %v", a.side.view, a.side.libLoading)
	}
	if b, _ := os.ReadFile(active.channel + ".catalog"); string(b) != "list" {
		t.Fatal("the library was not requested")
	}
	if got := ansi.StringWidth(a.panelCounts()); got != 29 || !strings.Contains(ansi.Strip(a.panelCounts()), "…") {
		t.Fatalf("chips %q width %d", ansi.Strip(a.panelCounts()), got)
	}
	a.panelKey("\x1b[D")
	a.panelKey("\x1b[D")
	a.panelKey("\x1b[D")
	if a.side.view != viewAll {
		t.Fatalf("view %d", a.side.view)
	}
}
