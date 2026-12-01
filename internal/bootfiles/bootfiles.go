package bootfiles

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

//go:embed files/*
var embedded embed.FS

// Known returns the bootloader files shipped in the binary.
func Known() []string {
	entries, err := fs.ReadDir(embedded, "files")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// Get returns the raw bytes of a shipped bootloader file.
func Get(name string) ([]byte, error) {
	name = strings.TrimPrefix(name, "/")
	if strings.Contains(name, "..") {
		return nil, fmt.Errorf("invalid bootloader name %q", name)
	}
	return fs.ReadFile(embedded, "files/"+name)
}

// Has reports whether a bootloader is embedded.
func Has(name string) bool {
	_, err := fs.Stat(embedded, "files/"+name)
	return err == nil
}

// ForClient picks the stage-1 bootloader for a PXE client.
// arch follows RFC 4578 client system architecture values.
func ForClient(arch uint16, secureBoot bool) string {
	switch arch {
	case 0: // x86 BIOS
		return "undionly.kpxe"
	case 6: // EFI IA32
		return "ipxe-ia32.efi"
	case 7, 9: // EFI x86-64 (9 = EFI x86-64 BC)
		if secureBoot {
			return "shimx64.efi"
		}
		return "ipxe.efi"
	case 11: // EFI ARM64
		if secureBoot {
			return "ipxe-arm64-sb.efi"
		}
		return "ipxe-arm64.efi"
	default:
		return "ipxe.efi"
	}
}

// AutoexecName is the second-stage script name shim expects next to itself.
const AutoexecName = "autoexec.ipxe"

// Autoexec returns the iPXE script that chains into the Pxeboot menu.
func Autoexec(serverURL string) []byte {
	return []byte(fmt.Sprintf(`#!ipxe
dhcp || goto retry
set server %s
chain ${server}/boot/menu.ipxe?mac=${net0/mac}&arch=${buildarch}
:retry
prompt Network boot failed. Press any key to retry... || exit
goto dhcp
`, serverURL))
}
