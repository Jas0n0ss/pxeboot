package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jas0n0ss/pxeboot/internal/catalog"
	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/spf13/cobra"
)

// catalogState owns the last discovery snapshot and refreshes it on a timer.
type catalogState struct {
	mu      sync.RWMutex
	snap    *catalog.Snapshot
	opts    catalog.Options
	dataDir string
	log     *slog.Logger
	// apply pushes the new Linux entries into the live store.
	apply func(*catalog.Snapshot)
}

func (c *catalogState) Snapshot() *catalog.Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snap
}

func (c *catalogState) setSnap(s *catalog.Snapshot) {
	c.mu.Lock()
	c.snap = s
	c.mu.Unlock()
}

// Refresh probes every family once, persists the result and publishes it.
func (c *catalogState) Refresh(ctx context.Context) (*catalog.Snapshot, error) {
	snap := catalog.DiscoverAll(ctx, c.opts)
	if len(snap.Entries) == 0 {
		return &snap, fmt.Errorf("discovery returned no usable entries")
	}
	c.setSnap(&snap)
	if err := snap.Save(c.dataDir); err != nil && c.log != nil {
		c.log.Warn("catalog cache not saved", "err", err)
	}
	if c.apply != nil {
		c.apply(&snap)
	}
	return &snap, nil
}

// Run refreshes immediately when the cache is missing or stale, then keeps
// refreshing on the configured interval until the context ends.
func (c *catalogState) Run(ctx context.Context, interval time.Duration) {
	if snap := c.Snapshot(); snap == nil || snap.Age() > interval {
		if _, err := c.Refresh(ctx); err != nil && c.log != nil {
			c.log.Warn("catalog refresh failed", "err", err)
		}
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := c.Refresh(ctx); err != nil && c.log != nil {
				c.log.Warn("catalog refresh failed", "err", err)
			}
		}
	}
}

func catalogCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "catalog",
		Short: "Inspect or refresh the discovered boot catalog",
	}
	cmd.AddCommand(catalogListCmd(), catalogRefreshCmd())
	return cmd
}

func catalogListCmd() *cobra.Command {
	var cfgPath string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "Show what the last discovery run found",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			snap, err := catalog.LoadSnapshot(cfg.DataDir)
			if err != nil {
				fmt.Println("no cached catalog; run `pxeboot catalog refresh` first")
				return nil
			}
			printSnapshot(snap)
			return nil
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	return cmd
}

func catalogRefreshCmd() *cobra.Command {
	var cfgPath string
	var versions int
	cmd := &cobra.Command{
		Use:   "refresh",
		Short: "Probe every family online and rewrite the cached catalog",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			if versions <= 0 {
				versions = cfg.CatalogVersions
			}
			logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
			state := &catalogState{
				opts: catalog.Options{
					MaxVersions: versions,
					Verify:      true,
					ISOIndex:    cfg.ISOCatalog,
					ISOMirror:   cfg.ISOMirror,
					ISOURL:      cfg.ISOIndexURL,
				},
				dataDir: cfg.DataDir,
				log:     logger,
			}
			fmt.Printf("probing %d families (max %d versions each)...\n", len(catalog.LinuxFamilies()), versions)
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			snap, err := state.Refresh(ctx)
			if err != nil {
				printSnapshot(snap)
				return err
			}
			printSnapshot(snap)
			return nil
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	cmd.Flags().IntVar(&versions, "versions", 0, "max versions per family (default from config)")
	return cmd
}

func printSnapshot(snap *catalog.Snapshot) {
	if snap == nil {
		fmt.Println("no snapshot")
		return
	}
	rows := append([]catalog.FamilyReport(nil), snap.Report...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Slug < rows[j].Slug })

	fmt.Printf("\n%-16s %-14s %-28s %s\n", "FAMILY", "STATUS", "VERSIONS", "NOTE")
	fmt.Println(strings.Repeat("-", 78))
	ok := 0
	for _, r := range rows {
		status := "ok"
		note := ""
		switch {
		case r.Error != "":
			status = "FAILED"
			note = truncate(r.Error, 30)
		case len(r.Versions) == 0:
			status = "NO VERIFY"
			note = "all candidates unreachable"
		default:
			ok++
		}
		if len(r.Skipped) > 0 {
			note += " skipped: " + strings.Join(r.Skipped, ",")
		}
		fmt.Printf("%-16s %-14s %-28s %s\n", r.Slug, status, strings.Join(r.Versions, " "), truncate(note, 34))
	}
	fmt.Printf("\n%d/%d families usable, %d versions, %d entries in %dms, generated %s\n",
		ok, len(rows), versionCount(snap), len(snap.Entries), snap.DurationMS,
		snap.GeneratedAt.Format("2006-01-02 15:04:05"))
}

func versionCount(snap *catalog.Snapshot) int {
	n := 0
	for _, r := range snap.Report {
		n += len(r.Versions)
	}
	return n
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func parseDuration(s string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}
