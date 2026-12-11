//go:build windows

package main

import (
	"os"
	"syscall"
)

// enableVirtualTerminalProcessing makes a Windows console interpret ANSI
// escape codes.
const enableVirtualTerminalProcessing = 0x0004

var procSetConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

// ansiTerminal reports whether f is a console that can show ANSI escape
// codes, turning on their support when the console has it off.
func ansiTerminal(f *os.File) bool {
	handle := syscall.Handle(f.Fd())

	var mode uint32
	if err := syscall.GetConsoleMode(handle, &mode); err != nil {
		return false // not a console: redirected to a file or pipe
	}

	if mode&enableVirtualTerminalProcessing != 0 {
		return true
	}

	ok, _, _ := procSetConsoleMode.Call(uintptr(handle), uintptr(mode|enableVirtualTerminalProcessing))
	return ok != 0
}
