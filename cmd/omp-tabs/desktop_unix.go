//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var writeSelectedText = copyUnicode

func systemLanguage() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(name); value != "" {
			if strings.HasPrefix(strings.ToLower(value), "zh") {
				return "zh"
			}
			break
		}
	}
	return "en"
}

// Keep helper arguments fixed. Selected text goes exclusively to stdin.
func copyUnicode(text string) error {
	if text == "" {
		return errors.New("empty selection")
	}
	copyWith := func(name string, args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Stdin = strings.NewReader(strings.ReplaceAll(text, "\r\n", "\n"))
		cmd.WaitDelay = 100 * time.Millisecond
		return cmd.Run()
	}
	if runtime.GOOS == "darwin" {
		return copyWith("/usr/bin/pbcopy")
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" && copyWith("wl-copy") == nil {
		return nil
	}
	if os.Getenv("DISPLAY") != "" {
		if copyWith("xclip", "-selection", "clipboard") == nil {
			return nil
		}
		return copyWith("xsel", "--clipboard", "--input")
	}
	return errors.New("no graphical clipboard")
}
