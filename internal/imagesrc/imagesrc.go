// Package imagesrc models where mirrored OS images come from, and lets the
// operator reorder the sources per platform. A source declares how far it can
// take you: a direct artifact URL, a build that must be assembled first, or a
// page a human has to click through.
package imagesrc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jas0n0ss/pxeboot/internal/netx"
	"github.com/jas0n0ss/pxeboot/internal/osindex"
)

// Capability is how much automation a source supports.
type Capability string

const (
	// CapDirect yields URLs that iPXE can sanboot or download right away.
	CapDirect Capability = "direct"
	// CapAssemble yields Microsoft CDN file sets that need an ISO assembly step.
	CapAssemble Capability = "assemble"
	// CapManual yields genuine links that a browser must open (anti-bot gate).
	CapManual Capability = "manual"
	// CapMetadata lists products but publishes no downloadable artifact.
	CapMetadata Capability = "metadata"
)

// Source is one catalogue of downloadable media.
type Source struct {
	ID       string     `json:"id"`
	Label    string     `json:"label"`
	Cap      Capability `json:"cap"`
	Homepage string     `json:"homepage"`
	Note     string     `json:"note"`
}

// Builtin lists the sources pxeboot knows how to talk to.
var Builtin = []Source{
	{
		ID:       "official",
		Label:    "Official distro mirrors",
		Cap:      CapDirect,
		Homepage: "https://releases.ubuntu.com/",
		Note:     "Kernel + initrd published by the distribution. Fastest path, most complete installer options.",
	},
	{
		ID:       "os-index",
		Label:    "os.404x.io index",
		Cap:      CapDirect,
		Homepage: "https://os.404x.io/",
		Note:     "Whole ISOs for distros without a netboot tree, booted with sanboot. Its Windows entries carry metadata only.",
	},
	{
		ID:       "massgrave",
		Label:    "massgrave.dev",
		Cap:      CapManual,
		Homepage: "https://massgrave.dev/genuine-installation-media",
		Note:     "Genuine Microsoft ISO links per language and edition. The download sits behind Turnstile, so a browser has to start it.",
	},
	{
		ID:       "uupdump",
		Label:    "uupdump.net",
		Cap:      CapAssemble,
		Homepage: "https://uupdump.net/",
		Note:     "UUP file sets straight from Microsoft's CDN. Needs an ISO assembly step before anything can boot.",
	},
}

// Lookup returns the builtin source with the given id.
func Lookup(id string) (Source, bool) {
	for _, s := range Builtin {
		if s.ID == id {
			return s, true
		}
	}
	return Source{}, false
}

// Defaults is the per-platform preference chain. Linux prefers what the distro
// publishes itself; Windows prefers the index because it is the only Windows
// source that needs no human step, then falls back to the browsable catalogues.
func Defaults() Choice {
	return Choice{
		Linux:   []string{"official", "os-index"},
		Windows: []string{"os-index", "massgrave", "uupdump"},
	}
}

// Choice is the ordered preference chain per platform.
type Choice struct {
	Linux   []string `json:"linux"`
	Windows []string `json:"windows"`
}

// Order returns the chain for a platform ("linux" or "windows").
func (c Choice) Order(platform string) []string {
	if platform == "windows" {
		if len(c.Windows) > 0 {
			return c.Windows
		}
		return Defaults().Windows
	}
	if len(c.Linux) > 0 {
		return c.Linux
	}
	return Defaults().Linux
}

// Normalize drops unknown ids and duplicates, then appends anything missing so
// a partially hand-written config still behaves sensibly.
func (c *Choice) Normalize() {
	c.Linux = clean(c.Linux, Defaults().Linux)
	c.Windows = clean(c.Windows, Defaults().Windows)
}

