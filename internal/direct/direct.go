// Package direct manages the WiFi Direct ("Direct link") radio link
// between engines — the mesh path for peers who are on DIFFERENT WiFi
// networks (or mobile data) and cannot reach each other over LAN, but
// can form a peer-to-peer Wi-Fi link while each KEEPS its own normal
// WiFi connection up.
//
// Design (docs/USAGE.md "Direct link", feature D):
//
//   - engine↔engine only. WiFi Direct has no browser/phone-side
//     story: iPhone and macOS cannot join. Everything else (hub,
//     LAN discovery, relay) keeps working for those peers.
//   - The link is a SECOND network interface created next to the
//     normal WiFi connection — it never replaces or tears it down.
//     A driver that cannot do STA + P2P concurrently is reported as
//     unsupported and the radio is left alone entirely.
//   - Rendezvous is fully offline: no hub involvement ever. Peers
//     find each other by the ChunkDrop marker advertised in the Wi-Fi
//     Direct beacon (device name on Linux, vendor IE + legacy SSID on
//     Windows) and the mesh (discovery beacons, syncmesh pulls) flows
//     over the P2P interface automatically — discovery already
//     broadcasts on every up IPv4 interface.
//   - Role arbitration is deterministic and hub-free, inside the
//     backends (see Arbitration below). Pairing (WPS) is transport,
//     not trust: every HTTP request on the link is group-key gated
//     exactly like on the LAN.
//   - Persistent: once up, the link stays while both engines run;
//     syncmesh simply sees another interface with peers on it.
//
// The OS plumbing differs per platform (Linux: wpa_supplicant P2P over
// D-Bus; Windows: WinRT WiFiDirectAdvertisementPublisher via
// PowerShell) and lives behind the Backend interface — registered by
// GOOS at engine startup; a nil backend reports "unsupported" honestly
// instead of pretending.
//
// Arbitration (marker protocol):
//
// Each engine advertises the marker "ChunkDrop-<id8>" where id8 is the
// first 8 hex chars of its persistent device ID, suffixed "-C" when
// that engine CAN take the client role. Decision table, evaluated
// independently on each side when a peer is discovered:
//
//   - peer lacks "-C" (Windows v1: advertise-only) → the peer is
//     necessarily the group owner; we join it.
//   - both can join → the lexicographically SMALLER id8 becomes group
//     owner and starts advertising a group; the other joins it. Both
//     sides reach the same conclusion, so no negotiation needed.
//   - neither can join (Windows ↔ Windows) → both just advertise and
//     report honestly that a link needs a later build or a manual
//     join.
package direct

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"
)

// States of the link manager (mirrored in the dashboard and /api/direct).
const (
	// StateOff: the user toggle is off — nothing touches the radio.
	StateOff = "off"
	// StateUnsupported: the OS/driver cannot run a direct link
	// concurrently with the normal WiFi. Loud, with a Detail —
	// never a silent half-broken state.
	StateUnsupported = "unsupported"
	// StateSearching: enabled and listening for a ChunkDrop peer.
	StateSearching = "searching"
	// StateGroupOwner: this engine advertises the P2P group.
	StateGroupOwner = "group-owner"
	// StateClient: this engine is joining the peer's group.
	StateClient = "client"
	// StateUp: peers associated and reachable over the P2P interface.
	StateUp = "up"
)

// linkStates is the vocabulary a backend may report through Link's
// onState callback (off/unsupported remain manager-owned).
var linkStates = map[string]bool{
	StateSearching:  true,
	StateGroupOwner: true,
	StateClient:     true,
	StateUp:         true,
}

// DetailNilBackend: no OS link manager is compiled in / registered.
const DetailNilBackend = "direct link bring-up not implemented on this OS yet"

// MarkerPrefix identifies ChunkDrop engines in the WiFi Direct beacon:
// the device name (Linux) or the legacy SSID / vendor IE payload
// (Windows) reads "ChunkDrop-<id8>" (+ "-C" when the engine can join).
const MarkerPrefix = "ChunkDrop-"

