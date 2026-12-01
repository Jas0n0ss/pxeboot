// Package osindex reads the public ISO index published at os.404x.io and
// turns its products into bootable sanboot entries. It only needs the JSON
// document, so it keeps working when the site's UI changes.
package osindex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/jas0n0ss/pxeboot/internal/netx"
)

// DefaultURL is the index document the site itself loads.
const DefaultURL = "https://os.404x.io/data/iso.json"

// Index mirrors the document at data/iso.json.
type Index struct {
	Updated   string     `json:"updated"`
	Keep      int        `json:"keep"`
	Platforms []Platform `json:"platforms"`
	Mirrors   []Mirror   `json:"mirrors"`
	Products  []Product  `json:"products"`
}

// Platform is one top-level section (linux, tools, ...).
type Platform struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Groups []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"groups"`
}

// Mirror is a download mirror with a health check result.
type Mirror struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Country string `json:"country"`
	Base    string `json:"base"`
	Health  struct {
		OK bool `json:"ok"`
	} `json:"health"`
}

// Product is one distributable (Ubuntu, Debian, GParted, ...).
type Product struct {
	ID       string                       `json:"id"`
	Platform string                       `json:"platform"`
	Group    string                       `json:"group"`
	Name     string                       `json:"name"`
	Vendor   string                       `json:"vendor"`
	Summary  string                       `json:"summary"`
	Sources  map[string]map[string]string `json:"sources"`
	Versions []Version                    `json:"versions"`
}

// Version is one release of a product.
type Version struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	LTS       bool     `json:"lts"`
	Mirrors   []string `json:"mirrors"`
	Files     []File   `json:"files"`
	Released  string   `json:"released"`
	EOL       string   `json:"eol"`
	Supported bool     `json:"supported"`
}

// File is one artifact inside a version.
type File struct {
	Edition string `json:"edition"`
	Arch    string `json:"arch"`
	Name    string `json:"name"`
	Tree    string `json:"tree"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

// Fetch downloads and parses the index.
func Fetch(ctx context.Context, c *netx.Client, url string) (*Index, error) {
	if url == "" {
		url = DefaultURL
	}
	body, err := c.Get(ctx, url, 8<<20)
	if err != nil {
		return nil, err
	}
	return Parse(body)
}

// Parse decodes an index document.
func Parse(body []byte) (*Index, error) {
	var ix Index
	if err := json.Unmarshal(body, &ix); err != nil {
		return nil, fmt.Errorf("parse iso index: %w", err)
	}
	if len(ix.Products) == 0 {
		return nil, fmt.Errorf("iso index has no products")
	}
	return &ix, nil
}

// Options tunes entry generation.
type Options struct {
	// Mirror prefers one mirror id ("official", "tuna", "ustc", ...).
	Mirror string
	// Skip lists product ids already covered by a kernel-level family.
	Skip map[string]bool
	// Verify probes each artifact before publishing it.
	Verify bool
	// MaxPerProduct caps versions per product (default 1).
	MaxPerProduct int
}

// bootCategory maps (platform, group) to a menu category. The index groups
// products as linux/*, windows/*, virt/{hypervisor,drivers}, tools/*
// {writers,disk,pxe,rescue}. Only sections that ship a bootable ISO qualify:
// writer utilities are host-side .exe files, pxe tools are not images, and
// virtio drivers are not bootable.
func bootCategory(platform, group string) (string, bool) {
	switch platform {
	case "linux":
		return "ISO · Linux", true
	case "virt":
		if group == "hypervisor" {
			return "ISO · Tools", true
		}
	case "tools":
		if group == "disk" || group == "rescue" {
			return "ISO · Tools", true
		}
	}
	return "", false
}

