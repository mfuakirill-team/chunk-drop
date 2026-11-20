//go:build windows

// Windows direct-link backend: WiFi Direct via WinRT
// (Windows.Devices.WiFiDirect), driven from Go through an embedded
// PowerShell 5.1 script (PowerShell projects WinRT types; Go does not
// without cgo+COM).
//
// v1 scope — ADVERTISE ONLY (Windows is always the group owner):
//
//   - WiFiDirectAdvertisementPublisher with LegacySettingsEnabled:
//     the "legacy" mode is what makes the group connectable by
//     non-WinRT peers (wpa_supplicant) and runs Windows' own DHCP on
//     the group (192.168.137.x style) — joiners get addresses without
//     any IP work on this side.
//   - The ChunkDrop marker rides the legacy SSID (and, when accepted,
//     a vendor information element): WinRT does not expose a settable
//     WPS DeviceName, so Linux peers identify + arbitrate us by the
//     IE/SSID bytes.
//   - Joining a peer's group from Windows (WiFiDirectDevice client
//     role) is deliberately NOT in v1 — it is the riskiest API surface
//     and is device-test-gated (see docs/DEVICE-TESTS.md). Until it
//     lands, Windows ↔ Windows cannot link automatically.
//
// The publisher lives as long as this process lives; the Go side
// kills the script process on Down, which stops the advertisement —
// the radio is never left advertising behind the engine's back.

package direct

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// advertiseScript is the long-running PowerShell script: starts the
// publisher, reports STARTED, then heartbeats STATUS lines (the Go
// side notices a dead pipe). Line protocol: STARTED / STATUS <state> /
// WARN <msg> / FAILED <msg>.
const advertiseScript = `param([string]$Marker = "ChunkDrop-00000000")
$ErrorActionPreference = 'Stop'
function Say($msg) { [Console]::Out.WriteLine($msg); [Console]::Out.Flush() }
try {
  $pub = New-Object Windows.Devices.WiFiDirect.WiFiDirectAdvertisementPublisher
  # Legacy mode: connectable by wpa_supplicant-style peers AND runs
  # the built-in DHCP server on the group.
  $pub.LegacySettingsEnabled = $true
  $pub.Advertisement.LegacySettings.Ssid = $Marker
  try {
    $ie = New-Object Windows.Devices.WiFiDirect.WiFiDirectInformationElement
    $ie.Oui = [byte[]]@(0x50,0x6F,0x9A)  # Wi-Fi Alliance vendor OUI
    $ie.OuiType = 0x11
    $ie.Value = [System.Text.Encoding]::UTF8.GetBytes($Marker)
    $null = $pub.Advertisement.InformationElements.Append($ie)
  } catch {
    Say "WARN vendor IE rejected: $($_.Exception.Message) (SSID still carries the marker)"
  }
  $pub.Start()
  if ("$($pub.State)" -ne 'Started') { throw "publisher did not start: $($pub.State)" }
  Say "STARTED"
  while ($true) {
    Start-Sleep -Seconds 10
    Say "STATUS $($pub.State)"
  }
} catch {
  Say "FAILED $($_.Exception.Message)"
  exit 1
}
`

type winBackend struct {
	mu         sync.Mutex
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
	// One spawn checks both gates: the WinRT Wi-Fi Direct projection
	// (Windows 10+) and a visible 802.11 adapter.
	code := probeExit(ctx)
	switch code {
	case 0:
		return true, ""
	case 3:
		return false, "no 802.11 Wi-Fi adapter visible to Windows"
	default:
		return false, "WinRT Wi-Fi Direct types unavailable — Windows 10+ required"
	}
}

// probeExit isolates the probe command (kept separate to stay cheap to
// read): 0 = ok, 2 = no WinRT types, 3 = no Wi-Fi adapter, 1 = other.
// Order matters: the adapter check runs FIRST and the WinRT type load
// is wrapped in try/catch — a statement-level failure inside -Command
// does not stop the next statement, so an unwrapped type-load error
// would let the script fall through to a misleading exit code.
func probeExit(ctx context.Context) int {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell",
		"-NoProfile", "-NonInteractive",
		"-Command", `$a = Get-NetAdapter -ErrorAction SilentlyContinue | Where-Object { $_.MediaType -like '*802.11*' }; if (-not $a) { exit 3 }; try { [void][Windows.Devices.WiFiDirect.WiFiDirectAdvertisementPublisher] } catch { exit 2 }; exit 0`)
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if ok := asExitError(err, &ee); ok {
			return ee.ExitCode()
		}
		return 2
	}
	return 0
}

func asExitError(err error, target **exec.ExitError) bool {
	ee, ok := err.(*exec.ExitError)
	if ok {
		*target = ee
	}
	return ok
}

