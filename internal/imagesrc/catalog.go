package imagesrc

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/netx"
)

// Candidate is one concrete image a source can offer.
type Candidate struct {
	ID       string `json:"id"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	Edition  string `json:"edition"`
	Lang     string `json:"lang"`
	Arch     string `json:"arch"`
	Group    string `json:"group,omitempty"`     // product bucket for the 2nd UI level
	URL      string `json:"url,omitempty"`       // bootable/downloadable directly
	FetchURL string `json:"fetch_url,omitempty"` // where a human starts the transfer
	Size     int64  `json:"size,omitempty"`
	Source   string `json:"source"`
	Kind     string `json:"kind"`
	Note     string `json:"note,omitempty"`
}

// Build is one Windows build uupdump can reproduce.
type Build struct {
	UUID      string `json:"uuid"`
	Title     string `json:"title"`
	Build     string `json:"build"`
	Arch      string `json:"arch"`
	Created   int64  `json:"created"`
	FileCount int    `json:"file_count"`
}

// massgravePages are the catalogue pages that list genuine Microsoft ISOs.
// Every row is Language | Arch | Link, and the href attributes are unquoted.
var massgravePages = []struct {
	path string
	os   string
}{
	{"windows_11_links", "Windows 11"},
	{"windows_10_links", "Windows 10"},
	{"windows_ltsc_links", "Windows LTSC"},
	{"windows-server-links", "Windows Server"},
}

var massgraveRow = regexp.MustCompile(
	`<td[^>]*>([^<]*)<td[^>]*>([^<]*)<td[^>]*><a href=([^\s>]+)[^>]*>([^<]+)</a>`)

var versionToken = regexp.MustCompile(`version_([0-9]{2}h[0-9](?:_[0-9]+)?|\d{4})`)
var ltscYear = regexp.MustCompile(`_ltsc_(20[0-9]{2})`)
var serverYear = regexp.MustCompile(`_server_(20[0-9]{2})`)
var yearToken = regexp.MustCompile(`_(20[0-9]{2})_x64`)

// MassgraveCandidates scrapes the genuine-ISO catalogue. Links there sit behind
// a Turnstile gate, so they are reported as fetch targets, never as direct
// sanboot URLs.
func MassgraveCandidates(ctx context.Context, c *netx.Client) ([]Candidate, error) {
	var out []Candidate
	var lastErr error
	reachable := 0
	for _, page := range massgravePages {
		body, err := c.Get(ctx, "https://massgrave.dev/"+page.path, 8<<20)
		if err != nil {
			lastErr = err
			continue
		}
		reachable++
		out = append(out, parseMassgrave(body, page.os)...)
	}
	if reachable == 0 {
		return nil, fmt.Errorf("massgrave unreachable: %w", lastErr)
	}
	sortCandidates(out)
	return out, nil
}

// parseMassgrave turns one catalogue page into candidates.
func parseMassgrave(body []byte, osName string) []Candidate {
	var out []Candidate
	for _, m := range massgraveRow.FindAllStringSubmatch(string(body), -1) {
		lang := strings.TrimSpace(m[1])
		arch := strings.TrimSpace(m[2])
		link := strings.TrimSpace(m[3])
		name := strings.TrimSpace(m[4])
		if !strings.EqualFold(arch, "x64") || !strings.HasSuffix(strings.ToLower(name), ".iso") {
			continue
		}
		cand := parseISOname(name)
		cand.OS = osName
		cand.Arch = "x64"
		cand.Lang = normalizeLang(lang, name)
		cand.FetchURL = link
		cand.Source = "massgrave"
		cand.Kind = string(CapManual)
		cand.Note = "genuine Microsoft ISO; a browser starts the transfer"
		cand.ID = slugify(cand.OS + "-" + cand.Version + "-" + cand.Lang + "-" + cand.Edition)
		out = append(out, cand)
	}
	return out
}

func normalizeLang(label, name string) string {
	if i := strings.Index(name, "_"); i > 0 {
		return strings.ToLower(name[:i])
	}
	return strings.ToLower(strings.ReplaceAll(label, " ", ""))
}

// parseISOname pulls version and edition out of a Microsoft ISO filename, e.g.
// en-us_windows_11_consumer_editions_version_26h2_updated_nov_2026_x64_dvd_x.iso
func parseISOname(name string) Candidate {
	cand := Candidate{}
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "enterprise_ltsc"), strings.Contains(low, "_ltsc"):
		cand.Edition = "Enterprise LTSC"
	case strings.Contains(low, "iot_enterprise"):
		cand.Edition = "IoT Enterprise"
	case strings.Contains(low, "business_editions"):
		cand.Edition = "Business"
	case strings.Contains(low, "consumer_editions"):
		cand.Edition = "Consumer"
	case strings.Contains(low, "server"):
		cand.Edition = "Server"
	}
	if m := versionToken.FindStringSubmatch(low); m != nil {
		cand.Version = strings.ToUpper(strings.ReplaceAll(m[1], "_", "."))
	}
	if cand.Version == "" {
		if m := ltscYear.FindStringSubmatch(low); m != nil {
			cand.Version = m[1]
		}
	}
	if cand.Version == "" {
		if m := serverYear.FindStringSubmatch(low); m != nil {
			cand.Version = m[1]
		}
	}
	if cand.Version == "" {
		if m := yearToken.FindStringSubmatch(low); m != nil {
			cand.Version = m[1]
		}
	}
	return cand
}

func sortCandidates(list []Candidate) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].OS != list[j].OS {
			return list[i].OS < list[j].OS
		}
		if list[i].Version != list[j].Version {
			return list[i].Version > list[j].Version
		}
		if (list[i].Lang == "en-us") != (list[j].Lang == "en-us") {
			return list[i].Lang == "en-us"
		}
		return list[i].Edition < list[j].Edition
	})
}

// uupDrop filters out update packages: only full OS builds are worth assembling.
var uupDrop = []string{
	"insider", "update for", "preview", ".net", "driver",
	"language pack", "feature update", "dynamic update", "oobe",
}

// UUPBuilds lists full Windows builds. With limit 1 it also counts the files of
// the newest build, which is what the console shows.
func UUPBuilds(ctx context.Context, c *netx.Client, limit int) ([]Build, error) {
	if limit <= 0 {
		limit = 5
	}
	u := "https://api.uupdump.net/listid.php?search=Windows%2011&sortBy=dateCreated&win=11"
	body, err := c.Get(ctx, u, 8<<20)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Response struct {
			Builds map[string]struct {
				Title   string `json:"title"`
				Build   string `json:"build"`
				Arch    string `json:"arch"`
				Created int64  `json:"created"`
			} `json:"builds"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("parse uupdump list: %w", err)
	}

	var out []Build
	for uuid, b := range doc.Response.Builds {
		if b.Arch != "amd64" || !strings.Contains(b.Title, "Windows 11") {
			continue
		}
		low := strings.ToLower(b.Title)
		drop := false
		for _, d := range uupDrop {
			if strings.Contains(low, d) {
				drop = true
				break
			}
		}
		if drop {
			continue
		}
		out = append(out, Build{UUID: uuid, Title: b.Title, Build: b.Build, Arch: b.Arch, Created: b.Created})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	if len(out) > limit {
		out = out[:limit]
	}
	if len(out) > 0 {
		if n, err := UUPFiles(ctx, c, out[0].UUID); err == nil {
			out[0].FileCount = n
		}
	}
	return out, nil
}

// UUPFiles returns how many Microsoft CDN objects a build is split into.
func UUPFiles(ctx context.Context, c *netx.Client, uuid string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	u := "https://api.uupdump.net/get.php?id=" + uuid + "&lang=en-us&edition=professional&pack=0"
	body, err := c.Get(ctx, u, 8<<20)
	if err != nil {
		return 0, err
	}
	var doc struct {
		Response struct {
			Files map[string]json.RawMessage `json:"files"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return 0, err
	}
	return len(doc.Response.Files), nil
}

// FormatSize renders a compact human readable size.
func FormatSize(n int64) string {
	if n <= 0 {
		return ""
	}
	const gb = 1 << 30
	const mb = 1 << 20
	if n >= gb {
		return strconv.FormatFloat(float64(n)/gb, 'f', 1, 64) + " GB"
	}
	return strconv.FormatFloat(float64(n)/mb, 'f', 0, 64) + " MB"
}

func slugify(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	return out
}
