// Package logx is the engine's leveled logger: debug/info/warn/error,
// gated by --log-level / --debug (docs/USAGE.md §3). Every failure and
// every transfer step lands here — nothing fails silently.
//
// Sinks: stderr always (the terminal format is unchanged); optionally
// a bounded in-memory ring buffer for the desktop window, and a
// rotating file engine.log in the config directory (always on in the
// engine). Log lines in the file/ring carry a timestamp prefix so a
// pasted log is useful without the terminal's context.
package logx

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Level is a log severity. Debug is off unless explicitly enabled —
// it is chatty (every HTTP request, every chunk).
type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

var current atomic.Int32

func init() { current.Store(int32(LevelInfo)) }

// SetLevel sets the minimum level that is printed.
func SetLevel(l Level) { current.Store(int32(l)) }

// Current returns the active level.
func Current() Level { return Level(current.Load()) }

// ParseLevel maps a --log-level value to a Level (case-insensitive).
func ParseLevel(s string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return LevelDebug, nil
	case "info":
		return LevelInfo, nil
	case "warn", "warning":
		return LevelWarn, nil
	case "error":
		return LevelError, nil
	default:
		return LevelInfo, fmt.Errorf("unknown log level %q (want debug|info|warn|error)", s)
	}
}

// String returns the canonical config/CLI spelling of a level.
func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	default:
		return "info"
	}
}

// Sinks are process-global: the engine has one log stream (multiple
// goroutines emit concurrently), the desktop window reads the ring
// and the file is appended by every component.
var (
	sinkMu   sync.Mutex
	ring     []string
	ringCap  int
	fileSink *rotatingFile
)

const tsLayout = "2006-01-02 15:04:05"

// EnableRing starts (or resizes) the in-memory log tail used by the
// desktop window. maxLines ≤ 0 disables it. Existing lines inside the
// new bound are kept.
func EnableRing(maxLines int) {
	sinkMu.Lock()
	defer sinkMu.Unlock()
	ringCap = maxLines
	if maxLines <= 0 {
		ring = nil
		return
	}
	if len(ring) > maxLines {
		ring = append([]string(nil), ring[len(ring)-maxLines:]...)
	}
}

// Lines returns a copy of the current ring buffer, oldest first. GUI
// consumers poll this on a timer; it never blocks emitters for long.
func Lines() []string {
	sinkMu.Lock()
	defer sinkMu.Unlock()
	if len(ring) == 0 {
		return nil
	}
	out := make([]string, len(ring))
	copy(out, ring)
	return out
}

// rotatingFile is a size-rotated append sink: path is the live file,
// path.1 … path.backups are the older ones (backups=2 → three files
// of at most maxBytes each).
type rotatingFile struct {
	path    string
	max     int64
	backups int
	f       *os.File
	size    int64
}

func (r *rotatingFile) open() error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	r.f = f
	r.size = size
	// A file already over the limit from an older run rotates before
	// the first new line so the cap holds from the next write on.
	if r.max > 0 && r.backups > 0 && r.size >= r.max {
		return r.rotate()
	}
	return nil
}

