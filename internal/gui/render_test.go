package gui

import (
	"testing"
	"time"
)

func rectsOverlap(a, b zone) bool {
	return a.x < b.x+b.w && b.x < a.x+a.w && a.y < b.y+b.h && b.y < a.y+a.h
}

func TestLinuxLayoutResponsive(t *testing.T) {
	r, err := newUIRenderer()
	if err != nil {
		t.Fatalf("newUIRenderer: %v", err)
	}
	defer r.close()

	opts := &Options{
		Version:      "v1.2.3",
		DashboardURL: "http://192.168.1.5:8090/",
		SyncDir:      "/home/user/ChunkDrop Sync Folder",
		ConfigPath:   "/home/user/.config/chunkdrop/engine.toml",
		LogFile:      "/home/user/.config/chunkdrop/engine.log",
	}
	collapsed := uiRenderState{
		opts:      opts,
		debugOn:   true,
		statusMsg: "opened sync folder",
		now:       time.Now(),
	}
	wantActs := []action{
		actOpenDashboard, actCopyDashboard, actOpenSync, actOpenConfig,
		actToggleDebug, actToggleLogs, actShareExe,
	}
	heights := make(map[int]int)
	for _, width := range []int{winMinW, 400, winIdealW} {
		img, zones, minH := r.draw(collapsed, width, 0)
		b := img.Bounds()
		if b.Dx() != width {
			t.Fatalf("width %d: rendered width = %d", width, b.Dx())
		}
		if b.Dy() != minH {
			t.Fatalf("width %d: collapsed height = %d, minH = %d", width, b.Dy(), minH)
		}
		heights[width] = b.Dy()
		seen := make(map[action]bool)
		for i, z := range zones {
			if z.x < 0 || z.y < 0 || z.x+z.w > b.Dx() || z.y+z.h > b.Dy() || z.w <= 0 || z.h <= 0 {
				t.Fatalf("width %d: zone %+v outside %v", width, z, b)
			}
			for _, other := range zones[:i] {
				if rectsOverlap(z, other) {
					t.Fatalf("width %d: zones overlap: %+v and %+v", width, z, other)
				}
			}
			seen[z.act] = true
		}
		for _, act := range wantActs {
			if !seen[act] {
				t.Fatalf("width %d: missing action %q in zones %+v", width, act, zones)
			}
		}
	}
	if heights[winMinW] < heights[winIdealW] {
		t.Fatalf("narrow layout height %d should be >= wide layout height %d",
			heights[winMinW], heights[winIdealW])
	}

	// A resized window taller than the collapsed content must still be
	// fully painted (no unpainted stripe garbage below the controls).
	imgTallCollapsed, _, minTall := r.draw(collapsed, winIdealW, 900)
	if got := imgTallCollapsed.Bounds().Dy(); got != 900 || minTall != heights[winIdealW] {
		t.Fatalf("collapsed tall render = %d (min %d), want 900 (min %d)",
			got, minTall, heights[winIdealW])
	}

	// Logs open: default height accommodates the log panel, and extra
	// available height expands the panel instead of leaving blank space.
	expanded := collapsed
	expanded.logsOpen = true
	expanded.logs = []string{"line one", "line two"}
	imgDefault, _, minH := r.draw(expanded, winIdealW, 0)
	if imgDefault.Bounds().Dy() < minH || minH <= heights[winIdealW] {
		t.Fatalf("expanded layout height %d/minH %d not below/above collapsed %d",
			imgDefault.Bounds().Dy(), minH, heights[winIdealW])
	}
	imgTall, _, _ := r.draw(expanded, winIdealW, 900)
	if got := imgTall.Bounds().Dy(); got != 900 {
		t.Fatalf("expanded height with avail 900 = %d, want 900", got)
	}
}
