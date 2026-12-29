//go:build linux

package gui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// chooseSavePath asks for a destination file with zenity/kdialog when
// available. Without either helper it falls back to ~/Downloads (or the
// home directory), so sharing still works on minimal desktops.
func chooseSavePath(defaultName, title string) (string, bool) {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Downloads")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = home
	}
	fallback := filepath.Join(dir, defaultName)

	if path, err := exec.LookPath("zenity"); err == nil {
		out, err := exec.Command(path,
			"--file-selection", "--save", "--confirm-overwrite",
			"--title", title, "--filename", fallback).Output()
		if err != nil {
			return "", false // cancelled (or dialog failed)
		}
		chosen := strings.TrimSpace(string(out))
		if chosen == "" {
			return "", false
		}
		return chosen, true
	}
	if path, err := exec.LookPath("kdialog"); err == nil {
		out, err := exec.Command(path,
			"--title", title, "--getsavefilename", fallback, "Executable (*)").Output()
		if err != nil {
			return "", false
		}
		chosen := strings.TrimSpace(string(out))
		if chosen == "" {
			return "", false
		}
		return chosen, true
	}
	return fallback, true
}

// confirmDialog shows a Yes/No question through zenity or kdialog.
func confirmDialog(title, text string) bool {
	if path, err := exec.LookPath("zenity"); err == nil {
		return exec.Command(path, "--question", "--title", title, "--text", text).Run() == nil
	}
	if path, err := exec.LookPath("kdialog"); err == nil {
		return exec.Command(path, "--title", title, "--yesno", text).Run() == nil
	}
	return false
}
