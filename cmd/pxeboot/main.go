package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jas0n0ss/pxeboot/internal/audit"
	"github.com/jas0n0ss/pxeboot/internal/bootfiles"
	"github.com/jas0n0ss/pxeboot/internal/catalog"
	"github.com/jas0n0ss/pxeboot/internal/config"
	"github.com/jas0n0ss/pxeboot/internal/dhcp"
	"github.com/jas0n0ss/pxeboot/internal/hosts"
	"github.com/jas0n0ss/pxeboot/internal/httpsrv"
	"github.com/jas0n0ss/pxeboot/internal/imagesrc"
	"github.com/jas0n0ss/pxeboot/internal/menu"
	"github.com/jas0n0ss/pxeboot/internal/netutil"
	"github.com/jas0n0ss/pxeboot/internal/netx"
	"github.com/jas0n0ss/pxeboot/internal/store"
	"github.com/jas0n0ss/pxeboot/internal/tftp"
)

var version = "0.1.0-dev"

func main() {
	root := &cobra.Command{
		Use:           "pxeboot",
		Short:         "Modern multi-platform PXE server",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(serveCmd(), doctorCmd(), catalogCmd(), sourceCmd(), importCmd(), probeCmd(), testBootCmd(), versionCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func serveCmd() *cobra.Command {
	var (
		cfgPath   string
		httpAddr  string
		dhcpPort  int
		tftpPort  int
		iface     string
		serverIP  string
		dataDir   string
		assetsDir string
		publicURL string
		mode      string
		verbose   bool
	)

	var secureBoot bool
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the PXE server (DHCP + TFTP + HTTP + console)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			if httpAddr != "" {
				cfg.HTTPAddr = httpAddr
			}
			if dhcpPort != 0 {
				cfg.DHCPPort = dhcpPort
			}
			if tftpPort != 0 {
				cfg.TFTPPort = tftpPort
			}
			if iface != "" {
				cfg.Interface = iface
			}
			if serverIP != "" {
				cfg.ServerIP = serverIP
			}
			if dataDir != "" {
				cfg.DataDir = dataDir
			}
			if assetsDir != "" {
				cfg.AssetsDir = assetsDir
			}
			if publicURL != "" {
				cfg.PublicURL = publicURL
			}
			if mode != "" {
				cfg.DHCPMode = mode
			}
			if secureBoot {
				cfg.SecureBoot = true
			}
			if err := cfg.Validate(); err != nil {
				return err
			}
			if err := cfg.EnsureDirs(); err != nil {
				return err
			}

			level := slog.LevelInfo
			if verbose {
				level = slog.LevelDebug
			}
			log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
			httpsrv.Version = version

			// A restart spawned by the console sets this so the ports the
			// previous process held are free before we bind.
			if ms, err := strconv.Atoi(os.Getenv("PXEBOOT_RESTART_DELAY_MS")); err == nil && ms > 0 {
				log.Info("restart handover", "delay_ms", ms)
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}

			ifi, ip, _, err := netutil.Lookup(cfg.Interface)
			if err != nil {
				return err
			}
			if cfg.ServerIP != "" {
				ip = net.ParseIP(cfg.ServerIP)
				if ip == nil {
					return fmt.Errorf("invalid server_ip %q", cfg.ServerIP)
				}
			}

			httpPort := portOf(cfg.HTTPAddr, "8080")
			serverURL := cfg.PublicURL
			if serverURL == "" {
				serverURL = "http://" + ip.String()
				if httpPort != "80" {
					serverURL += ":" + httpPort
				}
			}
			serverURL = strings.TrimRight(serverURL, "/")

			// Linux entries come from the last discovery snapshot when we have
			// one; otherwise the offline fallback keeps the menu usable.
			var snap *catalog.Snapshot
			linux := catalog.LinuxFallback()
			if !cfg.CatalogOffline {
				if cached, err := catalog.LoadSnapshot(cfg.DataDir); err == nil && len(cached.Entries) > 0 {
					snap = cached
					linux = cached.Entries
				}
			}
			entries := merge(configEntries(cfg), append(catalog.Builtin(), linux...))
			for i := range entries {
				if entries[i].Source == "" {
					entries[i].Source = "custom"
				}
			}
			st := store.New(entries, cfg.DataDir)
			mr := &menu.Renderer{
				Server:  serverURL,
				Title:   cfg.Title,
				Timeout: cfg.MenuTimeout,
			}
			if cfg.DefaultEntry != "" {
				if _, ok := st.Entry(cfg.DefaultEntry); ok {
					mr.Default = cfg.DefaultEntry
				}
			}
			if mr.Default == "" {
				for _, e := range entries {
					if e.IsEnabled() {
						mr.Default = e.Slug
						break
					}
				}
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			log.Info("pxeboot starting",
				"version", version,
				"interface", ifi.Name,
				"ip", ip.String(),
				"http", cfg.HTTPAddr,
				"server_url", serverURL,
				"entries", len(entries),
				"catalog_offline", cfg.CatalogOffline,
				"auth", cfg.Auth.Enabled,
				"maintenance", cfg.Maintenance,
			)

			// Discovery stays off when the host has no internet or the config
			// asks for offline mode; the menu then serves the fallback set.
			var catalogAPI *catalogState
			if !cfg.CatalogOffline {
				catalogAPI = &catalogState{
					snap: snap,
					opts: catalog.Options{
						MaxVersions: cfg.CatalogVersions,
						Verify:      true,
						ISOIndex:    cfg.ISOCatalog,
						ISOMirror:   cfg.ISOMirror,
						ISOURL:      cfg.ISOIndexURL,
					},
					dataDir: cfg.DataDir,
					log:     log,
				}
				catalogAPI.apply = func(s *catalog.Snapshot) {
					if len(s.Entries) == 0 {
						return
					}
					all := merge(configEntries(cfg), append(catalog.Builtin(), s.Entries...))
					for i := range all {
						if all[i].Source == "" {
							all[i].Source = "custom"
						}
					}
					st.ReplaceEntries(all)
					log.Info("catalog updated", "entries", len(s.Entries), "versions", len(all))
				}
				go catalogAPI.Run(ctx, parseDuration(cfg.CatalogRefresh, 6*time.Hour))
			}

			hostBook := hosts.NewBook(filepath.Join(cfg.DataDir, "hosts.json"))
			auditLog := audit.New(filepath.Join(cfg.DataDir, "audit.jsonl"), 300)
			maint := &atomic.Bool{}
			maint.Store(cfg.Maintenance)

			ctl := make(chan string, 1)
			h := &httpsrv.Server{
				Addr:      cfg.HTTPAddr,
				ServerURL: serverURL,
				Iface:     ifi.Name,
				Started:   time.Now(),
				Cfg:       cfg,
				Store:     st,
				Menu:      mr,
				Log:       log,
				Hosts:     hostBook,
				Audit:     auditLog,
				Maint:     maint,
			}
			if catalogAPI != nil {
				h.CatalogSnapshot = catalogAPI.Snapshot
				h.CatalogRefresh = catalogAPI.Refresh
			}
			h.Control = func(action string) {
				select {
				case ctl <- action:
				default:
				}
			}
			h.SourceState = func(ctx context.Context) *imagesrc.State {
				return imagesrc.Probe(ctx, netx.NewClient(25*time.Second), sourceChoice(cfg))
			}
			h.SourceOverview = func() *imagesrc.State {
				return imagesrc.Overview(sourceChoice(cfg))
			}
			h.SourceSet = func(_ context.Context, platform, id string) error {
				if platform != "linux" && platform != "windows" {
					return fmt.Errorf("platform must be linux or windows")
				}
				if _, ok := imagesrc.Lookup(id); !ok {
					return fmt.Errorf("unknown source %q", id)
				}
				ch := sourceChoice(cfg)
				chain := []string{id}
				for _, v := range ch.Order(platform) {
					if v != id {
						chain = append(chain, v)
					}
				}
				if platform == "linux" {
					ch.Linux = chain
				} else {
					ch.Windows = chain
				}
				return imagesrc.SaveChoice(sourceFile(cfg), ch)
			}

			errCh := make(chan error, 3)
			go func() {
				if err := h.ListenAndServe(ctx); err != nil {
					errCh <- err
				}
			}()

			ts := &tftp.Server{Port: cfg.TFTPPort, ServerURL: serverURL, Store: st, Log: log}
			go func() {
				if err := ts.ListenAndServe(ctx); err != nil {
					errCh <- err
				}
			}()

			if cfg.DHCPMode != "off" {
				ds := &dhcp.Server{
					Port:       cfg.DHCPPort,
					ServerIP:   ip,
					Interface:  ifi.Name,
					ServerURL:  serverURL,
					SecureBoot: cfg.SecureBoot,
					Store:      st,
					Log:        log,
				}
				go func() {
					if err := ds.ListenAndServe(ctx); err != nil {
						errCh <- err
					}
				}()
			} else {
				log.Info("dhcp disabled; serving menu over HTTP only")
			}

			select {
			case <-ctx.Done():
				log.Info("shutting down")
				return nil
			case action := <-ctl:
				if action == "restart" {
					if err := restartSelf(log); err != nil {
						log.Error("restart failed", "err", err)
						stop()
						return err
					}
				} else {
					log.Info("stop requested from console")
				}
				stop()
				return nil
			case err := <-errCh:
				stop()
				return err
			}
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	cmd.Flags().StringVar(&httpAddr, "http", "", "HTTP listen address (default :8080)")
	cmd.Flags().IntVar(&dhcpPort, "dhcp-port", 0, "DHCP port (default 67)")
	cmd.Flags().IntVar(&tftpPort, "tftp-port", 0, "TFTP port (default 69)")
	cmd.Flags().StringVar(&iface, "iface", "", "network interface (default: first active IPv4)")
	cmd.Flags().StringVar(&serverIP, "ip", "", "override the advertised server IP")
	cmd.Flags().StringVar(&dataDir, "data", "", "data directory (default data)")
	cmd.Flags().StringVar(&assetsDir, "assets", "", "assets directory (default assets)")
	cmd.Flags().StringVar(&publicURL, "public-url", "", "URL clients should use, e.g. http://10.0.0.5:8080")
	cmd.Flags().StringVar(&mode, "dhcp-mode", "", "proxy or off")
	cmd.Flags().BoolVar(&secureBoot, "secure-boot", false, "advertise the signed shim chain (shimx64.efi) instead of raw iPXE")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "debug logging")
	return cmd
}

func doctorCmd() *cobra.Command {
	var cfgPath, iface string
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check interfaces, privileges and port availability",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			if iface != "" {
				cfg.Interface = iface
			}
			fmt.Printf("pxeboot %s (%s/%s)\n\n", version, runtime.GOOS, runtime.GOARCH)

			ifi, ip, ipnet, err := netutil.Lookup(cfg.Interface)
			if err != nil {
				fmt.Printf("[FAIL] interface      %v\n", err)
			} else {
				fmt.Printf("[ ok ] interface      %s (%s, broadcast %s)\n", ifi.Name, ip, netutil.Broadcast(ipnet))
			}

			if os.Geteuid() == 0 {
				fmt.Printf("[ ok ] privileges     root\n")
			} else if runtime.GOOS == "windows" {
				fmt.Printf("[ ?? ] privileges     run as Administrator for ports 67/69\n")
			} else if runtime.GOOS == "linux" {
				fmt.Printf("[warn] privileges     not root; ports <1024 will be refused (use sudo or:\n")
				fmt.Printf("                       sudo setcap 'cap_net_bind_service=+ep' $(which pxeboot))\n")
			} else {
				fmt.Printf("[warn] privileges     not root; ports <1024 will be refused, use sudo\n")
			}

			checkPort("DHCP", "udp", cfg.DHCPPort)
			checkPort("TFTP", "udp", cfg.TFTPPort)
			checkPort("HTTP", "tcp", atoiOr(portOf(cfg.HTTPAddr, "8080")))

			fmt.Printf("\nbootloaders embedded: %s\n", strings.Join(bootfiles.Known(), ", "))
			if snap, err := catalog.LoadSnapshot(cfg.DataDir); err == nil && len(snap.Entries) > 0 {
				fmt.Printf("catalog: %d discovered entries from %s ago (run `pxeboot catalog refresh` to re-probe)\n",
					len(snap.Entries), snap.Age().Round(time.Minute))
			} else {
				fmt.Printf("catalog: %d offline fallback entries, no snapshot yet (run `pxeboot catalog refresh`)\n",
					len(catalog.LinuxFallback())+len(catalog.Builtin()))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&cfgPath, "config", "configs/pxeboot.yaml", "path to pxeboot.yaml")
	cmd.Flags().StringVar(&iface, "iface", "", "network interface to check")
	return cmd
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("pxeboot %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		},
	}
}

func checkPort(name, network string, port int) {
	addr := fmt.Sprintf(":%d", port)
	var err error
	if network == "udp" {
		var pc net.PacketConn
		pc, err = net.ListenPacket("udp4", addr)
		if err == nil {
			_ = pc.Close()
		}
	} else {
		var ln net.Listener
		ln, err = net.Listen("tcp", addr)
		if err == nil {
			_ = ln.Close()
		}
	}
	if err != nil {
		fmt.Printf("[FAIL] %-12s port %d busy: %v\n", name, port, err)
		return
	}
	fmt.Printf("[ ok ] %-12s port %d free (%s)\n", name, port, network)
}

func portOf(addr, fallback string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil || p == "" {
		return fallback
	}
	return p
}

func atoiOr(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// merge lets user entries override builtin ones with the same slug.
func merge(user, builtin []config.Entry) []config.Entry {
	out := append([]config.Entry{}, builtin...)
	idx := map[string]int{}
	for i, e := range out {
		idx[e.Slug] = i
	}
	for _, e := range user {
		if i, ok := idx[e.Slug]; ok {
			out[i] = e
		} else {
			out = append(out, e)
			idx[e.Slug] = len(out) - 1
		}
	}
	return out
}

func configEntries(cfg *config.Config) []config.Entry { return cfg.Entries }
