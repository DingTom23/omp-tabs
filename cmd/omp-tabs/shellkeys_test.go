package main

import (
	"strings"
	"testing"
)

func TestEncodeKeys(t *testing.T) {
	cases := []struct {
		keys []string
		want string
	}{
		{[]string{"Down", "Enter"}, "\x1b[B\r"},
		{[]string{"Tab", "Shift+Tab", "Esc"}, "\t\x1b[Z\x1b"},
		{[]string{"PageUp", "PgDn", "Home", "End", "Insert", "Delete"}, "\x1b[5~\x1b[6~\x1b[H\x1b[F\x1b[2~\x1b[3~"},
		{[]string{"Ctrl+C", "Ctrl+O", "Alt+T", "Alt+Left"}, "\x03\x0f\x1bt\x1b[1;3D"},
		{[]string{"ctrl+shift+up", "Shift+PageDown"}, "\x1b[1;6A\x1b[6;2~"},
		{[]string{"F1", "F12", "?", "Ctrl+Space"}, "\x1bOP\x1b[24~?\x00"},
	}
	for _, c := range cases {
		got, err := encodeKeys(c.keys)
		if err != nil || got != c.want {
			t.Fatalf("%v: got %q, %v; want %q", c.keys, got, err, c.want)
		}
	}
	for _, bad := range []string{"Ctrl+", "Alt+Bogus", "Ctrl+1", "Shift+Enter", "Hyper+X", "Ctrl+Alt+a", "Bogus"} {
		if got, err := encodeKeys([]string{bad}); err == nil {
			t.Fatalf("%q encoded to %q; want an error", bad, got)
		}
	}
	if _, err := encodeKeys(nil); err == nil {
		t.Fatal("empty key list must fail")
	}
	if _, err := encodeKeys([]string{" "}); err == nil {
		t.Fatal("blank key must fail")
	}
}

func TestSendPayload(t *testing.T) {
	cases := []struct {
		r           adminRequest
		want, shown string
	}{
		{adminRequest{Input: "echo hi", Enter: true}, "echo hi\r", "echo hi ⏎"},
		{adminRequest{Input: "a\nb", Enter: false}, "a\rb", "a\nb"},
		{adminRequest{Paste: "line1\nline2", Enter: true}, "\x1b[200~line1\rline2\x1b[201~\r", "line1\nline2 ⏎"},
		{adminRequest{Paste: "one", Enter: false}, "\x1b[200~one\x1b[201~", "one"},
		{adminRequest{Keys: []string{"Down", "Enter"}}, "\x1b[B\r", "Down Enter"},
		{adminRequest{Keys: []string{"Ctrl+O"}}, "\x0f", "Ctrl+O"},
		{adminRequest{Keys: []string{"Down"}, Enter: true}, "\x1b[B\r", "Down ⏎"},
		{adminRequest{CtrlC: true}, "\x03", "Ctrl+C"},
	}
	for _, c := range cases {
		data, shown, err := sendPayload(c.r)
		if err != nil || data != c.want || shown != c.shown {
			t.Fatalf("sendPayload(%+v) = %q, %q, %v; want %q, %q", c.r, data, shown, err, c.want, c.shown)
		}
	}
}

func TestScreenLogSnapshot(t *testing.T) {
	s := newScreenLog(40, 5)
	t.Cleanup(func() { s.vt.Close() })
	_, _ = s.vt.Write([]byte("\x1b]2;nested omp-tabs\x07hello\r\nworld\r\n> "))
	got := s.snapshot()
	if !strings.HasPrefix(got, "[screen 40x5 · normal-screen · cursor row 3 col 3") {
		t.Fatalf("header: %q", got)
	}
	if !strings.Contains(got, `title "nested omp-tabs"`) {
		t.Fatalf("title: %q", got)
	}
	if !strings.Contains(got, "\nhello\nworld\n>") {
		t.Fatalf("rows: %q", got)
	}
	// A snapshot must not consume or commit the incremental read.
	if d := s.delta(true); !strings.Contains(d, "hello") || !strings.Contains(d, "world") {
		t.Fatalf("delta after snapshot: %q", d)
	}
	_, _ = s.vt.Write([]byte("\x1b[?1049h\x1b[?25l\x1b[HALT"))
	got = s.snapshot()
	if !strings.Contains(got, "alt-screen") || !strings.Contains(got, "cursor row 1 col 4 hidden") || !strings.HasSuffix(got, "\nALT") {
		t.Fatalf("alt screen snapshot: %q", got)
	}
}
