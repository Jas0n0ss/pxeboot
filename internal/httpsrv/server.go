package httpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/audit"
	"github.com/jas0n0ss/pxeboot/internal/bootfiles"
	"github.com/jas0n0ss/pxeboot/internal/catalog"
	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/jas0n0ss/pxeboot/internal/hosts"
	"github.com/jas0n0ss/pxeboot/internal/imagesrc"
	"github.com/jas0n0ss/pxeboot/internal/menu"
	"github.com/jas0n0ss/pxeboot/internal/netx"
	"github.com/jas0n0ss/pxeboot/internal/store"
	"github.com/jas0n0ss/pxeboot/internal/webui"
)

// Server exposes the boot menu, assets, JSON API and the embedded console.
type Server struct {
	Addr      string
	ServerURL string
	Iface     string
	Started   time.Time
	Cfg       *config.Config
	Store     *store.Store
	Menu      *menu.Renderer
	Log       *slog.Logger

	// CatalogSnapshot and CatalogRefresh expose the discovery state; both are
	// optional so the server still works in offline mode.
	CatalogSnapshot func() *catalog.Snapshot
	CatalogRefresh  func(context.Context) (*catalog.Snapshot, error)

	// SourceState and SourceSet drive the image-origin panel; optional.
	SourceState    func(context.Context) *imagesrc.State
	SourceOverview func() *imagesrc.State
	SourceSet      func(context.Context, string, string) error

	// Control asks the process owner (cmd/pxeboot) to stop or restart. It is
	// nil when the server is embedded somewhere that cannot honour it.
	Control func(action string)

	// Hosts queues one-shot boots, Audit records console actions, Maint stops
	// the menu from advertising entries while an operator works on the box.
	Hosts *hosts.Book
	Audit *audit.Log
	Maint *atomic.Bool
}

func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := listenWithRetry(ctx, s.Addr, 15, 400*time.Millisecond)
	if err != nil {
		return fmt.Errorf("http listen %s: %w", s.Addr, err)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	s.Log.Info("http listening", "addr", ln.Addr().String(), "url", s.ServerURL)
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// listenWithRetry exists for console-driven restarts: the old process may hold
// the port for a moment after answering, so binding retries instead of dying.
func listenWithRetry(ctx context.Context, addr string, tries int, gap time.Duration) (net.Listener, error) {
	var last error
	for i := 0; i < tries; i++ {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			return ln, nil
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(gap):
		}
	}
	return nil, last
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /boot/menu.ipxe", s.handleMenu)
	mux.HandleFunc("GET /boot/entry/", s.handleEntry)
	mux.HandleFunc("GET /wimboot", s.handleWimboot)
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.Dir(s.Cfg.AssetsDir))))

	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/entries", s.handleEntries)
	mux.HandleFunc("GET /api/sessions", s.handleSessions)
	mux.HandleFunc("GET /api/events", s.handleSSE)
	mux.HandleFunc("GET /api/catalog", s.handleCatalog)
	mux.HandleFunc("POST /api/catalog/refresh", s.handleCatalogRefresh)
	mux.HandleFunc("GET /api/sources", s.handleSources)
	mux.HandleFunc("POST /api/sources", s.handleSourceSet)
	mux.HandleFunc("GET /api/sources/candidates", s.handleSourceCandidates)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("GET /logout", s.handleLogout)
	mux.HandleFunc("GET /boot/host.ipxe", s.handleHostIpxe)
	mux.HandleFunc("GET /api/hosts", s.handleHostsList)
	mux.HandleFunc("POST /api/hosts", s.handleHostSet)
	mux.HandleFunc("DELETE /api/hosts/{mac}", s.handleHostClear)
	mux.HandleFunc("POST /api/progress", s.handleProgress)
	mux.HandleFunc("GET /api/events/history", s.handleEventHistory)
	mux.HandleFunc("GET /api/audit", s.handleAudit)
	mux.HandleFunc("GET /api/maintenance", s.handleMaintenance)
	mux.HandleFunc("POST /api/maintenance", s.handleMaintenance)
	mux.HandleFunc("GET /api/sources/speed", s.handleSourceSpeed)
	mux.HandleFunc("GET /api/entry/{slug}/script", s.handleEntryScript)
	mux.HandleFunc("GET /api/service", s.handleService)
	mux.HandleFunc("POST /api/service/{action}", s.handleServiceAction)
	mux.HandleFunc("GET /api/windows", s.handleWindows)
	mux.HandleFunc("POST /api/windows/upload", s.handleWindowsUpload)
	mux.HandleFunc("POST /api/windows/fetch", s.handleWindowsFetch)

	mux.HandleFunc("GET /", s.handleUI)
	return logging(s.Log, mux)
}

func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(webui.Index)
}

func (s *Server) handleMenu(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mac := normalizeMAC(q.Get("mac"))
	arch := q.Get("arch")
	ip := clientIP(r)
	fw := "uefi"
	if strings.Contains(arch, "bios") || arch == "i386" {
		fw = "bios"
	}
	if s.Maint != nil && s.Maint.Load() {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, "#!ipxe\necho Pxeboot is in maintenance mode\necho Falling back to the next boot device\nexit\n")
		return
	}
	s.Store.Touch(mac, ip, arch, fw, "menu", "", 40)
	s.Store.Log("info", "menu", mac, "menu served to "+ip)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, s.Menu.Render(s.availableEntries()))
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimPrefix(r.URL.Path, "/boot/entry/")
	slug = strings.TrimSuffix(slug, ".ipxe")
	e, ok := s.Store.Entry(slug)
	if !ok {
		http.NotFound(w, r)
		return
	}
	mac := normalizeMAC(r.URL.Query().Get("mac"))
	if mac != "" {
		s.Store.Touch(mac, clientIP(r), "", "", "entry", slug, 60)
		s.Store.Log("info", "entry", mac, "selected "+slug)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, s.Menu.RenderEntry(e))
}

