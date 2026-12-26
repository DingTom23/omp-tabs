//go:build !linux

package main

// Only Linux brings sudo's prompt and the approvals into the window.
// Windows has UAC and dialogs of its own.
func (a *app) startAdminGate() (func(), error) { return func() {}, nil }
