//go:build darwin

package gui

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether stdout or stdin is a real terminal (TTY).
// A Finder double-click starts the process with /dev/null attached,
// which is a character device but not a terminal — the ioctl is the
// reliable test.
func IsTerminal() bool {
	for _, f := range []*os.File{os.Stdout, os.Stdin} {
		if _, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA); err == nil {
			return true
		}
	}
	return false
}

// DesktopAvailable reports whether an interactive macOS session is
// present. A logged-in macOS desktop always has WindowServer; SSH
// sessions do not have a usable GUI session for the control window.
func DesktopAvailable() bool {
	if os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != "" {
		return false
	}
	return true
}
