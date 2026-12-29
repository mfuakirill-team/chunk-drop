//go:build darwin

package gui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func runOsascript(script string, args ...string) (string, error) {
	argv := append([]string{"-e", script}, args...)
	out, err := exec.Command("osascript", argv...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// chooseSavePath asks for a destination file with the native macOS save
// panel through osascript. Without osascript it falls back to ~/Downloads.
func chooseSavePath(defaultName, title string) (string, bool) {
	const script = `on run argv
  set defaultName to item 1 of argv
  set promptText to item 2 of argv
  try
    set p to choose file name with prompt promptText default name defaultName default location (path to downloads folder)
    return POSIX path of p
  on error number -128
    return ""
  end try
end run`
	if out, err := runOsascript(script, defaultName, title); err == nil {
		if out == "" {
			return "", false
		}
		return out, true
	}
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Downloads")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = home
	}
	return filepath.Join(dir, defaultName), true
}

// confirmDialog shows a native Yes/No dialog through osascript.
func confirmDialog(title, text string) bool {
	const script = `on run argv
  set msgText to item 1 of argv
  set dlgTitle to item 2 of argv
  try
    set r to display dialog msgText with title dlgTitle buttons {"No", "Yes"} default button "Yes" cancel button "No" with icon caution
    return button returned of r
  on error number -128
    return "No"
  end try
end run`
	out, err := runOsascript(script, text, title)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(out), "Yes")
}
