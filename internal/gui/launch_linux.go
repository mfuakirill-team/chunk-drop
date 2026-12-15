//go:build linux

package gui

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether stdout or stdin is a real terminal (TTY).
// File-manager launches have neither; SSH/service/logged launches may
// have char-device stdin/out (/dev/null) — the ioctl is the reliable
// test, not ModeCharDevice.
func IsTerminal() bool {
	for _, f := range []*os.File{os.Stdout, os.Stdin} {
		if _, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS); err == nil {
			return true
		}
	}
	return false
}

// sessionBusAdvertised reports whether a session bus address is
// available (environment override or the standard XDG runtime socket).
func sessionBusAdvertised() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		if st, err := os.Stat(filepath.Join(dir, "bus")); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// DesktopAvailable reports whether a desktop session is present (not
// an SSH login, a display is advertised, and a session bus exists).
// Without any of these the engine keeps its unchanged headless
// behavior. GUI startup still degrades gracefully if the display or
// bus is advertised but unreachable.
func DesktopAvailable() bool {
	if os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != "" {
		return false
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	return sessionBusAdvertised()
}
