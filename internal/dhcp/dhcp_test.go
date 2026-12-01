package dhcp

import (
	"strings"
	"testing"
)

const testServer = "http://192.168.50.64:8080"

func TestBootfileForArchitecture(t *testing.T) {
	cases := []struct {
		name       string
		arch       uint16
		class      string
		secureBoot bool
		want       string
	}{
		{"bios", 0, "PXEClient", false, "undionly.kpxe"},
		{"uefi ia32", 6, "PXEClient", false, "ipxe-ia32.efi"},
		{"uefi x64", 7, "PXEClient", false, "ipxe.efi"},
		{"uefi x64 sb", 9, "PXEClient", false, "ipxe.efi"},
		{"uefi arm64", 11, "PXEClient", false, "ipxe-arm64.efi"},
		{"x64 signed", 9, "PXEClient", true, "shimx64.efi"},
		{"arm64 signed", 11, "PXEClient", true, "ipxe-arm64-sb.efi"},
		{"ipxe second stage", 6, "iPXE", false, testServer + "/boot/menu.ipxe"},
		{"ipxe legacy case", 0, "ipxe", false, testServer + "/boot/menu.ipxe"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := bootfileFor(c.class, c.arch, testServer, c.secureBoot)
			if got != c.want {
				t.Fatalf("bootfileFor(%q,%d,sb=%v) = %q, want %q", c.class, c.arch, c.secureBoot, got, c.want)
			}
		})
	}
}

func TestVendorOptionsShape(t *testing.T) {
	opt := pxeVendorOptions()
	if len(opt) < 6 {
		t.Fatalf("option 43 too short: % x", opt)
	}
	// 0x06 0x01 0x03 => discovery control = boot server only, no bcast/mcast
	if opt[0] != 0x06 || opt[1] != 0x01 || opt[2] != 0x03 {
		t.Fatalf("unexpected discovery control: % x", opt[:3])
	}
}

func TestArchName(t *testing.T) {
	cases := map[uint16]string{
		0:  "bios-x86",
		6:  "uefi-ia32",
		9:  "uefi-x64",
		11: "uefi-arm64",
	}
	for arch, want := range cases {
		if got := archName(arch); got != want {
			t.Errorf("archName(%d) = %q, want %q", arch, got, want)
		}
	}
	if got := archName(99); !strings.HasPrefix(got, "arch-") {
		t.Errorf("unknown arch -> %q", got)
	}
}
