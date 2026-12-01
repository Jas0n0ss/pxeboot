// Package winimport slices the four wimboot inputs out of a Windows ISO.
//
// It is shared by `pxeboot import windows` and the console upload flow, so
// the CLI and the browser end up with byte-identical assets.
package winimport

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Targets maps the four files wimboot needs to their destination inside
// assets/windows/<slug>/.
var Targets = []struct{ Dest, Pattern string }{
	{"bootmgr", `^bootmgr$`},
	{"boot/bcd", `^boot/bcd$`},
	{"boot/boot.sdi", `^boot/boot\.sdi$`},
	{"sources/boot.wim", `^sources/boot\.wim$`},
}

// PickEntries finds the wimboot inputs in a `tar -tf` listing of an ISO.
// Windows images mix uppercase ISO9660 names with lowercase UDF names, so the
// match is case-insensitive.
func PickEntries(listing []string) map[string]string {
	found := map[string]string{}
	for _, dest := range Targets {
		re := regexp.MustCompile("(?i)" + dest.Pattern)
		for _, line := range listing {
			name := EntryName(line)
			if re.MatchString(name) {
				found[dest.Dest] = name
				break
			}
		}
	}
	return found
}

// EntryName turns a `tar -tf` (or `7z l -ba`) line into a bare path.
func EntryName(line string) string {
	line = strings.TrimSpace(line)
	if fields := strings.Fields(line); len(fields) > 1 {
		line = fields[len(fields)-1]
	}
	line = strings.TrimPrefix(line, "./")
	return strings.TrimSuffix(line, "/")
}

// FindTool returns an extractor that can read ISO9660/UDF images, encoded as
// "path" or "path|7z".
func FindTool() (string, error) {
	for _, name := range []string{"bsdtar", "tar"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		out, err := exec.Command(path, "--version").Output()
		if err != nil {
			continue
		}
		low := strings.ToLower(string(out))
		if strings.Contains(low, "bsdtar") || strings.Contains(low, "libarchive") || strings.Contains(low, "bsd tar") {
			return path, nil
		}
	}
	for _, name := range []string{"7z", "7zz"} {
		if path, err := exec.LookPath(name); err == nil {
			return path + "|7z", nil
		}
	}
	return "", fmt.Errorf("no ISO extractor found: install libarchive-tools (bsdtar) or p7zip")
}

// Run extracts the stage-2 payload into assetsDir/windows/<slug>.
func Run(iso, assetsDir, slug string, logf func(string, ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	absISO, err := filepath.Abs(iso)
	if err != nil {
		return err
	}
	st, err := os.Stat(absISO)
	if err != nil {
		return fmt.Errorf("iso not found: %w", err)
	}
	logf("importing %s (%d MB) as %s", filepath.Base(absISO), st.Size()/(1<<20), slug)

	tool, err := FindTool()
	if err != nil {
		return err
	}
	logf("using %s", tool)

	listing, err := list(tool, absISO)
	if err != nil {
		return err
	}
	found := PickEntries(listing)
	for _, dest := range Targets {
		if _, ok := found[dest.Dest]; !ok {
			return fmt.Errorf("ISO is missing %s — is this a Windows installation image?", dest.Dest)
		}
	}

	destRoot := filepath.Join(assetsDir, "windows", slug)
	if err := os.MkdirAll(destRoot, 0o755); err != nil {
		return err
	}
	for _, target := range Targets {
		src := found[target.Dest]
		out := filepath.Join(destRoot, filepath.FromSlash(target.Dest))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := extract(tool, absISO, src, out); err != nil {
			return fmt.Errorf("extract %s: %w", src, err)
		}
		sz, _ := fileSize(out)
		logf("  %-18s <- %-24s %6d MB", target.Dest, src, sz/(1<<20))
	}
	logf("done. Assets live in %s", destRoot)
	return nil
}

func list(tool, iso string) ([]string, error) {
	var stdout, stderr bytes.Buffer
	var cmd *exec.Cmd
	if strings.HasSuffix(tool, "|7z") {
		cmd = exec.Command(strings.TrimSuffix(tool, "|7z"), "l", "-ba", iso)
	} else {
		cmd = exec.Command(tool, "-tf", iso)
	}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s does not open as an ISO image: %s", filepath.Base(iso), msg)
	}
	return strings.Split(stdout.String(), "\n"), nil
}

func extract(tool, iso, inside, dest string) error {
	tmp, err := os.MkdirTemp("", "pxeboot-iso-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	var cmd *exec.Cmd
	if strings.HasSuffix(tool, "|7z") {
		cmd = exec.Command(strings.TrimSuffix(tool, "|7z"), "e", "-y", "-o"+tmp, iso, inside)
	} else {
		cmd = exec.Command(tool, "-xf", iso, "-C", tmp, inside)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %s", err, strings.TrimSpace(string(out)))
	}

	var src string
	err = filepath.Walk(tmp, func(p string, info os.FileInfo, e error) error {
		if e != nil || info.IsDir() {
			return e
		}
		src = p
		return nil
	})
	if err != nil || src == "" {
		return fmt.Errorf("extracted file not found in %s", tmp)
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func fileSize(path string) (int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}
