package direct

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBackend: a probe with a switchable verdict plus a scriptable
// Link (the real backends are OS-bound; the manager's logic is what
// these tests exercise).
type fakeBackend struct {
	mu        sync.Mutex
	ok        bool
	detail    string
	probeRuns int
	linkRuns  int
	downRuns  int
	linkErr   error
	// onLink replaces the default Link behavior (default: block until
	// ctx is done, return nil — a healthy, quiet link).
	onLink func(f *fakeBackend, ctx context.Context, self Self, onState func(string, string), onIface func(string)) error
	// lastLinkCtxErr records whether Link exited via cancellation.
	lastLinkCtxErr atomic.Bool
}

func (f *fakeBackend) Name() string  { return "fake" }
func (f *fakeBackend) CanJoin() bool { return true }
func (f *fakeBackend) Down() error {
	f.mu.Lock()
	f.downRuns++
	f.mu.Unlock()
	return nil
}
func (f *fakeBackend) Probe(context.Context) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probeRuns++
	return f.ok, f.detail
}
func (f *fakeBackend) Link(ctx context.Context, self Self, onState func(string, string), onIface func(string)) error {
	f.mu.Lock()
	f.linkRuns++
	fn := f.linkErr
	f.mu.Unlock()
	defer func() { f.lastLinkCtxErr.Store(ctx.Err() != nil) }()
	if fn != nil {
		return fn
	}
	if f.onLink != nil {
		return f.onLink(f, ctx, self, onState, onIface)
	}
	<-ctx.Done()
	return nil
}

func (f *fakeBackend) runs() (probe, link, down int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.probeRuns, f.linkRuns, f.downRuns
}

func testSelf() Self { return Self{ID: "abcdef12" + strings.Repeat("9", 24), Name: "testhost"} }

// A capable host, enabled: the link starts and backend-reported
// states flow through to Status (searching → group-owner → up).
func TestLinkLifecycle(t *testing.T) {
	b := &fakeBackend{ok: true}
	b.onLink = func(f *fakeBackend, ctx context.Context, self Self, onState func(string, string), onIface func(string)) error {
		onState(StateSearching, "")
		time.Sleep(30 * time.Millisecond) // let the test observe searching
		onState(StateGroupOwner, "")
		time.Sleep(30 * time.Millisecond) // let the test observe group-owner
		onIface("p2p-wlan0-0")
		<-ctx.Done()
		return nil
	}
	m := New(true, testSelf(), t.Logf, b)
	m.maintainTick = 50 * time.Millisecond // stress the reconcile loop
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateSearching, 2*time.Second)
	waitState(t, m, StateGroupOwner, 2*time.Second)
	waitState(t, m, StateUp, 2*time.Second)
	if d := m.Status().Detail; !strings.Contains(d, "p2p-wlan0-0") {
		t.Errorf("detail = %q, want the group interface name", d)
	}
	if !m.Status().Supported {
		t.Error("supported = false, want true")
	}
}

// No backend registered: unsupported with the nil-backend detail —
// never a fake "searching".
func TestRunNilBackendUnsupported(t *testing.T) {
	m := New(true, testSelf(), t.Logf, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateUnsupported, 2*time.Second)
	st := m.Status()
	if st.Supported || st.Detail != DetailNilBackend {
		t.Errorf("status = %+v, want unsupported with %q", st, DetailNilBackend)
	}
}

