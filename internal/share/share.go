// Package share names and copies "share with key" engine executables.
//
// A shared executable carries the group key in its file name:
//
//	chunk-drop-SHARE-<group-key>            (Linux/macOS)
//	chunk-drop-SHARE-<group-key>.exe        (Windows)
//
// Starting a binary with that name initializes the local config with the
// embedded group key and suggests renaming the file back to the normal
// platform name (chunkdrop-<os>-<arch>[.exe]).
package share

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Prefix starts every shared-engine file name.
const Prefix = "chunk-drop-SHARE-"

// FileName returns the shared executable file name for key on the
// current platform.
func FileName(key string) (string, error) {
	return fileName(key, runtime.GOOS)
}

func fileName(key, goos string) (string, error) {
	if !validKeyName(key) {
		return "", fmt.Errorf("group key cannot be used in a file name")
	}
	name := Prefix + key
	if goos == "windows" {
		name += ".exe"
	}
	return name, nil
}

// KeyFromName extracts the group key from a shared executable name (or
// path). The optional trailing .exe is stripped case-insensitively.
func KeyFromName(name string) (string, bool) {
	base := filepath.Base(name)
	if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".exe") {
		base = base[:len(base)-4]
	}
	if !strings.HasPrefix(base, Prefix) {
		return "", false
	}
	key := strings.TrimPrefix(base, Prefix)
	if key == "" {
		return "", false
	}
	return key, true
}

// DefaultName returns the normal executable name for the current
// platform, e.g. chunkdrop-windows-amd64.exe.
func DefaultName() string {
	return defaultName(runtime.GOOS, runtime.GOARCH)
}

func defaultName(goos, goarch string) string {
	name := "chunkdrop-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// validKeyName rejects keys that cannot be a file-name component on any
// supported platform (Windows' reserved characters are the strictest).
func validKeyName(key string) bool {
	if key == "" || len(key) > 230 {
		return false
	}
	for _, r := range key {
		if r < ' ' || r == 0x7f {
			return false
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			return false
		}
	}
	if strings.HasSuffix(key, " ") || strings.HasSuffix(key, ".") {
		return false
	}
	return true
}

// CopySelf copies the executable at srcPath (or the current executable
// when empty) into destDir under the shared name for key. The copy is
// written to a temporary file first so a failed copy never leaves a
// truncated executable behind.
func CopySelf(srcPath, destDir, key string) (string, error) {
	name, err := FileName(key)
	if err != nil {
		return "", err
	}
	if srcPath == "" {
		srcPath, err = os.Executable()
		if err != nil {
			return "", fmt.Errorf("locate executable: %w", err)
		}
	}
	dest := filepath.Join(destDir, name)
	if srcInfo, err := os.Stat(srcPath); err == nil {
		if dstInfo, err := os.Stat(dest); err == nil && os.SameFile(srcInfo, dstInfo) {
			return "", fmt.Errorf("this executable is already saved there")
		}
	}

	in, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("open executable: %w", err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp(destDir, ".chunkdrop-share-*")
	if err != nil {
		return "", fmt.Errorf("create shared executable: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("copy executable: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("save shared executable: %w", err)
	}
	if err := os.Chmod(tmpName, 0o755); err != nil && runtime.GOOS != "windows" {
		return "", fmt.Errorf("mark shared executable executable: %w", err)
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return "", fmt.Errorf("save shared executable: %w", err)
	}
	cleanup = false
	return dest, nil
}
