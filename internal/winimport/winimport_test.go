package winimport

import "testing"

func TestEntryName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"bootmgr", "bootmgr"},
		{"./boot/bcd", "boot/bcd"},
		{"sources/", "sources"},
		{"2026-11-01 12:00:00   D   4096  BOOT/BCD", "BOOT/BCD"},
	}
	for _, c := range cases {
		if got := EntryName(c.in); got != c.want {
			t.Errorf("EntryName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPickEntriesHandlesBothCasings(t *testing.T) {
	// libarchive on macOS lists UDF names in lowercase, ISO9660 in uppercase.
	upper := []string{
		"BOOTMGR",
		"BOOT/",
		"BOOT/BCD",
		"BOOT/BOOT.SDI",
		"SOURCES/",
		"SOURCES/BOOT.WIM",
		"SOURCES/INSTALL.WIM",
	}
	found := PickEntries(upper)
	for _, want := range []string{"bootmgr", "boot/bcd", "boot/boot.sdi", "sources/boot.wim"} {
		if _, ok := found[want]; !ok {
			t.Errorf("missing %s in %v", want, found)
		}
	}

	lower := []string{"./bootmgr", "./boot/bcd", "./boot/boot.sdi", "./sources/boot.wim"}
	found = PickEntries(lower)
	if found["bootmgr"] != "bootmgr" {
		t.Errorf("lowercase lookup failed: %v", found)
	}
}

func TestPickEntriesRejectsNonWindowsImage(t *testing.T) {
	found := PickEntries([]string{"casper/", "casper/vmlinuz", "casper/initrd", "install/"})
	for _, dest := range []string{"bootmgr", "boot/bcd", "boot/boot.sdi", "sources/boot.wim"} {
		if _, ok := found[dest]; ok {
			t.Fatalf("linux iso must not satisfy %s", dest)
		}
	}
}