// Entries converts the index into catalog entries, newest version per product.
func (ix *Index) Entries(ctx context.Context, c *netx.Client, opt Options) ([]config.Entry, []string, []string) {
	if opt.MaxPerProduct <= 0 {
		opt.MaxPerProduct = 1
	}
	var (
		entries []config.Entry
		keys    []string
		skipped []string
	)
	sortBase := 200
	for _, p := range ix.Products {
		category, ok := bootCategory(p.Platform, p.Group)
		if !ok {
			continue
		}
		if opt.Skip[p.ID] {
			continue
		}
		if len(p.Versions) == 0 {
			continue
		}
		added := 0
		for _, v := range p.Versions {
			if added >= opt.MaxPerProduct {
				break
			}
			f, ok := pickFile(v)
			if !ok {
				skipped = append(skipped, p.ID+":"+v.ID+":no-iso")
				continue
			}
			url, mirror := p.urlFor(v, f, opt.Mirror)
			if url == "" {
				skipped = append(skipped, p.ID+":"+v.ID+":no-source")
				continue
			}
			if opt.Verify && !c.Exists(ctx, url) {
				skipped = append(skipped, p.ID+":"+v.ID)
				continue
			}
			entries = append(entries, buildEntry(p, v, f, url, category, sortBase))
			keys = append(keys, p.ID+"-"+v.ID)
			sortBase += 2
			added++
			_ = mirror
		}
	}
	return entries, keys, skipped
}

func buildEntry(p Product, v Version, f File, url, category string, sort int) config.Entry {
	name := p.Name + " " + v.Label
	if f.Edition != "" {
		name += " · " + f.Edition
	}
	desc := fmt.Sprintf("sanboot direct from %s (%.1f GB)%s", hostOf(url), float64(f.Size)/(1<<30), shaNote(f.SHA256))
	return config.Entry{
		Slug:        "iso-" + p.ID + "-" + sanitize(v.ID),
		Name:        name,
		Description: desc,
		Category:    category,
		OSFamily:    "linux",
		BootType:    "iso",
		ISOMode:     "sanboot",
		Arch:        "x64",
		ISO:         url,
		Sort:        sort,
		Source:      "os-index",
	}
}

// pickFile chooses one x86_64 artifact per version. sanboot needs a real
// .iso; .img, .zip, .exe and zipped ISOs cannot be booted directly. Server
// editions win because they boot without a live-desktop detour.
// ISOLink exposes the resolved ISO URL for a release so callers can list
// products without re-implementing mirror selection.
func (p Product) ISOLink(v Version) (string, bool) {
	f, ok := pickFile(v)
	if !ok {
		return "", false
	}
	url, _ := p.urlFor(v, f, "")
	return url, url != ""
}

func pickFile(v Version) (File, bool) {
	var fallback *File
	for i, f := range v.Files {
		if !isAMD64(f.Arch) || !strings.HasSuffix(strings.ToLower(f.Name), ".iso") {
			continue
		}
		if strings.Contains(strings.ToLower(f.Edition), "server") {
			return f, true
		}
		if fallback == nil {
			fallback = &v.Files[i]
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return File{}, false
}

func isAMD64(arch string) bool {
	switch strings.ToLower(arch) {
	case "amd64", "x86_64", "x64", "x86-64":
		return true
	}
	return false
}

// urlFor resolves the artifact URL through the preferred mirror, then any
// mirror the version lists. It returns the mirror id actually used.
func (p Product) urlFor(v Version, f File, prefer string) (string, string) {
	candidates := make([]string, 0, len(v.Mirrors)+1)
	if prefer != "" {
		candidates = append(candidates, prefer)
	}
	if !contains(candidates, "official") {
		candidates = append(candidates, "official")
	}
	candidates = append(candidates, v.Mirrors...)

	for _, id := range candidates {
		src, ok := p.Sources[id]
		if !ok {
			continue
		}
		base, ok := src[f.Tree]
		if !ok || base == "" {
			continue
		}
		return joinURL(base, f.Path), id
	}
	return "", ""
}

func joinURL(base, path string) string {
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func hostOf(u string) string {
	i := strings.Index(u, "://")
	if i < 0 {
		return u
	}
	rest := u[i+3:]
	if j := strings.Index(rest, "/"); j >= 0 {
		return rest[:j]
	}
	return rest
}

func shaNote(sha string) string {
	if len(sha) < 12 {
		return ""
	}
	return " · sha256 " + sha[:12]
}

// sanitize keeps ids slug-safe for the iPXE menu label.
func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + 32)
		default:
			b.WriteRune('_')
		}
	}
	return strings.Trim(b.String(), "_")
}