// Status is the manager's full observable state, returned by Status()
// and serialized by GET /api/direct.
type Status struct {
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
	Enabled   bool   `json:"enabled"`
	Supported bool   `json:"supported"`
}

// Self carries this engine's mesh identity into the backend: ID is the
// persistent device ID (hex), Name the hostname.
type Self struct {
	ID   string
	Name string
}

// ID8 is the first 8 hex chars of the device ID — the marker suffix.
func (s Self) ID8() string {
	if len(s.ID) > 8 {
		return s.ID[:8]
	}
	return s.ID
}

// Marker builds this engine's beacon marker. canJoin is a backend
// property (Linux: always true; Windows v1: false).
func (s Self) Marker(canJoin bool) string { return Marker(s.ID8(), canJoin) }

// Marker assembles the wire form; see package comment for the format.
func Marker(id8 string, canJoin bool) string {
	m := MarkerPrefix + strings.ToLower(id8)
	if canJoin {
		m += "-C"
	}
	return m
}

// markerRE parses a marker wherever it is embedded (device name, IE
// bytes decoded, SSID): id8 then optionally the join-capability flag,
// followed by a non-hex boundary so "ChunkDrop-abcdef12" does not
// swallow a longer hex run around it.
var markerRE = regexp.MustCompile(`(?i)` + MarkerPrefix + `([0-9a-f]{8})(-C)?([^0-9a-f]|$)`)

// ParseMarker extracts (id8 lowercased, peerCanJoin) from any string
// that may contain the marker (device name, SSID, IE payload).
func ParseMarker(s string) (id8 string, canJoin bool, ok bool) {
	m := markerRE.FindStringSubmatch(s)
	if m == nil {
		return "", false, false
	}
	return strings.ToLower(m[1]), m[2] == "-C", true
}

// ParseMarkerIEs scans concatenated IE payloads (the raw Information
// Element bytes a peer's beacon carries) for the marker. Windows does
// not advertise a settable device name, so its marker rides the
// legacy SSID / vendor IE — always present in the beacon bytes.
func ParseMarkerIEs(ies [][]byte) (string, bool, bool) {
	var all []byte
	for _, ie := range ies {
		all = append(all, ie...)
	}
	return ParseMarker(string(all))
}

// Backend is the per-OS link bring-up. The manager owns ALL policy
// (probe cadence, link lifecycle, states); a Backend is an actuator
// that runs the link and reports through callbacks. Arbitration (GO
// vs client) lives INSIDE the backend — only the OS layer knows
// whether it can join or only advertise.
type Backend interface {
	// Name identifies the backend in logs ("wpa_supplicant", "winrt").
	Name() string
	// CanJoin reports whether this backend can take the CLIENT role
	// (join a peer's group). false = advertise/group-owner only.
	CanJoin() bool
	// Probe reports whether a direct link is possible AT ALL on this
	// host right now. Must never change radio state, must stay cheap
	// (the manager re-probes on a slow timer). A false return carries
	// a human Detail (the reason).
	Probe(ctx context.Context) (ok bool, detail string)
	// Link blocks, maintaining the link until ctx is canceled. It
	// reports state transitions (searching → group-owner|client → up)
	// through onState and the group's network interface name through
	// onIface once that interface exists — the engine's discovery and
	// sync then flow over it automatically. An error return is a
	// failed link attempt (the manager retries with a backoff).
	Link(ctx context.Context, self Self, onState func(state, detail string), onIface func(iface string)) error
	// Down tears down whatever Link left holding the radio (group,
	// publisher, child process). The manager calls it after stop AND
	// after a spontaneous Link exit, before the retry backoff. Must
	// be idempotent and safe with nothing held.
	Down() error
}

// linkRestartBackoffDefault is how long the manager waits after a
// failed link attempt before retrying (per-manager; tests shorten it).
const linkRestartBackoffDefault = 10 * time.Second

