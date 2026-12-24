//go:build !windows

package main

import (
	"context"
	"errors"
)

// The Administrator channel exists on Windows only. Elsewhere the tools
// answer with an explanation, so an agent never waits on them.
func adminClient(bool, bool) (adminCaller, func()) {
	return func(context.Context, adminRequest) adminReply {
		return failed("the Administrator tools work on Windows only; use sudo in a terminal you control")
	}, func() {}
}

func adminBroker([]string) error { return errors.New("admin-broker runs on Windows only") }

func adminElevate(string, []string) error {
	return errors.New("elevate works on Windows only; use sudo in a terminal you control")
}

func adminElevateHost([]string) error { return errors.New("elevate-host runs on Windows only") }

func localTerminals() (adminCaller, func()) {
	return func(context.Context, adminRequest) adminReply {
		return failed("interactive terminals work on Windows only for now")
	}, func() {}
}
