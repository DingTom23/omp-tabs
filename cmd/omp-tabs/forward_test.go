package main

import "testing"

func TestOscSanitizesControlBytes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "0;title", "\x1b]0;title\x1b\\"},
		{"unicode", "2;项目 — ✓", "\x1b]2;项目 — ✓\x1b\\"},
		{"esc", "0;bad\x1b]2;x", ""},
		{"bell", "0;bad\x07", ""},
		{"encoded c1", "0;bad\u009b31m", ""},
		{"raw c1", "0;bad\x9b31m", ""},
		{"invalid utf8", "0;bad\xff", ""},
		{"del", "0;bad\x7f", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := osc([]byte(tc.in)); got != tc.want {
				t.Fatalf("osc(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
