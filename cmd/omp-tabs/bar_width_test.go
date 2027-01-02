package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPlainWidthMatchesANSIWidth(t *testing.T) {
	for _, s := range []string{
		"",
		"plain ASCII title",
		" ",
		strings.Repeat(" ", 200),
		"● tab-12 ×",
		"中文标题",
		"🚀 rocket",
		"\x1b[31mred\x1b[0m",
		"\x1b]2;title\x1b\\x",
		"a\x1bb",
	} {
		if got, want := plainWidth(s), ansi.StringWidth(s); got != want {
			t.Fatalf("plainWidth(%q) = %d, want %d", s, got, want)
		}
	}
}
