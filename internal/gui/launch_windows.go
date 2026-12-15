//go:build windows

package gui

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32           = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleWindow  = modKernel32.NewProc("GetConsoleWindow")
	procGetConsoleProcess = modKernel32.NewProc("GetConsoleProcessList")
	procFreeConsole       = modKernel32.NewProc("FreeConsole")
)

// IsTerminal reports whether the process was started from an existing
// terminal (cmd, PowerShell, Windows Terminal): more than one process
// shares this console. A double-click from Explorer creates a fresh
// console with only this process attached → false.
func IsTerminal() bool {
	var pids [8]uint32
	n, _, _ := procGetConsoleProcess.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n == 0 {
		return false // no console at all (detached / service)
	}
	return n > 1
}

// DesktopAvailable is always true on Windows: a desktop session exists
// whenever an interactive user runs the program; the tray/window
// creation reports its own error if something is truly missing.
func DesktopAvailable() bool { return true }

// hideConsole detaches and hides the console window that Explorer
// created for a double-click on the console-subsystem exe. Best
// effort: if anything fails the GUI still starts (the console just
// stays visible).
func hideConsole() {
	hwnd, _, _ := procGetConsoleWindow.Call()
	if hwnd != 0 {
		showWindow(hwnd, swHide)
	}
	_, _, _ = procFreeConsole.Call()
}
