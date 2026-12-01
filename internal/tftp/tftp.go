package tftp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"time"

	tftpserver "github.com/pin/tftp/v3"

	"github.com/jas0n0ss/pxeboot/internal/bootfiles"
	"github.com/jas0n0ss/pxeboot/internal/store"
)

// Server serves the stage-1 bootloaders over TFTP (the only TFTP traffic).
type Server struct {
	Port      int
	ServerURL string
	Store     *store.Store
	Log       *slog.Logger
}

func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := tftpserver.NewServer(s.read, nil)
	srv.SetTimeout(5 * time.Second)
	srv.SetBlockSize(1468)
	srv.SetRetries(3)
	srv.SetBlockSizeNegotiation(true)

	go func() {
		<-ctx.Done()
		srv.Shutdown()
	}()

	addr := fmt.Sprintf(":%d", s.Port)
	s.Log.Info("tftp listening", "port", s.Port)
	if err := srv.ListenAndServe(addr); err != nil {
		return fmt.Errorf("tftp listen %s: %w (raw ports need root/Administrator)", addr, err)
	}
	return nil
}

// aliasFor maps the fixed names a signed shim looks for onto our shipped
// images, so the Secure Boot chain works without renaming files on disk.
func aliasFor(name string) string {
	switch strings.ToLower(name) {
	case "grubx64.efi":
		return "ipxe-sb.efi"
	case "grubaa64.efi":
		return "ipxe-arm64-sb.efi"
	case "grubia32.efi":
		return "ipxe-ia32.efi"
	}
	return name
}

func (s *Server) read(filename string, rf io.ReaderFrom) error {
	name := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if name == "" || strings.Contains(name, "..") {
		return fmt.Errorf("invalid filename %q", filename)
	}

	var payload []byte
	var err error
	switch name {
	case bootfiles.AutoexecName:
		payload = bootfiles.Autoexec(s.ServerURL)
	case "menu.ipxe":
		payload = []byte(fmt.Sprintf("#!ipxe\nchain %s/boot/menu.ipxe\n", s.ServerURL))
	default:
		payload, err = bootfiles.Get(aliasFor(name))
		if err != nil {
			s.Log.Debug("tftp miss", "file", name)
			return err
		}
	}

	if _, err := rf.ReadFrom(bytes.NewReader(payload)); err != nil {
		return err
	}
	s.Log.Debug("tftp served", "file", name, "bytes", len(payload))
	return nil
}
