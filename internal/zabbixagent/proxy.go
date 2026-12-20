package zabbixagent

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

// ProxyServer as the proxy setting means: monitor new hosts from the Zabbix
// server itself. An empty setting means automatic.
const ProxyServer = "-"

// Proxy is a Zabbix proxy as proxy.get returns it.
type Proxy struct {
	ID     string
	Name   string
	Online bool
}

// Proxies lists the proxies known to Zabbix. A proxy is online when Zabbix
// reports state 2 (online) for it.
func (c *Client) Proxies(ctx context.Context) ([]Proxy, error) {
	var ps []struct {
		ProxyID string `json:"proxyid"`
		Name    string `json:"name"`
		State   string `json:"state"`
	}
	if err := c.call(ctx, "proxy.get", map[string]any{"output": []string{"proxyid", "name", "state"}}, &ps); err != nil {
		return nil, err
	}
	out := make([]Proxy, 0, len(ps))
	for _, p := range ps {
		out = append(out, Proxy{ID: p.ProxyID, Name: p.Name, Online: p.State == "2"})
	}
	return out, nil
}

// HostOnServer lists the hosts among ids that Zabbix monitors from the
// server itself (monitored_by 0) and that have an agent interface.
func (c *Client) HostOnServer(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var hs []struct {
		HostID      string `json:"hostid"`
		MonitoredBy string `json:"monitored_by"`
		Interfaces  []struct {
			Type string `json:"type"`
		} `json:"interfaces"`
	}
	if err := c.call(ctx, "host.get", map[string]any{"output": []string{"hostid", "monitored_by"}, "hostids": ids,
		"selectInterfaces": []string{"type"}}, &hs); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range hs {
		agent := false
		for _, i := range h.Interfaces {
			agent = agent || i.Type == "1"
		}
		if h.MonitoredBy == "0" && agent {
			out = append(out, h.HostID)
		}
	}
	return out, nil
}

// SetProxy moves a host to a proxy.
func (c *Client) SetProxy(ctx context.Context, hostID, proxyID string) error {
	return c.call(ctx, "host.update", map[string]any{"hostid": hostID, "monitored_by": 1, "proxyid": proxyID}, nil)
}

// PickProxy chooses the proxy for a host with rendezvous hashing: every
// host gets the online proxy with the highest hash of proxy and host name.
// Adding or removing a proxy only moves the hosts that belong to it. With
// no online proxy the result is empty: the server monitors the host.
func PickProxy(host string, proxies []Proxy) (Proxy, bool) {
	var best Proxy
	var bestScore uint64
	found := false
	for _, p := range proxies {
		if !p.Online {
			continue
		}
		sum := sha256.Sum256([]byte(strings.ToLower(p.Name) + "\x00" + strings.ToLower(host)))
		if s := binary.BigEndian.Uint64(sum[:8]); !found || s > bestScore || (s == bestScore && p.Name < best.Name) {
			best, bestScore, found = p, s, true
		}
	}
	return best, found
}

// resolveProxy turns the proxy setting into the proxy for host: empty means
// automatic, ProxyServer means the server, anything else is a proxy name.
// It returns the proxy, or ok false for the server.
func resolveProxy(ctx context.Context, api *Client, setting, host string) (Proxy, bool, error) {
	switch setting {
	case ProxyServer:
		return Proxy{}, false, nil
	case "":
		ps, err := api.Proxies(ctx)
		if err != nil {
			return Proxy{}, false, err
		}
		p, ok := PickProxy(host, ps)
		return p, ok, nil
	}
	id, err := api.proxyID(ctx, setting)
	if err != nil {
		return Proxy{}, false, err
	}
	return Proxy{ID: id, Name: setting, Online: true}, true, nil
}
