//go:build windows

// Windows direct-link backend: WiFi Direct via WinRT
// (Windows.Devices.WiFiDirect), driven from Go through an embedded
// PowerShell 5.1 script (PowerShell projects WinRT types; Go does not
// without cgo+COM).
//
// v1 scope — ADVERTISE ONLY (Windows is always the group owner):
//
//   - WiFiDirectAdvertisementPublisher in autonomous group-owner +
//     legacy mode: legacy mode is what makes the group connectable by
//     non-WinRT peers (wpa_supplicant) and runs Windows' own DHCP on
//     the group (192.168.137.x style) — joiners get addresses without
//     any IP work on this side.
//   - The ChunkDrop marker rides the legacy SSID and a vendor
//     information element (OUI 50:6F:9A): WinRT does not expose a
//     settable WPS DeviceName, so Linux peers identify + arbitrate us
//     by the SSID / IE bytes (wpa_supplicant surfaces the custom IE as
//     Peer.VSIE).
//   - Joining a peer's group from Windows (WiFiDirectDevice client
//     role) is deliberately NOT in v1 — it is the riskiest API surface
//     and is device-test-gated (see docs/DEVICE-TESTS.md). Until it
//     lands, Windows ↔ Windows cannot link automatically.
//
// The publisher lives as long as the script process lives; the Go side
// kills the script process on Down, which stops the advertisement —
// the radio is never left advertising behind the engine's back.

package direct

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const createNoWindow = 0x08000000

// hideChildConsole keeps Windows from allocating a console window for
// the PowerShell helper processes (Probe/Link otherwise flash a black
// window on every spawn/retry).
func hideChildConsole(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	return cmd
}

// syncBuffer is a goroutine-safe bytes.Buffer for capturing the child
// process's stderr while the Link loop may read it concurrently.
type syncBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	b.buf = append(b.buf, p...)
	b.mu.Unlock()
	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

type winBackend struct {
	mu         sync.Mutex
	busy       bool // one Link at a time (until its cleanup finishes)
	cmd        *exec.Cmd
	scriptPath string
}

// NewBackend builds the OS backend for this platform (nil = none).
func NewBackend() Backend { return &winBackend{} }

func (b *winBackend) Name() string { return "winrt" }

// CanJoin: v1 advertises only — the client role is device-test-gated.
func (b *winBackend) CanJoin() bool { return false }

