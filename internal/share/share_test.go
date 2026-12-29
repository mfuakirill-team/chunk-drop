package share

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileName(t *testing.T) {
	got, err := fileName("abc_123-XYZ", "windows")
	if err != nil || got != "chunk-drop-SHARE-abc_123-XYZ.exe" {
		t.Fatalf("windows name = %q, %v", got, err)
	}
	got, err = fileName("abc_123-XYZ", "linux")
	if err != nil || got != "chunk-drop-SHARE-abc_123-XYZ" {
		t.Fatalf("linux name = %q, %v", got, err)
	}
	for _, bad := range []string{"", "a/b", "a:b", "bad*key", "trail ", "trail."} {
		if _, err := fileName(bad, "windows"); err == nil {
			t.Errorf("fileName(%q) succeeded, want error", bad)
		}
	}
}

func TestKeyFromName(t *testing.T) {
	cases := []struct {
		name string
		key  string
		ok   bool
	}{
		{"chunk-drop-SHARE-mykey.exe", "mykey", true},
		{"chunk-drop-SHARE-mykey.EXE", "mykey", true},
		{"/tmp/chunk-drop-SHARE-k_1-2", "k_1-2", true},
		{"chunkdrop-windows-amd64.exe", "", false},
		{"chunk-drop-SHARE-", "", false},
		{"chunk-drop-SHARE-.exe", "", false},
	}
	for _, c := range cases {
		got, ok := KeyFromName(c.name)
		if got != c.key || ok != c.ok {
			t.Errorf("KeyFromName(%q) = %q, %v; want %q, %v", c.name, got, ok, c.key, c.ok)
		}
	}
}

func TestDefaultName(t *testing.T) {
	if got := defaultName("windows", "amd64"); got != "chunkdrop-windows-amd64.exe" {
		t.Errorf("windows default = %q", got)
	}
	if got := defaultName("linux", "arm64"); got != "chunkdrop-linux-arm64" {
		t.Errorf("linux default = %q", got)
	}
	if got := defaultName("darwin", "arm64"); got != "chunkdrop-darwin-arm64" {
		t.Errorf("darwin default = %q", got)
	}
}

func TestCopySelf(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.bin")
	if err := os.WriteFile(src, []byte("hello engine"), 0o755); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "shared")
	if err := os.Mkdir(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := CopySelf(src, outDir, "group-key")
	if err != nil {
		t.Fatal(err)
	}
	wantName, _ := FileName("group-key")
	if filepath.Base(got) != wantName {
		t.Errorf("saved as %q, want %q", filepath.Base(got), wantName)
	}
	b, err := os.ReadFile(got)
	if err != nil || string(b) != "hello engine" {
		t.Fatalf("copied content = %q, %v", b, err)
	}
}
