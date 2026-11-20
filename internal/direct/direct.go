// Package direct manages the WiFi Direct ("Direct link") radio link
// between engines — the mesh path for peers who are on DIFFERENT WiFi
// networks (or mobile data) and cannot reach each other over LAN, but
// can form a peer-to-peer Wi-Fi link while each KEEPS its own normal
// WiFi connection up.
//
// Design (docs/USAGE.md "Direct link", PLAN for feature D):
//
//   - engine↔engine only. WiFi Direct has no browser/phone-side
//     story: iPhone and macOS cannot join. Everything else (hub,
//     LAN discovery, relay) keeps working for those peers.
//   - The link is a SECOND network interface created next to the
//     normal WiFi connection — it never replaces or tears it down.
//     A driver that cannot do STA + P2P concurrently is reported as
//     unsupported and the radio is left alone entirely.
//   - Role arbitration is deterministic and hub-free: of two engines
//     that both want a link, the one with the lexicographically
//     smaller device ID becomes the Group Owner and advertises; the
//     other joins. Beacuse pairing (WPS) is transport, not trust, the
//     WFD beacons carry a discovery marker + HMAC of the group key,
//     and every HTTP request on the link is group-key gated as usual.
//   - Persistent: once up, the link stays while both engines run;
//     syncmesh simply sees another interface with peers on it.
//
// The OS plumbing differs per platform (Windows: WinRT
// WiFiDirectAdvertisementPublisher; Linux: wpa_supplicant P2P over
// D-Bus) and lives behind the Backend interface — real backends land
// in the following steps; until then Probe reports the manager as
// unsupported on every OS rather than pretending.
package direct

import (
	"context"
	"sync"
	"time"
)

