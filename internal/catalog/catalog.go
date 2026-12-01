package catalog

import "github.com/jas0n0ss/pxeboot/internal/config"

func boolPtr(v bool) *bool { return &v }

// Builtin is the part of the catalog that never depends on network
// discovery: the Windows WinPE templates and the local tools.
func Builtin() []config.Entry {
	return append(Windows(), Tools()...)
}

// Windows returns the WinPE templates. They stay disabled until an ISO has
// been imported into assets/ (bootmgr, BCD, boot.sdi, boot.wim).
func Windows() []config.Entry {
	var out []config.Entry
	for i, w := range []struct {
		slug string
		name string
	}{
		{"windows-11", "Windows 11"},
		{"windows-10", "Windows 10"},
		{"windows-server-2025", "Windows Server 2025"},
	} {
		out = append(out, config.Entry{
			Slug:        w.slug,
			Name:        w.name,
			Description: "WinPE via wimboot — needs ISO media before this entry can serve",
			Category:    "Windows",
			OSFamily:    "windows",
			BootType:    "wim",
			Arch:        "x64",
			WIM: config.WIMFiles{
				Bootmgr: "/assets/windows/" + w.slug + "/bootmgr",
				BCD:     "/assets/windows/" + w.slug + "/boot/bcd",
				BootSDI: "/assets/windows/" + w.slug + "/boot/boot.sdi",
				BootWIM: "/assets/windows/" + w.slug + "/sources/boot.wim",
			},
			Enabled: boolPtr(false),
			Sort:    80 + i*2,
			Source:  "catalog",
		})
	}
	return out
}

// Tools returns the always-present maintenance entries.
func Tools() []config.Entry {
	return []config.Entry{
		{
			Slug:        "local-disk",
			Name:        "Boot from local disk",
			Description: "Skip the network and hand control back to the firmware",
			Category:    "Tools",
			OSFamily:    "tool",
			BootType:    "disk",
			Arch:        "any",
			Sort:        95,
			Source:      "catalog",
		},
		{
			Slug:        "ipxe-shell",
			Name:        "iPXE shell",
			Description: "Drop to the iPXE command line for debugging",
			Category:    "Tools",
			OSFamily:    "tool",
			BootType:    "script",
			Arch:        "any",
			Script:      "shell",
			Sort:        96,
			Source:      "catalog",
		},
	}
}

// LinuxFallback is used when discovery has never run or the host is offline.
// It mirrors the oldest set of entries that used to be hard-coded.
func LinuxFallback() []config.Entry {
	return []config.Entry{
		{
			Slug:        "ubuntu-24.04",
			Name:        "Ubuntu 24.04 LTS",
			Description: "Server installer from releases.ubuntu.com (offline fallback)",
			Category:    "Ubuntu",
			OSFamily:    "linux",
			BootType:    "kernel",
			Arch:        "x64",
			Kernel:      "https://releases.ubuntu.com/24.04/netboot/amd64/linux",
			Initrd:      []string{"https://releases.ubuntu.com/24.04/netboot/amd64/initrd"},
			AutoBoot:    true,
			Sort:        10,
			Source:      "catalog",
		},
		{
			Slug:        "debian-12",
			Name:        "Debian 12 Bookworm",
			Description: "Official netboot installer (offline fallback)",
			Category:    "Debian",
			OSFamily:    "linux",
			BootType:    "kernel",
			Arch:        "x64",
			Kernel:      "https://deb.debian.org/debian/dists/bookworm/main/installer-amd64/current/images/netboot/debian-installer/amd64/linux",
			Initrd:      []string{"https://deb.debian.org/debian/dists/bookworm/main/installer-amd64/current/images/netboot/debian-installer/amd64/initrd.gz"},
			Sort:        20,
			Source:      "catalog",
		},
		{
			Slug:        "fedora-43",
			Name:        "Fedora 43",
			Description: "Anaconda installer from the Fedora mirror (offline fallback)",
			Category:    "Fedora",
			OSFamily:    "linux",
			BootType:    "kernel",
			Arch:        "x64",
			Kernel:      "https://dl.fedoraproject.org/pub/fedora/linux/releases/43/Everything/x86_64/os/images/pxeboot/vmlinuz",
			Initrd:      []string{"https://dl.fedoraproject.org/pub/fedora/linux/releases/43/Everything/x86_64/os/images/pxeboot/initrd.img"},
			Cmdline:     "ip=dhcp inst.repo=https://dl.fedoraproject.org/pub/fedora/linux/releases/43/Everything/x86_64/os/",
			Sort:        30,
			Source:      "catalog",
		},
		{
			Slug:        "rocky-9",
			Name:        "Rocky Linux 9",
			Description: "RHEL-compatible installer over HTTP (offline fallback)",
			Category:    "Rocky Linux",
			OSFamily:    "linux",
			BootType:    "kernel",
			Arch:        "x64",
			Kernel:      "https://dl.rockylinux.org/pub/rocky/9/BaseOS/x86_64/os/images/pxeboot/vmlinuz",
			Initrd:      []string{"https://dl.rockylinux.org/pub/rocky/9/BaseOS/x86_64/os/images/pxeboot/initrd.img"},
			Cmdline:     "ip=dhcp inst.repo=https://dl.rockylinux.org/pub/rocky/9/BaseOS/x86_64/os/,https://dl.rockylinux.org/pub/rocky/9/AppStream/x86_64/os/",
			Sort:        40,
			Source:      "catalog",
		},
		{
			Slug:        "alpine-3.20",
			Name:        "Alpine Linux 3.20",
			Description: "Tiny netboot image (offline fallback)",
			Category:    "Alpine Linux",
			OSFamily:    "linux",
			BootType:    "kernel",
			Arch:        "x64",
			Kernel:      "https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/x86_64/netboot/vmlinuz-lts",
			Initrd:      []string{"https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/x86_64/netboot/initramfs-lts"},
			Cmdline:     "alpine_repo=https://dl-cdn.alpinelinux.org/alpine/v3.20/main modloop=https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/x86_64/netboot/modloop-lts quiet",
			Sort:        60,
			Source:      "catalog",
		},
	}
}
