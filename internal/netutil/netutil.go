package netutil

import (
	"fmt"
	"net"
)

// IPv4Of returns the first IPv4 address and its network for an interface.
func IPv4Of(ifi *net.Interface) (net.IP, *net.IPNet, error) {
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil, nil, err
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if v4 := ipnet.IP.To4(); v4 != nil {
			return v4, ipnet, nil
		}
	}
	return nil, nil, fmt.Errorf("interface %s has no IPv4 address", ifi.Name)
}

// Lookup finds an interface by name, or the first up, non-loopback one.
func Lookup(name string) (*net.Interface, net.IP, *net.IPNet, error) {
	if name != "" {
		ifi, err := net.InterfaceByName(name)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("interface %q: %w", name, err)
		}
		ip, ipnet, err := IPv4Of(ifi)
		if err != nil {
			return nil, nil, nil, err
		}
		return ifi, ip, ipnet, nil
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, nil, nil, err
	}
	for i := range ifaces {
		ifi := &ifaces[i]
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		ip, ipnet, err := IPv4Of(ifi)
		if err != nil {
			continue
		}
		return ifi, ip, ipnet, nil
	}
	return nil, nil, nil, fmt.Errorf("no active IPv4 interface found")
}

// Broadcast returns the directed broadcast address of a network.
func Broadcast(ipnet *net.IPNet) net.IP {
	ip := ipnet.IP.To4()
	mask := ipnet.Mask
	out := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		out[i] = ip[i] | ^mask[i]
	}
	return out
}
