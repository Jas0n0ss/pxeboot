package main

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// probeCmd listens for DHCP servers on the local segment. Pxeboot runs in
// proxy mode by design; this tells you whether something else is already
// answering on :67 before you blame the menu.
func probeCmd() *cobra.Command {
	var iface string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "dhcp-probe",
		Short: "Broadcast a DHCPDISCOVER and report who answers on :67",
		RunE: func(cmd *cobra.Command, args []string) error {
			mac, err := randomMAC()
			if err != nil {
				return err
			}
			xid, err := randomXID()
			if err != nil {
				return err
			}
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
			if err != nil {
				return err
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(timeout))

			pkt := discoverPacket(xid, mac)
			dst := &net.UDPAddr{IP: net.IPv4bcast, Port: 67}
			if _, err := conn.WriteToUDP(pkt, dst); err != nil {
				return fmt.Errorf("send: %w (broadcast to :67 usually needs root)", err)
			}

			fmt.Printf("discover sent from %s (xid %08x), listening %s...\n\n", mac, xid, timeout)
			seen := map[string]bool{}
			for {
				buf := make([]byte, 1500)
				n, addr, err := conn.ReadFromUDP(buf)
				if err != nil {
					break
				}
				offer, ok := parseOffer(buf[:n], xid)
				if !ok || seen[offer.serverID] {
					continue
				}
				seen[offer.serverID] = true
				fmt.Printf("[offer] server %-16s relay %s\n", offer.serverID, addr.IP)
				if offer.bootfile != "" {
					fmt.Printf("        bootfile  %s\n", offer.bootfile)
				}
				if offer.vendor != "" {
					fmt.Printf("        next-server %s\n", offer.vendor)
				}
			}
			if len(seen) == 0 {
				fmt.Println("no DHCP server answered. That is the healthy result for proxy mode.")
				fmt.Println("if you expected one: check the interface, then try as root.")
				return nil
			}
			fmt.Printf("\n%d DHCP server(s) on this segment. Pxeboot must stay in proxy mode\n", len(seen))
			fmt.Println("so the firmware still gets an address from the real one.")
			return nil
		},
	}
	cmd.Flags().StringVar(&iface, "iface", "", "interface to broadcast on (default: all)")
	cmd.Flags().DurationVar(&timeout, "timeout", 700*time.Millisecond, "how long to wait for offers")
	return cmd
}

