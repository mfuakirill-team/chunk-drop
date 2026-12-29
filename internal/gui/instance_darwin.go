//go:build darwin

package gui

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Instance is the single-instance guard for the macOS desktop surface.
// The first engine holds an exclusive lock and listens on a short Unix
// socket in /tmp; a second launch asks the running instance to show its
// window and then exits.
type Instance struct {
	ln       net.Listener
	lockFile *os.File
	sockPath string

	mu          sync.Mutex
	show        func()
	showPending bool
	closeOnce   sync.Once
}

func instanceSocketPath() string {
	return fmt.Sprintf("/tmp/chunkdrop-instance-%d.sock", os.Getuid())
}

// Show raises the control window (thread-safe; safe before Start).
func (i *Instance) Show() {
	if i == nil {
		return
	}
	i.mu.Lock()
	fn := i.show
	if fn == nil {
		i.showPending = true
		i.mu.Unlock()
		return
	}
	i.mu.Unlock()
	go fn()
}

// SetShow installs the window's show function. A Show that arrived
// while the engine was still starting is replayed immediately.
func (i *Instance) SetShow(fn func()) {
	if i == nil {
		return
	}
	i.mu.Lock()
	i.show = fn
	pending := i.showPending
	i.showPending = false
	i.mu.Unlock()
	if pending && fn != nil {
		go fn()
	}
}

func (i *Instance) serve() {
	for {
		c, err := i.ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			_, _ = bufio.NewReader(c).ReadString('\n')
			i.Show()
		}(c)
	}
}

// Acquire takes the single-instance lock. When another instance owns
// it, Acquire asks that instance to show its window and returns
// ErrAlreadyRunning.
func Acquire() (*Instance, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.TempDir()
	}
	dir := filepath.Join(home, ".config", "chunkdrop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(dir, "instance.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		sock := instanceSocketPath()
		for n := 0; n < 25; n++ {
			if c, derr := net.DialTimeout("unix", sock, 200*time.Millisecond); derr == nil {
				_, _ = fmt.Fprintln(c, "show")
				_ = c.Close()
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		return nil, ErrAlreadyRunning
	}
	sockPath := instanceSocketPath()
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = os.Chmod(sockPath, 0o600)
	inst := &Instance{ln: ln, lockFile: f, sockPath: sockPath}
	go inst.serve()
	return inst, nil
}

// Close releases the single-instance lock and removes the socket.
func (i *Instance) Close() {
	if i == nil {
		return
	}
	i.closeOnce.Do(func() {
		if i.ln != nil {
			_ = i.ln.Close()
		}
		if i.sockPath != "" {
			_ = os.Remove(i.sockPath)
		}
		if i.lockFile != nil {
			_ = unix.Flock(int(i.lockFile.Fd()), unix.LOCK_UN)
			_ = i.lockFile.Close()
		}
	})
}
