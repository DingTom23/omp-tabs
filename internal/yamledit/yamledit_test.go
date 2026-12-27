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
