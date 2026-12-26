//go:build !windows

package main

import "errors"

// Windows keeps programs that aren't elevated away from elevated windows,
// which is what elevate is for. Other systems have no such barrier.
func adminElevate(string, []string) error {
	return errors.New("elevate works on Windows only; use sudo in a terminal you control")
}

func adminElevateHost([]string) error { return errors.New("elevate-host runs on Windows only") }
