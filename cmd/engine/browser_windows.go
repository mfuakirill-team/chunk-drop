//go:build windows

package main

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modShell32        = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = modShell32.NewProc("ShellExecuteW")
)

// openBrowser opens url with the default browser via ShellExecuteW.
// Unlike "cmd /c start", this never allocates a console window.
func openBrowser(url string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	const swShowNormal = 1
	r, _, callErr := procShellExecuteW.Call(0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0, 0, swShowNormal)
	runtime.KeepAlive(verb)
	runtime.KeepAlive(target)
	if r <= 32 { // ShellExecute returns >32 on success
		return fmt.Errorf("ShellExecuteW failed (%d): %v", r, callErr)
	}
	return nil
}
