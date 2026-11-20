package api

import (
	"net/http"
	"strings"

	"chunkdrop/internal/config"
	"chunkdrop/internal/direct"
	"chunkdrop/internal/logx"
)

// Direct link (feature D): the WiFi Direct P2P radio link between
// engines on different WiFi networks. One toggle, engine-wide state —
// same shape as the mesh mode: the dashboard reads GET /api/direct
// and switches it (POST /api/direct → OnDirect, which flips the
// manager and persists engine.toml wifi_direct).
//
// The toggle is deliberately a mode ("auto"|"off"), not a boolean, so
// the config vocabulary and the API body are one and the same thing.

// handleDirectGet returns the link state:
// {"state":"…","detail":"…","enabled":true,"supported":true,
//
//	"modes":["auto","off"]}. state/detail come from the direct
//
// manager; enabled maps back to the wifi_direct mode vocabulary.
func (s *Server) handleDirectGet(w http.ResponseWriter, r *http.Request) {
	modes := []string{config.WiFiDirectAuto, config.WiFiDirectOff}
	if s.DirectStatus == nil {
		// No manager wired (bare server in tests/tooling): report the
		// toggle's absence honestly rather than a fake state.
		writeJSON(w, http.StatusOK, map[string]any{
			"state":     direct.StateUnsupported,
			"detail":    direct.DetailNilBackend,
			"enabled":   false,
			"supported": false,
			"modes":     modes,
		})
		return
	}
	st := s.DirectStatus()
	mode := config.WiFiDirectAuto
	if !st.Enabled {
		mode = config.WiFiDirectOff
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"state":     st.State,
		"detail":    st.Detail,
		"mode":      mode,
		"enabled":   st.Enabled,
		"supported": st.Supported,
		"modes":     modes,
	})
}

// handleDirectSet applies a new wifi_direct mode: body
// {"mode":"auto|off"} → {"ok":true,"mode":…}. OnDirect (the engine)
// flips the manager and persists engine.toml; an error refuses the
// switch. Local-only + group-key gated like every dashboard control:
// the toggle controls THIS PC's radio.
func (s *Server) handleDirectSet(w http.ResponseWriter, r *http.Request) {
	if s.OnDirect == nil {
		http.Error(w, `{"error":"direct link control unavailable"}`, http.StatusNotImplemented)
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := decodeBody(r, w, &body, 1<<20); err != nil {
		return
	}
	body.Mode = strings.TrimSpace(body.Mode)
	if !config.ValidDirectMode(body.Mode) {
		http.Error(w, `{"error":"unknown mode (auto|off)"}`, http.StatusBadRequest)
		return
	}
	if err := s.OnDirect(body.Mode); err != nil {
		logx.Error("direct", "toggle to %s refused: %v", body.Mode, err)
		http.Error(w, `{"error":"direct toggle failed"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": body.Mode})
}
