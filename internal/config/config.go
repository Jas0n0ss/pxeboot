package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// WIMFiles maps the wimboot initrd slots to local asset paths.
type WIMFiles struct {
	Bootmgr string `yaml:"bootmgr" json:"bootmgr"`
	BCD     string `yaml:"bcd" json:"bcd"`
	BootSDI string `yaml:"boot_sdi" json:"boot_sdi"`
	BootWIM string `yaml:"boot_wim" json:"boot_wim"`
}

// Entry is a single bootable menu item.
type Entry struct {
	Slug        string   `yaml:"slug" json:"slug"`
	Name        string   `yaml:"name" json:"name"`
	Description string   `yaml:"description" json:"description"`
	Category    string   `yaml:"category" json:"category"`
	OSFamily    string   `yaml:"os_family" json:"os_family"`
	BootType    string   `yaml:"boot_type" json:"boot_type"`
	Arch        string   `yaml:"arch" json:"arch"`
	Kernel      string   `yaml:"kernel" json:"kernel"`
	Initrd      []string `yaml:"initrd" json:"initrd"`
	Cmdline     string   `yaml:"cmdline" json:"cmdline"`
	ISO         string   `yaml:"iso" json:"iso"`
	ISOMode     string   `yaml:"iso_mode" json:"iso_mode"`
	WIM         WIMFiles `yaml:"wim" json:"wim"`
	Chain       string   `yaml:"chain" json:"chain"`
	Script      string   `yaml:"script" json:"script"`
	Enabled     *bool    `yaml:"enabled" json:"enabled,omitempty"`
	AutoBoot    bool     `yaml:"auto_boot" json:"auto_boot"`
	Sort        int      `yaml:"sort" json:"sort"`
	Source      string   `yaml:"source" json:"source"`
}

// IsEnabled defaults to true when the field is omitted.
func (e Entry) IsEnabled() bool { return e.Enabled == nil || *e.Enabled }

// ImageSources is the per-platform preference chain for image origins.
type ImageSources struct {
	Linux   []string `yaml:"linux"`
	Windows []string `yaml:"windows"`
}

// Config is the on-disk pxeboot.yaml.
type Config struct {
	Title           string `yaml:"title"`
	HTTPAddr        string `yaml:"http_addr"`
	PublicURL       string `yaml:"public_url"`
	DHCPMode        string `yaml:"dhcp_mode"`
	SecureBoot      bool   `yaml:"secure_boot"`
	DHCPPort        int    `yaml:"dhcp_port"`
	TFTPPort        int    `yaml:"tftp_port"`
	Interface       string `yaml:"interface"`
	ServerIP        string `yaml:"server_ip"`
	DataDir         string `yaml:"data_dir"`
	AssetsDir       string `yaml:"assets_dir"`
	MenuTimeout     int    `yaml:"menu_timeout"`
	DefaultEntry    string `yaml:"default_entry"`
	CatalogVersions int    `yaml:"catalog_versions"`
	CatalogRefresh  string `yaml:"catalog_refresh"`
	CatalogOffline  bool   `yaml:"catalog_offline"`
	ISOCatalog      bool   `yaml:"iso_catalog"`
	ISOMirror       string `yaml:"iso_mirror"`
	ISOIndexURL     string `yaml:"iso_index_url"`

	ImageSources ImageSources `yaml:"image_sources"`
	Quiet        bool         `yaml:"quiet"`
	Entries      []Entry      `yaml:"entries"`

	Auth        AuthConfig `yaml:"auth"`
	Maintenance bool       `yaml:"maintenance"`
}

// AuthConfig is deliberately small: one operator account, optional cookie
// session. Put a TLS proxy in front if the console leaves your LAN.
type AuthConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Realm    string `yaml:"realm"`
}

func Default() *Config {
	return &Config{
		Title:           "Pxeboot",
		HTTPAddr:        ":8080",
		DHCPMode:        "proxy",
		DHCPPort:        67,
		TFTPPort:        69,
		DataDir:         "data",
		AssetsDir:       "assets",
		MenuTimeout:     10,
		DefaultEntry:    "ubuntu-24.04",
		CatalogVersions: 3,
		CatalogRefresh:  "6h",
		ISOCatalog:      true,
		ISOMirror:       "official",
		ISOIndexURL:     "https://os.404x.io/data/iso.json",
	}
}

// Load reads a YAML file, filling unset fields from Default.
func Load(path string) (*Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}
	// Decode over the defaults so omitted keys keep working values.
	if err := yaml.Unmarshal(b, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.normalize()
	return cfg, nil
}

func (c *Config) normalize() {
	if c.Title == "" {
		c.Title = "Pxeboot"
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":8080"
	}
	if c.DHCPMode == "" {
		c.DHCPMode = "proxy"
	}
	if c.DHCPPort == 0 {
		c.DHCPPort = 67
	}
	if c.TFTPPort == 0 {
		c.TFTPPort = 69
	}
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	if c.AssetsDir == "" {
		c.AssetsDir = "assets"
	}
	if c.MenuTimeout <= 0 {
		c.MenuTimeout = 10
	}
	if c.CatalogVersions <= 0 {
		c.CatalogVersions = 3
	}
	if c.CatalogRefresh == "" {
		c.CatalogRefresh = "6h"
	}
	if c.DefaultEntry == "" && len(c.Entries) > 0 {
		c.DefaultEntry = c.Entries[0].Slug
	}
	for i := range c.Entries {
		e := &c.Entries[i]
		if e.Category == "" {
			e.Category = "Other"
		}
		if e.OSFamily == "" {
			e.OSFamily = "linux"
		}
		if e.Arch == "" {
			e.Arch = "x64"
		}
		if e.Source == "" {
			e.Source = "custom"
		}
	}
}

// Validate checks boot_type specific requirements.
func (c *Config) Validate() error {
	if c.DHCPMode != "proxy" && c.DHCPMode != "off" {
		return fmt.Errorf("dhcp_mode must be proxy or off, got %q", c.DHCPMode)
	}
	for _, e := range c.Entries {
		if e.Slug == "" || e.Name == "" {
			return fmt.Errorf("entry needs both slug and name")
		}
		switch e.BootType {
		case "kernel":
			if e.Kernel == "" {
				return fmt.Errorf("%s: kernel boot needs kernel url", e.Slug)
			}
		case "iso":
			if e.ISO == "" {
				return fmt.Errorf("%s: iso boot needs iso url", e.Slug)
			}
		case "wim":
			if e.WIM.BootWIM == "" {
				return fmt.Errorf("%s: wim boot needs boot_wim", e.Slug)
			}
		case "chain":
			if e.Chain == "" {
				return fmt.Errorf("%s: chain boot needs chain url", e.Slug)
			}
		case "disk", "script":
			// nothing to validate
		default:
			return fmt.Errorf("%s: unknown boot_type %q", e.Slug, e.BootType)
		}
	}
	return nil
}

// EnsureDirs creates the data and asset directories.
func (c *Config) EnsureDirs() error {
	for _, d := range []string{c.DataDir, c.AssetsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// AssetsPath resolves a path inside AssetsDir and refuses traversal.
func (c *Config) AssetsPath(rel string) (string, error) {
	clean := filepath.Clean("/" + strings.TrimSpace(rel))
	full := filepath.Join(c.AssetsDir, clean)
	if !strings.HasPrefix(full, filepath.Clean(c.AssetsDir)+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes assets dir")
	}
	return full, nil
}
