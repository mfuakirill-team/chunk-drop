//go:build linux

package gui

import (
	"fmt"
	"os"
	"path/filepath"

	"chunkdrop/internal/config"
	"chunkdrop/internal/share"
)

// shareExe implements the Linux "SHARE EXE WITH KEY" button: pick a
// save location, then save a copy of this executable named
// chunk-drop-SHARE-<group-key>.
func (w *x11Window) shareExe() {
	key := ""
	if w.opts.GetGroupKey != nil {
		key = w.opts.GetGroupKey()
	}
	if !config.UsableKey(key) {
		w.toast("set a group key in the dashboard first")
		return
	}
	name, err := share.FileName(key)
	if err != nil {
		w.toast("cannot share: " + err.Error())
		return
	}
	toast := func(msg string) {
		w.post(func() { w.toast(msg) })
	}
	go func() {
		chosen, ok := chooseSavePath(name, "Save shared ChunkDrop executable")
		if !ok {
			return
		}
		destDir := filepath.Dir(chosen)
		dest := filepath.Join(destDir, name)
		src := w.opts.ExePath
		if src == "" {
			src, err = os.Executable()
			if err != nil {
				toast("share failed: " + err.Error())
				return
			}
		}
		if srcInfo, err := os.Stat(src); err == nil {
			if dstInfo, err := os.Stat(dest); err == nil && os.SameFile(srcInfo, dstInfo) {
				toast("this executable is already saved there")
				return
			}
		}
		if _, err := os.Stat(dest); err == nil {
			msg := fmt.Sprintf("%s already exists in:\n\n%s\n\nOverwrite it?", name, destDir)
			if !confirmDialog("ChunkDrop — overwrite shared exe", msg) {
				return
			}
		}
		out, err := share.CopySelf(src, destDir, key)
		if err != nil {
			toast("share failed: " + err.Error())
			return
		}
		toast("shared exe saved: " + out)
	}()
}
