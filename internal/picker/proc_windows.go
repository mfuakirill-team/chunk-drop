//go:build windows

package picker

import (
	"os/exec"
	"syscall"
)

// hiddenCommand starts a child process without allocating a visible
// console window (CREATE_NO_WINDOW).
func hiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	return cmd
}
