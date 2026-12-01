package catalog

import (
	"strings"
	"testing"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/config"
)

func TestCompareNumeric(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"10", "9", 1},
		{"9", "10", -1},
		{"3.24", "3.20", 1},
		{"16.0", "15.6", 1},
		{"26.04", "26.10", -1},
		{"v3.25", "v3.24", 1},
		{"10-stream", "9-stream", 1},
		{"26.04", "26.04", 0},
	}
	for _, c := range cases {
		if got := compareNumeric(c.a, c.b); got != c.want {
			t.Errorf("compareNumeric(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestDirsMatchingParsesIndexes(t *testing.T) {
	ubuntu := []byte(`<a href="26.04/">26.04/</a> <a href="24.04/">24.04/</a> <a href="26.10/">26.10/</a>
		<a href="14.04.6/">14.04.6/</a> <a href="../">../</a>`)
	got := dirsMatching(ubuntu, `^(\d{2}\.\d{2})/`)
	if len(got) != 3 {
		t.Fatalf("expected 3 version dirs, got %v", got)
	}

	alpine := []byte(`<a href="v3.24/">v3.24/</a> <a href="v3.20/">v3.20/</a> <a href="edge/">edge/</a>`)
	got = dirsMatching(alpine, `^(v3\.\d+)/`)
	if len(got) != 2 {
		t.Fatalf("expected 2 alpine dirs, got %v", got)
	}
}

func TestUbuntuPrefersLTS(t *testing.T) {
	versions := []Version{
		{Key: "26.10"}, {Key: "26.04"}, {Key: "24.04"}, {Key: "25.10"},
	}
	SortNewestFirst(versions)
	if versions[0].Key != "26.10" {
		t.Fatalf("expected newest first, got %v", versions[0])
	}
	if !ubuntuLTS("26.04") || ubuntuLTS("26.10") || !ubuntuLTS("24.04") {
		t.Fatalf("LTS detection is wrong")
	}
}

func TestBuildersProduceMirrorPaths(t *testing.T) {
	e := buildUbuntu(Version{Key: "26.04", Label: "26.04 LTS"})
	if e.Kernel != "https://releases.ubuntu.com/26.04/netboot/amd64/linux" {
		t.Fatalf("bad ubuntu kernel: %s", e.Kernel)
	}
	if len(e.Initrd) != 1 || !strings.HasSuffix(e.Initrd[0], "/initrd") {
		t.Fatalf("bad ubuntu initrd: %v", e.Initrd)
	}

	r := buildRocky(Version{Key: "10", Label: "10"})
	if !strings.HasSuffix(r.Kernel, "/BaseOS/x86_64/os/images/pxeboot/vmlinuz") {
		t.Fatalf("bad rocky kernel: %s", r.Kernel)
	}
	if !strings.Contains(r.Cmdline, "inst.repo=") || !strings.Contains(r.Cmdline, "AppStream") {
		t.Fatalf("rocky cmdline must point at both repos: %s", r.Cmdline)
	}

	a := buildAlpine(Version{Key: "v3.24", Label: "3.24"})
	if !strings.Contains(a.Cmdline, "modloop=") || !strings.Contains(a.Cmdline, "alpine_repo=") {
		t.Fatalf("alpine cmdline incomplete: %s", a.Cmdline)
	}

	d := buildDebian(Version{Key: "trixie", Label: "13 (Trixie)"})
	if !strings.Contains(d.Kernel, "/dists/trixie/") {
		t.Fatalf("debian kernel must follow the codename: %s", d.Kernel)
	}
}

func TestEntryForAssignsSlugAndOrder(t *testing.T) {
	f := Family{Slug: "debian", Name: "Debian", Sort: 20, Build: buildDebian}
	first := entryFor(f, Version{Key: "trixie"}, 0)
	second := entryFor(f, Version{Key: "bookworm"}, 1)
	if first.Slug != "debian-trixie" {
		t.Fatalf("slug = %q", first.Slug)
	}
	if first.Category != "Debian" {
		t.Fatalf("category = %q", first.Category)
	}
	if second.Sort <= first.Sort {
		t.Fatalf("rank must increase sort: %d vs %d", first.Sort, second.Sort)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := Snapshot{
		GeneratedAt: time.Now().Round(time.Second),
		Entries: []config.Entry{
			{Slug: "debian-trixie", Name: "Debian 13", BootType: "kernel", Kernel: "https://example.com/linux"},
		},
		Report: []FamilyReport{{Slug: "debian", Versions: []string{"trixie"}}},
	}
	if err := in.Save(dir); err != nil {
		t.Fatalf("save: %v", err)
	}
	out, err := LoadSnapshot(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(out.Entries) != 1 || out.Entries[0].Slug != "debian-trixie" {
		t.Fatalf("entries did not survive: %+v", out.Entries)
	}
	if !out.GeneratedAt.Equal(in.GeneratedAt) {
		t.Fatalf("timestamp changed: %s vs %s", out.GeneratedAt, in.GeneratedAt)
	}
}