// testBootCmd prepares a QEMU run for one entry. It checks the pieces that
// actually decide whether a PXE boot works and prints the exact command.
func testBootCmd() *cobra.Command {
	var entry, firmware, iface string
	var run bool
	cmd := &cobra.Command{
		Use:   "test-boot",
		Short: "Check the local QEMU/OVMF pieces and print a PXE test command",
		RunE: func(cmd *cobra.Command, args []string) error {
			qemu := findQEMU()
			ovmf := findOVMF()
			fmt.Printf("qemu        %s\n", orMissing(qemu))
			fmt.Printf("ovmf        %s\n", orMissing(ovmf))
			fmt.Printf("entry       %s\n", entry)
			fmt.Printf("firmware    %s\n\n", firmware)

			if qemu == "" || ovmf == "" {
				fmt.Println("install the missing pieces first:")
				switch runtime.GOOS {
				case "darwin":
					fmt.Println("  brew install qemu")
				case "linux":
					fmt.Println("  apt install qemu-system-x86 ovmf   # or dnf install qemu-system-x86 edk2-ovmf")
				default:
					fmt.Println("  install qemu and an OVMF build, then re-run")
				}
				fmt.Println("\nnote: a PXE boot test needs the VM on a bridged interface.")
				fmt.Println("      qemu's user-mode network has its own DHCP server and will not")
				fmt.Println("      hand the VM to pxeboot at all.")
				return nil
			}

			bridge := iface
			if bridge == "" {
				bridge = "bridge0"
			}
			cmdline := fmt.Sprintf(`%s \
  -m 2048 -machine q35 -boot n \
  -drive if=pflash,format=raw,readonly=on,file=%s \
  -netdev bridge,id=n0,br=%s \
  -device e1000,netdev=n0`, qemu, ovmf, bridge)
			fmt.Println("1) bridge the host NIC first (once, may drop your network briefly):")
			if runtime.GOOS == "darwin" {
				fmt.Println("   sudo ifconfig bridge0 create && sudo ifconfig bridge0 addm en0 && sudo ifconfig bridge0 up")
			} else {
				fmt.Println("   sudo ip link add name br0 type bridge && sudo ip link set en0 master br0")
			}
			fmt.Println("\n2) run the VM (needs root for the bridge):")
			fmt.Println(cmdline)
			fmt.Printf("\n3) in the iPXE menu pick %q, or open http://<server>/boot/entry/%s?mac=xx in a browser to eyeball the script.\n", entry, entry)

			if run {
				fmt.Println("\n--run is not wired to the bridge yet; run the command above so the")
				fmt.Println("packets actually leave the host. A user-mode run would only test qemu.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&entry, "entry", "ubuntu-24.04", "entry slug to pick in the menu")
	cmd.Flags().StringVar(&firmware, "firmware", "uefi", "uefi or bios")
	cmd.Flags().StringVar(&iface, "bridge", "", "bridge interface for the VM NIC")
	cmd.Flags().BoolVar(&run, "run", false, "reserved: start the VM automatically")
	return cmd
}

func orMissing(s string) string {
	if s == "" {
		return "MISSING"
	}
	return s
}

func findQEMU() string {
	names := []string{"qemu-system-x86_64", "qemu-system-x86_64.exe"}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	for _, p := range []string{"/opt/homebrew/bin/qemu-system-x86_64", "/usr/local/bin/qemu-system-x86_64", "/usr/bin/qemu-system-x86_64", `C:\Program Files\qemu\qemu-system-x86_64.exe`} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func findOVMF() string {
	candidates := []string{
		"/opt/homebrew/share/qemu/edk2-x86_64-code.fd",
		"/usr/local/share/qemu/edk2-x86_64-code.fd",
		"/usr/share/OVMF/OVMF_CODE.fd",
		"/usr/share/ovmf/OVMF.fd",
		"/usr/share/edk2/ovmf/OVMF_CODE.fd",
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if root, err := exec.Command("brew", "--prefix").Output(); err == nil {
		p := filepath.Join(strings.TrimSpace(string(root)), "share/qemu/edk2-x86_64-code.fd")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// --- DHCP packet helpers -------------------------------------------------

func randomMAC() (string, error) {
	b := make([]byte, 6)
	if err := fillRandom(b); err != nil {
		return "", err
	}
	b[0] &^= 0x01 // unicast
	b[0] |= 0x02  // locally administered
	return net.HardwareAddr(b).String(), nil
}

func discoverPacket(xid uint32, macStr string) []byte {
	mac, _ := net.ParseMAC(macStr)
	buf := make([]byte, 0, 300)
	head := make([]byte, 28)
	head[0] = 1 // boot request
	head[1] = 1 // ethernet
	head[2] = 6 // hlen
	binary.BigEndian.PutUint32(head[4:8], xid)
	binary.BigEndian.PutUint16(head[10:12], 0x8000) // broadcast reply
	buf = append(buf, head...)
	buf = append(buf, mac...)                            // chaddr (16 bytes padded)
	buf = append(buf, make([]byte, 10)...)               // rest of chaddr + sname
	buf = append(buf, make([]byte, 64)...)               // file
	buf = append(buf, []byte{0x63, 0x82, 0x53, 0x63}...) // magic cookie
	buf = append(buf, 53, 1, 1)                          // DHCP message type: DISCOVER
	buf = append(buf, 12, 13)                            // host name option
	buf = append(buf, []byte("pxeboot-probe")...)
	buf = append(buf, 55, 4, 1, 3, 12, 54) // requested: mask, router, hostname, server-id
	buf = append(buf, 255)
	return buf
}

type offerInfo struct {
	serverID string
	bootfile string
	vendor   string
}

func parseOffer(buf []byte, xid uint32) (offerInfo, bool) {
	if len(buf) < 240 {
		return offerInfo{}, false
	}
	if buf[0] != 2 { // boot reply
		return offerInfo{}, false
	}
	if binary.BigEndian.Uint32(buf[4:8]) != xid {
		return offerInfo{}, false
	}
	file := strings.TrimSpace(string(buf[108:236]))
	out := offerInfo{bootfile: file}
	opts := buf[240:]
	for i := 0; i+1 < len(opts); i++ {
		code, ln := opts[i], int(opts[i+1])
		if code == 0 || code == 255 {
			break
		}
		if i+2+ln > len(opts) {
			break
		}
		val := opts[i+2 : i+2+ln]
		switch code {
		case 54:
			if ln == 4 {
				out.serverID = net.IP(val).String()
			}
		case 60:
			out.vendor = string(val)
		}
		i += 1 + ln
	}
	if out.serverID == "" {
		return offerInfo{}, false
	}
	return out, true
}

func fillRandom(b []byte) error {
	_, err := rand.Read(b)
	return err
}

func randomXID() (uint32, error) {
	b := make([]byte, 4)
	if err := fillRandom(b); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b), nil
}