// The user toggle: off → state off + link torn down (ctx canceled,
// Down called); back on → the link restarts.
func TestToggleStopsLink(t *testing.T) {
	b := &fakeBackend{ok: true}
	m := New(true, testSelf(), t.Logf, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	waitState(t, m, StateSearching, 2*time.Second)

	m.SetEnabled(false)
	waitState(t, m, StateOff, 2*time.Second)
	if st := m.Status(); st.Detail != "" || st.Supported {
		t.Errorf("off status = %+v, want plain off (no capability claims)", st)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, link, down := b.runs()
		if down > 0 && b.lastLinkCtxErr.Load() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("link not torn down (link runs=%d downs=%d canceled=%v)",
				link, down, b.lastLinkCtxErr.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}

	m.SetEnabled(true)
	waitState(t, m, StateSearching, 2*time.Second)
}

// Disable wins over everything: an off manager stays off, the radio
// is untouched (probe not even called).
func TestOffDoesNotProbe(t *testing.T) {
	b := &fakeBackend{ok: false, detail: "driver refuses STA+P2P"}
	m := New(false, testSelf(), t.Logf, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateOff, 2*time.Second)
	if p, _, _ := b.runs(); p != 0 {
		t.Errorf("probe called %d times while off", p)
	}
}

// Unsupported carries the backend's human reason and the link never
// starts.
func TestUnsupportedNoLink(t *testing.T) {
	b := &fakeBackend{ok: false, detail: "no P2P interface combinations"}
	m := New(true, testSelf(), t.Logf, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateUnsupported, 2*time.Second)
	if d := m.Status().Detail; d != b.detail {
		t.Errorf("detail = %q, want backend reason %q", d, b.detail)
	}
	if _, link, _ := b.runs(); link != 0 {
		t.Errorf("Link started %d times on an unsupported host", link)
	}
}

// A failed link attempt (error return, no cancellation) surfaces in
// the detail and is retried after the backoff.
func TestLinkErrorRetry(t *testing.T) {
	b := &fakeBackend{ok: true, linkErr: errors.New("D-Bus connection refused")}
	m := New(true, testSelf(), t.Logf, b)
	m.maintainTick = 20 * time.Millisecond
	m.restartBackoff = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitDetail(t, m, "link error: D-Bus connection refused", 2*time.Second)

	// The manager always runs Down after a Link exit (here: a
	// spontaneous one) — the radio/child-process release is not left
	// to the backend's own hygiene.
	if _, _, down := b.runs(); down == 0 {
		t.Error("Down never ran after the failed link attempt")
	}

	// After the backoff the manager retries; the second attempt fails
	// the same way (fake returns the error every time) — the runs
	// count proves the retry loop, the state stays honest.
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, link, _ := b.runs()
		if link >= 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("link not retried after error (runs=%d)", link)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A late backend callback after disabling must not resurrect the
// state (the user turned the radio off; states stay off).
func TestLateCallbackIgnoredWhenOff(t *testing.T) {
	m := New(false, testSelf(), t.Logf, &fakeBackend{ok: true})
	m.onLinkState(StateGroupOwner, "")
	m.onIface("p2p-wlan0-0")
	if st := m.Status(); st.State != StateOff {
		t.Errorf("state = %q, want off (callbacks must not apply while disabled)", st.State)
	}
}

// SetBackend swaps the actuator: the old link is stopped, the new
// backend is probed and takes over.
func TestSetBackend(t *testing.T) {
	dead := &fakeBackend{ok: true}
	m := New(true, testSelf(), t.Logf, dead)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	waitState(t, m, StateSearching, 2*time.Second)

	fresh := &fakeBackend{ok: true}
	m.SetBackend(fresh)
	waitState(t, m, StateSearching, 2*time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, _, down := dead.runs()
		if down > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("old backend's link never torn down on SetBackend")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p, _, _ := fresh.runs(); p == 0 {
		t.Error("new backend never probed")
	}
}

// Marker protocol: round-trips, the -C capability flag, IE embedding
// and non-marker noise.
func TestMarkerProtocol(t *testing.T) {
	self := Self{ID: "abcdef12" + strings.Repeat("7", 24), Name: "h"}
	if got := self.Marker(true); got != "ChunkDrop-abcdef12-C" {
		t.Errorf("Marker(true) = %q", got)
	}
	if got := self.Marker(false); got != "ChunkDrop-abcdef12" {
		t.Errorf("Marker(false) = %q", got)
	}

	id8, canJoin, ok := ParseMarker(self.Marker(true))
	if !ok || id8 != "abcdef12" || !canJoin {
		t.Errorf("ParseMarker(-C) = %q %v %v", id8, canJoin, ok)
	}
	id8, canJoin, ok = ParseMarker(self.Marker(false))
	if !ok || id8 != "abcdef12" || canJoin {
		t.Errorf("ParseMarker(no flag) = %q %v %v", id8, canJoin, ok)
	}
	// Embedded (Windows vendor IE bytes / SSID with trailing junk).
	_, canJoin, ok = ParseMarker("\x00junk ChunkDrop-abcdef12-C rest")
	if !ok || !canJoin {
		t.Errorf("embedded marker: %v %v", canJoin, ok)
	}
	// Boundary safety: "-C" followed by more hex cannot be the flag.
	_, canJoin, ok = ParseMarker("ChunkDrop-abcdef12-C0")
	if !ok || canJoin {
		t.Errorf("boundary: %v %v (want ok, no -C)", canJoin, ok)
	}
	// Non-markers must not parse.
	for _, s := range []string{"DESKTOP-ABC123", "ChunkDrop-abc", "ChunkDrop-abcdefghij", "my laptop"} {
		if _, _, ok := ParseMarker(s); ok {
			t.Errorf("%q parsed as a marker", s)
		}
	}
	// IE scanning (Linux reading Windows beacons).
	ies := [][]byte{{0x50, 0x6F, 0x9A, 0x11}, []byte("ChunkDrop-abcdef12")}
	id8, canJoin, ok = ParseMarkerIEs(ies)
	if !ok || id8 != "abcdef12" || canJoin {
		t.Errorf("ParseMarkerIEs = %q %v %v", id8, canJoin, ok)
	}
}

// Windows peers advertise the marker in WinRT custom IE bytes: the raw
// beacon IE (id 0xdd, length, OUI 50:6F:9A, OuiType 0x11, UTF-8 marker)
// is exposed by wpa_supplicant as Peer.VSIE. Uppercase hex markers are
// normalized and the -C flag is preserved.
func TestParseMarkerWindowsVSIE(t *testing.T) {
	ie := append([]byte{0xdd, 0x20, 0x50, 0x6f, 0x9a, 0x11}, []byte("ChunkDrop-ABCDEF12-C")...)
	id8, canJoin, ok := ParseMarker(string(ie))
	if !ok || id8 != "abcdef12" || !canJoin {
		t.Fatalf("VSIE marker = %q %v %v", id8, canJoin, ok)
	}
	// A marker embedded in concatenated vendor IEs with a long boundary.
	padded := append([]byte{0xdd, 0x01, 0xaa}, []byte(" xx ChunkDrop-12345678-C yy")...)
	id8, canJoin, ok = ParseMarker(string(padded))
	if !ok || id8 != "12345678" || !canJoin {
		t.Fatalf("embedded padded marker = %q %v %v", id8, canJoin, ok)
	}
	// Hex run directly after the id is not swallowed as an id8 match.
	if _, _, ok := ParseMarker("ChunkDrop-abcdef123"); ok {
		t.Error("9-hex suffix must not parse as an 8-hex marker")
	}
}

// State vocabulary sanity: the states the dashboard can see.
func TestStateVocabulary(t *testing.T) {
	for _, s := range []string{
		StateOff, StateUnsupported, StateSearching, StateGroupOwner, StateClient, StateUp,
	} {
		if s == "" || strings.ContainsAny(s, " _") {
			t.Errorf("state %q is not a clean API token", s)
		}
	}
	if !linkStates[StateUp] || linkStates[StateOff] {
		t.Error("linkStates vocabulary drift")
	}
}

func waitState(t *testing.T, m *Manager, want string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if m.Status().State == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Status args evaluate NOW — at failure time, not call time.
	t.Fatalf("state never became %q (now %q, status %+v)", want, m.Status().State, m.Status())
}

func waitDetail(t *testing.T, m *Manager, wantSub string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if strings.Contains(m.Status().Detail, wantSub) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("detail never contained %q (now %q)", wantSub, m.Status().Detail)
}
