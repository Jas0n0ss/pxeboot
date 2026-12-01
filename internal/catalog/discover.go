package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/jas0n0ss/pxeboot/internal/osindex"
)

// FamilyReport is what happened while probing one distro family.
type FamilyReport struct {
	Slug     string   `json:"slug"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Versions []string `json:"versions"`
	Skipped  []string `json:"skipped,omitempty"`
	Error    string   `json:"error,omitempty"`
	Millis   int64    `json:"millis"`
}

// Snapshot is the result of one full discovery run.
type Snapshot struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Entries     []config.Entry `json:"entries"`
	Report      []FamilyReport `json:"report"`
	DurationMS  int64          `json:"duration_ms"`
}

// Age reports how stale the snapshot is.
func (s *Snapshot) Age() time.Duration { return time.Since(s.GeneratedAt) }

// Options tunes a discovery run.
type Options struct {
	// MaxVersions caps how many releases per family land in the menu.
	MaxVersions int
	// Timeout bounds each HTTP call.
	Timeout time.Duration
	// Concurrency bounds how many families are probed at once.
	Concurrency int
	// Verify HEAD-checks every generated entry before publishing it.
	Verify bool
	// ISOIndex also merges the os.404x.io ISO catalog (sanboot entries).
	ISOIndex bool
	// ISOURL overrides the index document location.
	ISOURL string
	// ISOMirror prefers a mirror id ("official", "tuna", ...).
	ISOMirror string
}

func (o Options) withDefaults() Options {
	if o.MaxVersions <= 0 {
		o.MaxVersions = 3
	}
	if o.Timeout <= 0 {
		o.Timeout = 20 * time.Second
	}
	if o.Concurrency <= 0 {
		o.Concurrency = 6
	}
	return o
}

// DiscoverAll probes every family in parallel and returns the merged catalog.
// A family that fails to answer is reported, never silently dropped.
func DiscoverAll(ctx context.Context, opt Options) Snapshot {
	opt = opt.withDefaults()
	started := time.Now()
	client := NewClient(opt.Timeout)
	families := LinuxFamilies()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		entries []config.Entry
		report  []FamilyReport
		sem     = make(chan struct{}, opt.Concurrency)
	)

	for _, f := range families {
		wg.Add(1)
		go func(f Family) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			began := time.Now()
			r := FamilyReport{Slug: f.Slug, Name: f.Name, Kind: f.Kind}
			defer func() {
				r.Millis = time.Since(began).Milliseconds()
				mu.Lock()
				report = append(report, r)
				mu.Unlock()
			}()

			fctx, cancel := context.WithTimeout(ctx, 3*opt.Timeout)
			defer cancel()

			versions, err := f.Discover(fctx, client)
			if err != nil {
				r.Error = err.Error()
				return
			}
			// Each discoverer owns its ordering (Ubuntu puts LTS first, CentOS
			// stream numbers descend); do not flatten it here.

			var built []config.Entry
			for _, v := range versions {
				if len(built) >= opt.MaxVersions {
					break
				}
				e := entryFor(f, v, len(built))
				if opt.Verify {
					if !client.Exists(fctx, probeURL(e)) {
						r.Skipped = append(r.Skipped, v.Key)
						continue
					}
				}
				built = append(built, e)
				r.Versions = append(r.Versions, v.Key)
			}
			mu.Lock()
			entries = append(entries, built...)
			mu.Unlock()
		}(f)
	}
	if opt.ISOIndex {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			began := time.Now()
			r := FamilyReport{Slug: "iso-index", Name: "os.404x.io ISO catalog", Kind: "iso"}
			defer func() {
				r.Millis = time.Since(began).Milliseconds()
				mu.Lock()
				report = append(report, r)
				mu.Unlock()
			}()

			fctx, cancel := context.WithTimeout(ctx, 4*opt.Timeout)
			defer cancel()

			idx, err := osindex.Fetch(fctx, client, opt.ISOURL)
			if err != nil {
				r.Error = err.Error()
				return
			}
			// Products that already have a kernel-level entry would only
			// duplicate the menu; the sanboot copy is strictly worse.
			skip := map[string]bool{}
			for _, f := range families {
				skip[f.Slug] = true
			}
			isoEntries, keys, skipped := idx.Entries(fctx, client, osindex.Options{
				Mirror:        opt.ISOMirror,
				Skip:          skip,
				Verify:        opt.Verify,
				MaxPerProduct: 1,
			})
			r.Versions = keys
			r.Skipped = skipped
			if len(isoEntries) == 0 {
				r.Error = "no artifact reachable"
			}
			mu.Lock()
			entries = append(entries, isoEntries...)
			mu.Unlock()
		}()
	}

	wg.Wait()

	out := Snapshot{
		GeneratedAt: time.Now(),
		Entries:     entries,
		Report:      report,
		DurationMS:  time.Since(started).Milliseconds(),
	}
	return out
}

func entryFor(f Family, v Version, rank int) config.Entry {
	e := f.Build(v)
	e.Slug = f.Slug + "-" + v.Key
	e.Category = f.Name
	e.OSFamily = "linux"
	if e.Arch == "" {
		e.Arch = "x64"
	}
	e.Sort = f.Sort + rank*2
	e.Source = "catalog"
	return e
}

// probeURL is the artifact that must exist for an entry to be trustworthy.
func probeURL(e config.Entry) string {
	switch e.BootType {
	case "kernel":
		return e.Kernel
	case "iso":
		return e.ISO
	case "chain":
		return e.Chain
	}
	return ""
}

// Save writes the snapshot atomically so a crashed refresh cannot corrupt it.
func (s Snapshot) Save(dataDir string) error {
	if dataDir == "" {
		return errors.New("no data dir")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dataDir, "catalog.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadSnapshot reads the last successful discovery run.
func LoadSnapshot(dataDir string) (*Snapshot, error) {
	if dataDir == "" {
		return nil, errors.New("no data dir")
	}
	b, err := os.ReadFile(filepath.Join(dataDir, "catalog.json"))
	if err != nil {
		return nil, err
	}
	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}
