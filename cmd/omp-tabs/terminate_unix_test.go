//go:build linux || darwin

package main

import (
	"os/signal"
	"syscall"
)

func ignoreTerminationSignals() {
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
}
