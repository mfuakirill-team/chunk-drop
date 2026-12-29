//go:build !darwin

package gui

// RunMacHelper is a no-op on platforms that do not use the macOS
// AppKit helper process.
func RunMacHelper() (int, bool) { return 0, false }
