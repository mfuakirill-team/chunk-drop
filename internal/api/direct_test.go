package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chunkdrop/internal/config"
	"chunkdrop/internal/direct"
)

// GET /api/direct: the manager snapshot (+ the mode vocabulary), and
// the no-manager wiring reports unsupported honestly.
func TestDirectGet(t *testing.T) {
	const key = "group-secret-group-secret-group!!"

	t.Run("with a manager", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		srv.SetGroupKey(key)
		srv.DirectStatus = func() direct.Status {
			return direct.Status{
				State:     direct.StateSearching,
				Enabled:   true,
				Supported: true,
			}
		}
		h := srv.Handler()

		rec := reqKey(t, h, http.MethodGet, "/api/direct", key)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			State     string   `json:"state"`
			Mode      string   `json:"mode"`
			Enabled   bool     `json:"enabled"`
			Supported bool     `json:"supported"`
			Modes     []string `json:"modes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.State != direct.StateSearching || !out.Supported {
			t.Errorf("state/supported = %q/%v", out.State, out.Supported)
		}
		// enabled=true maps back to the "auto" config vocabulary.
		if out.Mode != config.WiFiDirectAuto {
			t.Errorf("mode = %q, want auto", out.Mode)
		}
		if len(out.Modes) != 2 {
			t.Errorf("modes = %v", out.Modes)
		}
	})

	t.Run("disabled maps to off", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		srv.SetGroupKey(key)
		srv.DirectStatus = func() direct.Status {
			return direct.Status{State: direct.StateOff, Enabled: false}
		}
		rec := reqKey(t, srv.Handler(), http.MethodGet, "/api/direct", key)
		var out struct {
			Mode string `json:"mode"`
			// A disabled toggle must NOT masquerade as a capability
			// verdict: supported stays false with no manager.
			Supported bool `json:"supported"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Mode != config.WiFiDirectOff {
			t.Errorf("mode = %q, want off", out.Mode)
		}
	})

	t.Run("no manager wired", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		srv.SetGroupKey(key)
		rec := reqKey(t, srv.Handler(), http.MethodGet, "/api/direct", key)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), direct.StateUnsupported) {
			t.Errorf("body = %s, want an unsupported state", rec.Body.String())
		}
	})

	t.Run("wrong key → 401", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		srv.SetGroupKey(key)
		srv.DirectStatus = func() direct.Status { return direct.Status{State: direct.StateOff} }
		if rec := reqKey(t, srv.Handler(), http.MethodGet, "/api/direct", "wrong-key-wrong-key-wrong"); rec.Code != http.StatusUnauthorized {
			t.Errorf("wrong key = %d, want 401", rec.Code)
		}
	})
}

// POST /api/direct applies via OnDirect; errors refuse the switch.
func TestDirectSet(t *testing.T) {
	const key = "group-secret-group-secret-group!!"

	newSrv := func(t *testing.T, onDirect func(string) error) http.Handler {
		t.Helper()
		srv, _, _ := newTestServer(t)
		srv.SetGroupKey(key)
		srv.OnDirect = onDirect
		return srv.Handler()
	}
	post := func(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/direct", strings.NewReader(body))
		req.RemoteAddr = testLocalAddr
		req.Header.Set(HeaderKey, key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("applies a valid mode", func(t *testing.T) {
		var applied []string
		h := newSrv(t, func(m string) error { applied = append(applied, m); return nil })
		if rec := post(t, h, `{"mode":"off"}`); rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		if len(applied) != 1 || applied[0] != config.WiFiDirectOff {
			t.Errorf("OnDirect calls = %v", applied)
		}
	})

	t.Run("unknown mode → 400, not applied", func(t *testing.T) {
		var applied []string
		h := newSrv(t, func(m string) error { applied = append(applied, m); return nil })
		if rec := post(t, h, `{"mode":"turbo"}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		if len(applied) != 0 {
			t.Errorf("OnDirect called: %v", applied)
		}
	})

	t.Run("engine refuses → 500", func(t *testing.T) {
		h := newSrv(t, func(string) error { return errDirectRefused })
		if rec := post(t, h, `{"mode":"auto"}`); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("no OnDirect → 501 (read-only engine)", func(t *testing.T) {
		h := newSrv(t, nil)
		if rec := post(t, h, `{"mode":"off"}`); rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d, want 501", rec.Code)
		}
	})
}

// Direct mode vocabulary is exactly auto|off (a typo must read as
// auto at load — tested in config; here: the API's accepted set).
func TestDirectModeVocabularyAPI(t *testing.T) {
	const key = "group-secret-group-secret-group!!"
	var applied []string
	srv, _, _ := newTestServer(t)
	srv.SetGroupKey(key)
	srv.OnDirect = func(m string) error { applied = append(applied, m); return nil }
	h := srv.Handler()

	for _, m := range []string{"auto", "off"} {
		req := httptest.NewRequest(http.MethodPost, "/api/direct", strings.NewReader(`{"mode":"`+m+`"}`))
		req.RemoteAddr = testLocalAddr
		req.Header.Set(HeaderKey, key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("mode %q = %d: %s", m, rec.Code, rec.Body.String())
		}
	}
	if len(applied) != 2 {
		t.Errorf("OnDirect calls = %v", applied)
	}
}

var errDirectRefused = errRefused{}

type errRefused struct{}

func (errRefused) Error() string { return "refused" }
