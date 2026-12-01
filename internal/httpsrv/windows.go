package httpsrv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/jas0n0ss/pxeboot/internal/imagesrc"
	"github.com/jas0n0ss/pxeboot/internal/netx"
	"github.com/jas0n0ss/pxeboot/internal/winimport"
)

// winMedia describes whether the stage-2 payload for one Windows entry is on
// this server, plus the ways a missing one can be obtained.
type winMedia struct {
	Slug     string           `json:"slug"`
	Name     string           `json:"name"`
	Ready    bool             `json:"ready"`
	Enabled  bool             `json:"enabled"`
	Files    map[string]int64 `json:"files"`
	Missing  []string         `json:"missing"`
	Job      string           `json:"job,omitempty"`
	JobError string           `json:"job_error,omitempty"`
	Fetch    []fetchOption    `json:"fetch"`
}

type fetchOption struct {
	Source string `json:"source"`
	Label  string `json:"label"`
	Cap    string `json:"cap"`
	Status string `json:"status"` // direct | manual | assemble | metadata
	URL    string `json:"url"`
	Note   string `json:"note"`
	OS     string `json:"os"`
}

type winJob struct {
	State string
	ISO   string
	Error string
	At    time.Time
}

var (
	winMu   sync.Mutex
	winJobs = map[string]winJob{}
)

// handleWindows reports the media state of every Windows entry.
func (s *Server) handleWindows(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"items": s.windowsItems(), "uploads": filepath.Join(s.Cfg.DataDir, "uploads")})
}

func (s *Server) windowsItems() []winMedia {
	var out []winMedia
	opts := s.fetchOptions()
	for _, e := range s.Store.Entries() {
		if e.OSFamily != "windows" {
			continue
		}
		item := winMedia{
			Slug:    e.Slug,
			Name:    e.Name,
			Enabled: e.Enabled != nil && *e.Enabled,
			Files:   map[string]int64{},
			Fetch:   opts,
		}
		for label, ref := range map[string]string{
			"bootmgr":  e.WIM.Bootmgr,
			"bcd":      e.WIM.BCD,
			"boot.sdi": e.WIM.BootSDI,
			"boot.wim": e.WIM.BootWIM,
		} {
			p, err := s.assetPath(ref)
			if err != nil {
				item.Missing = append(item.Missing, label)
				continue
			}
			st, err := os.Stat(p)
			if err != nil {
				item.Missing = append(item.Missing, label)
				continue
			}
			item.Files[label] = st.Size()
		}
		item.Ready = len(item.Missing) == 0
		winMu.Lock()
		if job, ok := winJobs[e.Slug]; ok {
			item.Job, item.JobError = job.State, job.Error
		}
		winMu.Unlock()
		out = append(out, item)
	}
	return out
}

