//go:build windows

package gui

// earlyInit hides the console window that Explorer created for a
// double-click launch (mode TrayWindow from a non-terminal). A launch
// from cmd/PowerShell keeps its console and its wait/exit behavior.
func earlyInit(mode Mode, terminal bool) {
	if mode == ModeTrayWindow && !terminal {
		hideConsole()
	}
}