func (b *winBackend) Probe(ctx context.Context) (bool, string) {
	if _, err := exec.LookPath("powershell"); err != nil {
		return false, "Windows PowerShell not found (needed to drive the WinRT Wi-Fi Direct API)"
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := hideChildConsole(exec.CommandContext(pctx, "powershell",
		"-NoProfile", "-NonInteractive",
		"-EncodedCommand", encodePowerShellCommand(probeScript)))
	var stderr syncBuffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if errors.Is(pctx.Err(), context.DeadlineExceeded) {
		return false, probeFailureDetail(-1, true, stderr.String())
	}
	if err == nil {
		return true, ""
	}
	if ctx.Err() != nil {
		return false, "WinRT Wi-Fi Direct probe canceled"
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return false, probeFailureDetail(ee.ExitCode(), false, stderr.String())
	}
	return false, fmt.Sprintf("Windows PowerShell probe failed: %v", err)
}

func (b *winBackend) Link(ctx context.Context, self Self, onState func(string, string), onIface func(string)) error {
	// Single-flight: b.busy covers the whole Link + cleanup lifetime
	// (b.cmd alone could be cleared by Down before the process exits).
	b.mu.Lock()
	if b.busy {
		b.mu.Unlock()
		return fmt.Errorf("link already in progress")
	}
	b.busy = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.busy = false
		b.mu.Unlock()
	}()

	if ctx.Err() != nil {
		return nil
	}
	onState(StateSearching, "")
	// Marker WITHOUT -C: Windows v1 cannot join, and the peer reads
	// the missing flag as "this peer is the group owner, join it".
	marker := self.Marker(false)

	// A unique temp script per session: two engines/profiles on the
	// same machine must not write over each other's script.
	f, err := os.CreateTemp("", "chunkdrop-direct-advertise-*.ps1")
	if err != nil {
		return fmt.Errorf("create publisher script: %w", err)
	}
	script := f.Name()
	defer func() { _ = os.Remove(script) }()
	if _, err := f.WriteString(advertiseScript); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", script, err)
	}
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return fmt.Errorf("chmod %s: %w", script, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", script, err)
	}

	cmd := hideChildConsole(exec.CommandContext(ctx, "powershell",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-File", script, "-Marker", marker))
	var stderr syncBuffer
	cmd.Stderr = &stderr
	// Own pipe: assigning io.PipeWriter to Stdout makes os/exec copy the
	// child's output into it and Wait waits for that copy to finish, so
	// reading the last protocol lines can never race Wait closing a
	// StdoutPipe. The Wait goroutine closes pw after Wait so the
	// scanner sees EOF once all output has been written.
	pr, pw := io.Pipe()
	cmd.Stdout = pw

	// Register + start under one lock so Down (stop or the post-exit
	// safety net) can never observe the command without its process.
	b.mu.Lock()
	if ctx.Err() != nil {
		b.mu.Unlock()
		_ = pr.Close()
		_ = pw.Close()
		return nil
	}
	b.cmd = cmd
	b.scriptPath = script
	err = cmd.Start()
	if err != nil {
		b.cmd, b.scriptPath = nil, ""
		b.mu.Unlock()
		_ = pr.Close()
		_ = pw.Close()
		return fmt.Errorf("start publisher: %w (PowerShell execution policy?)", err)
	}
	b.mu.Unlock()

	procDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = pw.Close()
		close(procDone)
	}()

	// Scanner stops promptly when Link returns even if its channel is
	// full — no goroutine left blocked after teardown.
	done := make(chan struct{})
	lines := make(chan string, 8)
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		defer close(lines)
		s := bufio.NewScanner(pr)
		s.Buffer(make([]byte, 0, 64*1024), 64*1024)
		for s.Scan() {
			select {
			case lines <- s.Text():
			case <-done:
				return
			}
		}
	}()

	cleanup := func() {
		close(done)
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		// Unblock exec's output copy / parser if the scanner already
		// left, then wait for Wait to reap the child.
		_ = pr.Close()
		select {
		case <-procDone:
		case <-time.After(teardownTimeout):
		}
		select {
		case <-scanDone:
		case <-time.After(teardownTimeout):
		}
		_ = os.Remove(script)
		b.mu.Lock()
		if b.cmd == cmd {
			b.cmd = nil
		}
		if b.scriptPath == script {
			b.scriptPath = ""
		}
		b.mu.Unlock()
	}
	defer cleanup()

	// Group-interface watcher: when a legacy client connects, Windows
	// brings up a "Local Area Connection*" virtual adapter with an
	// IPv4 (the group's DHCP side). Report the first one so the state
	// turns honest ("up"). Nothing here changes radio state.
	ifaceCtx, ifaceCancel := context.WithCancel(ctx)
	defer ifaceCancel()
	newIface := make(chan string, 1)
	go watchGroupIface(ifaceCtx, newIface)

	advertised := false
	warn := ""
	waitExited := func() {
		select {
		case <-procDone:
		case <-time.After(teardownTimeout):
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case name := <-newIface:
			onIface(name)
		case line, ok := <-lines:
			if !ok {
				waitExited()
				msg := stderrTailFrom(stderr.String())
				if !advertised {
					return fmt.Errorf("publisher exited before starting: %s", nonEmpty(msg, "(no stderr)"))
				}
				return fmt.Errorf("publisher exited: %s", nonEmpty(msg, "(no stderr)"))
			}
			p := parseWinLine(line)
			switch p.kind {
			case "started":
				advertised = true
				onState(StateSearching, winAdvertisingDetail(warn))
			case "failed":
				return fmt.Errorf("%s", nonEmpty(p.value, "publisher failed"))
			case "warn":
				warn = p.value
				onState(StateSearching, p.value)
			case "status":
				if winStatusFatal(p.value) {
					return fmt.Errorf("publisher status changed to %s", p.value)
				}
			}
		}
	}
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// watchGroupIface polls for a Wi-Fi Direct group adapter with an IPv4
// address — the legacy group adapter once a client connected. Pre-
// existing adapters are checked too (an adapter may linger across a
// quick link restart), non-group interfaces are ignored, and at most
// one name is reported.
func watchGroupIface(ctx context.Context, out chan<- string) {
	check := func() bool {
		ifaces, err := net.Interfaces()
		if err != nil {
			return false
		}
		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			if !groupAdapterName(ifc.Name) {
				continue
			}
			addrs, err := ifc.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLinkLocalUnicast() {
					select {
					case out <- ifc.Name:
					default:
					}
					return true
				}
			}
		}
		return false
	}
	if check() {
		return
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if check() {
				return
			}
		}
	}
}

// Down stops the advertisement by killing the publisher process (the
// WinRT publisher dies with its process — nothing persists in the
// radio) and removes the temp script. Idempotent.
func (b *winBackend) Down() error {
	b.mu.Lock()
	cmd, script := b.cmd, b.scriptPath
	b.cmd, b.scriptPath = nil, ""
	b.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if script != "" {
		_ = os.Remove(script)
	}
	// Wait is owned by Link's cleanup goroutine; the killed process is
	// reaped there (Link's defer runs even when Down beats it).
	return nil
}
