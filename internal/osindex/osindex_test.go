package osindex

import (
	"context"
	"strings"
	"testing"
)

const fixture = `{
  "updated": "2026-12-01T06:55:58.769Z",
  "platforms": [
    {"id":"linux","label":"Linux","groups":[{"id":"general","label":"General"}]},
    {"id":"virt","label":"Virtualisation","groups":[{"id":"hypervisor","label":"Hypervisors"},{"id":"drivers","label":"Drivers"}]},
    {"id":"tools","label":"Tools","groups":[{"id":"writers","label":"Writers"},{"id":"disk","label":"Disk"},{"id":"rescue","label":"Rescue"}]},
    {"id":"windows","label":"Microsoft","groups":[{"id":"windows","label":"Windows"},{"id":"apps","label":"Apps"}]}
  ],
  "products": [
    {
      "id":"arch","platform":"linux","group":"general","name":"Arch Linux","vendor":"Arch",
      "sources":{"official":{"main":"https://mirror.archlinux.org/iso/"},"tuna":{"main":"https://mirrors.tuna.tsinghua.edu.cn/archlinux/iso/"}},
      "versions":[{"id":"2026.11.01","label":"2026.11.01","mirrors":["official","tuna"],
        "files":[{"edition":"Live","arch":"x64","name":"archlinux-2026.11.01-x86_64.iso","tree":"main","path":"2026.11.01/archlinux-2026.11.01-x86_64.iso","size":1181116006,"sha256":"aabbccddeeff0011"}]}]
    },
    {
      "id":"rhel","platform":"linux","group":"enterprise","name":"Red Hat Enterprise Linux","vendor":"Red Hat",
      "versions":[{"id":"10","label":"10","files":[]}]
    },
    {
      "id":"ubuntu","platform":"linux","group":"general","name":"Ubuntu","vendor":"Canonical",
      "sources":{"official":{"releases":"https://releases.ubuntu.com/"}},
      "versions":[{"id":"26.04","label":"26.04 LTS","mirrors":["official"],
        "files":[
          {"edition":"Desktop","arch":"amd64","name":"ubuntu-26.04-desktop-amd64.iso","tree":"releases","path":"26.04/ubuntu-26.04-desktop-amd64.iso"},
          {"edition":"Server","arch":"amd64","name":"ubuntu-26.04-live-server-amd64.iso","tree":"releases","path":"26.04/ubuntu-26.04-live-server-amd64.iso"}
        ]}]
    },
    {
      "id":"memtest86plus","platform":"tools","group":"rescue","name":"Memtest86+","vendor":"Memtest86+",
      "sources":{"official":{"main":"https://www.memtest.org/download/"}},
      "versions":[{"id":"9.00","label":"9.00","mirrors":["official"],
        "files":[
          {"edition":"ISO image","arch":"x64","name":"mt86plus_9.00_x86_64.iso.zip","tree":"main","path":"9.00/mt86plus_9.00_x86_64.iso.zip"},
          {"edition":"Windows package","arch":"x64","name":"mt86plus_9.00_USB_Installer.exe","tree":"main","path":"9.00/mt86plus_9.00_USB_Installer.exe"}
        ]}]
    },
    {
      "id":"shredos","platform":"tools","group":"disk","name":"ShredOS","vendor":"PartialVolume",
      "sources":{"official":{"main":"https://download.shredos.example/"}},
      "versions":[{"id":"v2025.11_32_x86-64_0.43.1","label":"2025.11","mirrors":["official"],
        "files":[
          {"edition":"USB image","arch":"x64","name":"shredos.img","tree":"main","path":"shredos.img"},
          {"edition":"ISO image","arch":"x64","name":"shredos.iso","tree":"main","path":"shredos.iso"}
        ]}]
    },
    {
      "id":"proxmox","platform":"virt","group":"hypervisor","name":"Proxmox VE","vendor":"Proxmox",
      "sources":{"official":{"main":"https://download.proxmox.com/iso/"}},
      "versions":[{"id":"9.3-1","label":"9.3","mirrors":["official"],
        "files":[{"edition":"Installer","arch":"amd64","name":"proxmox-ve_9.3-1.iso","tree":"main","path":"proxmox-ve_9.3-1.iso"}]}]
    },
    {
      "id":"virtio","platform":"virt","group":"drivers","name":"virtio-win","vendor":"Red Hat",
      "versions":[{"id":"0.1.302","label":"0.1.302","files":[{"edition":"ISO","arch":"x64","name":"virtio-win.iso","tree":"main","path":"virtio-win.iso"}]}]
    },
    {
      "id":"rufus","platform":"tools","group":"writers","name":"Rufus","vendor":"Akeo",
      "versions":[{"id":"v4.16","label":"4.16","files":[]}]
    },
    {
      "id":"atlas","platform":"windows","group":"windows","name":"Atlas OS","vendor":"Atlas",
      "versions":[{"id":"0.6.2","label":"0.6.2","files":[]}]
    }
  ]
}`