// availableEntries drops Windows entries whose install media is not on this
// server: a client that picks one would reach wimboot with nothing to serve.
func (s *Server) availableEntries() []config.Entry {
	entries := s.Store.Entries()
	out := make([]config.Entry, 0, len(entries))
	for _, e := range entries {
		if e.BootType == "wim" {
			ok := true
			for _, ref := range []string{e.WIM.Bootmgr, e.WIM.BCD, e.WIM.BootSDI, e.WIM.BootWIM} {
				p, err := s.assetPath(ref)
				if err != nil {
					ok = false
					break
				}
				if _, err := os.Stat(p); err != nil {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func (s *Server) assetPath(ref string) (string, error) {
	if !strings.HasPrefix(ref, "/assets/") {
		return "", fmt.Errorf("not an asset path: %q", ref)
	}
	return s.Cfg.AssetsPath(strings.TrimPrefix(ref, "/assets/"))
}

// fetchOptions lists the Windows chain in order, with the honest capability
// of each source for install media.
func (s *Server) fetchOptions() []fetchOption {
	chain := imagesrc.Defaults().Windows
	if s.SourceOverview != nil {
		if st := s.SourceOverview(); len(st.Windows) > 0 {
			chain = st.Windows
		}
	}
	out := make([]fetchOption, 0, len(chain))
	for _, id := range chain {
		src, ok := imagesrc.Lookup(id)
		if !ok {
			continue
		}
		opt := fetchOption{Source: id, Label: src.Label, Cap: string(src.Cap), URL: src.Homepage}
		switch id {
		case "os-index":
			opt.Status = "metadata"
			opt.Note = "indexes Windows releases but publishes no ISO URL"
		case "massgrave":
			opt.Status = "manual"
			opt.Note = "genuine ISO links per language; a browser has to start the transfer"
		case "uupdump":
			opt.Status = "assemble"
			opt.Note = "UUP file set from Microsoft's CDN; needs assembly into an ISO"
		default:
			opt.Status = "direct"
			opt.Note = "downloadable by the server"
		}
		out = append(out, opt)
	}
	return out
}

// handleWindowsUpload accepts an ISO from the browser and slices it in the
// background. Only one file part is read, streamed straight to disk.
func (s *Server) handleWindowsUpload(w http.ResponseWriter, r *http.Request) {
	slug := r.URL.Query().Get("slug")
	if slug == "" {
		http.Error(w, "slug required", http.StatusBadRequest)
		return
	}
	if _, ok := s.Store.Entry(slug); !ok {
		http.Error(w, "unknown slug "+slug, http.StatusNotFound)
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "multipart required: "+err.Error(), http.StatusBadRequest)
		return
	}
	part, err := mr.NextPart()
	if err != nil {
		http.Error(w, "no file part", http.StatusBadRequest)
		return
	}
	defer part.Close()
	name := filepath.Base(part.FileName())
	if !strings.HasSuffix(strings.ToLower(name), ".iso") {
		http.Error(w, "expected a .iso file, got "+name, http.StatusBadRequest)
		return
	}

	dir := filepath.Join(s.Cfg.DataDir, "uploads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	dst := filepath.Join(dir, slug+"-"+name)
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	n, copyErr := io.Copy(f, part)
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(tmp)
		http.Error(w, "upload failed: "+copyErr.Error(), http.StatusBadGateway)
		return
	}
	if closeErr != nil {
		os.Remove(tmp)
		http.Error(w, closeErr.Error(), http.StatusInternalServerError)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.Log.Info("windows upload", "slug", slug, "iso", name, "mb", n>>20)
	s.startImport(slug, dst)
	writeJSON(w, map[string]any{"status": "importing", "slug": slug, "iso": dst, "bytes": n})
}

// handleWindowsFetch either downloads a direct link or explains why it cannot.
func (s *Server) handleWindowsFetch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug   string `json:"slug"`
		Source string `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if _, ok := s.Store.Entry(req.Slug); !ok {
		http.Error(w, "unknown slug "+req.Slug, http.StatusNotFound)
		return
	}
	if _, ok := imagesrc.Lookup(req.Source); !ok {
		http.Error(w, "unknown source "+req.Source, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	cands, err := imagesrc.Candidates(ctx, netx.NewClient(25*time.Second), req.Source)
	if err != nil {
		writeJSON(w, map[string]any{"status": "failed", "error": err.Error()})
		return
	}
	e, _ := s.Store.Entry(req.Slug)
	var match *imagesrc.Candidate
	for i := range cands {
		c := &cands[i]
		if !strings.HasPrefix(strings.ToLower(c.OS), strings.ToLower(e.Name)) &&
			!strings.HasPrefix(strings.ToLower(e.Name), strings.ToLower(c.OS)) {
			continue
		}
		if c.URL != "" {
			match = c
			break
		}
	}
	if match == nil {
		writeJSON(w, map[string]any{
			"status": "manual",
			"reason": req.Source + " has no direct ISO URL for " + e.Name,
		})
		return
	}
	iso, err := s.download(ctx, req.Slug, match.URL)
	if err != nil {
		writeJSON(w, map[string]any{"status": "failed", "error": err.Error()})
		return
	}
	s.startImport(req.Slug, iso)
	writeJSON(w, map[string]any{"status": "importing", "iso": iso, "url": match.URL})
}

// download streams a remote ISO into data/uploads and returns its path.
func (s *Server) download(ctx context.Context, slug, url string) (string, error) {
	dir := filepath.Join(s.Cfg.DataDir, "uploads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "pxeboot-windows/0.1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	name := filepath.Base(url)
	if !strings.HasSuffix(strings.ToLower(name), ".iso") {
		name = slug + ".iso"
	}
	dst := filepath.Join(dir, slug+"-"+name)
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(dst)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}

func (s *Server) startImport(slug, iso string) {
	winMu.Lock()
	winJobs[slug] = winJob{State: "importing", ISO: iso, At: time.Now()}
	winMu.Unlock()
	go func() {
		err := winimport.Run(iso, s.Cfg.AssetsDir, slug, func(f string, a ...any) {
			s.Log.Info("windows import", "slug", slug, "step", fmt.Sprintf(f, a...))
		})
		winMu.Lock()
		job := winJobs[slug]
		job.At = time.Now()
		if err != nil {
			job.State, job.Error = "failed", err.Error()
			s.Log.Error("windows import failed", "slug", slug, "err", err)
		} else {
			job.State = "ready"
			s.Log.Info("windows import done", "slug", slug, "iso", iso)
			if s.Store.SetEnabled(slug, true) {
				s.Log.Info("windows entry enabled", "slug", slug)
			}
		}
		winJobs[slug] = job
		winMu.Unlock()
	}()
}
