//go:build !linux && !windows

package gui

import "os"

// IsTerminal approximates TTY detection via ModeCharDevice (macOS and
// other platforms have no desktop implementation yet; the value only
// decides the default launch mode for platforms that do).
func IsTerminal() bool {
	for _, f := range []*os.File{os.Stdout, os.Stdin} {
		if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			return true
		}
	}
	return false
}

// DesktopAvailable reports an advertised desktop session.
func DesktopAvailable() bool {
	if os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != "" {
		return false
	}
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}
