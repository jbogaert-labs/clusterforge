package monproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// Discovery of a subnet (net.discover[<cidr>]): every address of an IPv4
// network up to /22 gets a ping, a TCP connect to the chosen ports and an
// SNMP get of the system group, all at the same time and with a short
// timeout. Addresses that answer anything are returned, with their reverse
// DNS name.

const (
	discoverParallel = 64
	discoverTimeout  = time.Second
	// discoverMax is how long a whole scan may take.
	discoverMax = 120
)

func discover(ctx context.Context, cidr string, params map[string]any) (string, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil || !p.Addr().Is4() {
		return "", fmt.Errorf("geen IPv4-netwerk: %s", cidr)
	}
	if p.Bits() < monitor.SubnetMinBits {
		return "", fmt.Errorf("%s is te groot (hoogstens /%d)", cidr, monitor.SubnetMinBits)
	}
	var ports []int
	if raw, ok := params["ports"].([]any); ok {
		for _, v := range raw {
			if f, ok := v.(float64); ok && f >= 1 && f <= 65535 && len(ports) < monitor.SubnetMaxPorts {
				ports = append(ports, int(f))
			}
		}
	}
	var exclude []netip.Prefix
	if raw, ok := params["exclude"].([]any); ok {
		for _, v := range raw {
			if s, ok := v.(string); ok {
				if pf, err := monitor.ParseAddrOrPrefix(s); err == nil {
					exclude = append(exclude, pf)
				}
			}
		}
	}
	snmpConf, _ := params["snmp"].(map[string]any)
	p = p.Masked()
	var addrs []netip.Addr
	for a := p.Addr(); p.Contains(a); a = a.Next() {
		if !slices.ContainsFunc(exclude, func(x netip.Prefix) bool { return x.Contains(a) }) {
			addrs = append(addrs, a)
		}
	}
	if p.Bits() < 31 && len(addrs) > 0 {
		// Without the network and broadcast address.
		addrs = slices.DeleteFunc(addrs, func(a netip.Addr) bool { return a == p.Addr() || a == lastAddr(p) })
	}
	var (
		mu    sync.Mutex
		found []monitor.SubnetHit
		wg    sync.WaitGroup
		slots = make(chan struct{}, discoverParallel)
	)
	for _, a := range addrs {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if h, ok := probe(ctx, a.String(), ports, snmpConf); ok {
				mu.Lock()
				found = append(found, h)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	slices.SortFunc(found, func(x, y monitor.SubnetHit) int {
		return netip.MustParseAddr(x.IP).Compare(netip.MustParseAddr(y.IP))
	})
	if found == nil {
		found = []monitor.SubnetHit{}
	}
	raw, err := json.Marshal(found)
	return string(raw), err
}

func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]) | host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// probe asks one address everything at once.
func probe(ctx context.Context, ip string, ports []int, snmpConf map[string]any) (monitor.SubnetHit, bool) {
	h := monitor.SubnetHit{IP: ip, Ports: []int{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	wg.Go(func() {
		if r, err := ping(ctx, ip, 1, discoverTimeout); err == nil && r.received > 0 {
			mu.Lock()
			h.ICMP = true
			mu.Unlock()
		}
	})
	for _, port := range ports {
		wg.Go(func() {
			if tcpUp(ctx, ip, strconv.Itoa(port), discoverTimeout) {
				mu.Lock()
				h.Ports = append(h.Ports, port)
				mu.Unlock()
			}
		})
	}
	if snmpConf != nil {
		wg.Go(func() {
			name, descr, oid := snmpSystem(ip, snmpConf)
			mu.Lock()
			h.SNMPName, h.SNMPDescr, h.SNMPOID = name, descr, oid
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.Sort(h.Ports)
	ok := h.ICMP || len(h.Ports) > 0 || h.SNMPOID != "" || h.SNMPDescr != ""
	if ok {
		c, cancel := context.WithTimeout(ctx, discoverTimeout)
		names, _ := net.DefaultResolver.LookupAddr(c, ip)
		cancel()
		if len(names) > 0 {
			h.DNS = strings.TrimSuffix(names[0], ".")
		}
	}
	return h, ok
}

// snmpSystem reads sysName, sysDescr and sysObjectID; empty when the
// address does not answer SNMP.
func snmpSystem(ip string, conf map[string]any) (name, descr, oid string) {
	g, err := snmpClient(conf, ip, discoverTimeout)
	if err != nil {
		return "", "", ""
	}
	g.Retries = 0
	if err := g.Connect(); err != nil {
		return "", "", ""
	}
	defer func() { _ = g.Conn.Close() }()
	res, err := g.Get([]string{".1.3.6.1.2.1.1.5.0", ".1.3.6.1.2.1.1.1.0", ".1.3.6.1.2.1.1.2.0"})
	if err != nil || len(res.Variables) != 3 {
		return "", "", ""
	}
	v := func(i int) string { return strings.TrimSpace(pduValue(res.Variables[i])) }
	return clip(v(0), 128), clip(v(1), 256), clip(strings.TrimPrefix(v(2), "."), 128)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
