package main

import (
	"os"
	"strings"
	"time"
)

// ompStubArgs reports whether the test binary is being started by the launcher
// as a stand-in OMP process. The launcher always passes --session-id=<uuid>
// followed by --config and --extension.
func ompStubArgs(args []string) bool {
	// Tests that play the program inside a tab (keyboard/unix) set this and
	// own the process behavior themselves; never intercept those.
	if os.Getenv("OMP_TABS_TEST_INSIDE") != "" {
		return false
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "--session-id=") {
			return true
		}
	}
	return false
}

// ompStubMain plays a live OMP process: it stays running until the launcher
// stops it so roster and ownership tests observe a real PID instead of racing
// an instant exit.
func ompStubMain() {
	time.Sleep(2 * time.Minute)
	os.Exit(0)
}
