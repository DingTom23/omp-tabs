//go:build !windows && !linux

package main

import (
	"context"
	"errors"

	"github.com/DingTom23/omp-tabs/internal/stream"
)

// The terminals and the Administrator channel exist on Windows and Linux.
// Elsewhere the tools answer with an explanation, so an agent never waits on them.
func adminClient(bool, bool) (adminCaller, func()) {
	return func(context.Context, adminRequest) adminReply {
		return failed("running commands as root works on Windows and Linux only; use sudo in a terminal you control")
	}, func() {}
}

func adminBroker([]string) error { return errors.New("admin-broker runs on Windows and Linux only") }

func localTerminals(func(stream.Event)) (adminCaller, func()) {
	return func(context.Context, adminRequest) adminReply {
		return failed("interactive terminals work on Windows and Linux only for now")
	}, func() {}
}
