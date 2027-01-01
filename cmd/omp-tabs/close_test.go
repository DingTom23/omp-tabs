package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func releaseTab(t *testing.T, dir, name string) *tab {
	t.Helper()
	proc, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	return &tab{
		channel: filepath.Join(dir, name),
		process: proc,
		done:    make(chan struct{}),
	}
}

func TestConsoleCloseReachesCleanup(t *testing.T) {
	for _, sig := range exitSignals {
		if sig == syscall.SIGTERM {
			return
		}
	}
	t.Fatal("console close must be a quit signal so sessions can exit before the window dies")
}

func TestReleaseTabsClosesIdleAndConfirmsBusy(t *testing.T) {
	dir := t.TempDir()
	idle := releaseTab(t, dir, "idle.close")
	busy := releaseTab(t, dir, "busy.close")
	gone := releaseTab(t, dir, "gone.close")
	close(gone.done)
	dormant := releaseTab(t, dir, "dormant.close")
	dormant.dormant = true
	dead := &tab{channel: filepath.Join(dir, "dead.close"), done: make(chan struct{})}

	go func() {
		for {
			b, err := os.ReadFile(idle.channel)
			if err == nil && strings.HasPrefix(string(b), "close ") {
				close(idle.done)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	go func() {
		acked := false
		for {
			b, err := os.ReadFile(busy.channel)
			if err != nil {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			s := string(b)
			if !acked && strings.HasPrefix(s, "close ") {
				if err := os.WriteFile(busy.channel, []byte("working"), 0600); err != nil {
					return
				}
				acked = true
			} else if strings.HasPrefix(s, "confirm ") {
				close(busy.done)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	releaseTabs([]*tab{nil, idle, busy, gone, dormant, dead})

	select {
	case <-idle.done:
	default:
		t.Fatal("idle session was not asked to exit")
	}
	select {
	case <-busy.done:
	default:
		t.Fatal("busy session was not confirmed")
	}
	if b, err := os.ReadFile(gone.channel); err == nil {
		t.Fatalf("exited session was asked again: %q", b)
	}
	if b, err := os.ReadFile(dormant.channel); err == nil {
		t.Fatalf("dormant session was asked to exit: %q", b)
	}
	if b, err := os.ReadFile(dead.channel); err == nil {
		t.Fatalf("session without a process was asked to exit: %q", b)
	}
}
