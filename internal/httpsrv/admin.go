package httpsrv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/audit"
	"github.com/jas0n0ss/pxeboot/internal/imagesrc"
)

func auditEntry(actor, action, target string, r *http.Request, note string) audit.Entry {
	remote := ""
	if r != nil {
		remote = clientIP(r)
	}
	return audit.Entry{Actor: actor, Action: action, Target: target, Remote: remote, Note: note}
}

// actor names the operator in the audit trail, falling back to the login user
// or "console" for unauthenticated deployments.
func (s *Server) actor() string {
	if s.authEnabled() {
		if s.Cfg.Auth.Username != "" {
			return s.Cfg.Auth.Username
		}
		return "operator"
	}
	return "console"
}

// ---------- per-host one-shot boots ----------

func (s *Server) handleHostsList(w http.ResponseWriter, r *http.Request) {
	if s.Hosts == nil {
		writeJSON(w, map[string]any{"items": []any{}})
		return
	}
	writeJSON(w, map[string]any{"items": s.Hosts.List()})
}

func (s *Server) handleHostSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MAC        string `json:"mac"`
		Slug       string `json:"slug"`
		Note       string `json:"note"`
		TTLSeconds int    `json:"ttl_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "invalid json"})
		return
	}
	if _, ok := s.Store.Entry(body.Slug); !ok {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "unknown entry " + body.Slug})
		return
	}
	if s.Hosts == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		writeJSON(w, map[string]any{"error": "host book unavailable"})
		return
	}
	ttl := time.Duration(body.TTLSeconds) * time.Second
	if err := s.Hosts.Set(body.MAC, body.Slug, body.Note, s.actor(), ttl); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	s.Store.Log("info", "host", body.MAC, "next boot pinned to "+body.Slug)
	s.Audit.Add(auditEntry(s.actor(), "host-pin", body.MAC, r, body.Slug))
	writeJSON(w, map[string]any{"ok": true, "mac": body.MAC, "slug": body.Slug})
}

func (s *Server) handleHostClear(w http.ResponseWriter, r *http.Request) {
	mac := normalizeMAC(r.PathValue("mac"))
	if s.Hosts == nil || !s.Hosts.Clear(mac) {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"error": "no override for " + mac})
		return
	}
	s.Audit.Add(auditEntry(s.actor(), "host-unpin", mac, r, ""))
	writeJSON(w, map[string]any{"ok": true})
}

// handleHostIpxe is the first hop of every iPXE menu: a pinned machine gets
// chained straight into its entry and the pin burns itself out.
func (s *Server) handleHostIpxe(w http.ResponseWriter, r *http.Request) {
	mac := normalizeMAC(r.URL.Query().Get("mac"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if mac == "" || s.Hosts == nil {
		fmt.Fprint(w, "#!ipxe\nexit 1\n")
		return
	}
	o, ok := s.Hosts.Take(mac)
	if !ok {
		fmt.Fprint(w, "#!ipxe\nexit 1\n")
		return
	}
	s.Store.Log("info", "host", mac, "one-shot boot into "+o.Slug+" (consumed)")
	s.Audit.Add(audit.Entry{Actor: "system", Action: "one-shot-consumed", Target: mac, Note: o.Slug})
	fmt.Fprintf(w, "#!ipxe\nset server %s\necho One-shot boot: %s\nchain ${server}/boot/entry/%s?mac=${mac:hexhyp}\n",
		s.ServerURL, o.Slug, o.Slug)
}

// ---------- install progress from the client ----------

func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MAC     string `json:"mac"`
		Stage   string `json:"stage"`
		Percent int    `json:"percent"`
		Detail  string `json:"detail"`
		Entry   string `json:"entry"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "invalid json"})
		return
	}
	if body.MAC == "" {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "mac is required"})
		return
	}
	if body.Percent < 0 {
		body.Percent = 0
	}
	if body.Percent > 100 {
		body.Percent = 100
	}
	stage := body.Stage
	if stage == "" {
		stage = "installing"
	}
	s.Store.Touch(body.MAC, clientIP(r), "", "", stage, body.Entry, body.Percent)
	msg := stage
	if body.Detail != "" {
		msg += ": " + body.Detail
	}
	s.Store.Log("info", "progress", body.MAC, msg)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- events, audit, maintenance ----------

func (s *Server) handleEventHistory(w http.ResponseWriter, r *http.Request) {
	limit := clampInt(r.URL.Query().Get("limit"), 50, 1, 500)
	writeJSON(w, map[string]any{"events": s.Store.RecentEvents(limit)})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	limit := clampInt(r.URL.Query().Get("limit"), 40, 1, 300)
	if s.Audit == nil {
		writeJSON(w, map[string]any{"entries": []any{}})
		return
	}
	writeJSON(w, map[string]any{"entries": s.Audit.Recent(limit)})
}

func (s *Server) handleMaintenance(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, map[string]any{"on": s.Maint.Load()})
	case http.MethodPost:
		var body struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]any{"error": "invalid json"})
			return
		}
		s.Maint.Store(body.On)
		state := "off"
		if body.On {
			state = "on"
		}
		s.Store.Log("warn", "maintenance", "", "maintenance mode "+state)
		s.Audit.Add(auditEntry(s.actor(), "maintenance-"+state, "", r, ""))
		writeJSON(w, map[string]any{"ok": true, "on": body.On})
	}
}

// ---------- source latency ----------

func (s *Server) handleSourceSpeed(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	src, ok := imagesrc.Lookup(id)
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "unknown source " + id})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.Homepage, nil)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	req.Header.Set("Range", "bytes=0-1048575")
	req.Header.Set("User-Agent", "pxeboot/"+Version+" source-probe")
	client := &http.Client{Timeout: 18 * time.Second}
	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		writeJSON(w, map[string]any{"id": id, "ok": false, "error": err.Error(), "ms": elapsed.Milliseconds()})
		return
	}
	defer resp.Body.Close()
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	mbps := 0.0
	if elapsed > 0 {
		mbps = float64(n) * 8 / elapsed.Seconds() / 1e6
	}
	writeJSON(w, map[string]any{
		"id":         id,
		"ok":         resp.StatusCode < 400,
		"status":     resp.StatusCode,
		"ms":         elapsed.Milliseconds(),
		"bytes":      n,
		"mbps":       float64(int(mbps*100)) / 100,
		"checked_at": time.Now(),
	})
}

// ---------- entry script preview ----------

func (s *Server) handleEntryScript(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	e, ok := s.Store.Entry(slug)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, map[string]any{"error": "unknown entry " + slug})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, s.Menu.RenderEntry(e))
}

func clampInt(raw string, def, lo, hi int) int {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}
