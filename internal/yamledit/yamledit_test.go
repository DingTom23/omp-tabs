package yamledit

import (
	"fmt"
	"strings"
	"testing"
)

func TestSetKeepsCommentsAndOrder(t *testing.T) {
	const before = "# hello\r\nscroll:\r\n  wheel: 2  # chat\r\n  detail: off\r\n"
	out, err := Set([]byte(before), "scroll", "wheel", "8", nil)
	if err != nil || string(out) != strings.Replace(before, "wheel: 2", "wheel: 8", 1) {
		t.Fatalf("%q, %v", out, err)
	}
	// Removing a key leaves the rest of the hand-written file intact.
	out, err = Set([]byte(before), "scroll", "detail", "", nil)
	if err != nil || strings.Contains(string(out), "detail") || !strings.Contains(string(out), "# hello") {
		t.Fatalf("%q, %v", out, err)
	}
	// A new section is appended with its own spacing.
	out, err = Set([]byte("# only\n"), "keys", "find", "Ctrl+Shift+F", nil)
	if err != nil || !strings.Contains(string(out), "keys:\n  find: Ctrl+Shift+F\n") || !strings.HasPrefix(string(out), "# only") {
		t.Fatalf("%q, %v", out, err)
	}
}

func TestSetRejectsAmbiguousFiles(t *testing.T) {
	for _, input := range []string{
		"keys: []\n",
		"keys: 1\n",
		"keys: [\n",
		"scroll: {}\n---\nkeys: {}\n",
	} {
		if _, err := Set([]byte(input), "keys", "find", "Ctrl+Shift+H", nil); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	if _, err := Set([]byte("scroll: [\n"), "scroll", "wheel", "3", nil); err == nil {
		t.Fatal("accepted invalid YAML")
	}
}

func TestSetLocalizesErrors(t *testing.T) {
	tr := func(zh, en string) string { return "ZH:" + zh }
	_, err := Set([]byte("scroll: 1\n"), "scroll", "wheel", "3", tr)
	if err == nil || !strings.HasPrefix(err.Error(), "ZH:") {
		t.Fatalf("translation not used: %v", err)
	}
}

func TestSetTopLevelList(t *testing.T) {
	// Empty input -> create list.
	out, err := SetTopLevelList(nil, "disabledExtensions", []string{"mcp:rea", "mcp:cairn"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "disabledExtensions:\n  - mcp:rea\n  - mcp:cairn\n" {
		t.Fatalf("unexpected create output: %q", out)
	}

	// Empty items on empty/missing key -> unchanged.
	out, err = SetTopLevelList([]byte("model: foo\n"), "disabledExtensions", nil, nil)
	if err != nil || string(out) != "model: foo\n" {
		t.Fatalf("unexpected no-op delete: %q %v", out, err)
	}

	// Append to file with other keys, BOM, CRLF, and comments.
	before := "\xef\xbb\xbf# project config\r\nmodel: fast  # keep\r\n"
	out, err = SetTopLevelList([]byte(before), "disabledExtensions", []string{"mcp:a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := before + "\r\ndisabledExtensions:\r\n  - mcp:a\r\n"
	if string(out) != want {
		t.Fatalf("append mismatch:\ngot:  %q\nwant: %q", out, want)
	}

	// Replace block sequence while keeping surrounding keys and comments.
	block := "# head\nfoo: bar\ndisabledExtensions:  # keep note\n  - ext:one\n  - mcp:old\nbaz: qux\n"
	out, err = SetTopLevelList([]byte(block), "disabledExtensions", []string{"ext:one", "mcp:new"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantBlock := "# head\nfoo: bar\ndisabledExtensions:  # keep note\n  - ext:one\n  - mcp:new\nbaz: qux\n"
	if string(out) != wantBlock {
		t.Fatalf("block replace mismatch:\ngot:  %q\nwant: %q", out, wantBlock)
	}

	// Replace flow sequence.
	flow := "# keep\ndisabledExtensions: [ext:one, mcp:old]\nfoo: 1\n"
	out, err = SetTopLevelList([]byte(flow), "disabledExtensions", []string{"ext:one"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantFlow := "# keep\ndisabledExtensions:\n  - ext:one\nfoo: 1\n"
	if string(out) != wantFlow {
		t.Fatalf("flow replace mismatch:\ngot:  %q\nwant: %q", out, wantFlow)
	}

	// Delete key from file with other keys -> preserves rest.
	out, err = SetTopLevelList([]byte("foo: bar\n\ndisabledExtensions:\n  - mcp:a\n"), "disabledExtensions", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "foo: bar\n" {
		t.Fatalf("delete mismatch: %q", out)
	}

	// Delete only key -> returns empty slice.
	out, err = SetTopLevelList([]byte("disabledExtensions:\n  - mcp:a\n"), "disabledExtensions", nil, nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("delete-all mismatch: %q %v", out, err)
	}

	// Rejects invalid / multi-document YAML.
	for _, input := range []string{"disabledExtensions: [\n", "a: 1\n---\nb: 2\n"} {
		if _, err := SetTopLevelList([]byte(input), "disabledExtensions", []string{"mcp:a"}, nil); err == nil {
			t.Fatalf("accepted invalid YAML %q", input)
		}
	}
}

func TestSetHandlesExoticLineBreaksWithoutPanicking(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{"cr-only", "scroll:\r  detail: off\r  wheel: 2\r"},
		{"nel", "scroll:\n  detail: \"a\u0085b\"\n  wheel: 2\n"},
		{"ls-in-quoted", "scroll:\n  detail: \"a\u2028b\"\n  wheel: 2\n"},
		{"ps", "scroll:\n  detail: \"a\u2029b\"\n  wheel: 2\n"},
		{"quoted-newline", "scroll:\n  detail: \"line1\nline2\"\n  wheel: 2\n"},
		{"cr-in-quoted", "scroll:\n  detail: \"a\rb\"\n  wheel: 2\n"},
	}
	for _, tc := range cases {
		out, err := Set([]byte(tc.input), "scroll", "wheel", "8", nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got, err := values(out, nil)
		if err != nil {
			t.Fatalf("%s: output invalid: %v\n%q", tc.name, err, out)
		}
		group, _ := got["scroll"].(map[string]any)
		if fmt.Sprint(group["wheel"]) != "8" {
			t.Fatalf("%s: wheel=%v (%q)", tc.name, group["wheel"], out)
		}
		if group["detail"] == nil {
			t.Fatalf("%s: detail lost: %q", tc.name, out)
		}
	}
	// Deleting the key after an exotic scalar must not panic either.
	if _, err := Set([]byte("scroll:\n  detail: \"a\u2028b\"\n  wheel: 2\n"), "scroll", "wheel", "", nil); err != nil {
		t.Fatal(err)
	}
}

func TestSetTopLevelListExoticLineBreaksAndComments(t *testing.T) {
	// CR-only input falls back to the tree editor instead of panicking.
	out, err := SetTopLevelList([]byte("disabledExtensions:\r  - mcp:old\rmodel: fast\r"), "disabledExtensions", []string{"mcp:new"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := values(out, nil)
	if err != nil {
		t.Fatalf("invalid output: %v\n%q", err, out)
	}
	if fmt.Sprint(got["disabledExtensions"]) != "[mcp:new]" || got["model"] != "fast" {
		t.Fatalf("got=%v (%q)", got, out)
	}

	// Standalone comments inside the block and inline comments on surviving
	// items are preserved.
	block := "foo: bar\ndisabledExtensions:  # note\n  # keep inner\n  - ext:one  # keep inline\n  - mcp:old\nbaz: qux\n"
	out, err = SetTopLevelList([]byte(block), "disabledExtensions", []string{"ext:one", "mcp:new"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "foo: bar\ndisabledExtensions:  # note\n  # keep inner\n  - ext:one  # keep inline\n  - mcp:new\nbaz: qux\n"
	if string(out) != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out, want)
	}

	// Indentless (zero-indent) sequences are edited in place.
	indentless := "disabledExtensions:\n- ext:one  # keep\n- mcp:old\n"
	out, err = SetTopLevelList([]byte(indentless), "disabledExtensions", []string{"ext:one", "mcp:new"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantIndentless := "disabledExtensions:\n- ext:one  # keep\n- mcp:new\n"
	if string(out) != wantIndentless {
		t.Fatalf("got:\n%q\nwant:\n%q", out, wantIndentless)
	}
	out, err = SetTopLevelList([]byte(indentless), "disabledExtensions", nil, nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("delete indentless: %q %v", out, err)
	}
}

func TestSetTopLevelScalar(t *testing.T) {
	// Create on empty input.
	out, err := SetTopLevelScalar(nil, "symbolPreset", "nerd", nil)
	if err != nil || string(out) != "symbolPreset: nerd\n" {
		t.Fatalf("create = %q, %v", out, err)
	}
	// Update preserving comments and CRLF.
	before := "# config\r\nsymbolPreset: unicode  # glyphs\r\ntheme:\r\n  dark: titanium\r\n"
	out, err = SetTopLevelScalar([]byte(before), "symbolPreset", "nerd", nil)
	want := "# config\r\nsymbolPreset: nerd  # glyphs\r\ntheme:\r\n  dark: titanium\r\n"
	if err != nil || string(out) != want {
		t.Fatalf("update = %q, want %q, err=%v", out, want, err)
	}
	// Insert with CRLF spacing.
	noKey := "# config\r\ntheme:\r\n  dark: titanium\r\n"
	out, err = SetTopLevelScalar([]byte(noKey), "symbolPreset", "ascii", nil)
	wantInsert := noKey + "\r\nsymbolPreset: ascii\r\n"
	if err != nil || string(out) != wantInsert {
		t.Fatalf("insert = %q, want %q, err=%v", out, wantInsert, err)
	}
	// Delete key preserving others.
	out, err = SetTopLevelScalar([]byte(before), "symbolPreset", "", nil)
	if err != nil || strings.Contains(string(out), "symbolPreset") || !strings.Contains(string(out), "dark: titanium") {
		t.Fatalf("delete = %q, err=%v", out, err)
	}
	// Delete only key -> empty slice.
	out, err = SetTopLevelScalar([]byte("symbolPreset: unicode\n"), "symbolPreset", "", nil)
	if err != nil || len(out) != 0 {
		t.Fatalf("delete-all = %q, err=%v", out, err)
	}
	// Delete missing key -> no-op.
	out, err = SetTopLevelScalar([]byte("foo: bar\n"), "symbolPreset", "", nil)
	if err != nil || string(out) != "foo: bar\n" {
		t.Fatalf("delete-missing = %q, err=%v", out, err)
	}
	// Exotic line break fallback.
	out, err = SetTopLevelScalar([]byte("symbolPreset: unicode\rfoo: bar\r"), "symbolPreset", "nerd", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := values(out, nil)
	if err != nil || got["symbolPreset"] != "nerd" || got["foo"] != "bar" {
		t.Fatalf("exotic = %v, %v", got, err)
	}
}

func TestSetPath(t *testing.T) {
	// 4-level insert on existing config preserving comments and siblings.
	before := "# main\ntheme:\n  dark: titanium  # keep\nstatusLine:\n  preset: custom\n"
	out, err := SetPath([]byte(before), []string{"statusLine", "segmentOptions", "model", "showProvider"}, "false", nil)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"# main", "dark: titanium", "# keep", "preset: custom", "showProvider: false"} {
		if !strings.Contains(text, want) {
			t.Fatalf("SetPath insert missing %q:\n%s", want, text)
		}
	}
	// 4-level update.
	out, err = SetPath(out, []string{"statusLine", "segmentOptions", "model", "showProvider"}, "true", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "showProvider: true") {
		t.Fatalf("SetPath update failed:\n%s", out)
	}
	// 4-level delete.
	out, err = SetPath(out, []string{"statusLine", "segmentOptions", "model", "showProvider"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "showProvider") {
		t.Fatalf("SetPath delete failed:\n%s", out)
	}
	// 1-level and 2-level delegation.
	out1, err := SetPath(nil, []string{"symbolPreset"}, "nerd", nil)
	if err != nil || string(out1) != "symbolPreset: nerd\n" {
		t.Fatalf("SetPath len 1 = %q, %v", out1, err)
	}
	out2, err := SetPath(nil, []string{"composer", "shape"}, "claude", nil)
	if err != nil || string(out2) != "composer:\n  shape: claude\n" {
		t.Fatalf("SetPath len 2 = %q, %v", out2, err)
	}
	// Non-map intermediate returns error.
	if _, err := SetPath([]byte("statusLine: minimal\n"), []string{"statusLine", "segmentOptions", "model", "showProvider"}, "false", nil); err == nil {
		t.Fatal("expected error for non-map intermediate")
	}
}
