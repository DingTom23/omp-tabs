package yamledit

import (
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
