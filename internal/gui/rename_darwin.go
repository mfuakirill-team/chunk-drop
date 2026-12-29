//go:build darwin

package gui

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func confirmRename(oldPath, newName string) bool {
	if IsTerminal() {
		fmt.Fprintf(os.Stderr, "Rename %s to %s? [y/N]: ",
			filepath.Base(oldPath), newName)
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return false
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		return ans == "y" || ans == "yes"
	}
	msg := fmt.Sprintf(
		"This executable was shared with a group key.\n\n"+
			"The group key has been set on this device.\n\n"+
			"Rename %q to %q now?",
		filepath.Base(oldPath), newName)
	return confirmDialog("ChunkDrop — shared engine", msg)
}
