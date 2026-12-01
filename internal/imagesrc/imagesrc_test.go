package imagesrc

import (
	"os"
	"path/filepath"
	"testing"
)

const massgraveFixture = `<table>
<thead><tr><th>Language<th>Arch<th>Link<tbody>
<tr><td>English<td>x64<td><a href=https://zerofs.link/f/vThaGF9/ target=_blank>x</a><td style=text-align:left>English<td style=text-align:left>x64<td style=text-align:left><a href=https://zerofs.link/f/vThaGF9/ target=_blank rel="noopener noreferrer" class="">en-us_windows_11_consumer_editions_version_26h2_updated_nov_2026_x64_dvd_699230be.iso</a>
<tr><td style=text-align:left>German<td style=text-align:left>x64<td style=text-align:left><a href=https://zerofs.link/f/bNYJwKh/ target=_blank rel="noopener noreferrer" class="">de-de_windows_11_consumer_editions_version_26h2_updated_nov_2026_x64_dvd_699230be.iso</a>
<tr><td style=text-align:left>English<td style=text-align:left>arm64<td style=text-align:left><a href=https://zerofs.link/f/armX/ target=_blank rel="noopener noreferrer" class="">en-us_windows_11_consumer_editions_version_26h2_updated_nov_2026_arm64_dvd_x.iso</a>
<tr><td style=text-align:left>English<td style=text-align:left>x64<td style=text-align:left><a href=https://zerofs.link/f/zip/ target=_blank rel="noopener noreferrer" class="">en-us_windows_11_consumer_editions_version_26h2_x64_dvd_x.iso.zip</a>
<tr><td style=text-align:left>English<td style=text-align:left>x64<td style=text-align:left><a href=https://zerofs.link/f/biz/ target=_blank rel="noopener noreferrer" class="">en-us_windows_11_business_editions_version_26h1_updated_nov_2026_x64_dvd_b9b9c498.iso</a>
<tr><td style=text-align:left>English<td style=text-align:left>x64<td style=text-align:left><a href=https://zerofs.link/f/ltsc/ target=_blank rel="noopener noreferrer" class="">en-us_windows_11_enterprise_ltsc_2024_x64_dvd_x.iso</a>
</table>`

func TestParseMassgraveFiltersAndClassifies(t *testing.T) {
	cands := parseMassgrave([]byte(massgraveFixture), "Windows 11")
	// de-de is kept (all languages are listed), arm64 and .iso.zip are dropped.
	if len(cands) != 4 {
		t.Fatalf("expected 4 candidates, got %d", len(cands))
	}

	byID := map[string]Candidate{}
	for _, c := range cands {
		byID[c.ID] = c
		if c.OS != "Windows 11" {
			t.Errorf("%s: os = %q", c.ID, c.OS)
		}
		if c.Kind != string(CapManual) || c.Source != "massgrave" {
			t.Errorf("%s: kind/source = %q/%q", c.ID, c.Kind, c.Source)
		}
		if c.Lang == "" {
			t.Errorf("%s: missing lang", c.ID)
		}
		if c.FetchURL == "" {
			t.Errorf("%s: missing fetch url", c.ID)
		}
	}

	consumer, ok := byID["windows-11-26h2-en-us-consumer"]
	if !ok {
		t.Fatalf("consumer candidate missing, have %v", keysOf(byID))
	}
	if consumer.Edition != "Consumer" || consumer.Version != "26H2" {
		t.Errorf("consumer = %q/%q", consumer.Edition, consumer.Version)
	}
	if biz := byID["windows-11-26h1-en-us-business"]; biz.Version != "26H1" {
		t.Errorf("business version = %q", biz.Version)
	}
	if ltsc := byID["windows-11-2024-en-us-enterprise-ltsc"]; ltsc.Edition != "Enterprise LTSC" {
		t.Errorf("ltsc edition = %q", ltsc.Edition)
	}
}

func keysOf(m map[string]Candidate) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestParseISOname(t *testing.T) {
	cases := []struct {
		name, version, edition string
	}{
		{"en-us_windows_11_consumer_editions_version_26h2_updated_nov_2026_x64_dvd_699230be.iso", "26H2", "Consumer"},
		{"en-us_windows_11_business_editions_version_26h1_updated_nov_2026_x64_dvd_b9b9c498.iso", "26H1", "Business"},
		{"en-us_windows_11_iot_enterprise_version_26h2_x64_dvd_7788c4bc.iso", "26H2", "IoT Enterprise"},
		{"en-us_windows_10_consumer_editions_version_22h2_x64_dvd_x.iso", "22H2", "Consumer"},
		{"en-us_windows_server_2025_x64_dvd_x.iso", "2025", "Server"},
	}
	for _, c := range cases {
		got := parseISOname(c.name)
		if got.Version != c.version {
			t.Errorf("%s: version = %q want %q", c.name, got.Version, c.version)
		}
		if c.edition != "" && got.Edition != c.edition {
			t.Errorf("%s: edition = %q want %q", c.name, got.Edition, c.edition)
		}
	}
}

func TestChoiceNormalizeAndPersist(t *testing.T) {
	ch := Choice{Linux: []string{"os-index", "bogus", "os-index"}, Windows: []string{"uupdump"}}
	ch.Normalize()
	if want := []string{"os-index", "official"}; !equal(ch.Linux, want) {
		t.Errorf("linux chain = %v want %v", ch.Linux, want)
	}
	if want := []string{"uupdump", "os-index", "massgrave"}; !equal(ch.Windows, want) {
		t.Errorf("windows chain = %v want %v", ch.Windows, want)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "sources.json")
	if err := SaveChoice(path, ch); err != nil {
		t.Fatalf("save: %v", err)
	}
	back := LoadChoice(path)
	if !equal(back.Order("windows"), ch.Windows) {
		t.Errorf("round trip windows = %v", back.Windows)
	}

	// A stale file from an older build must not break the chain.
	if err := os.WriteFile(path, []byte(`{"linux":["gone"],"windows":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	back = LoadChoice(path)
	if !equal(back.Linux, Defaults().Linux) {
		t.Errorf("unknown ids should fall back to defaults, got %v", back.Linux)
	}
}

func TestRankOf(t *testing.T) {
	if got := rankOf([]string{"a", "b"}, "b"); got != 2 {
		t.Errorf("rank = %d", got)
	}
	if got := rankOf([]string{"a"}, "z"); got != 0 {
		t.Errorf("absent rank = %d", got)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
