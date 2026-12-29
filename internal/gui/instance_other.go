//go:build !linux && !windows && !darwin

package gui

// Instance is a no-op single-instance guard on platforms without a
// desktop surface.
type Instance struct{}

// Acquire always succeeds on unsupported GUI platforms.
func Acquire() (*Instance, error) { return &Instance{}, nil }

// Show is a no-op.
func (i *Instance) Show() {}

// SetShow is a no-op.
func (i *Instance) SetShow(fn func()) {}

// Close is a no-op.
func (i *Instance) Close() {}
