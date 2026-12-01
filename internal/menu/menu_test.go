package menu

import (
	"strings"
	"testing"

	"github.com/jas0n0ss/pxeboot/internal/config"
)

func TestIDForSanitisesSlug(t *testing.T) {
	cases := map[string]string{
		"ubuntu-24.04": "ubuntu_24_04",
		"Rocky 9":      "rocky_9",
		"9-lives":      "e_9_lives",
		"---":          "entry",
		"local-disk":   "local_disk",
	}
	for in, want := range cases {
		if got := idFor(in); got != want {
			t.Errorf("idFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestURLOrLocalExpandsAssets(t *testing.T) {
	if got := urlOrLocal("/assets/debian/linux"); got != "${server}/assets/debian/linux" {
		t.Fatalf("asset path not expanded: %q", got)
	}
	if got := urlOrLocal(" https://example.com/vmlinuz "); got != "https://example.com/vmlinuz" {
		t.Fatalf("expected trimmed remote url, got %q", got)
	}
}

func TestRenderGroupsAndSkipsDisabled(t *testing.T) {
	r := Renderer{Server: "http://10.0.0.5:8080", Title: "Pxeboot", Timeout: 10, Default: "debian-12"}
	entries := []config.Entry{
		{Slug: "win-11", Name: "Windows 11", Category: "Windows", Arch: "x64", Sort: 80, Enabled: boolPtr(false)},
		{Slug: "tools-x", Name: "Tools", Category: "Tools", Sort: 95, Enabled: boolPtr(true)},
		{Slug: "debian-12", Name: "Debian 12", Category: "Debian", Arch: "x64", Sort: 10, Enabled: boolPtr(true),
			BootType: "kernel", Kernel: "https://example.com/linux", Initrd: []string{"https://example.com/initrd.gz"}},
	}
	out := r.Render(entries)

	if strings.Contains(out, "Windows 11") {
		t.Fatalf("disabled entry leaked into menu:\n%s", out)
	}
	li := strings.Index(out, "------- Debian -------")
	wi := strings.Index(out, "------- Tools -------")
	if li < 0 || wi < 0 || li > wi {
		t.Fatalf("category order wrong (linux=%d tools=%d)", li, wi)
	}
	if !strings.Contains(out, "choose --timeout 10 --default debian_12") {
		t.Fatalf("default entry label missing:\n%s", out)
	}
	if !strings.Contains(out, "initrd https://example.com/initrd.gz initrd0") {
		t.Fatalf("initrd line missing")
	}
	if !strings.Contains(out, "kernel https://example.com/linux initrd=initrd0") {
		t.Fatalf("kernel/initrd pairing missing")
	}
}

func TestRenderEntryIsStandalone(t *testing.T) {
	r := Renderer{Server: "http://10.0.0.5:8080"}
	out := r.RenderEntry(config.Entry{Slug: "disk", BootType: "disk"})
	if !strings.HasPrefix(out, "#!ipxe\n") {
		t.Fatalf("entry script must start with shebang")
	}
	if !strings.Contains(out, "set server http://10.0.0.5:8080") {
		t.Fatalf("entry script must define server:\n%s", out)
	}
}

func boolPtr(b bool) *bool { return &b }
