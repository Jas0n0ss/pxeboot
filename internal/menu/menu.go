package menu

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jas0n0ss/pxeboot/internal/config"
)

// Renderer turns catalogue entries into an iPXE menu script.
type Renderer struct {
	Server  string // e.g. http://10.0.0.5:8080
	Title   string
	Timeout int
	Default string
}

// Render builds the top-level menu.
func (r *Renderer) Render(entries []config.Entry) string {
	var b strings.Builder
	b.WriteString("#!ipxe\n")
	fmt.Fprintf(&b, "set server %s\n", r.Server)
	fmt.Fprintf(&b, "echo %s — network boot\n", r.Title)
	b.WriteString("chain ${server}/boot/host.ipxe?mac=${mac:hexhyp} || goto menu\n")
	b.WriteString(":menu\n")
	b.WriteString("menu ")
	b.WriteString(r.Title)
	b.WriteString("\n")

	groups := groupByCategory(entries)
	for _, g := range groups {
		fmt.Fprintf(&b, "item --gap -- ------- %s -------\n", g.name)
		for _, e := range g.entries {
			if !e.IsEnabled() {
				continue
			}
			fmt.Fprintf(&b, "item %s %s\n", idFor(e.Slug), menuLabel(e))
		}
	}
	b.WriteString("item --gap --\n")
	b.WriteString("item reboot Reboot\n")
	b.WriteString("item shell iPXE shell\n")

	def := idFor(r.Default)
	fmt.Fprintf(&b, "choose --timeout %d --default %s target || goto cancelled\n", r.Timeout, def)
	b.WriteString("goto ${target}\n\n")

	for _, e := range entries {
		if !e.IsEnabled() {
			continue
		}
		fmt.Fprintf(&b, ":%s\n", idFor(e.Slug))
		b.WriteString(r.renderEntry(e))
		b.WriteString("\n")
	}

	b.WriteString(":reboot\nreboot\n")
	b.WriteString(":shell\nshell\n")
	b.WriteString(":cancelled\necho Boot cancelled\nexit\n")
	b.WriteString(":failed\necho Boot failed: ${errmsg}\nprompt Press any key to return to menu... || exit\ngoto menu\n")
	return b.String()
}

// RenderEntry builds a standalone script for one entry (used by /boot/entry).
func (r *Renderer) RenderEntry(e config.Entry) string {
	head := "#!ipxe\n" + fmt.Sprintf("set server %s\n", r.Server)
	tail := ":failed\necho Boot failed: ${errmsg}\nprompt Press any key... || exit\n"
	return head + r.renderEntry(e) + tail
}

func (r *Renderer) renderEntry(e config.Entry) string {
	var b strings.Builder
	switch e.BootType {
	case "kernel":
		var inits []string
		for i, u := range e.Initrd {
			if u == "" {
				continue
			}
			inits = append(inits, fmt.Sprintf("initrd=%s%d", "initrd", i))
		}
		fmt.Fprintf(&b, "kernel %s", urlOrLocal(e.Kernel))
		for _, n := range inits {
			fmt.Fprintf(&b, " %s", n)
		}
		if strings.TrimSpace(e.Cmdline) != "" {
			fmt.Fprintf(&b, " %s", e.Cmdline)
		}
		b.WriteString(" || goto failed\n")
		for i, u := range e.Initrd {
			if u == "" {
				continue
			}
			fmt.Fprintf(&b, "initrd %s initrd%d || goto failed\n", urlOrLocal(u), i)
		}
		b.WriteString("boot\n")

	case "iso":
		mode := e.ISOMode
		if mode == "" {
			mode = "sanboot"
		}
		switch mode {
		case "memdisk":
			fmt.Fprintf(&b, "kernel memdisk\ninitrd %s\nboot\n", urlOrLocal(e.ISO))
		default:
			fmt.Fprintf(&b, "sanboot %s || goto failed\n", urlOrLocal(e.ISO))
		}

	case "wim":
		fmt.Fprintf(&b, "kernel %s/wimboot\n", r.Server)
		fmt.Fprintf(&b, "initrd %s bootmgr || goto failed\n", urlOrLocal(e.WIM.Bootmgr))
		fmt.Fprintf(&b, "initrd %s BCD || goto failed\n", urlOrLocal(e.WIM.BCD))
		fmt.Fprintf(&b, "initrd %s boot.sdi || goto failed\n", urlOrLocal(e.WIM.BootSDI))
		fmt.Fprintf(&b, "initrd %s boot.wim || goto failed\n", urlOrLocal(e.WIM.BootWIM))
		b.WriteString("boot\n")

	case "chain":
		fmt.Fprintf(&b, "chain %s || goto failed\n", urlOrLocal(e.Chain))

	case "disk":
		b.WriteString("exit\n")

	case "script":
		b.WriteString(e.Script)
		if !strings.HasSuffix(e.Script, "\n") {
			b.WriteString("\n")
		}
	}

	return b.String()
}

// urlOrLocal expands "/assets/..." into the HTTP asset URL.
func urlOrLocal(u string) string {
	u = strings.TrimSpace(u)
	if strings.HasPrefix(u, "/assets/") {
		return "${server}" + u
	}
	return u
}

func idFor(slug string) string {
	var b strings.Builder
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + 32)
		default:
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "entry"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "e_" + out
	}
	return out
}

func menuLabel(e config.Entry) string {
	name := e.Name
	if utf8.RuneCountInString(name) > 26 {
		name = string([]rune(name)[:26]) + "…"
	}
	arch := e.Arch
	switch arch {
	case "x64":
		arch = "x64"
	case "any":
		arch = ""
	}
	if arch == "" {
		return name
	}
	// iPXE splits label from description on the first double space, so pad by
	// rune count: %-28s counts bytes and misaligns non-ASCII names.
	return padRight(name, 28) + " " + arch
}

func padRight(s string, width int) string {
	if n := utf8.RuneCountInString(s); n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s
}

type group struct {
	name    string
	entries []config.Entry
}

func minSort(g group) int {
	m := 1 << 30
	for _, e := range g.entries {
		if e.Sort < m {
			m = e.Sort
		}
	}
	return m
}

func groupByCategory(entries []config.Entry) []group {
	var gs []group
	idx := map[string]int{}
	for _, e := range entries {
		if !e.IsEnabled() {
			continue
		}
		i, ok := idx[e.Category]
		if !ok {
			gs = append(gs, group{name: e.Category})
			i = len(gs) - 1
			idx[e.Category] = i
		}
		gs[i].entries = append(gs[i].entries, e)
	}
	// Group order follows the smallest Sort of its entries, so families stay
	// in the order the catalog numbers them (Ubuntu first, Tools last).
	sort.SliceStable(gs, func(i, j int) bool {
		mi, mj := minSort(gs[i]), minSort(gs[j])
		if mi != mj {
			return mi < mj
		}
		return gs[i].name < gs[j].name
	})
	for i := range gs {
		sort.SliceStable(gs[i].entries, func(a, b int) bool {
			return gs[i].entries[a].Sort < gs[i].entries[b].Sort
		})
	}
	return gs
}
