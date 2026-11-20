package direct

import (
	"context"
	"strings"
	"testing"
	"time"
)

// fakeBackend: a probe with a switchable verdict.
type fakeBackend struct {
	ok     bool
	detail string
	calls  int
}

func (f *fakeBackend) Name() string { return "fake" }
func (f *fakeBackend) Probe(context.Context) (bool, string) {
	f.calls++
	return f.ok, f.detail
}

// A capable host, enabled: probing lands on searching.
func TestRunCapableSearching(t *testing.T) {
	b := &fakeBackend{ok: true}
	m := New(true, t.Logf, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateSearching, 2*time.Second)
	if !m.Status().Supported {
		t.Fatal("supported = false, want true")
	}
	if d := m.Status().Detail; d != "" {
		t.Errorf("detail = %q, want empty", d)
	}
	if b.calls == 0 {
		t.Error("backend never probed")
	}
}

// No backend registered (the between-steps state): unsupported with
// the nil-backend detail — never a fake "searching".
func TestRunNilBackendUnsupported(t *testing.T) {
	m := New(true, t.Logf, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateUnsupported, 2*time.Second)
	st := m.Status()
	if st.Supported {
		t.Error("supported = true with no backend")
	}
	if st.Detail != DetailNilBackend {
		t.Errorf("detail = %q, want %q", st.Detail, DetailNilBackend)
	}
}

// The user toggle: off → state off; back on → probing resumes.
func TestToggle(t *testing.T) {
	b := &fakeBackend{ok: true}
	m := New(true, t.Logf, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	waitState(t, m, StateSearching, 2*time.Second)

	m.SetEnabled(false)
	waitState(t, m, StateOff, 2*time.Second)
	if st := m.Status(); st.Detail != "" || st.Supported {
		t.Errorf("off status = %+v, want plain off", st)
	}

	m.SetEnabled(true)
	waitState(t, m, StateSearching, 2*time.Second)
}

// Disable wins over a probe failure: an off manager stays off, the
// radio is untouched (probe not even called after disabling).
func TestOffDoesNotProbe(t *testing.T) {
	b := &fakeBackend{ok: false, detail: "driver refuses STA+P2P"}
	m := New(false, t.Logf, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateOff, 2*time.Second)
	if b.calls != 0 {
		t.Errorf("probe called %d times while off", b.calls)
	}
}

// Unsupported carries the backend's human reason AND is re-probed on
// the slow timer (hardware can appear later without a restart).
func TestUnsupportedReprobe(t *testing.T) {
	b := &fakeBackend{ok: false, detail: "no P2P interface combinations"}
	m := New(true, t.Logf, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	waitState(t, m, StateUnsupported, 2*time.Second)
	if d := m.Status().Detail; d != b.detail {
		t.Errorf("detail = %q, want backend reason %q", d, b.detail)
	}

	// The 60 s default tick is too slow to wait out in a test; drive a
	// tick manually through the same path by flipping the verdict and
	// forcing a refresh via SetBackend (the re-probe-on-tick and
	// re-probe-on-event paths share refresh()).
	b.ok = true
	m.SetBackend(b)
	waitState(t, m, StateSearching, 2*time.Second)

	// Disable stops the run loop entirely (radio must stay untouched).
	m.Stop()
	select {
	case <-m.stopProbe:
	case <-time.After(time.Second):
		t.Fatal("Stop did not close stopProbe")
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
	t.Fatalf("state never became %q (now %q, status %+v)", want, m.Status().State, m.Status())
}
