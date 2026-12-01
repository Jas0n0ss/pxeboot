// Package hosts stores per-machine boot overrides: "next time this MAC boots,
// go straight into this entry, then forget it".
package hosts

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Override is one machine's pending boot directive.
type Override struct {
	MAC       string    `json:"mac"`
	Slug      string    `json:"slug"`
	Note      string    `json:"note,omitempty"`
	SetAt     time.Time `json:"set_at"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	Source    string    `json:"source,omitempty"`
}

// Book keeps overrides on disk so a restart does not lose a queued install.
type Book struct {
	mu    sync.Mutex
	path  string
	items map[string]Override
}

func NewBook(path string) *Book {
	b := &Book{path: path, items: map[string]Override{}}
	b.load()
	return b
}

func normalize(mac string) string {
	mac = strings.ToLower(strings.TrimSpace(mac))
	mac = strings.NewReplacer("-", ":", ".", ":", " ", "").Replace(mac)
	return mac
}

func (b *Book) load() {
	if b.path == "" {
		return
	}
	raw, err := os.ReadFile(b.path)
	if err != nil {
		return
	}
	var list []Override
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	now := time.Now()
	for _, o := range list {
		if !o.ExpiresAt.IsZero() && now.After(o.ExpiresAt) {
			continue
		}
		b.items[normalize(o.MAC)] = o
	}
}

// saveLocked is called with mu held; it must not call List().
func (b *Book) saveLocked() {
	if b.path == "" {
		return
	}
	list := make([]Override, 0, len(b.items))
	for _, o := range b.items {
		list = append(list, o)
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(b.path), 0o755)
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		_ = os.Rename(tmp, b.path)
	}
}

// Set queues a one-shot boot for mac. ttl == 0 means "until it boots".
func (b *Book) Set(mac, slug, note, source string, ttl time.Duration) error {
	mac = normalize(mac)
	if mac == "" {
		return errors.New("mac is required")
	}
	if slug == "" {
		return errors.New("entry is required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	o := Override{MAC: mac, Slug: slug, Note: note, SetAt: time.Now(), Source: source}
	if ttl > 0 {
		o.ExpiresAt = time.Now().Add(ttl)
	}
	b.items[mac] = o
	b.saveLocked()
	return nil
}

// Take returns and removes the override: a one-shot boot is consumed once.
func (b *Book) Take(mac string) (Override, bool) {
	mac = normalize(mac)
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.items[mac]
	if !ok {
		return Override{}, false
	}
	delete(b.items, mac)
	b.saveLocked()
	return o, true
}

func (b *Book) Get(mac string) (Override, bool) {
	mac = normalize(mac)
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.items[mac]
	return o, ok
}

func (b *Book) Clear(mac string) bool {
	mac = normalize(mac)
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.items[mac]
	delete(b.items, mac)
	if ok {
		b.saveLocked()
	}
	return ok
}

func (b *Book) List() []Override {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Override, 0, len(b.items))
	for _, o := range b.items {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SetAt.After(out[j].SetAt) })
	return out
}