func clean(in, fallback []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		if seen[id] {
			return
		}
		if _, ok := Lookup(id); !ok {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range in {
		add(id)
	}
	for _, id := range fallback {
		add(id)
	}
	return out
}

// LoadChoice reads a saved choice, falling back to defaults.
func LoadChoice(path string) Choice {
	ch := Defaults()
	b, err := os.ReadFile(path)
	if err != nil {
		return ch
	}
	var loaded Choice
	if err := json.Unmarshal(b, &loaded); err != nil {
		return Defaults()
	}
	loaded.Normalize()
	return loaded
}

// SaveChoice persists the choice so the console and CLI agree.
func SaveChoice(path string, ch Choice) error {
	ch.Normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(ch, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Status is one probe result rendered in the console.
type Status struct {
	ID               string     `json:"id"`
	Label            string     `json:"label"`
	Cap              Capability `json:"cap"`
	Note             string     `json:"note"`
	Homepage         string     `json:"homepage"`
	State            string     `json:"state"` // ok | warn | down
	Detail           string     `json:"detail"`
	Candidates       int        `json:"candidates"`
	PreferredLinux   int        `json:"preferred_linux"`
	PreferredWindows int        `json:"preferred_windows"`
}

// State is everything the console needs to render the source panel.
type State struct {
	Linux   []string `json:"linux"`
	Windows []string `json:"windows"`
	Sources []Status `json:"sources"`
}

// Overview lists the configured chains without touching the network, so the
// console can paint instantly and probe only when asked.
func Overview(ch Choice) *State {
	ch.Normalize()
	st := &State{Linux: ch.Order("linux"), Windows: ch.Order("windows")}
	for _, s := range Builtin {
		st.Sources = append(st.Sources, Status{
			ID:       s.ID,
			Label:    s.Label,
			Cap:      s.Cap,
			Note:     s.Note,
			Homepage: s.Homepage,
			State:    "unknown",
		})
	}
	for i := range st.Sources {
		st.Sources[i].PreferredLinux = rankOf(st.Linux, st.Sources[i].ID)
		st.Sources[i].PreferredWindows = rankOf(st.Windows, st.Sources[i].ID)
	}
	return st
}

// Probe checks every source and reports what each can actually deliver. A
// dead source is a "down" row, never an error.
func Probe(ctx context.Context, c *netx.Client, ch Choice) *State {
	st := &State{Linux: ch.Order("linux"), Windows: ch.Order("windows")}
	for _, s := range Builtin {
		row := Status{
			ID:               s.ID,
			Label:            s.Label,
			Cap:              s.Cap,
			Note:             s.Note,
			Homepage:         s.Homepage,
			PreferredLinux:   rankOf(st.Linux, s.ID),
			PreferredWindows: rankOf(st.Windows, s.ID),
		}
		probeOne(ctx, c, &row)
		st.Sources = append(st.Sources, row)
	}
	return st
}

func rankOf(list []string, id string) int {
	for i, v := range list {
		if v == id {
			return i + 1
		}
	}
	return 0
}

func probeOne(ctx context.Context, c *netx.Client, row *Status) {
	switch row.ID {
	case "official":
		row.State = "ok"
		row.Detail = "kernel-level netboot for 9 distro families"
	case "os-index":
		ix, err := osindex.Fetch(ctx, c, "")
		if err != nil {
			row.State, row.Detail = "down", err.Error()
			return
		}
		var linux, windows int
		for _, p := range ix.Products {
			switch p.Platform {
			case "windows":
				windows++
			case "linux":
				linux++
			}
		}
		row.State = "ok"
		row.Candidates = linux
		row.Detail = fmt.Sprintf("%d Linux products, %d Windows products (metadata only)", linux, windows)
	case "massgrave":
		cands, err := MassgraveCandidates(ctx, c)
		if err != nil {
			row.State, row.Detail = "down", err.Error()
			return
		}
		row.State = "warn"
		row.Candidates = len(cands)
		row.Detail = fmt.Sprintf("%d genuine ISO links; transfer needs a browser", len(cands))
	case "uupdump":
		builds, err := UUPBuilds(ctx, c, 1)
		if err != nil {
			row.State, row.Detail = "down", err.Error()
			return
		}
		row.State = "warn"
		row.Candidates = len(builds)
		if len(builds) > 0 && builds[0].FileCount > 0 {
			row.Detail = fmt.Sprintf("%s · %d files need assembly", builds[0].Title, builds[0].FileCount)
		} else if len(builds) > 0 {
			row.Detail = builds[0].Title + " · needs ISO assembly"
		} else {
			row.Detail = "no retail build matched"
		}
	}
}
