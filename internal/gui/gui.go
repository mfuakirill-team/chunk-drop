// Package gui is the engine's desktop surface: a tray icon and a small
// "Engine" control window (dashboard address, sync folder, config path,
// debug checkbox, collapsible live log, Direct-link status).
//
// All three desktop surfaces draw the same control window with the shared
// Go renderer in render.go. The package is deliberately CGO-free:
//
//   - Windows: Win32 through golang.org/x/sys/windows — a custom-drawn
//     window (GDI blit of the shared RGBA frame) plus tray icon via
//     Shell_NotifyIcon. The engine stays a single console-subsystem exe:
//     when double-clicked it detects that it owns the only process
//     attached to its console, hides that console window and switches to
//     tray+window mode; launched from cmd/PowerShell the console stays
//     and logging is unchanged.
//   - Linux: an X11 window drawn directly over the X protocol (xgb +
//     Go fonts; works under XWayland) and a tray icon via
//     StatusNotifierItem + com.canonical.dbusmenu on the session bus.
//   - macOS: an AppKit control window + menu-bar icon in a helper process
//     (the engine re-executes itself as the helper so AppKit owns the
//     process's real main thread), driven through purego + the Objective-C
//     runtime. The engine and helper talk over a local Unix socket.
//   - Other platforms: no desktop surface — Start returns an error and
//     the engine keeps its terminal/headless behavior.
//
// The transfer dashboard is NOT part of this window; it stays in the
// browser. The window is the local engine control surface only.
package gui

import (
	_ "embed"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed icon.png
var iconPNG []byte

// Options is everything the desktop surface shows or calls back into.
type Options struct {
	Version      string
	DashboardURL string
	SyncDir      string // may be empty when the sync folder is unavailable
	ConfigPath   string
	LogFile      string
	ExePath      string // path of the running executable (for "SHARE EXE WITH KEY")
	Terminal     bool   // started from an existing terminal/console
	ShowWindow   bool   // show the window at startup (desktop double-click / --gui)

	// GetGroupKey returns the device's current group key, used by the
	// "SHARE EXE WITH KEY" button to name the shared copy.
	GetGroupKey func() string

	// GetDebug/SetDebug drive the Debug checkbox: the checkbox state
	// is the live logx level; toggling it flips the logger and persists
	// log_level to engine.toml (no process restart).
	GetDebug func() bool
	SetDebug func(bool) error

	// LinkStatus returns the Direct-link state/detail for the window's
	// status line (may be nil when no link manager exists).
	LinkStatus func() (state, detail string)

	// OpenURL opens the dashboard in the system browser (default:
	// openExternal). OnQuit is called when the user picks Quit in the
	// tray menu; the engine performs its normal graceful shutdown.
	OpenURL func(string) error
	OnQuit  func()
}

// startDetached launches a helper without blocking the caller and
// reaps the child in the background so no zombie is left behind.
func startDetached(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// openExternal opens a URL or folder with the OS default handler. It
// never blocks the UI thread.
func openExternal(target string) error {
	switch runtime.GOOS {
	case "windows":
		return startDetached(hiddenCommand("cmd", "/c", "start", "", target))
	case "darwin":
		return startDetached(exec.Command("open", target))
	default:
		for _, b := range []string{"xdg-open", "x-www-browser", "firefox", "chromium", "google-chrome"} {
			if _, err := exec.LookPath(b); err != nil {
				continue
			}
			if err := startDetached(exec.Command(b, target)); err == nil {
				return nil
			}
		}
		return fmt.Errorf("no opener found (xdg-open missing)")
	}
}

func (o *Options) openURL(u string) error {
	if o.OpenURL != nil {
		return o.OpenURL(u)
	}
	return openExternal(u)
}

func (o *Options) openFolder(path string) error {
	if path == "" {
		return fmt.Errorf("folder path unknown")
	}
	return openExternal(path)
}

// openConfigFolder opens the directory holding engine.toml (selecting
// the file where the platform supports it).
func (o *Options) openConfigFolder() error {
	if o.ConfigPath == "" {
		return fmt.Errorf("config path unknown")
	}
	return openExternal(filepath.Dir(o.ConfigPath))
}

func (o *Options) debugEnabled() bool {
	return o.GetDebug != nil && o.GetDebug()
}

func (o *Options) setDebug(on bool) error {
	if o.SetDebug == nil {
		return fmt.Errorf("debug toggle unavailable")
	}
	return o.SetDebug(on)
}

func (o *Options) linkStatus() string {
	if o.LinkStatus == nil {
		return ""
	}
	state, detail := o.LinkStatus()
	state = strings.TrimSpace(state)
	detail = strings.TrimSpace(detail)
	if state == "" {
		return ""
	}
	if detail == "" {
		return state
	}
	return state + " — " + detail
}

func (o *Options) quit() {
	if o.OnQuit != nil {
		o.OnQuit()
	}
}
