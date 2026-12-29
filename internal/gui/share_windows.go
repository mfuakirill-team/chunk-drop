//go:build windows

package gui

import (
	"fmt"
	"os"
	"path/filepath"

	"chunkdrop/internal/config"
	"chunkdrop/internal/share"
)

// shareExe implements the "SHARE EXE WITH KEY" button: pick a save
// location, then save a copy of this executable named
// chunk-drop-SHARE-<group-key>.exe.
func (a *winApp) shareExe() {
	key := ""
	if a.opts.GetGroupKey != nil {
		key = a.opts.GetGroupKey()
	}
	if !config.UsableKey(key) {
		a.toast("set a group key in the dashboard first")
		return
	}
	name, err := share.FileName(key)
	if err != nil {
		a.toast("cannot share: " + err.Error())
		return
	}
	chosen, ok := saveFileDialog(a.hwnd, name, "Save shared ChunkDrop executable")
	if !ok {
		return
	}
	destDir := filepath.Dir(chosen)
	dest := filepath.Join(destDir, name)
	src := a.opts.ExePath
	if src == "" {
		src, err = os.Executable()
		if err != nil {
			a.toast("share failed: " + err.Error())
			return
		}
	}
	if srcInfo, err := os.Stat(src); err == nil {
		if dstInfo, err := os.Stat(dest); err == nil && os.SameFile(srcInfo, dstInfo) {
			a.toast("this executable is already saved there")
			return
		}
	}
	if _, err := os.Stat(dest); err == nil {
		msg := fmt.Sprintf("%s already exists in:\n\n%s\n\nOverwrite it?", name, destDir)
		if messageBox(a.hwnd, msg, "ChunkDrop — overwrite shared exe",
			mbYesNo|mbIconQuestion) != idYes {
			return
		}
	}
	out, err := share.CopySelf(src, destDir, key)
	if err != nil {
		a.toast("share failed: " + err.Error())
		return
	}
	a.toast("shared exe saved: " + out)
}
