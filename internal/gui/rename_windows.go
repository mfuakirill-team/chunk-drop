//go:build windows

package gui

import (
	"fmt"
	"path/filepath"
)

func confirmRename(oldPath, newName string) bool {
	msg := fmt.Sprintf(
		"This executable was shared with a group key.\n\n"+
			"The group key has been set on this device.\n\n"+
			"Rename %q to %q now?",
		filepath.Base(oldPath), newName)
	return messageBox(0, msg, "ChunkDrop — shared engine", mbYesNo|mbIconQuestion|mbSetForeground) == idYes
}
