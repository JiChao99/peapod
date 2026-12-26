package main

import "runtime"

// primaryModifier names the Cmd/Ctrl modifier the way the running platform
// writes it: Mac keyboards show ⌘, Windows and Linux show Ctrl. Shortcut hints
// read "Ctrl+B" on Windows and "⌘+B" on macOS instead of showing both.
func primaryModifier() string {
	if runtime.GOOS == "darwin" {
		return "⌘"
	}
	return "Ctrl"
}