func (b *winBackend) Link(ctx context.Context, self Self, onState func(string, string), onIface func(string)) error {
	// Single-flight: b.cmd is non-nil exactly while a Link is live —
	// every exit path (Down from stopLink, Down from the manager's
	// post-error safety net) nils it.
	b.mu.Lock()
	if b.cmd != nil {
		b.mu.Unlock()
		return fmt.Errorf("link already in progress")
	}
	b.mu.Unlock()

	onState(StateSearching, "")
	// Marker WITHOUT -C: Windows v1 cannot join, and the peer reads
	// the missing flag as "this peer is the group owner, join it".
	marker := self.Marker(false)

	script := filepath.Join(os.TempDir(), "chunkdrop-direct-advertise.ps1")
	if err := os.WriteFile(script, []byte(advertiseScript), 0600); err != nil {
		return fmt.Errorf("write %s: %w", script, err)
	}
	b.mu.Lock()
	b.scriptPath = script
	b.mu.Unlock()

	cmd := exec.CommandContext(ctx, "powershell",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-File", script, "-Marker", marker)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("publisher pipe: %w", err)
	}
	// Register the process BEFORE starting it: Down (stop or the
	// post-exit safety net) must never miss it, whatever the timing.
	b.mu.Lock()
	b.cmd = cmd
	b.mu.Unlock()
	if err := cmd.Start(); err != nil {
		b.mu.Lock()
		if b.cmd == cmd {
			b.cmd = nil
		}
		b.mu.Unlock()
		return fmt.Errorf("start publisher: %w (PowerShell execution policy?)", err)
	}

	lines := make(chan string, 8)
	go func() {
		s := bufio.NewScanner(out)
		s.Buffer(make([]byte, 0, 64*1024), 64*1024)
		for s.Scan() {
			lines <- s.Text()
		}
		close(lines)
	}()

	// Group-interface watcher: when a legacy client connects, Windows
	// brings up a "Local Area Connection*" virtual adapter with an
	// IPv4 (the group's DHCP side). Report the first one so the state
	// turns honest ("up"). Nothing here changes radio state.
	newIface := make(chan string, 1)
	go watchGroupIface(ctx, newIface)

	advertised := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case name := <-newIface:
			onIface(name)
		case line, ok := <-lines:
			if !ok {
				if !advertised {
					return fmt.Errorf("publisher exited before starting: %s", stderrTail(&stderr))
				}
				return fmt.Errorf("publisher exited: %s", stderrTail(&stderr))
			}
			switch {
			case line == "STARTED":
				advertised = true
				onState(StateSearching,
					"advertising — waiting for another engine to join (this Windows build only advertises)")
			case strings.HasPrefix(line, "FAILED"):
				return fmt.Errorf("%s", strings.TrimPrefix(line, "FAILED "))
			case strings.HasPrefix(line, "WARN"):
				onState(StateSearching, strings.TrimPrefix(line, "WARN "))
			case strings.HasPrefix(line, "STATUS Stopped"):
				return fmt.Errorf("publisher stopped unexpectedly")
			}
		}
	}
}

// watchGroupIface polls for an adapter that appeared since Link
// started and has an IPv4 — the legacy group adapter once a client
// connected. Reports at most one name.
func watchGroupIface(ctx context.Context, out chan<- string) {
	known := map[string]bool{}
	if ifaces, err := net.Interfaces(); err == nil {
		for _, ifc := range ifaces {
			known[ifc.Name] = true
		}
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ifaces, err := net.Interfaces()
			if err != nil {
				continue
			}
			for _, ifc := range ifaces {
				if known[ifc.Name] || ifc.Flags&net.FlagUp == 0 {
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
						return
					}
				}
			}
		}
	}
}

// groupAdapterName matches the naming pattern of Windows' Wi-Fi
// Direct virtual adapters ("Local Area Connection* 12", the WinRT
// API surface also calls them "Wi-Fi Direct … Virtual Adapter").
func groupAdapterName(name string) bool {
	n := strings.ToLower(name)
	return strings.Contains(n, "local area connection*") || strings.Contains(n, "wi-fi direct")
}

func stderrTail(buf *bytes.Buffer) string {
	s := strings.TrimSpace(buf.String())
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	if s == "" {
		return "(no stderr)"
	}
	return s
}

// Down stops the advertisement by killing the publisher process (the
// WinRT publisher dies with its process — nothing persists in the
// radio) and removes the temp script. Idempotent.
func (b *winBackend) Down() error {
	b.mu.Lock()
	cmd, script := b.cmd, b.scriptPath
	b.cmd = nil
	b.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}
	if script != "" {
		_ = os.Remove(script)
	}
	// The publisher may also have been killed via CommandContext —
	// either way the advertisement stops with the process.
	return nil
}
