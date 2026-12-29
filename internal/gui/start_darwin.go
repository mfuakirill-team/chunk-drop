//go:build darwin

package gui

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// macState is the serializable UI state pushed from the engine process
// (which owns logging, Direct-link status, config and group keys) to
// the AppKit helper process (which draws the Linux-style control
// window and the menu-bar icon).
type macState struct {
	DashboardURL string   `json:"dashboard_url"`
	SyncDir      string   `json:"sync_dir"`
	ConfigPath   string   `json:"config_path"`
	LogFile      string   `json:"log_file"`
	DebugOn      bool     `json:"debug_on"`
	LogsOpen     bool     `json:"logs_open"`
	Logs         []string `json:"logs,omitempty"`
	LinkState    string   `json:"link_state,omitempty"`
	LinkDetail   string   `json:"link_detail,omitempty"`
	StatusMsg    string   `json:"status_msg,omitempty"`
}

type macMsg struct {
	Type  string    `json:"type"` // state | show | quit
	State *macState `json:"state,omitempty"`
}

type macClientMsg struct {
	Type   string `json:"type"` // ready | action
	Action string `json:"action,omitempty"`
}

type macApp struct {
	opts    Options
	cmd     *exec.Cmd
	sockDir string
	conn    net.Conn

	readyCh  chan error
	readyOne sync.Once

	actCh      chan action
	showCh     chan struct{}
	toastCh    chan string
	closeCh    chan struct{}
	readerDone chan struct{}
	doneCh     chan struct{}
	procDone   chan struct{}

	closeOnce sync.Once

	logsOpen    bool
	statusMsg   string
	statusUntil time.Time
	lastState   string
	helperReady atomic.Bool
}

// App is the running desktop surface (control window + menu-bar icon).
type App struct{ a *macApp }

// Start launches the AppKit helper process, connects to it, and pushes
// the initial engine state. If the helper cannot start, Start returns an
// error and the caller keeps the terminal/browser behavior.
func Start(opts Options) (*App, error) {
	exe := opts.ExePath
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			return nil, fmt.Errorf("locate executable: %w", err)
		}
	}
	sockDir, err := os.MkdirTemp("/tmp", "chunkdrop-gui-")
	if err != nil {
		return nil, fmt.Errorf("gui socket dir: %w", err)
	}
	sockPath := filepath.Join(sockDir, "sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		_ = os.RemoveAll(sockDir)
		return nil, fmt.Errorf("gui socket: %w", err)
	}
	_ = os.Chmod(sockPath, 0o600)

	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(),
		"CHUNKDROP_MAC_HELPER=1",
		"CHUNKDROP_MAC_SOCKET="+sockPath,
	)
	if err := cmd.Start(); err != nil {
		_ = ln.Close()
		_ = os.RemoveAll(sockDir)
		return nil, fmt.Errorf("start desktop helper: %w", err)
	}

	_ = ln.Close()

	a := &macApp{
		opts:       opts,
		cmd:        cmd,
		sockDir:    sockDir,
		readyCh:    make(chan error, 1),
		actCh:      make(chan action, 16),
		showCh:     make(chan struct{}, 4),
		toastCh:    make(chan string, 16),
		closeCh:    make(chan struct{}),
		readerDone: make(chan struct{}),
		doneCh:     make(chan struct{}),
		procDone:   make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(a.procDone)
	}()

	if ul, ok := ln.(*net.UnixListener); ok {
		_ = ul.SetDeadline(time.Now().Add(6 * time.Second))
	}
	conn, err := ln.Accept()
	if ul, ok := ln.(*net.UnixListener); ok {
		_ = ul.SetDeadline(time.Time{})
	}
	if err != nil {
		_ = ln.Close()
		_ = cmd.Process.Kill()
		<-a.procDone
		_ = os.RemoveAll(sockDir)
		return nil, fmt.Errorf("desktop helper did not connect: %w", err)
	}
	a.conn = conn
	go a.run()

	select {
	case err := <-a.readyCh:
		if err != nil {
			a.close()
			return nil, err
		}
	case <-time.After(6 * time.Second):
		a.close()
		return nil, fmt.Errorf("desktop helper did not become ready")
	}
	return &App{a: a}, nil
}

// Show raises and activates the control window (thread-safe).
func (a *App) Show() {
	if a != nil && a.a != nil {
		a.a.Show()
	}
}

// Close shuts down the helper and removes the socket directory.
func (a *App) Close() {
	if a == nil || a.a == nil {
		return
	}
	a.a.close()
}

func (a *macApp) Show() {
	select {
	case a.showCh <- struct{}{}:
	default:
	}
}

func (a *macApp) markReady(err error) {
	a.readyOne.Do(func() {
		a.readyCh <- err
	})
}