// rotate closes the live file, shifts path.N → path.N-1, moves the
// live file to path.1 and opens a fresh live file.
func (r *rotatingFile) rotate() error {
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
	if r.backups > 0 {
		if r.backups > 1 {
			_ = os.Remove(fmt.Sprintf("%s.%d", r.path, r.backups))
		}
		for i := r.backups - 1; i >= 1; i-- {
			old := fmt.Sprintf("%s.%d", r.path, i)
			newer := fmt.Sprintf("%s.%d", r.path, i+1)
			if err := os.Rename(old, newer); err != nil && !errors.Is(err, fs.ErrNotExist) {
				// Best effort: a blocked rotate must not lose the
				// live log — fall through and reopen the same path.
			}
		}
		_ = os.Rename(r.path, r.path+".1")
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	r.f = f
	r.size = 0
	return nil
}

func (r *rotatingFile) write(line []byte) {
	if r == nil {
		return
	}
	if r.f == nil {
		if err := r.open(); err != nil {
			return // unwritable log file never breaks the engine
		}
	}
	if r.max > 0 && r.backups > 0 && r.size > 0 && r.size+int64(len(line)) > r.max {
		if err := r.rotate(); err != nil {
			return
		}
	}
	n, err := r.f.Write(line)
	if err == nil {
		r.size += int64(n)
	}
}

func (r *rotatingFile) close() {
	if r == nil {
		return
	}
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
}

// OpenFile turns on the rotating engine.log sink at path. maxBytes ≤ 0
// defaults to 1 MiB; backups < 0 defaults to 2. Calling it again
// replaces the previous file sink.
func OpenFile(path string, maxBytes int64, backups int) error {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	if backups < 0 {
		backups = 2
	}
	rf := &rotatingFile{path: path, max: maxBytes, backups: backups}
	if err := rf.open(); err != nil {
		return err
	}
	sinkMu.Lock()
	old := fileSink
	fileSink = rf
	sinkMu.Unlock()
	old.close()
	return nil
}

// CloseFile closes the rotating file sink (the next OpenFile reopens
// it). Mainly for tests and clean shutdown.
func CloseFile() {
	sinkMu.Lock()
	old := fileSink
	fileSink = nil
	sinkMu.Unlock()
	old.close()
}

// appendSink writes one already-formatted line to the ring and the
// file (both timestamped).
func appendSink(line string) {
	ts := time.Now().Format(tsLayout) + " " + line
	sinkMu.Lock()
	if ringCap > 0 {
		ring = append(ring, ts)
		if len(ring) > ringCap {
			// Drop the oldest in chunks so a busy debug log stays
			// O(1) per line instead of copying on every append.
			drop := len(ring) - ringCap
			copy(ring, ring[drop:])
			ring = ring[:ringCap]
		}
	}
	if fileSink != nil {
		fileSink.write([]byte(ts + "\n"))
	}
	sinkMu.Unlock()
}

// rawLine writes a complete line (no trailing newline) to stderr and
// the sinks unchanged. Used by the standard-log adapter and Echo.
func rawLine(line string) {
	_, _ = fmt.Fprintln(os.Stderr, line)
	appendSink(line)
}

// Echo prints a plain terminal line (like fmt.Println) and mirrors it
// into the ring/file sinks. Startup banner and shutdown notice use it
// so the desktop log view shows the same story as the terminal.
func Echo(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	_, _ = fmt.Fprintln(os.Stdout, line)
	appendSink(line)
}

// stdWriter captures the standard library logger (log.Printf — used
// by main wiring and older components) into the same sinks instead of
// bypassing them. Lines already carry main's "engine: " prefix.
type stdWriter struct{}

func (stdWriter) Write(p []byte) (int, error) {
	s := strings.TrimRight(string(p), "\r\n")
	for _, line := range strings.Split(s, "\n") {
		if line != "" {
			rawLine(line)
		}
	}
	return len(p), nil
}

// CaptureStandardLog redirects the standard library's default logger
// through logx's stderr + ring + file sinks. Idempotent; call once at
// engine startup (after log.SetPrefix/SetFlags).
func CaptureStandardLog() {
	log.SetOutput(stdWriter{})
}

// ResetSinksForTest clears the ring/file (tests only).
func ResetSinksForTest() {
	sinkMu.Lock()
	ring = nil
	ringCap = 0
	old := fileSink
	fileSink = nil
	sinkMu.Unlock()
	old.close()
}

// tag is the component the line came from ("http", "upload", "sync"…).
func emit(l Level, tag, format string, args ...any) {
	if int32(l) < current.Load() {
		return
	}
	msg := fmt.Sprintf(format, args...)
	var line string
	switch l {
	case LevelDebug:
		line = fmt.Sprintf("engine: [debug] %s: %s", tag, msg)
	case LevelInfo:
		line = fmt.Sprintf("engine: %s: %s", tag, msg)
	case LevelWarn:
		line = fmt.Sprintf("engine: [warn] %s: %s", tag, msg)
	default:
		line = fmt.Sprintf("engine: [error] %s: %s", tag, msg)
	}
	_, _ = fmt.Fprintln(os.Stderr, line)
	appendSink(line)
}

// Debug logs at debug level (only with --debug / --log-level debug).
func Debug(tag, format string, args ...any) { emit(LevelDebug, tag, format, args...) }

// Info logs an ordinary progress step.
func Info(tag, format string, args ...any) { emit(LevelInfo, tag, format, args...) }

// Warn logs a recovered/unusual condition worth seeing by default.
func Warn(tag, format string, args ...any) { emit(LevelWarn, tag, format, args...) }

// Error logs a failure — always visible.
func Error(tag, format string, args ...any) { emit(LevelError, tag, format, args...) }

// Adapter returns a log.Printf-style function that logs at the given
// level under a tag — for components configured with a Logf field.
func Adapter(l Level, tag string) func(format string, args ...any) {
	return func(format string, args ...any) { emit(l, tag, format, args...) }
}

// Nowf is a convenience for elapsed-time prefixes in debug lines.
func Nowf() string { return time.Now().Format("15:04:05.000") }