// maintainIntervalDefault drives the reconciliation loop (the engine
// keeps the 3 s default; tests shorten it).
const maintainIntervalDefault = 3 * time.Second

// probeInterval is the slow re-probe while unsupported: hardware
// (a USB Wi-Fi dongle) or services (wpa_supplicant) can appear
// without an engine restart.
const probeInterval = 60 * time.Second

// teardownTimeout bounds backend cleanup calls (D-Bus round trips,
// child-process wait) so a wedged daemon or dying helper cannot hang
// the manager's reconciliation loop.
const teardownTimeout = 3 * time.Second

// Manager is the link state machine. Create with New, start with Run.
// All methods are safe for concurrent use (the HTTP handlers and the
// run loop race on everything).
type Manager struct {
	logf func(string, ...any)

	mu        sync.Mutex
	backend   Backend
	self      Self
	enabled   bool
	support   bool
	probed    bool // a probe has run (vs. never-probed placeholder)
	detail    string
	state     string
	lastProbe time.Time

	// reconcile serializes maintain() calls: SetEnabled/SetBackend,
	// the Run tick and a link goroutine's exit reconcile must not
	// interleave stale reads (a stale !enabled snapshot could tear
	// down a link a newer reconcile just started).
	reconcile sync.Mutex

	// link lifecycle: at most one Link goroutine at a time.
	parentCtx   context.Context
	linkCancel  context.CancelFunc
	linkGen     int
	linkRunning bool
	linkStop    time.Time // when the last link goroutine exited

	stopProbe chan struct{}
	once      sync.Once

	// kick nudges the Run loop to reconcile immediately (a link
	// goroutine exited → maybe restart). Buffered, never blocks; if
	// Run has already exited the kick is simply dropped — nothing
	// ever reconciles (or logs) after the loop is gone.
	kick chan struct{}

	// Tunables (per-manager so tests can speed the loop up without
	// racing other managers).
	maintainTick   time.Duration
	restartBackoff time.Duration
}

// New builds a manager. enabled is the user toggle (config
// wifi_direct / CLI --wifi-direct: "off" = false). backend may be nil
// (no OS plumbing on this OS) — the manager then reports unsupported
// with DetailNilBackend instead of pretending.
func New(enabled bool, self Self, logf func(string, ...any), backend Backend) *Manager {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Manager{
		logf:           logf,
		self:           self,
		backend:        backend,
		enabled:        enabled,
		state:          StateOff,
		stopProbe:      make(chan struct{}),
		kick:           make(chan struct{}, 1),
		maintainTick:   maintainIntervalDefault,
		restartBackoff: linkRestartBackoffDefault,
	}
}

// SetBackend swaps the OS actuator in (registered before Run in the
// engine; also how tests inject fakes). Any running link is stopped
// first; the new backend is probed on the next maintain.
func (m *Manager) SetBackend(b Backend) {
	// Serialize with maintain(): swap + old-link teardown must not
	// interleave with a reconcile that already read the old backend.
	m.reconcile.Lock()
	m.stopLink()
	m.mu.Lock()
	m.backend = b
	m.probed = false // a new backend must be re-probed
	m.mu.Unlock()
	m.reconcile.Unlock()
	m.maintain()
}

// SetEnabled applies the user toggle ("auto" = true, "off" = false).
// Disabling stops the link and drops any capability claim; enabling
// re-probes and resumes.
func (m *Manager) SetEnabled(on bool) {
	m.mu.Lock()
	if m.enabled == on {
		m.mu.Unlock()
		return
	}
	m.enabled = on
	m.logf("direct link → %s", map[bool]string{true: "on", false: "off"}[on])
	if on {
		// Re-enabling is a user decision, not a retry: ignore any
		// failed-attempt backoff and start the link immediately.
		m.linkStop = time.Time{}
		// Reconcile on the Run loop, NOT here: enabling may need a
		// probe first, and probing can cost a process spawn (Windows
		// PowerShell) that must never stall the HTTP handler.
		m.mu.Unlock()
		m.notifyKick()
		return
	}
	m.mu.Unlock()
	m.maintain()
}