// States of the link manager (mirrored in the dashboard and /api/direct).
const (
	// StateOff: the user toggle is off — nothing touches the radio.
	StateOff = "off"
	// StateUnsupported: the OS/driver cannot run a direct link
	// concurrently with the normal WiFi (or no backend yet). Loud,
	// with a Detail — never a silent half-broken state.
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

// Detail texts for the canned states (keep dashboard-friendly).
const (
	// DetailNilBackend: no OS link manager is compiled in / registered.
	// This is the honest state between feature steps: the toggle and
	// the state machine exist, the radio bring-up does not yet.
	DetailNilBackend = "direct link bring-up not implemented on this OS yet"
	// DetailDisabled is not a Detail (off is its own state) but the
	// dashboard's explanation line for it.
	DetailDisabled = "direct link off — WiFi/hub mesh unaffected"
)

// Status is the manager's full observable state, returned by Status()
// and serialized by GET /api/direct.
type Status struct {
	// State is one of the State* constants.
	State string `json:"state"`
	// Detail explains the state in one line (why unsupported, what
	// searching means). Empty when the state needs no explanation.
	Detail string `json:"detail,omitempty"`
	// Enabled is the user toggle (config/CLI/API), independent of the
	// capability: an enabled manager on an unsupported host stays
	// unsupported, not off.
	Enabled bool `json:"enabled"`
	// Supported mirrors the backend probe: false → the engine cannot
	// form a direct link here; the UI grays the toggle accordingly.
	Supported bool `json:"supported"`
}

// Backend is the per-OS link bring-up (the only platform-specific
// part). The manager owns ALL policy: when to probe, when to call
// BringUp, state transitions; a Backend is a dumb actuator.
type Backend interface {
	// Name identifies the backend in logs and status detail
	// ("winrt", "wpa_supplicant").
	Name() string
	// Probe reports whether a direct link is possible AT ALL on this
	// host right now: OS version, radio present, driver willing to
	// run a P2P interface concurrently with the station connection.
	// It must never change radio state. A false return carries a
	// human Detail (the reason).
	Probe(ctx context.Context) (ok bool, detail string)
}

// Manager is the link state machine. Create with New, start with Run.
// All methods are safe for concurrent use (the HTTP handlers and the
// run loop race on everything).
type Manager struct {
	logf func(string, ...any)

	mu        sync.Mutex
	backend   Backend
	enabled   bool
	support   bool
	detail    string
	state     string
	probed    bool // a probe has run (vs. never-probed placeholder)
	stopProbe chan struct{}
	once      sync.Once
}

// New builds a manager. enabled is the user toggle (config
// wifi_direct / CLI --wifi-direct: false = "off"). backend may be nil
// (no OS plumbing registered yet) — the manager then reports
// unsupported with DetailNilBackend instead of pretending.
func New(enabled bool, logf func(string, ...any), backend Backend) *Manager {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Manager{
		logf:      logf,
		backend:   backend,
		enabled:   enabled,
		state:     StateOff,
		stopProbe: make(chan struct{}),
	}
}

// SetBackend swaps the OS actuator in (registered before Run in the
// engine; also how tests inject fakes).
func (m *Manager) SetBackend(b Backend) {
	m.mu.Lock()
	m.backend = b
	m.probed = false // a new backend must be re-probed
	m.mu.Unlock()
	m.refresh()
}

// SetEnabled applies the user toggle ("auto" = true, "off" = false).
// Disabling stops any link the OS layer may hold (the real backends
// tear down on the next refresh); enabling re-probes and resumes.
func (m *Manager) SetEnabled(on bool) {
	m.mu.Lock()
	if m.enabled == on {
		m.mu.Unlock()
		return
	}
	m.enabled = on
	m.logf("direct link → %s", map[bool]string{true: "on", false: "off"}[on])
	m.mu.Unlock()
	m.refresh()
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

// Run drives the manager until ctx is canceled: probe, then keep the
// state honest. Unsupported hosts are re-probed on a slow timer —
// plugging in a USB Wi-Fi dongle or a driver change must not require
// an engine restart. Everything else is event-driven (SetBackend /
// SetEnabled refresh immediately).
func (m *Manager) Run(ctx context.Context) {
	m.refresh()
	// Slow re-probe ONLY while unsupported+enabled: a capable host's
	// states are driven by events, and probing (wpa_supplicant D-Bus,
	// radio queries) costs a little on every tick.
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopProbe:
			return
		case <-t.C:
			m.mu.Lock()
			reprobe := m.enabled && !m.support
			m.mu.Unlock()
			if reprobe {
				m.refresh()
			}
		}
	}
}

// refresh is the single state-transition point: looks at enabled +
// the backend probe and lands on the honest state. Called from Run,
// SetBackend and SetEnabled — never concurrently mutated elsewhere.
func (m *Manager) refresh() {
	m.mu.Lock()
	backend, enabled := m.backend, m.enabled
	m.mu.Unlock()

	if !enabled {
		// Off reports NO capability claims at all: the radio is
		// untouched, so "supported" is not probed and the last
		// verdict is dropped — an off manager started from config
		// and one toggled off look exactly alike.
		m.mu.Lock()
		m.support, m.probed = false, false
		m.mu.Unlock()
		m.set(StateOff, "")
		return
	}
	if backend == nil {
		m.set(StateUnsupported, DetailNilBackend)
		return
	}
	ok, detail := backend.Probe(context.Background())
	m.mu.Lock()
	m.probed = true
	m.support = ok
	m.mu.Unlock()
	if !ok {
		if detail == "" {
			detail = "direct link not supported on this host"
		}
		m.set(StateUnsupported, detail)
		return
	}
	// Capable host, enabled, backend registered: the next steps
	// (advertising/joining) arrive with the real backends. Until a
	// backend implements bring-up callbacks, "searching" is the
	// truthful steady state — and the hub/LAN mesh is unaffected.
	m.set(StateSearching, "")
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
		m.logf("direct link searching (normal WiFi untouched)")
	default:
		m.logf("direct link state → %s", state)
	}
}

// Stop ends the run loop (tests only; the engine cancels via ctx).
func (m *Manager) Stop() {
	m.once.Do(func() { close(m.stopProbe) })
}
