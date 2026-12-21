package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// The Proxmox VE template of Zabbix (as users import it) reads the Proxmox API
// with an API token stored in host macros, and checks the API with a
// script item. ClusterForge already holds a connection to every Proxmox
// cluster it manages, so it answers those items itself through that
// connection: no token in a macro, no certificate problem with the
// self-signed Proxmox certificate, and the same JSON the template expects.

// ProxmoxAPIFunc reads a path of the Proxmox API of one connection and
// gives the "data" member of the answer.
type ProxmoxAPIFunc func(ctx context.Context, conn uuid.UUID, path string) (json.RawMessage, error)

// SetProxmoxAPI gives the reader for the Proxmox API items.
func (s *Service) SetProxmoxAPI(f ProxmoxAPIFunc) { s.pveAPI = f }

// pveAPIKeys maps the item keys of "Proxmox VE by HTTP" to the API path
// that ClusterForge reads for them. Only http and script items with these
// keys are answered here; the rest of the template is dependent items.
var pveAPIKeys = map[string]string{
	"proxmox.cluster.resources": "/cluster/resources",
	"proxmox.cluster.status":    "/cluster/status",
	"proxmox.api.available":     "/version",
}

// pveAPIItem says whether ClusterForge answers this item over its own
// Proxmox connection instead of a proxy.
func (s *Service) pveAPIItem(typ, key string) bool {
	if s.pveAPI == nil || (typ != "http" && typ != "script") {
		return false
	}
	name, _ := ParseKey(key)
	_, ok := pveAPIKeys[name]
	return ok
}

// collectProxmoxAPI answers the due Proxmox API items.
func (s *Service) collectProxmoxAPI(ctx context.Context, cfg *engConfig, now time.Time) {
	if s.pveAPI == nil {
		return
	}
	type job struct {
		h      *engHost
		key    string
		params map[string]any
	}
	var jobs []job
	s.eng.mu.Lock()
	for _, h := range cfg.hosts {
		for _, it := range cfg.items {
			if !s.pveAPIItem(it.typ, it.key) || !applies(h, it.templateID, it.hostID) {
				continue
			}
			ref := itemRef{h.id, it.key}
			if d, ok := s.eng.due[ref]; ok && now.Before(d) {
				continue
			}
			s.eng.due[ref] = now.Add(cfg.delay(h, it.delay))
			params, _ := cfg.expandParams(h, it.params).(map[string]any)
			jobs = append(jobs, job{h, it.key, params})
		}
	}
	s.eng.mu.Unlock()
	if len(jobs) == 0 {
		return
	}
	conns, err := s.pveConnections(ctx)
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func(j job) {
			defer wg.Done()
			value, errText := "", ""
			if err != nil {
				errText = err.Error()
			} else {
				value, errText = s.pveAPIValue(ctx, conns, j.h, j.key, j.params)
			}
			s.ingestValue(ctx, cfg, j.h, j.key, value, errText, now)
		}(j)
	}
	wg.Wait()
}

// pveAPIValue reads one item. The script item proxmox.api.available gives
// an HTTP status as the template's script does: 200, or 520 on an error.
func (s *Service) pveAPIValue(ctx context.Context, conns []pveConn, h *engHost, key string, params map[string]any) (string, string) {
	name, _ := ParseKey(key)
	conn, err := pickPVEConn(conns, h, params)
	if err != nil {
		if name == "proxmox.api.available" {
			return "520", ""
		}
		return "", err.Error()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	data, err := s.pveAPI(ctx, conn, pveAPIKeys[name])
	if name == "proxmox.api.available" {
		if err != nil {
			return "520", ""
		}
		return "200", ""
	}
	if err != nil {
		return "", err.Error()
	}
	if len(data) == 0 {
		data = json.RawMessage("null")
	}
	return `{"data":` + string(data) + `}`, ""
}

type pveConn struct {
	id    uuid.UUID
	host  string
	nodes []string
}

func (s *Service) pveConnections(ctx context.Context) ([]pveConn, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.api_url,
		COALESCE((SELECT array_agg(DISTINCT lower(r.pve_node)) FROM proxmox_resources r
			WHERE r.connection_id = c.id AND r.type = 'node'), '{}')
		FROM proxmox_connections c ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pveConn
	for rows.Next() {
		var c pveConn
		var api string
		if err := rows.Scan(&c.id, &api, &c.nodes); err != nil {
			return nil, err
		}
		c.host = urlHost(api)
		out = append(out, c)
	}
	return out, rows.Err()
}

// urlHost gives the lower-case host of a URL or a bare host[:port].
func urlHost(s string) string {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		return strings.ToLower(u.Hostname())
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return strings.ToLower(h)
	}
	return strings.ToLower(s)
}

// pickPVEConn finds the Proxmox connection an item is about: the host in
// its URL ({$PVE.URL.HOST}) or, for the script item, its url parameter;
// then the host's own address or name; then the only connection.
func pickPVEConn(conns []pveConn, h *engHost, params map[string]any) (uuid.UUID, error) {
	if len(conns) == 0 {
		return uuid.Nil, errors.New("ClusterForge heeft geen Proxmox-verbinding")
	}
	var want []string
	if u, _ := params["url"].(string); u != "" {
		want = append(want, urlHost(u))
	}
	if u, _ := params["param.url"].(string); u != "" {
		want = append(want, urlHost(u))
	}
	want = append(want, urlHost(h.address), strings.ToLower(h.name))
	for _, w := range want {
		if w == "" || strings.HasPrefix(w, "{$") {
			continue
		}
		for _, c := range conns {
			if c.host == w {
				return c.id, nil
			}
			for _, n := range c.nodes {
				if n == w || strings.HasPrefix(w, n+".") {
					return c.id, nil
				}
			}
		}
	}
	if len(conns) == 1 {
		return conns[0].id, nil
	}
	return uuid.Nil, errors.New("geen Proxmox-verbinding voor deze host; zet {$PVE.URL.HOST} op het adres van de verbinding")
}