func (a *macApp) send(msg macMsg) {
	if a.conn == nil {
		return
	}
	enc := json.NewEncoder(a.conn)
	_ = enc.Encode(msg)
}

func (a *macApp) setToast(msg string) {
	a.statusMsg = msg
	a.statusUntil = time.Now().Add(4 * time.Second)
}

func (a *macApp) toast(msg string) {
	select {
	case a.toastCh <- msg:
	case <-a.closeCh:
	}
}

func (a *macApp) currentState() macState {
	st := macState{
		DashboardURL: a.opts.DashboardURL,
		SyncDir:      a.opts.SyncDir,
		ConfigPath:   a.opts.ConfigPath,
		LogFile:      a.opts.LogFile,
		DebugOn:      a.opts.debugEnabled(),
		LogsOpen:     a.logsOpen,
		StatusMsg:    a.statusMsg,
	}
	if a.opts.LinkStatus != nil {
		st.LinkState, st.LinkDetail = a.opts.LinkStatus()
	}
	if a.logsOpen {
		st.Logs = logLines()
	}
	return st
}

func (a *macApp) pushState(force bool) {
	st := a.currentState()
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	if !force && string(b) == a.lastState {
		return
	}
	a.lastState = string(b)
	a.send(macMsg{Type: "state", State: &st})
}

func (a *macApp) readLoop() {
	dec := json.NewDecoder(a.conn)
	for {
		var m macClientMsg
		if err := dec.Decode(&m); err != nil {
			a.markReady(fmt.Errorf("desktop helper disconnected"))
			close(a.readerDone)
			return
		}
		switch m.Type {
		case "ready":
			a.helperReady.Store(true)
			a.markReady(nil)
		case "action":
			select {
			case a.actCh <- action(m.Action):
			case <-a.closeCh:
				return
			}
		}
	}
}

func (a *macApp) run() {
	defer close(a.doneCh)
	defer func() {
		if a.conn != nil {
			_ = a.conn.Close()
		}
	}()
	go a.readLoop()

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	a.pushState(true)
	if a.opts.ShowWindow {
		a.send(macMsg{Type: "show"})
	}
	for {
		select {
		case <-a.closeCh:
			a.send(macMsg{Type: "quit"})
			return
		case act := <-a.actCh:
			if act == "quit" {
				a.opts.quit()
				continue
			}
			a.dispatch(act)
			a.pushState(true)
		case msg := <-a.toastCh:
			a.setToast(msg)
			a.pushState(true)
		case <-a.showCh:
			a.send(macMsg{Type: "show"})
		case <-ticker.C:
			if a.statusMsg != "" && time.Now().After(a.statusUntil) {
				a.statusMsg = ""
				a.statusUntil = time.Time{}
			}
			a.pushState(false)
		case <-a.readerDone:
			select {
			case <-a.closeCh:
			default:
				if a.helperReady.Load() {
					a.opts.quit()
				}
			}
			return
		}
	}
}

func (a *macApp) dispatch(act action) {
	switch act {
	case actOpenDashboard:
		if err := a.opts.openURL(a.opts.DashboardURL); err != nil {
			a.setToast("open failed: " + err.Error())
		} else {
			a.setToast("opened dashboard in browser")
		}
	case actCopyDashboard:
		a.setToast("copied dashboard address")
	case "copy-failed":
		a.setToast("copy failed: clipboard unavailable")
	case actOpenSync:
		if err := a.opts.openFolder(a.opts.SyncDir); err != nil {
			a.setToast("open failed: " + err.Error())
		} else {
			a.setToast("opened sync folder")
		}
	case actOpenConfig:
		if err := a.opts.openConfigFolder(); err != nil {
			a.setToast("open failed: " + err.Error())
		} else {
			a.setToast("opened config folder")
		}
	case actToggleDebug:
		on := !a.opts.debugEnabled()
		if err := a.opts.setDebug(on); err != nil {
			a.setToast("debug toggle failed: " + err.Error())
		} else if on {
			a.setToast("debug mode on (live; saved)")
		} else {
			a.setToast("debug mode off (live; saved)")
		}
	case actToggleLogs:
		a.logsOpen = !a.logsOpen
	case actShareExe:
		go a.shareExe()
	}
}

func (a *macApp) close() {
	a.closeOnce.Do(func() {
		close(a.closeCh)
		select {
		case <-a.doneCh:
		case <-time.After(2 * time.Second):
		}
		select {
		case <-a.procDone:
		case <-time.After(2 * time.Second):
			if a.cmd != nil && a.cmd.Process != nil {
				_ = a.cmd.Process.Kill()
			}
			<-a.procDone
		}
		if a.sockDir != "" {
			_ = os.RemoveAll(a.sockDir)
		}
	})
}
