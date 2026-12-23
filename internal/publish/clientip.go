package publish

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Client address headers.
//
// NPM sets X-Real-IP and X-Forwarded-For in its own `location /`. As soon as
// the Advanced field has its own `location /` (forward auth to Authentik, the
// CSS theme), NPM leaves its location out, and nginx drops every header that
// is not set in the location itself. The app then sees NPM as every visitor,
// so its login limits and its inside-or-outside-the-network checks are wrong.
//
// Every location that ClusterForge writes and that proxies therefore sets
// Host, X-Real-IP, X-Forwarded-For and X-Forwarded-Proto, as NPM does in its
// own location. X-Real-IP is the address nginx sees ($remote_addr, the real
// visitor once real_ip trusts the proxy in front), never a value the
// visitor sends along. X-Forwarded-For appends that address to the chain
// ($proxy_add_x_forwarded_for), so the app must trust every NPM node as a
// proxy and take the address that NPM added. A header that a location
// already sets (in an edited theme template) is not added twice. Only the
// blocks of ClusterForge change; the user's own lines stay as they are.

var (
	locationOpen  = regexp.MustCompile(`^\s*location\b[^{]*\{\s*(#.*)?$`)
	proxyPassLine = regexp.MustCompile(`^(\s*)proxy_pass\b`)
	setHeaderName = regexp.MustCompile(`(?i)^\s*proxy_set_header\s+(\S+)\s`)
	// realIPFromClient: an X-Real-IP taken from a header the visitor can send.
	realIPFromClient = regexp.MustCompile(`(?i)^(\s*proxy_set_header\s+X-Real-IP\s+)\$http_x_(real_ip|forwarded_for)\s*;`)
)

// clientHeaderLines are the headers every proxying location gets, in order.
var clientHeaderLines = [][2]string{
	{"host", "proxy_set_header Host $host;"},
	{"x-real-ip", "proxy_set_header X-Real-IP $remote_addr;"},
	{"x-forwarded-for", "proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;"},
	{"x-forwarded-proto", "proxy_set_header X-Forwarded-Proto $scheme;"},
}

// clientHeaders adds the client address headers to every proxying location
// in a block of nginx configuration written by ClusterForge.
func clientHeaders(block string) string {
	lines := strings.Split(block, "\n")
	out := make([]string, 0, len(lines)+8)
	for i := 0; i < len(lines); i++ {
		if !locationOpen.MatchString(lines[i]) {
			out = append(out, lines[i])
			continue
		}
		// Collect the location up to its closing brace.
		end, depth := -1, 0
		for j := i; j < len(lines); j++ {
			depth += strings.Count(stripComment(lines[j]), "{") - strings.Count(stripComment(lines[j]), "}")
			if depth == 0 {
				end = j
				break
			}
		}
		if end < 0 {
			out = append(out, lines[i:]...)
			break
		}
		out = append(out, fixLocation(lines[i:end+1])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func stripComment(l string) string {
	if i := strings.Index(l, "#"); i >= 0 {
		return l[:i]
	}
	return l
}

// fixLocation adds the missing headers after the proxy_pass of one location
// (only at its own level, not in a nested location).
func fixLocation(loc []string) []string {
	pass := -1
	have := map[string]bool{}
	depth := 0
	for k, l := range loc {
		if k > 0 && depth == 1 {
			if proxyPassLine.MatchString(l) && pass < 0 {
				pass = k
			}
			if m := setHeaderName.FindStringSubmatch(l); m != nil {
				have[strings.ToLower(m[1])] = true
				loc[k] = realIPFromClient.ReplaceAllString(l, "${1}$$remote_addr;")
			}
		}
		depth += strings.Count(stripComment(l), "{") - strings.Count(stripComment(l), "}")
	}
	if pass < 0 {
		return loc
	}
	indent := proxyPassLine.FindStringSubmatch(loc[pass])[1]
	var add []string
	for _, h := range clientHeaderLines {
		if !have[h[0]] {
			add = append(add, indent+h[1])
		}
	}
	if len(add) == 0 {
		return loc
	}
	out := make([]string, 0, len(loc)+len(add))
	out = append(out, loc[:pass+1]...)
	out = append(out, add...)
	return append(out, loc[pass+1:]...)
}

// withClientHeaders applies clientHeaders to the blocks of ClusterForge in
// an Advanced field (forward auth, theme, extras) and leaves the rest alone.
func withClientHeaders(adv string) string {
	for _, m := range [][2]string{{snippetBegin, snippetEnd}, {themeBegin, themeEnd}, {extrasBegin, extrasEnd}} {
		i := strings.Index(adv, m[0])
		if i < 0 {
			continue
		}
		j := strings.Index(adv[i:], m[1])
		if j < 0 {
			continue
		}
		blk := adv[i : i+j]
		adv = adv[:i] + clientHeaders(blk) + adv[i+j:]
	}
	return adv
}

// upgradeClientHeaders gives the managed hosts whose blocks of ClusterForge
// still lack the client address headers those headers, once, at the next
// read of NPM. The stored wanted state gets the same change, so it does not
// show as drift and a drift that was already there stays visible.
func (s *Service) upgradeClientHeaders(ctx context.Context, st Settings, npm *NPMRead) {
	if npm == nil {
		return
	}
	managed, err := s.managed(ctx)
	if err != nil {
		return
	}
	var node *nodeRow
	for _, h := range npm.Hosts {
		m, ok := managed[h.ID]
		if !ok || len(h.DomainNames) == 0 {
			continue
		}
		want := withClientHeaders(h.AdvancedConfig)
		if want == h.AdvancedConfig {
			continue
		}
		if node == nil {
			n, err := s.npmNode(ctx, st)
			if err != nil {
				return
			}
			node = &n
		}
		if _, err := s.npmWrite(ctx, st, *node, h.ID, map[string]any{"advanced_config": want}, false); err != nil {
			s.log.Warn("publicatie: bezoekersadres zetten", "host", h.ID, "err", err)
			continue
		}
		if m.Desired != nil {
			if adv, ok := m.Desired["advanced_config"].(string); ok {
				m.Desired["advanced_config"] = withClientHeaders(adv)
				desired, _ := json.Marshal(m.Desired)
				if _, err := s.pool.Exec(ctx, `UPDATE publish_hosts SET desired = $2, updated_at = now() WHERE npm_host_id = $1`, h.ID, desired); err != nil {
					s.log.Warn("publicatie: gewenste staat bijwerken", "host", h.ID, "err", err)
				}
			}
		}
		s.event(ctx, events.System(), "publish.client_headers", map[string]any{"host_id": h.ID, "domain": strings.ToLower(h.DomainNames[0])})
	}
}
