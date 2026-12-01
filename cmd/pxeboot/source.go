package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/jas0n0ss/pxeboot/internal/imagesrc"
	"github.com/jas0n0ss/pxeboot/internal/netx"
	"github.com/spf13/cobra"
)

func sourceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "source",
		Short: "Choose where Windows and Linux images come from",
	}
	cmd.AddCommand(sourceListCmd(), sourceTestCmd(), sourceSetCmd(), sourceWindowsCmd())
	return cmd
}

// sourceChoice resolves the effective chain: saved choice, then config, then
// built-in defaults.
func sourceChoice(cfg *config.Config) imagesrc.Choice {
	path := sourceFile(cfg)
	if _, err := os.Stat(path); err == nil {
		return imagesrc.LoadChoice(path)
	}
	ch := imagesrc.Defaults()
	if len(cfg.ImageSources.Linux) > 0 {
		ch.Linux = cfg.ImageSources.Linux
	}
	if len(cfg.ImageSources.Windows) > 0 {
		ch.Windows = cfg.ImageSources.Windows
	}
	ch.Normalize()
	return ch
}

func sourceFile(cfg *config.Config) string {
	return filepath.Join(cfg.DataDir, "sources.json")
}

func sourceListCmd() *cobra.Command {
	var cfgPath string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show the preference chain and what each source can deliver",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			ch := sourceChoice(cfg)
			fmt.Println("linux  :", strings.Join(ch.Order("linux"), " -> "))
			fmt.Println("windows:", strings.Join(ch.Order("windows"), " -> "))
			fmt.Println()
			fmt.Printf("%-12s %-9s %-8s %-18s %s\n", "SOURCE", "CAPABILITY", "LINUX", "WINDOWS", "NOTE")
			for _, s := range imagesrc.Builtin {
				fmt.Printf("%-12s %-9s %-8s %-18s %s\n",
					s.ID, s.Cap, rankText(ch.Order("linux"), s.ID), rankText(ch.Order("windows"), s.ID), s.Note)
			}
			fmt.Printf("\nsaved at %s (absent = config/defaults)\n", sourceFile(cfg))
			return nil
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	return cmd
}

func rankText(chain []string, id string) string {
	for i, v := range chain {
		if v == id {
			return fmt.Sprintf("#%d", i+1)
		}
	}
	return "-"
}

func sourceTestCmd() *cobra.Command {
	var cfgPath string
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Probe every source and report reachability",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			st := imagesrc.Probe(ctx, netx.NewClient(25*time.Second), sourceChoice(cfg))
			fmt.Printf("%-12s %-6s %-8s %s\n", "SOURCE", "STATE", "ITEMS", "DETAIL")
			for _, r := range st.Sources {
				items := "-"
				if r.Candidates > 0 {
					items = fmt.Sprint(r.Candidates)
				}
				fmt.Printf("%-12s %-6s %-8s %s\n", r.ID, r.State, items, r.Detail)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	return cmd
}

func sourceSetCmd() *cobra.Command {
	var cfgPath string
	cmd := &cobra.Command{
		Use:   "set <linux|windows> <source...>",
		Short: "Reorder the preference chain for one platform",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			platform := strings.ToLower(args[0])
			if platform != "linux" && platform != "windows" {
				return fmt.Errorf("platform must be linux or windows, got %q", args[0])
			}
			for _, id := range args[1:] {
				if _, ok := imagesrc.Lookup(id); !ok {
					return fmt.Errorf("unknown source %q (known: official, os-index, massgrave, uupdump)", id)
				}
			}
			ch := sourceChoice(cfg)
			if platform == "linux" {
				ch.Linux = args[1:]
			} else {
				ch.Windows = args[1:]
			}
			if err := imagesrc.SaveChoice(sourceFile(cfg), ch); err != nil {
				return err
			}
			fmt.Printf("%s chain: %s\n", platform, strings.Join(ch.Order(platform), " -> "))
			return nil
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	return cmd
}

func sourceWindowsCmd() *cobra.Command {
	var cfgPath string
	var showAll bool
	cmd := &cobra.Command{
		Use:   "windows",
		Short: "List Windows images offered by the configured sources",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			ch := sourceChoice(cfg)
			c := netx.NewClient(25 * time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()

			for _, id := range ch.Order("windows") {
				src, _ := imagesrc.Lookup(id)
				switch id {
				case "massgrave":
					cands, err := imagesrc.MassgraveCandidates(ctx, c)
					if err != nil {
						fmt.Printf("\n== %s: %v\n", src.Label, err)
						continue
					}
					fmt.Printf("\n== %s (%d links, download opens in a browser)\n", src.Label, len(cands))
					fmt.Printf("%-8s %-9s %-16s %-8s %s\n", "OS", "VERSION", "EDITION", "LANG", "SIZE")
					shown := 0
					for _, x := range cands {
						if !showAll && x.Lang != "en-us" {
							continue
						}
						fmt.Printf("%-8s %-9s %-16s %-8s %s\n",
							x.OS, x.Version, x.Edition, x.Lang, imagesrc.FormatSize(x.Size))
						if shown++; shown >= 24 {
							break
						}
					}
				case "uupdump":
					builds, err := imagesrc.UUPBuilds(ctx, c, 5)
					if err != nil {
						fmt.Printf("\n== %s: %v\n", src.Label, err)
						continue
					}
					fmt.Printf("\n== %s (needs ISO assembly)\n", src.Label)
					for _, b := range builds {
						created := time.Unix(b.Created, 0).Format("2006-01-02")
						files := ""
						if b.FileCount > 0 {
							files = fmt.Sprintf(", %d files", b.FileCount)
						}
						fmt.Printf("  %-18s %-12s %s%s\n", created, b.Build, b.Title, files)
					}
				case "os-index":
					fmt.Printf("\n== %s\n", src.Label)
					fmt.Println("  Windows entries in this index carry metadata only (no downloadable URL).")
					fmt.Println("  Use `pxeboot import windows --iso <file>` after fetching it manually.")
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	cmd.Flags().BoolVar(&showAll, "all-langs", false, "also list non-English images")
	return cmd
}
