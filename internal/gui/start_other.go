//go:build !linux && !windows

package gui

import "fmt"

// App is the desktop surface handle; macOS/other platforms have no
// implementation yet.
type App struct{}

// Start reports that the desktop surface is unavailable on this OS;
// the engine keeps its terminal/browser behavior.
func Start(opts Options) (*App, error) {
	return nil, fmt.Errorf("desktop window/tray is not implemented on this OS yet")
}

// Show is a no-op.
func (a *App) Show() {}

// Close is a no-op.
func (a *App) Close() {}
