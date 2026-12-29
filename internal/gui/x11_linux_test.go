//go:build linux

package gui

import (
	"testing"

	"github.com/jezek/xgb/xproto"
)

func TestActiveWindowMessageBytes(t *testing.T) {
	ev := activeWindowMessage(xproto.Window(0x1234), xproto.Atom(0x5678))
	raw := ev.Bytes() // must not panic: Data8 is what xgb serializes
	if len(raw) != 32 {
		t.Fatalf("ClientMessage length = %d, want 32", len(raw))
	}
	if raw[0] != 33 || raw[1] != 32 {
		t.Fatalf("event type/format = %d/%d, want 33/32", raw[0], raw[1])
	}
	read32 := func(off int) uint32 {
		return uint32(raw[off]) | uint32(raw[off+1])<<8 |
			uint32(raw[off+2])<<16 | uint32(raw[off+3])<<24
	}
	if got := read32(4); got != 0x1234 {
		t.Fatalf("window = %#x, want 0x1234", got)
	}
	if got := read32(8); got != 0x5678 {
		t.Fatalf("type atom = %#x, want 0x5678", got)
	}
	if got := read32(12); got != 2 {
		t.Fatalf("source indication = %d, want 2", got)
	}
}

func TestSizeHints(t *testing.T) {
	vals := sizeHintValues(winMinW, 372)
	if vals[0]&16 == 0 {
		t.Fatalf("flags = %d, want PMinSize", vals[0])
	}
	if vals[0]&32 != 0 {
		t.Fatalf("flags = %d, window must stay width-resizable", vals[0])
	}
	if vals[4] != winMinW || vals[5] != 372 {
		t.Fatalf("min size hints = %d x %d, want %d x 372", vals[4], vals[5], winMinW)
	}
}

func TestInitialWindowWidth(t *testing.T) {
	if got := initialWindowWidth(1920); got != winIdealW {
		t.Fatalf("initialWindowWidth(1920) = %d, want %d", got, winIdealW)
	}
	if got := initialWindowWidth(640); got != 560 {
		t.Fatalf("initialWindowWidth(640) = %d, want 560", got)
	}
	if got := initialWindowWidth(400); got != winMinW {
		t.Fatalf("initialWindowWidth(400) = %d, want %d", got, winMinW)
	}
}
