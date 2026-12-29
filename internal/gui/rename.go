package gui

import (
	"fmt"
	"os"
	"path/filepath"
)

// SuggestRename asks the user whether to rename oldPath to newName in
// the same directory and performs the rename if accepted. It returns
// the new path and true when the file was renamed.
func SuggestRename(oldPath, newName string) (string, bool, error) {
	dir := filepath.Dir(oldPath)
	target := filepath.Join(dir, newName)
	if filepath.Clean(oldPath) == filepath.Clean(target) {
		return oldPath, false, nil
	}
	if _, err := os.Stat(target); err == nil {
		return oldPath, false, fmt.Errorf("%s already exists", target)
	}
	if !confirmRename(oldPath, newName) {
		return oldPath, false, nil
	}
	if err := os.Rename(oldPath, target); err != nil {
		return oldPath, false, err
	}
	return target, true, nil
}
