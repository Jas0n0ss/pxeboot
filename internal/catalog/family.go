package catalog

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/jas0n0ss/pxeboot/internal/netx"
)

// Version is one discoverable release of a distro family.
type Version struct {
	// Key goes into URLs and slugs: "26.04", "trixie", "10-stream".
	Key string
	// Label is what the menu shows: "26.04 LTS", "13 (Trixie)".
	Label string
}

// Family knows where a distro publishes its releases and how to boot them.
type Family struct {
	Slug     string
	Name     string
	Sort     int
	Kind     string // "kernel" or "iso"
	Discover func(ctx context.Context, c *Client) ([]Version, error)
	Build    func(v Version) config.Entry
}

// Client is the shared HTTP helper (see package netx).
type Client = netx.Client

// NewClient builds the client used for discovery and probing.
func NewClient(timeout time.Duration) *Client { return netx.NewClient(timeout) }

var hrefRE = regexp.MustCompile(`href="([^"]{1,120})"`)

// hrefs returns the raw link targets of an Apache/nginx index page.
func hrefs(body []byte) []string {
	matches := hrefRE.FindAllStringSubmatch(string(body), -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out
}

// dirsMatching keeps links that look like "<value>/" and returns the values.
func dirsMatching(body []byte, pattern string) []string {
	re := regexp.MustCompile(pattern)
	seen := map[string]bool{}
	var out []string
	for _, h := range hrefs(body) {
		m := re.FindStringSubmatch(h)
		if m == nil {
			continue
		}
		v := strings.TrimSuffix(m[1], "/")
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// SortNewestFirst orders versions by their numeric segments so "10" beats
// "9", "3.24" beats "3.20" and "16.0" beats "15.6".
func SortNewestFirst(versions []Version) {
	sort.SliceStable(versions, func(i, j int) bool {
		return compareNumeric(versions[i].Key, versions[j].Key) > 0
	})
}

func compareNumeric(a, b string) int {
	as := splitNumeric(a)
	bs := splitNumeric(b)
	for i := 0; i < len(as) && i < len(bs); i++ {
		av, aerr := strconv.Atoi(as[i])
		bv, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil:
			if av != bv {
				if av > bv {
					return 1
				}
				return -1
			}
		default:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(as) > len(bs):
		return 1
	case len(as) < len(bs):
		return -1
	}
	return 0
}

func splitNumeric(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '-' || r == '_' })
}
