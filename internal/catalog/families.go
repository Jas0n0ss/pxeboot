package catalog

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jas0n0ss/pxeboot/internal/config"
)

// LinuxFamilies is every distro the catalog can boot straight from the
// internet, without downloading an ISO first.
func LinuxFamilies() []Family {
	return []Family{
		{
			Slug: "ubuntu", Name: "Ubuntu", Sort: 10, Kind: "kernel",
			Discover: discoverUbuntu, Build: buildUbuntu,
		},
		{
			Slug: "debian", Name: "Debian", Sort: 20, Kind: "kernel",
			Discover: discoverDebian, Build: buildDebian,
		},
		{
			Slug: "fedora", Name: "Fedora", Sort: 30, Kind: "kernel",
			Discover: discoverNumericDirs("https://dl.fedoraproject.org/pub/fedora/linux/releases/"), Build: buildFedora,
		},
		{
			Slug: "rocky", Name: "Rocky Linux", Sort: 40, Kind: "kernel",
			Discover: discoverNumericDirs("https://dl.rockylinux.org/pub/rocky/"), Build: buildRocky,
		},
		{
			Slug: "almalinux", Name: "AlmaLinux", Sort: 45, Kind: "kernel",
			Discover: discoverNumericDirs("https://repo.almalinux.org/almalinux/"), Build: buildAlma,
		},
		{
			Slug: "centos-stream", Name: "CentOS Stream", Sort: 50, Kind: "kernel",
			Discover: discoverCandidates("11-stream", "10-stream", "9-stream"), Build: buildCentOS,
		},
		{
			Slug: "opensuse", Name: "openSUSE Leap", Sort: 55, Kind: "kernel",
			Discover: discoverCandidates("16.1", "16.0", "15.6"), Build: buildOpenSUSE,
		},
		{
			Slug: "alpine", Name: "Alpine Linux", Sort: 60, Kind: "kernel",
			Discover: discoverAlpine, Build: buildAlpine,
		},
		{
			Slug: "kali", Name: "Kali Linux", Sort: 70, Kind: "kernel",
			Discover: discoverKali, Build: buildKali,
		},
	}
}

func discoverUbuntu(ctx context.Context, c *Client) ([]Version, error) {
	body, err := c.Get(ctx, "https://releases.ubuntu.com/", 4<<20)
	if err != nil {
		return nil, err
	}
	var out []Version
	for _, v := range dirsMatching(body, `^(\d{2}\.\d{2})/`) {
		label := v
		if ubuntuLTS(v) {
			label += " LTS"
		}
		out = append(out, Version{Key: v, Label: label})
	}
	// LTS releases first (they get five years of support), then everything
	// else newest-first. A short-lived interim release should never be the
	// entry an operator accidentally boots by pressing Enter.
	sort.SliceStable(out, func(i, j int) bool {
		li, lj := ubuntuLTS(out[i].Key), ubuntuLTS(out[j].Key)
		if li != lj {
			return li
		}
		return compareNumeric(out[i].Key, out[j].Key) > 0
	})
	return out, nil
}

func ubuntuLTS(key string) bool {
	year, err := strconvAtoi(key[:2])
	return err == nil && strings.HasSuffix(key, ".04") && year%2 == 0
}

func buildUbuntu(v Version) config.Entry {
	netboot := "https://releases.ubuntu.com/" + v.Key + "/netboot/amd64"
	return config.Entry{
		Name:        "Ubuntu " + v.Label,
		Description: "Server installer fetched from releases.ubuntu.com (no ISO needed)",
		BootType:    "kernel",
		Kernel:      netboot + "/linux",
		Initrd:      []string{netboot + "/initrd"},
		AutoBoot:    true,
	}
}

func discoverDebian(ctx context.Context, c *Client) ([]Version, error) {
	var out []Version
	for _, channel := range []string{"stable", "oldstable"} {
		body, err := c.Get(ctx, "https://deb.debian.org/debian/dists/"+channel+"/Release", 4<<20)
		if err != nil {
			continue
		}
		codename := firstGroup(body, `(?m)^Codename: (.+)$`)
		major := firstGroup(body, `(?m)^Version: (\d+)`)
		if codename == "" {
			continue
		}
		label := codename
		if major != "" {
			label = major + " (" + strings.ToUpper(codename[:1]) + codename[1:] + ")"
		}
		out = append(out, Version{Key: codename, Label: label})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no debian release metadata reachable")
	}
	return out, nil
}

func buildDebian(v Version) config.Entry {
	base := "https://deb.debian.org/debian/dists/" + v.Key +
		"/main/installer-amd64/current/images/netboot/debian-installer/amd64"
	return config.Entry{
		Name:        "Debian " + v.Label,
		Description: "Official netboot installer, no ISO required",
		BootType:    "kernel",
		Kernel:      base + "/linux",
		Initrd:      []string{base + "/initrd.gz"},
	}
}

func discoverNumericDirs(index string) func(context.Context, *Client) ([]Version, error) {
	return func(ctx context.Context, c *Client) ([]Version, error) {
		body, err := c.Get(ctx, index, 4<<20)
		if err != nil {
			return nil, err
		}
		var out []Version
		for _, v := range dirsMatching(body, `^(\d{1,2})/`) {
			out = append(out, Version{Key: v, Label: v})
		}
		SortNewestFirst(out)
		return out, nil
	}
}

