//go:build linux

package gui

import (
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	engineBusName = "org.chunkdrop.Engine"
	engineObjPath = dbus.ObjectPath("/org/chunkdrop/Engine")
	engineIface   = "org.chunkdrop.Engine"
)

// Instance holds this process's single-instance D-Bus name. The running
// instance exports org.chunkdrop.Engine.Show on /org/chunkdrop/Engine so
// a second launch can raise its window instead of starting a second
// engine.
type Instance struct {
	conn *dbus.Conn

	mu          sync.Mutex
	show        func()
	showPending bool
}

type engineAPI struct{ inst *Instance }

func (e *engineAPI) Show() *dbus.Error {
	e.inst.Show()
	return nil
}

// Show raises the control window (thread-safe; safe before Start).
func (i *Instance) Show() {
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

// Acquire takes the session-bus single-instance name. When another
// instance owns it, Acquire asks that instance to show its window and
// returns ErrAlreadyRunning.
func Acquire() (*Instance, error) {
	conn, err := newSessionConn()
	if err != nil {
		return nil, err
	}
	reply, err := conn.RequestName(engineBusName, dbus.NameFlagDoNotQueue)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		// Existing instance: activate it. Retry briefly in case it has
		// just acquired the name and is still exporting its object.
		for n := 0; n < 20; n++ {
			if callErr := conn.Object(engineBusName, engineObjPath).Call(engineIface+".Show", 0).Err; callErr == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		_ = conn.Close()
		return nil, ErrAlreadyRunning
	}
	inst := &Instance{conn: conn}
	if err := conn.Export(&engineAPI{inst: inst}, engineObjPath, engineIface); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return inst, nil
}

// Close releases the single-instance name and the D-Bus connection.
func (i *Instance) Close() {
	if i == nil || i.conn == nil {
		return
	}
	conn := i.conn
	i.conn = nil
	_, _ = conn.ReleaseName(engineBusName)
	_ = conn.Close()
}

// newSessionConn opens a private connection to the user's session bus.
func newSessionConn() (*dbus.Conn, error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
