package imagesrc

import (
	"context"
	"fmt"

	"github.com/jas0n0ss/pxeboot/internal/catalog"
	"github.com/jas0n0ss/pxeboot/internal/netx"
	"github.com/jas0n0ss/pxeboot/internal/osindex"
)

// Candidates lists the concrete images one source can offer, so the console
// can walk source → platform → release instead of dumping everything at once.
// Callers should pass a context with a generous deadline: massgrave needs four
// page fetches and os-index needs the whole catalogue.
func Candidates(ctx context.Context, c *netx.Client, id string) ([]Candidate, error) {
	switch id {
	case "official":
		fams := catalog.LinuxFamilies()
		out := make([]Candidate, 0, len(fams))
		for _, f := range fams {
			out = append(out, Candidate{
				ID:      f.Slug,
				OS:      "Linux",
				Version: f.Name,
				Arch:    "x86_64",
				Source:  id,
				Kind:    "kernel",
				Note:    "netboot kernel + initrd published by the distribution",
			})
		}
		return out, nil

	case "os-index":
		ix, err := osindex.Fetch(ctx, c, "")
		if err != nil {
			return nil, err
		}
		out := make([]Candidate, 0, len(ix.Products))
		for _, p := range ix.Products {
			for _, v := range p.Versions {
				cand := Candidate{
					ID:      p.ID + "-" + v.ID,
					OS:      platformBucket(p.Platform),
					Group:   p.Name,
					Version: v.Label,
					Arch:    "x86_64",
					Source:  id,
					Kind:    "iso/sanboot",
					Note:    p.Summary,
				}
				if url, ok := p.ISOLink(v); ok {
					cand.URL = url
					cand.Note = "sanboot direct from " + p.Name
				} else {
					cand.Kind = "metadata"
					cand.Note = "the index lists this release without an ISO URL"
					if p.Platform == "windows" {
						cand.Note = "the index lists this release without an ISO URL (vendor sign-in may be required)"
					}
				}
				out = append(out, cand)
			}
		}
		return out, nil

	case "massgrave":
		return MassgraveCandidates(ctx, c)

	case "uupdump":
		builds, err := UUPBuilds(ctx, c, 8)
		if err != nil {
			return nil, err
		}
		out := make([]Candidate, 0, len(builds))
		for _, b := range builds {
			note := "UUP file set: Microsoft CDN pieces that need assembling into an ISO"
			if b.FileCount > 0 {
				note = fmt.Sprintf("%d Microsoft CDN files that need assembling into an ISO", b.FileCount)
			}
			out = append(out, Candidate{
				ID:       b.UUID,
				OS:       "Windows 11",
				Version:  b.Title,
				Edition:  b.Build,
				Arch:     b.Arch,
				Kind:     "uup",
				FetchURL: "https://uupdump.net/selectedition.php?id=" + b.UUID + "&pack=0",
				Source:   id,
				Note:     note,
			})
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown source %q", id)
}

// platformBucket folds an index platform into a console-level bucket.
func platformBucket(platform string) string {
	switch platform {
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	case "virt":
		return "Virtualization"
	case "tools":
		return "Tools"
	}
	return platform
}

// isoOS folds the catalogue category into a coarse platform bucket.
func isoOS(category string) string {
	switch {
	case category == "ISO · Linux":
		return "Linux"
	case category == "ISO · Tools":
		return "Tools"
	case category == "ISO · Rescue":
		return "Rescue"
	case category == "ISO · Windows":
		return "Windows"
	}
	return category
}