// Enabled reports the toggle state.
func (m *Manager) Enabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled
}

// Status snapshots the manager state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{
		State:     m.state,
		Detail:    m.detail,
		Enabled:   m.enabled,
		Supported: m.support,
	}
}

// Run drives the manager until ctx is canceled: a fast maintenance
// loop (3 s) that reconciles the desired state (enabled × capability)
// with the actual link goroutine, plus a slow re-probe (60 s) while
// unsupported. Everything else is event-driven (SetBackend /
// SetEnabled refresh immediately).
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	m.parentCtx = ctx
	m.mu.Unlock()
	m.maintain()
	t := time.NewTicker(m.maintainTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopProbe:
			return
		case <-m.kick:
			m.maintain()
		case <-t.C:
			m.maintain()
		}
	}
}

// notifyKick nudges the Run loop (never blocks, no-op once Run has
// exited — nothing reconciles or logs behind a dead loop).
func (m *Manager) notifyKick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// maintain is the single reconciliation point: look at enabled ×
// backend × probe freshness and land on the honest state, starting or
// stopping the link goroutine as needed. Called from Run, SetBackend
// and SetEnabled — never concurrently mutated elsewhere.
func (m *Manager) maintain() {
	m.reconcile.Lock()
	defer m.reconcile.Unlock()

	m.mu.Lock()
	backend, enabled := m.backend, m.enabled
	probed, support := m.probed, m.support
	sinceProbe := time.Since(m.lastProbe)
	parent := m.parentCtx
	m.mu.Unlock()

	if !enabled {
		// Off touches nothing: stop the link and report NO capability
		// claims — an off manager started from config and one toggled
		// off look exactly alike.
		m.stopLink()
		m.mu.Lock()
		m.support, m.probed = false, false
		m.mu.Unlock()
		m.set(StateOff, "")
		return
	}
	if backend == nil {
		m.stopLink()
		m.set(StateUnsupported, DetailNilBackend)
		return
	}
	// Probe only when stale: never probed, or unsupported long enough
	// for hardware/services to have changed (probing can cost a
	// process spawn on Windows — not a 3 s tick job).
	if !probed || (!support && sinceProbe > probeInterval) {
		ctx := parent
		if ctx == nil {
			ctx = context.Background()
		}
		ok, detail := backend.Probe(ctx)
		m.mu.Lock()
		m.probed = true
		m.lastProbe = time.Now()
		m.support = ok
		m.mu.Unlock()
		if !ok {
			m.stopLink()
			if detail == "" {
				detail = "direct link not supported on this host"
			}
			m.set(StateUnsupported, detail)
			return
		}
	}
	m.mu.Lock()
	support = m.support
	m.mu.Unlock()
	if !support {
		return // still unsupported, probe not stale yet
	}

	// Capable host, enabled: keep exactly one link goroutine running.
	m.mu.Lock()
	running := m.linkRunning
	neverRan := m.linkStop.IsZero()
	sinceStop := time.Since(m.linkStop)
	parentNow := m.parentCtx
	m.mu.Unlock()
	if running {
		return
	}
	// A canceled parent (engine shutting down) never restarts the
	// link — including from a link goroutine's own exit reconcile.
	if parentNow != nil && parentNow.Err() != nil {
		return
	}
	if !neverRan && sinceStop < m.restartBackoff {
		return // a failed attempt is backing off; retry later
	}
	m.startLink(backend)
}