func TestBootCategory(t *testing.T) {
	cases := []struct {
		platform, group string
		want            string
		ok              bool
	}{
		{"linux", "general", "ISO · Linux", true},
		{"linux", "nas", "ISO · Linux", true},
		{"virt", "hypervisor", "ISO · Tools", true},
		{"virt", "drivers", "", false},
		{"tools", "disk", "ISO · Tools", true},
		{"tools", "rescue", "ISO · Tools", true},
		{"tools", "writers", "", false},
		{"tools", "pxe", "", false},
		{"windows", "windows", "", false},
		{"windows", "apps", "", false},
	}
	for _, c := range cases {
		got, ok := bootCategory(c.platform, c.group)
		if ok != c.ok || got != c.want {
			t.Errorf("bootCategory(%q,%q) = %q,%v want %q,%v", c.platform, c.group, got, ok, c.want, c.ok)
		}
	}
}

func TestPickFileRejectsNonISOAndPrefersServer(t *testing.T) {
	ix := parse(t)
	ubuntu := product(t, ix, "ubuntu")
	f, ok := pickFile(ubuntu.Versions[0])
	if !ok {
		t.Fatal("ubuntu: expected a file")
	}
	if f.Edition != "Server" {
		t.Errorf("expected Server edition, got %q", f.Edition)
	}

	for _, id := range []string{"memtest86plus", "rufus", "rhel"} {
		p := product(t, ix, id)
		if _, ok := pickFile(p.Versions[0]); ok {
			t.Errorf("%s: should not yield a bootable file", id)
		}
	}

	shredos := product(t, ix, "shredos")
	f, ok = pickFile(shredos.Versions[0])
	if !ok || !strings.HasSuffix(f.Name, ".iso") {
		t.Errorf("shredos: expected the .iso, got %q (%v)", f.Name, ok)
	}
}

func TestURLForPrefersMirrorThenFallsBack(t *testing.T) {
	ix := parse(t)
	arch := product(t, ix, "arch")
	v := arch.Versions[0]
	f := v.Files[0]

	url, mirror := arch.urlFor(v, f, "tuna")
	if mirror != "tuna" || !strings.HasPrefix(url, "https://mirrors.tuna.tsinghua.edu.cn/") {
		t.Fatalf("preferred mirror not used: %q via %q", url, mirror)
	}
	if want := "https://mirrors.tuna.tsinghua.edu.cn/archlinux/iso/2026.11.01/archlinux-2026.11.01-x86_64.iso"; url != want {
		t.Errorf("url = %q want %q", url, want)
	}

	url, mirror = arch.urlFor(v, f, "missing-mirror")
	if mirror != "official" || !strings.HasPrefix(url, "https://mirror.archlinux.org/iso/") {
		t.Errorf("fallback failed: %q via %q", url, mirror)
	}

	// A version naming a mirror the product has no source for must not panic
	// and must fall back to official.
	arch.Versions[0].Mirrors = []string{"ghost"}
	if url, mirror = arch.urlFor(v, f, "ghost"); mirror != "official" {
		t.Errorf("unknown mirror should fall back to official, got %q", mirror)
	}
}

func TestEntriesSkipsCoveredAndUnbootable(t *testing.T) {
	ix := parse(t)
	entries, keys, skipped := ix.Entries(context.Background(), nil, Options{
		Skip: map[string]bool{"ubuntu": true},
	})

	got := map[string]bool{}
	for _, e := range entries {
		got[e.Slug] = true
		if e.BootType != "iso" || e.ISOMode != "sanboot" || e.Arch != "x64" {
			t.Errorf("%s: wrong boot fields %+v", e.Slug, e)
		}
		if e.Source != "os-index" {
			t.Errorf("%s: source = %q", e.Slug, e.Source)
		}
	}
	for _, slug := range []string{
		"iso-arch-2026_11_01",
		"iso-shredos-v2025_11_32_x86_64_0_43_1",
		"iso-proxmox-9_3_1",
	} {
		if !got[slug] {
			t.Errorf("missing entry %s (have %v)", slug, keys)
		}
	}
	for _, slug := range []string{"iso-ubuntu-26_04", "iso-memtest86plus-9_00", "iso-rufus-v4_16", "iso-atlas-0_6_2", "iso-virtio-0_1_302"} {
		if got[slug] {
			t.Errorf("entry %s should have been skipped", slug)
		}
	}

	var sawNoISO bool
	for _, s := range skipped {
		if strings.Contains(s, "memtest86plus:9.00:no-iso") {
			sawNoISO = true
		}
	}
	if !sawNoISO {
		t.Errorf("expected memtest86plus recorded as no-iso, skipped=%v", skipped)
	}

	// linux products sort before tool ISOs so the menu keeps OS first.
	if entries[0].Sort != 200 {
		t.Errorf("first sort = %d want 200", entries[0].Sort)
	}
	for i := 1; i < len(entries); i++ {
		if entries[i].Sort <= entries[i-1].Sort {
			t.Errorf("sort not increasing at %d: %d then %d", i, entries[i-1].Sort, entries[i].Sort)
		}
	}
}

func parse(t *testing.T) *Index {
	t.Helper()
	ix, err := Parse([]byte(fixture))
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return ix
}

func product(t *testing.T, ix *Index, id string) *Product {
	t.Helper()
	for i := range ix.Products {
		if ix.Products[i].ID == id {
			return &ix.Products[i]
		}
	}
	t.Fatalf("product %q missing from fixture", id)
	return nil
}
