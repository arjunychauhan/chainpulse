//go:build !windows

package main

import "os"

// ansiTerminal reports whether f is a terminal that can show ANSI escape
// codes.
func ansiTerminal(f *os.File) bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}

	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
