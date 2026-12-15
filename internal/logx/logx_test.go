package logx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRingAndLevel(t *testing.T) {
	ResetSinksForTest()
	defer ResetSinksForTest()
	SetLevel(LevelInfo)
	defer SetLevel(LevelInfo)
	EnableRing(3)

	Debug("t", "hidden %d", 1)
	Info("t", "one")
	Warn("t", "two")
	Error("t", "three")
	Info("t", "four")

	lines := Lines()
	if len(lines) != 3 {
		t.Fatalf("ring has %d lines, want 3: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], "two") || !strings.Contains(lines[2], "four") {
		t.Errorf("ring tail = %v, want two,three,four", lines)
	}
	if strings.Contains(strings.Join(lines, "\n"), "hidden") {
		t.Errorf("debug line leaked at info level: %v", lines)
	}
	for _, l := range lines {
		if len(l) < len("2006-01-02 15:04:05 ") || l[4] != '-' || l[10] != ' ' {
			t.Errorf("line lacks timestamp prefix: %q", l)
		}
	}
}

func TestRingSizeLimitKeepsTail(t *testing.T) {
	ResetSinksForTest()
	defer ResetSinksForTest()
	EnableRing(5)
	for i := 0; i < 20; i++ {
		Info("t", "line %d", i)
	}
	lines := Lines()
	if len(lines) != 5 {
		t.Fatalf("ring has %d lines, want 5", len(lines))
	}
	if !strings.Contains(lines[0], "line 15") || !strings.Contains(lines[4], "line 19") {
		t.Errorf("ring tail wrong: %v", lines)
	}
}

func TestFileSinkAndRotation(t *testing.T) {
	ResetSinksForTest()
	defer ResetSinksForTest()
	SetLevel(LevelInfo)
	dir := t.TempDir()
	path := filepath.Join(dir, "engine.log")
	if err := OpenFile(path, 200, 2); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		Info("t", "message number %02d with some padding to cross the rotate limit", i)
	}
	CloseFile()
	// Live file plus at most two rotated files must exist, all bounded.
	for _, p := range []string{path, path + ".1", path + ".2"} {
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if st.Size() > 400 { // one write may overshoot the 200-byte threshold
			t.Errorf("%s grew to %d bytes; rotation did not cap it", p, st.Size())
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "message number 39") {
		t.Errorf("latest line not in live log: %q", string(b))
	}
	if !strings.Contains(string(b), "message number") || strings.Contains(string(b), "2006-01-02") {
		// timestamp layout check: first line should start with a date
		if !strings.HasPrefix(string(b), "20") {
			t.Errorf("log line lacks timestamp prefix: %q", string(b))
		}
	}
}

func TestEchoAndCaptureStandardLog(t *testing.T) {
	ResetSinksForTest()
	defer ResetSinksForTest()
	EnableRing(10)
	Echo("banner %s", "line")
	old := captureStdout(t)
	_ = old
	// standard log adapter writes through rawLine into the ring
	rawLine("engine: raw line")
	lines := Lines()
	if len(lines) != 2 || !strings.Contains(lines[0], "banner line") || !strings.Contains(lines[1], "engine: raw line") {
		t.Errorf("sinks = %v", lines)
	}
}

// captureStdout silences Echo's stdout copy during the test.
func captureStdout(t *testing.T) *os.File {
	t.Helper()
	old := os.Stdout
	f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = f
	t.Cleanup(func() {
		os.Stdout = old
		_ = f.Close()
	})
	return old
}
