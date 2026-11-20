//go:build !linux && !windows

// Platforms without a direct-link backend (macOS: Apple's Wi-Fi stack
// offers no public Wi-Fi Direct story; other OSes: nothing wired up
// yet). NewBackend returns nil and the manager reports
// "unsupported: direct link bring-up not implemented on this OS yet"
// — honest, and the radio is never touched.
package direct

// NewBackend builds the OS backend for this platform (nil = none).
func NewBackend() Backend { return nil }
