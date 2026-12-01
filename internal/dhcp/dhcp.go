package dhcp

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/insomniacslk/dhcp/dhcpv4"
	"golang.org/x/net/ipv4"

	"github.com/jas0n0ss/pxeboot/internal/bootfiles"
	"github.com/jas0n0ss/pxeboot/internal/store"
)

// Server answers PXE clients without handing out addresses (ProxyDHCP).
type Server struct {
	Port       int
	ServerIP   net.IP
	Interface  string
	ServerURL  string
	SecureBoot bool
	Store      *store.Store
	Log        *slog.Logger

	conn *net.UDPConn
	pc   *ipv4.PacketConn
}

// ListenAndServe blocks until the context is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	addr := fmt.Sprintf(":%d", s.Port)
	lc := net.ListenConfig{}
	pconn, err := lc.ListenPacket(ctx, "udp4", addr)
	if err != nil {
		return fmt.Errorf("dhcp listen %s: %w (raw ports need root/Administrator)", addr, err)
	}
	s.conn = pconn.(*net.UDPConn)
	// PacketConn gives us the receiving interface index and lets us reply
	// through the same NIC a broadcast arrived on.
	s.pc = ipv4.NewPacketConn(s.conn)

	go func() {
		<-ctx.Done()
		_ = s.conn.Close()
	}()

	s.Log.Info("dhcp listening", "port", s.Port, "server_ip", s.ServerIP.String(), "mode", "proxy")

	buf := make([]byte, 1500)
	for {
		n, cm, src, err := s.pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			s.Log.Warn("dhcp read", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		s.handle(ctx, buf[:n], cm, src)
	}
}

func (s *Server) handle(ctx context.Context, raw []byte, cm *ipv4.ControlMessage, src net.Addr) {
	req, err := dhcpv4.FromBytes(raw)
	if err != nil {
		return
	}
	if req.OpCode != dhcpv4.OpcodeBootRequest {
		return
	}

	class := ""
	if opt := req.Options.Get(dhcpv4.OptionClassIdentifier); opt != nil {
		class = strings.TrimRight(string(opt), "\x00")
	}
	archs := req.ClientArch()
	if len(archs) == 0 && !strings.HasPrefix(class, "PXEClient") {
		return // not a network-boot client
	}

	arch := uint16(0)
	if len(archs) > 0 {
		arch = uint16(archs[0])
	}
	firmware := "bios"
	if arch >= 6 {
		firmware = "uefi"
	}

	bootfile := bootfileFor(class, arch, s.ServerURL, s.SecureBoot)

	msgType := req.MessageType()
	var replyType dhcpv4.MessageType
	switch msgType {
	case dhcpv4.MessageTypeDiscover:
		replyType = dhcpv4.MessageTypeOffer
	case dhcpv4.MessageTypeRequest:
		replyType = dhcpv4.MessageTypeAck
	default:
		return
	}

	reply, err := dhcpv4.NewReplyFromRequest(req, dhcpv4.WithMessageType(replyType))
	if err != nil {
		s.Log.Warn("dhcp build reply", "err", err)
		return
	}
	// ProxyDHCP never leases an address.
	reply.YourIPAddr = net.IPv4zero
	reply.ServerIPAddr = s.ServerIP
	reply.BootFileName = bootfile
	reply.UpdateOption(dhcpv4.OptServerIdentifier(s.ServerIP))
	reply.UpdateOption(dhcpv4.OptClassIdentifier("PXEClient"))
	reply.UpdateOption(dhcpv4.OptGeneric(dhcpv4.OptionVendorSpecificInformation, pxeVendorOptions()))

	out := reply.ToBytes()

	dstIP := net.IPv4bcast
	dstPort := 68
	if req.GatewayIPAddr != nil && !req.GatewayIPAddr.IsUnspecified() {
		dstIP = req.GatewayIPAddr
		dstPort = 67
	}
	dst := &net.UDPAddr{IP: dstIP, Port: dstPort}

	var writeErr error
	if cm != nil && cm.IfIndex > 0 {
		_, writeErr = s.pc.WriteTo(out, &ipv4.ControlMessage{IfIndex: cm.IfIndex}, dst)
	} else {
		_, writeErr = s.conn.WriteToUDP(out, dst)
	}
	if writeErr != nil {
		// Some platforms reject setting the outgoing interface for broadcasts.
		_, writeErr = s.conn.WriteToUDP(out, dst)
	}
	if writeErr != nil {
		s.Log.Warn("dhcp send", "err", writeErr)
		return
	}

	if replyType == dhcpv4.MessageTypeOffer {
		s.Log.Debug("dhcp offer", "mac", req.ClientHWAddr.String(), "class", class, "arch", archName(arch))
		s.Store.Touch(req.ClientHWAddr.String(), "", archName(arch), firmware, "discovered", "", 10)
	}
}

// bootfileFor decides which first-stage loader to advertise. iPXE's own
// requests carry class "iPXE" and get the menu URL so second-stage booting
// still works when autoexec.ipxe is unavailable.
func bootfileFor(class string, arch uint16, serverURL string, secureBoot bool) string {
	if strings.Contains(strings.ToUpper(class), "IPXE") {
		return serverURL + "/boot/menu.ipxe"
	}
	return bootfiles.ForClient(arch, secureBoot)
}

// pxeVendorOptions builds option 43: discovery control = boot server only.
func pxeVendorOptions() []byte {
	return []byte{
		0x06, 0x01, 0x03, // discovery control: use boot server, no broadcast/multicast
		0xEE, 0x01, 0x00, // end-ish padding tolerated by most clients
	}
}

func archName(arch uint16) string {
	// RFC 4578 client system architecture values, spelled out so the mapping
	// is stable regardless of how the dhcp library names its constants.
	switch arch {
	case 0:
		return "bios-x86"
	case 6:
		return "uefi-ia32"
	case 7, 9:
		return "uefi-x64"
	case 10:
		return "arm32"
	case 11:
		return "uefi-arm64"
	default:
		return fmt.Sprintf("arch-%d", arch)
	}
}
