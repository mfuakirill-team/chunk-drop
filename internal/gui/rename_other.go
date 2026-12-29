//go:build !windows && !linux && !darwin

package gui

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func confirmRename(oldPath, newName string) bool {
	if !IsTerminal() {
		return false
	}
	fmt.Fprintf(os.Stderr, "Rename %s to %s? [y/N]: ",
		filepath.Base(oldPath), newName)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}
