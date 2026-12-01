// Package audit keeps a short, human-readable record of console actions.
package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Entry is one console action worth remembering.
type Entry struct {
	Time   time.Time `json:"time"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target,omitempty"`
	Remote string    `json:"remote,omitempty"`
	Note   string    `json:"note,omitempty"`
}

// Log keeps the last N entries in memory and appends them to disk.
type Log struct {
	mu    sync.Mutex
	path  string
	items []Entry
	keep  int
}

func New(path string, keep int) *Log {
	if keep <= 0 {
		keep = 300
	}
	l := &Log{path: path, keep: keep}
	l.load()
	return l
}

func (l *Log) load() {
	if l.path == "" {
		return
	}
	f, err := os.Open(l.path)
	if err != nil {
		return
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for {
		var e Entry
		if err := dec.Decode(&e); err != nil {
			break
		}
		l.items = append(l.items, e)
	}
	if len(l.items) > l.keep {
		l.items = l.items[len(l.items)-l.keep:]
	}
}

// Add appends one entry. Failures to write the file never break the action.
func (l *Log) Add(e Entry) {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.items = append(l.items, e)
	if len(l.items) > l.keep {
		l.items = l.items[len(l.items)-l.keep:]
	}
	if l.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(l.path), 0o755)
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if raw, err := json.Marshal(e); err == nil {
		_, _ = f.Write(append(raw, '\n'))
	}
}

func (l *Log) Recent(n int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 || n > len(l.items) {
		n = len(l.items)
	}
	out := make([]Entry, 0, n)
	for i := len(l.items) - n; i < len(l.items); i++ {
		out = append(out, l.items[i])
	}
	return out
}
