//go:build windows

package gui

import (
	"errors"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Instance holds the per-session named mutex that makes the desktop
// surface single-instance. A second launch finds the running window
// and raises it before exiting.
type Instance struct {
	mutex windows.Handle

	mu          sync.Mutex
	show        func()
	showPending bool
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

func findMainWindow() uintptr {
	cls, err := windows.UTF16PtrFromString(windowClassName)
	if err != nil {
		return 0
	}
	r, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	runtime.KeepAlive(cls)
	return r
}

// Acquire takes the per-session single-instance mutex. When another
// instance already owns it, Acquire asks that instance to show its
// window and returns ErrAlreadyRunning.
func Acquire() (*Instance, error) {
	name, err := windows.UTF16PtrFromString(`Local\ChunkDropEngine`)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	runtime.KeepAlive(name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		// The first instance may just have taken the mutex and still be
		// creating its window; retry briefly.
		for n := 0; n < 25; n++ {
			if hwnd := findMainWindow(); hwnd != 0 {
				// Ask the owning UI thread to show itself: a cross-process
				// ShowWindow would not update its visible state or repaint.
				if r, _, _ := procPostMessageW.Call(hwnd, wmAppShow, 0, 0); r == 0 {
					showWindow(hwnd, swRestore)
					_, _, _ = procSetForegroundWindow.Call(hwnd)
				}
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		return nil, ErrAlreadyRunning
	}
	if err != nil {
		return nil, err
	}
	return &Instance{mutex: h}, nil
}

// Close releases the single-instance mutex.
func (i *Instance) Close() {
	if i == nil || i.mutex == 0 {
		return
	}
	_ = windows.CloseHandle(i.mutex)
	i.mutex = 0
}
