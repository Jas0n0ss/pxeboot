package tftp

import "testing"

func TestAliasForSignedShimNames(t *testing.T) {
	cases := map[string]string{
		"grubx64.efi":   "ipxe-sb.efi",
		"GRUBX64.EFI":   "ipxe-sb.efi",
		"grubaa64.efi":  "ipxe-arm64-sb.efi",
		"grubia32.efi":  "ipxe-ia32.efi",
		"ipxe.efi":      "ipxe.efi",
		"autoexec.ipxe": "autoexec.ipxe",
	}
	for in, want := range cases {
		if got := aliasFor(in); got != want {
			t.Errorf("aliasFor(%q) = %q, want %q", in, got, want)
		}
	}
}