// startLink spawns the backend's Link goroutine with its own context
// (canceled by stopLink). The backend drives states through the
// callbacks; a Link exit without cancel is an error (the manager logs
// it into the detail and restarts after the backoff).
func (m *Manager) startLink(b Backend) {
	m.mu.Lock()
	parent := m.parentCtx
	if parent == nil {
		parent = context.Background()
	}
	m.linkStop = time.Time{}
	ctx, cancel := context.WithCancel(parent)
	m.linkCancel, m.linkRunning = cancel, true
	self := m.self
	gen := m.linkGen + 1
	m.linkGen = gen
	m.mu.Unlock()

	m.set(StateSearching, "")
	m.logf("direct link: starting (%s backend)", b.Name())
	go func() {
		defer func() {
			m.mu.Lock()
			m.linkRunning = false
			if ctx.Err() == nil {
				// Spontaneous exit (not a policy stop): stamp the
				// backoff so a broken backend cannot hot-loop. A
				// canceled exit must NOT stamp it — SetEnabled(true)
				// clears the stamp to start immediately, and this
				// defer can run after that clear.
				m.linkStop = time.Now()
			}
			if m.linkGen == gen {
				m.linkCancel = nil
			}
			wasLatest := m.linkGen == gen
			m.mu.Unlock()
			// Reconcile soon so a disable→enable flip (or a
			// SetBackend swap) that raced this very exit does not
			// wait for the next tick. Via the Run loop's kick — the
			// loop owns reconciliation, and if it is already gone
			// (shutdown) the kick is dropped instead of reconciling
			// (and logging) behind a dead loop.
			if wasLatest {
				m.notifyKick()
			}
		}()
		err := b.Link(ctx, self, m.onLinkState, m.onIface)
		// Always release what Link left holding the radio or the
		// process table (idempotent; covers every exit reason,
		// including races with stopLink's own Down). linkRunning is
		// still true here, so no new link can race this teardown.
		b.Down()
		if ctx.Err() != nil {
			return // stopped by policy — nothing more to report
		}
		if err != nil {
			m.onLinkState(StateSearching, "link error: "+err.Error())
		} else {
			m.onLinkState(StateSearching, "link stopped unexpectedly — retrying")
		}
	}()
}

// stopLink cancels a running link goroutine and calls Down as the
// safety net (backends must tolerate Down with nothing held).
func (m *Manager) stopLink() {
	m.mu.Lock()
	cancel, hadLink, backend := m.linkCancel, m.linkRunning || m.linkCancel != nil, m.backend
	m.linkCancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if hadLink && backend != nil {
		if err := backend.Down(); err != nil {
			m.logf("direct link: teardown: %v", err)
		}
	}
}

// onLinkState applies a backend-reported state (link callbacks).
func (m *Manager) onLinkState(state, detail string) {
	m.mu.Lock()
	on := m.enabled
	m.mu.Unlock()
	if !on || !linkStates[state] {
		return // disabled mid-flight or unknown vocabulary — ignore
	}
	m.set(state, detail)
}

// onIface applies the group interface report: the P2P interface has
// an address, so discovery beacons and syncmesh pulls flow over it.
func (m *Manager) onIface(iface string) {
	m.mu.Lock()
	on := m.enabled
	m.mu.Unlock()
	if !on || iface == "" {
		return
	}
	m.set(StateUp, "direct link up on "+iface)
}

// set applies a state if it changed; every change is logged once.
func (m *Manager) set(state, detail string) {
	m.mu.Lock()
	if m.state == state && m.detail == detail {
		m.mu.Unlock()
		return
	}
	m.state, m.detail = state, detail
	m.mu.Unlock()
	switch state {
	case StateUnsupported:
		m.logf("direct link unsupported: %s", detail)
	case StateSearching:
		if detail != "" {
			m.logf("direct link searching: %s", detail)
		} else {
			m.logf("direct link searching (normal WiFi untouched)")
		}
	case StateUp:
		m.logf("direct link up: %s", detail)
	default:
		m.logf("direct link state → %s", state)
	}
}

// Stop ends the run loop (tests only; the engine cancels via ctx).
func (m *Manager) Stop() {
	m.once.Do(func() { close(m.stopProbe) })
}
