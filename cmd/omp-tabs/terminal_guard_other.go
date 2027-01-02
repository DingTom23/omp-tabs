//go:build !windows

package main

func terminalGuardMain([]string) (bool, error) { return false, nil }