func buildFedora(v Version) config.Entry {
	base := "https://dl.fedoraproject.org/pub/fedora/linux/releases/" + v.Key + "/Everything/x86_64/os"
	return config.Entry{
		Name:        "Fedora " + v.Key,
		Description: "Anaconda installer; repo pulled from the Fedora mirror",
		BootType:    "kernel",
		Kernel:      base + "/images/pxeboot/vmlinuz",
		Initrd:      []string{base + "/images/pxeboot/initrd.img"},
		Cmdline:     "ip=dhcp inst.repo=" + base + "/",
	}
}

func buildRocky(v Version) config.Entry {
	base := "https://dl.rockylinux.org/pub/rocky/" + v.Key
	return config.Entry{
		Name:        "Rocky Linux " + v.Key,
		Description: "RHEL-compatible installer over HTTP",
		BootType:    "kernel",
		Kernel:      base + "/BaseOS/x86_64/os/images/pxeboot/vmlinuz",
		Initrd:      []string{base + "/BaseOS/x86_64/os/images/pxeboot/initrd.img"},
		Cmdline: "ip=dhcp inst.repo=" + base + "/BaseOS/x86_64/os/," +
			base + "/AppStream/x86_64/os/",
	}
}

func buildAlma(v Version) config.Entry {
	base := "https://repo.almalinux.org/almalinux/" + v.Key
	return config.Entry{
		Name:        "AlmaLinux " + v.Key,
		Description: "RHEL-compatible installer over HTTP",
		BootType:    "kernel",
		Kernel:      base + "/BaseOS/x86_64/os/images/pxeboot/vmlinuz",
		Initrd:      []string{base + "/BaseOS/x86_64/os/images/pxeboot/initrd.img"},
		Cmdline: "ip=dhcp inst.repo=" + base + "/BaseOS/x86_64/os/," +
			base + "/AppStream/x86_64/os/",
	}
}

func discoverCandidates(candidates ...string) func(context.Context, *Client) ([]Version, error) {
	return func(ctx context.Context, c *Client) ([]Version, error) {
		var out []Version
		for _, v := range candidates {
			out = append(out, Version{Key: v, Label: v})
		}
		return out, nil
	}
}

func buildCentOS(v Version) config.Entry {
	base := "https://mirror.stream.centos.org/" + v.Key
	return config.Entry{
		Name:        "CentOS Stream " + strings.TrimSuffix(v.Key, "-stream"),
		Description: "Upstream of RHEL, installer over HTTP",
		BootType:    "kernel",
		Kernel:      base + "/BaseOS/x86_64/os/images/pxeboot/vmlinuz",
		Initrd:      []string{base + "/BaseOS/x86_64/os/images/pxeboot/initrd.img"},
		Cmdline: "ip=dhcp inst.repo=" + base + "/BaseOS/x86_64/os/," +
			base + "/AppStream/x86_64/os/",
	}
}

func buildOpenSUSE(v Version) config.Entry {
	base := "https://download.opensuse.org/distribution/leap/" + v.Key + "/repo/oss"
	return config.Entry{
		Name:        "openSUSE Leap " + v.Key,
		Description: "Leap installer; repo pulled from download.opensuse.org",
		BootType:    "kernel",
		Kernel:      base + "/boot/x86_64/loader/linux",
		Initrd:      []string{base + "/boot/x86_64/loader/initrd"},
		Cmdline:     "install=" + base + "/ quiet",
	}
}

func discoverAlpine(ctx context.Context, c *Client) ([]Version, error) {
	body, err := c.Get(ctx, "https://dl-cdn.alpinelinux.org/alpine/", 4<<20)
	if err != nil {
		return nil, err
	}
	var out []Version
	for _, v := range dirsMatching(body, `^(v3\.\d+)/`) {
		out = append(out, Version{Key: v, Label: strings.TrimPrefix(v, "v")})
	}
	SortNewestFirst(out)
	return out, nil
}

func buildAlpine(v Version) config.Entry {
	base := "https://dl-cdn.alpinelinux.org/alpine/" + v.Key + "/releases/x86_64/netboot"
	return config.Entry{
		Name:        "Alpine Linux " + v.Label,
		Description: "Tiny netboot image, boots in seconds",
		BootType:    "kernel",
		Kernel:      base + "/vmlinuz-lts",
		Initrd:      []string{base + "/initramfs-lts"},
		Cmdline: "alpine_repo=https://dl-cdn.alpinelinux.org/alpine/" + v.Key +
			"/main modloop=" + base + "/modloop-lts quiet",
	}
}

func discoverKali(ctx context.Context, c *Client) ([]Version, error) {
	return []Version{{Key: "kali-rolling", Label: "Rolling"}}, nil
}

func buildKali(v Version) config.Entry {
	base := "https://http.kali.org/kali/dists/kali-rolling/main/installer-amd64/current/images/netboot/debian-installer/amd64"
	return config.Entry{
		Name:        "Kali Linux Rolling",
		Description: "Rolling netboot installer, follows the Debian installer",
		BootType:    "kernel",
		Kernel:      base + "/linux",
		Initrd:      []string{base + "/initrd.gz"},
	}
}

func firstGroup(body []byte, pattern string) string {
	re := regexp.MustCompile(pattern)
	m := re.FindStringSubmatch(string(body))
	if m == nil || len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func strconvAtoi(s string) (int, error) {
	var n int
	_, err := fmt.Sscanf(s, "%d", &n)
	return n, err
}
