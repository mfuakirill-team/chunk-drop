package gui

import (
	"errors"
	"fmt"
)

// ErrAlreadyRunning is returned by Acquire when another engine instance
// already owns the desktop surface; that instance has been asked to
// show/focus its window.
var ErrAlreadyRunning = errors.New("another ChunkDrop engine instance is already running")

// Mode selects how the desktop surface starts.
type Mode int

const (
	// ModeHeadless: no tray, no control window — the historical
	// terminal/headless behavior (browser still opens unless
	// --no-browser when a desktop session exists).
	ModeHeadless Mode = iota
	// ModeTray: terminal launch — tray icon, no window at startup,
	// browser opens unless --no-browser.
	ModeTray
	// ModeTrayWindow: desktop double-click / --gui — tray icon plus the
	// control window; the browser dashboard also opens unless
	// --no-browser.
	ModeTrayWindow
)

// ResolveMode applies the launch matrix:
//
//   - --no-gui       → ModeHeadless (current behavior).
//   - --gui          → ModeTrayWindow, error without a desktop session.
//   - default        → headless when no desktop session (SSH, no
//     display or no session bus on Linux); tray-only from a terminal;
//     tray+window for a file-manager/double-click launch.
func ResolveMode(forceGUI, noGUI bool) (Mode, error) {
	if forceGUI && noGUI {
		return ModeHeadless, fmt.Errorf("--gui and --no-gui are mutually exclusive")
	}
	if noGUI {
		return ModeHeadless, nil
	}
	if !DesktopAvailable() {
		if forceGUI {
			return ModeHeadless, fmt.Errorf("--gui: no desktop session available (no display or session bus)")
		}
		return ModeHeadless, nil
	}
	if forceGUI {
		return ModeTrayWindow, nil
	}
	if IsTerminal() {
		return ModeTray, nil
	}
	return ModeTrayWindow, nil
}

// EarlyInit is called as soon as the launch mode is known, before the
// engine starts serving. On Windows a double-click launch detaches and
// hides its short-lived console here; other platforms have no-op.
func EarlyInit(mode Mode, terminal bool) { earlyInit(mode, terminal) }
