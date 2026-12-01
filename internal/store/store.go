package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/config"
)

// Session is one client's boot attempt, keyed by MAC.
type Session struct {
	ID        string    `json:"id"`
	MAC       string    `json:"mac"`
	IP        string    `json:"ip"`
	Arch      string    `json:"arch"`
	Firmware  string    `json:"firmware"`
	Stage     string    `json:"stage"`
	Entry     string    `json:"entry"`
	Progress  int       `json:"progress"`
	StartedAt time.Time `json:"started_at"`
	LastSeen  time.Time `json:"last_seen"`
	Error     string    `json:"error,omitempty"`
}

// Event is a single line in the control-plane feed.
type Event struct {
	Time      time.Time `json:"time"`
	Level     string    `json:"level"`
	Kind      string    `json:"kind"`
	SessionID string    `json:"session_id,omitempty"`
	Message   string    `json:"message"`
}

// Store holds catalogue entries, live sessions and an event ring buffer.
type Store struct {
	mu       sync.RWMutex
	entries  []config.Entry
	sessions map[string]*Session
	events   []Event
	subs     map[chan Event]struct{}
	path     string
}

func New(entries []config.Entry, dataDir string) *Store {
	s := &Store{
		entries:  entries,
		sessions: map[string]*Session{},
		subs:     map[chan Event]struct{}{},
	}
	if dataDir != "" {
		s.path = filepath.Join(dataDir, "sessions.json")
		s.load()
	}
	return s
}

// ReplaceEntries swaps the whole catalog; live sessions are untouched.
func (s *Store) ReplaceEntries(entries []config.Entry) {
	s.mu.Lock()
	s.entries = entries
	s.mu.Unlock()
}

func (s *Store) Entries() []config.Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]config.Entry, len(s.entries))
	copy(out, s.entries)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sort == out[j].Sort {
			return out[i].Slug < out[j].Slug
		}
		return out[i].Sort < out[j].Sort
	})
	return out
}

func (s *Store) Entry(slug string) (config.Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.entries {
		if e.Slug == slug {
			return e, true
		}
	}
	return config.Entry{}, false
}

// SetEnabled flips an entry on or off and reports whether the slug existed.
func (s *Store) SetEnabled(slug string, on bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		if s.entries[i].Slug == slug {
			v := on
			s.entries[i].Enabled = &v
			return true
		}
	}
	return false
}

// Touch records a stage transition for a client.
func (s *Store) Touch(mac, ip, arch, firmware, stage, entry string, progress int) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := mac
	if id == "" {
		id = ip
	}
	sess, ok := s.sessions[id]
	if !ok {
		sess = &Session{ID: id, MAC: mac, IP: ip, StartedAt: time.Now()}
		s.sessions[id] = sess
	}
	if mac != "" {
		sess.MAC = mac
	}
	if ip != "" {
		sess.IP = ip
	}
	if arch != "" {
		sess.Arch = arch
	}
	if firmware != "" {
		sess.Firmware = firmware
	}
	if entry != "" {
		sess.Entry = entry
	}
	sess.Stage = stage
	sess.Progress = progress
	sess.LastSeen = time.Now()
	s.persistLocked()
	return sess
}

func (s *Store) Sessions(limit int) []Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Session, 0, len(s.sessions))
	for _, v := range s.sessions {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Store) Stats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	active := 0
	now := time.Now()
	for _, v := range s.sessions {
		if now.Sub(v.LastSeen) < 5*time.Minute && v.Stage != "booted" && v.Stage != "failed" {
			active++
		}
	}
	return map[string]any{
		"active":   active,
		"sessions": len(s.sessions),
		"entries":  len(s.entries),
	}
}

// Log appends an event and fans it out to SSE subscribers.
func (s *Store) Log(level, kind, sessionID, message string) {
	ev := Event{Time: time.Now(), Level: level, Kind: kind, SessionID: sessionID, Message: message}
	s.mu.Lock()
	s.events = append(s.events, ev)
	if len(s.events) > 300 {
		s.events = s.events[len(s.events)-300:]
	}
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *Store) RecentEvents(limit int) []Event {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > len(s.events) {
		limit = len(s.events)
	}
	out := make([]Event, limit)
	copy(out, s.events[len(s.events)-limit:])
	return out
}

func (s *Store) Subscribe() chan Event {
	ch := make(chan Event, 64)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch
}

func (s *Store) Unsubscribe(ch chan Event) {
	s.mu.Lock()
	delete(s.subs, ch)
	s.mu.Unlock()
}

func (s *Store) load() {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var rows []Session
	if err := json.Unmarshal(b, &rows); err != nil {
		return
	}
	for _, r := range rows {
		s.sessions[r.ID] = &r
	}
}

func (s *Store) persistLocked() {
	if s.path == "" {
		return
	}
	rows := make([]Session, 0, len(s.sessions))
	for _, v := range s.sessions {
		rows = append(rows, *v)
	}
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err == nil {
		_ = os.Rename(tmp, s.path)
	}
}
