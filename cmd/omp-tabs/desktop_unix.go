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
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	copyWith := func(name string, args ...string) error {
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

func playWAV(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if runtime.GOOS == "darwin" {
		return exec.CommandContext(ctx, "/usr/bin/afplay", path).Run() == nil
	}
	for _, player := range []string{"pw-play", "paplay", "aplay"} {
		if exec.CommandContext(ctx, player, path).Run() == nil {
			return true
		}
	}
	return false
}
