package gui

import (
	"strings"
	"testing"
)

func TestResolveModeConflicts(t *testing.T) {
	if _, err := ResolveMode(true, true); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("want mutual-exclusion error, got %v", err)
	}
}

func TestResolveModeNoGUIBeatsEnvironment(t *testing.T) {
	mode, err := ResolveMode(false, true)
	if err != nil {
		t.Fatalf("no-gui: %v", err)
	}
	if mode != ModeHeadless {
		t.Fatalf("no-gui mode = %v, want headless", mode)
	}
}

func TestResolveModeForceGUINeedsDesktop(t *testing.T) {
	t.Setenv("SSH_TTY", "")
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	if DesktopAvailable() {
		t.Skip("environment reports a desktop session")
	}
	if _, err := ResolveMode(true, false); err == nil || !strings.Contains(err.Error(), "no desktop session") {
		t.Fatalf("--gui without desktop: want clear error, got %v", err)
	}
	mode, err := ResolveMode(false, false)
	if err != nil || mode != ModeHeadless {
		t.Fatalf("default without desktop = %v, %v; want headless", mode, err)
	}
}

func TestResolveModeDesktop(t *testing.T) {
	t.Setenv("SSH_TTY", "")
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/nonexistent")
	if !DesktopAvailable() {
		t.Skip("desktop detection unavailable on this platform")
	}
	mode, err := ResolveMode(true, false)
	if err != nil || mode != ModeTrayWindow {
		t.Fatalf("--gui = %v, %v; want tray+window", mode, err)
	}
}
