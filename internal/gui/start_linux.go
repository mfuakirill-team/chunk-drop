//go:build linux

package gui

import (
	"sync"

	"chunkdrop/internal/logx"
)

// App is the running desktop surface (window + tray).
type App struct {
	win  *x11Window
	tray *linuxTray
	once sync.Once
}

// Start opens the X11 control window and, when a StatusNotifierWatcher
// is present on the session bus, the tray icon. Without a tray host the
// window is shown directly (no-tray-host fallback). Start fails only
// when the display cannot be opened at all — the caller then keeps the
// historical headless behavior.
func Start(opts Options) (*App, error) {
	w, err := newX11Window(&opts)
	if err != nil {
		return nil, err
	}
	tray, terr := startTray(&opts, w)
	if terr != nil {
		logx.Info("gui", "tray unavailable (%v) — showing the control window directly", terr)
	}
	show := opts.ShowWindow || tray == nil
	w.trayActive = tray != nil
	w.start(show)
	return &App{win: w, tray: tray}, nil
}

// Show maps, raises and activates the control window.
func (a *App) Show() {
	if a != nil && a.win != nil {
		a.win.Show()
	}
}

// Close tears down the tray icon and the window.
func (a *App) Close() {
	if a == nil {
		return
	}
	a.once.Do(func() {
		if a.tray != nil {
			a.tray.close()
		}
		if a.win != nil {
			a.win.close()
		}
	})
}