func (s *Server) handleWimboot(w http.ResponseWriter, r *http.Request) {
	b, err := bootfiles.Get("wimboot")
	if err != nil {
		http.Error(w, "wimboot not embedded", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "wimboot", s.Started, bytes.NewReader(b))
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"catalog":     s.catalogStatus(),
		"version":     Version,
		"title":       s.Cfg.Title,
		"server_url":  s.ServerURL,
		"interface":   s.Iface,
		"dhcp":        map[string]any{"mode": s.Cfg.DHCPMode, "port": s.Cfg.DHCPPort},
		"tftp":        map[string]any{"port": s.Cfg.TFTPPort},
		"http":        map[string]any{"addr": s.Cfg.HTTPAddr},
		"stats":       s.Store.Stats(),
		"maintenance": s.Maint != nil && s.Maint.Load(),
		"auth":        s.authEnabled(),
		"started":     s.Started,
		"bootloaders": map[string]any{
			"files": bootfiles.Known(),
		},
	})
}

func (s *Server) catalogStatus() map[string]any {
	if s.CatalogSnapshot == nil {
		return map[string]any{"mode": "offline"}
	}
	snap := s.CatalogSnapshot()
	if snap == nil {
		return map[string]any{"mode": "discovering"}
	}
	families := 0
	versions := 0
	for _, rep := range snap.Report {
		if len(rep.Versions) > 0 {
			families++
			versions += len(rep.Versions)
		}
	}
	return map[string]any{
		"mode":         "online",
		"generated_at": snap.GeneratedAt,
		"age_seconds":  int(snap.Age().Seconds()),
		"families":     families,
		"versions":     versions,
		"entries":      len(snap.Entries),
		"report":       snap.Report,
	}
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if s.CatalogSnapshot == nil {
		writeJSON(w, map[string]any{"mode": "offline"})
		return
	}
	snap := s.CatalogSnapshot()
	if snap == nil {
		writeJSON(w, map[string]any{"mode": "discovering"})
		return
	}
	writeJSON(w, snap)
}

func (s *Server) handleCatalogRefresh(w http.ResponseWriter, r *http.Request) {
	if s.CatalogRefresh == nil {
		http.Error(w, "catalog discovery disabled", http.StatusNotImplemented)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	snap, err := s.CatalogRefresh(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, snap)
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	if s.SourceState == nil {
		writeJSON(w, map[string]any{"sources": []any{}})
		return
	}
	if r.URL.Query().Get("probe") != "1" && s.SourceOverview != nil {
		writeJSON(w, s.SourceOverview())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	writeJSON(w, s.SourceState(ctx))
}

// Candidates are cached briefly: walking source → platform → release should
// not hammer massgrave every click.
var (
	candMu    sync.Mutex
	candCache = map[string]candEntry{}
)

type candEntry struct {
	cands []imagesrc.Candidate
	err   error
	at    time.Time
}

const candTTL = 2 * time.Minute

func (s *Server) handleSourceCandidates(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "id required", http.StatusBadRequest)
		return
	}
	candMu.Lock()
	hit, ok := candCache[id]
	candMu.Unlock()
	if ok && time.Since(hit.at) < candTTL {
		if hit.err != nil {
			writeJSON(w, map[string]any{"id": id, "error": hit.err.Error(), "candidates": []any{}})
			return
		}
		writeJSON(w, map[string]any{"id": id, "candidates": hit.cands, "cached": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	cands, err := imagesrc.Candidates(ctx, netx.NewClient(25*time.Second), id)
	candMu.Lock()
	candCache[id] = candEntry{cands: cands, err: err, at: time.Now()}
	candMu.Unlock()
	if err != nil {
		writeJSON(w, map[string]any{"id": id, "error": err.Error(), "candidates": []any{}})
		return
	}
	writeJSON(w, map[string]any{"id": id, "candidates": cands})
}

func (s *Server) handleSourceSet(w http.ResponseWriter, r *http.Request) {
	if s.SourceSet == nil {
		http.Error(w, "source selection disabled", http.StatusNotImplemented)
		return
	}
	var req struct {
		Platform string `json:"platform"`
		ID       string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.SourceSet(ctx, req.Platform, req.ID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "platform": req.Platform, "preferred": req.ID})
}

func (s *Server) handleEntries(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Store.Entries())
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Store.Sessions(50))
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := s.Store.Subscribe()
	defer s.Store.Unsubscribe(ch)

	// Seed the stream with recent history so a fresh tab is not empty.
	for _, ev := range s.Store.RecentEvents(20) {
		sendEvent(w, ev)
	}
	flusher.Flush()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			sendEvent(w, ev)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func sendEvent(w http.ResponseWriter, ev store.Event) {
	b, _ := json.Marshal(ev)
	fmt.Fprintf(w, "data: %s\n\n", b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func normalizeMAC(mac string) string {
	if mac == "" {
		return ""
	}
	mac = strings.ToLower(mac)
	mac = strings.ReplaceAll(mac, "-", ":")
	if len(mac) != 17 {
		return mac
	}
	return mac
}

func logging(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			next.ServeHTTP(w, r) // asset fan-out is too noisy to log per request
			return
		}
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Debug("http", "method", r.Method, "path", path.Clean(r.URL.Path), "dur", time.Since(start).String())
	})
}

// Version is stamped by main.
var Version = "dev"
