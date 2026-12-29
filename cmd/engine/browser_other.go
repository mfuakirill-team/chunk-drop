//go:build !windows

package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

// openBrowser opens the dashboard in the default browser (#4).
// Linux: xdg-open (with a browser fallback list for bare setups).
// macOS: open(1).
func openBrowser(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Run()
	}
	for _, b := range []string{"xdg-open", "x-www-browser", "firefox", "chromium", "google-chrome"} {
		if _, err := exec.LookPath(b); err != nil {
			continue
		}
		if err := exec.Command(b, url).Start(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("no browser launcher found")
}
