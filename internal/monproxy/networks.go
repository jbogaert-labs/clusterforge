package monproxy

import (
	"net"
	"net/netip"
	"strings"
)

// networks are the networks the proxy reports in its hello: the ones set
// by hand, else the IPv4 and IPv6 networks of its interfaces without
// loopback, link-local and the bridges of Docker.
func (p *Proxy) networks() []string {
	if len(p.opt.Networks) > 0 {
		return p.opt.Networks
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || virtualInterface(ifc.Name) {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		out = append(out, interfaceNetworks(addrs)...)
	}
	return out
}

// interfaceNetworks turns interface addresses into their networks.
func interfaceNetworks(addrs []net.Addr) []string {
	var out []string
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(ipn.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast() {
			continue
		}
		ones, _ := ipn.Mask.Size()
		out = append(out, netip.PrefixFrom(ip, ones).Masked().String())
	}
	return out
}

// virtualInterface: container bridges and veth pairs say nothing about
// where the proxy is.
func virtualInterface(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "tailscale", "wg"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// splitList splits a list separated by commas or spaces.
func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
}
