package publish

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Blocking by the real visitor address behind a CDN (plugin CrowdSec,
// see crowdsec/edge.go). A proxy host that uses it gets one line in its
// own block in Advanced. Nginx Proxy Manager defines $cf_blocked in
// http_top.conf on each of its nodes; ClusterForge adds the line only once
// every running NPM node has that, since an unknown variable stops nginx.

const (
	edgeBegin = "# clusterforge-edge begin (managed by ClusterForge)"
	edgeEnd   = "# clusterforge-edge end"
	edgeRule  = "if ($cf_blocked) { return 403; }"
	// ActEdgeBlock turns blocking on (On true) or off for the hosts in
	// Hosts, for HostID, or for every host when both are empty.
	ActEdgeBlock = "edge_block"
)

// EdgeGate says whether proxy hosts may use $cf_blocked now, and why not.
type EdgeGate func(ctx context.Context) (ready bool, reason string)

func edgeBlock(adv string) string {
	i := strings.Index(adv, edgeBegin)
	if i < 0 {
		return ""
	}
	j := strings.Index(adv[i:], edgeEnd)
	if j < 0 {
		return ""
	}
	return adv[i : i+j+len(edgeEnd)]
}

// HasEdgeBlock says whether a host blocks by real visitor address.
func HasEdgeBlock(adv string) bool { return edgeBlock(adv) != "" }

// withEdge puts the block first in Advanced (on) or takes it out (off).
// The rest of Advanced stays as it is.
func withEdge(adv string, on bool) string {
	if b := edgeBlock(adv); b != "" {
		i := strings.Index(adv, b)
		rest := strings.TrimLeft(adv[i+len(b):], "\n")
		adv = strings.TrimRight(adv[:i], "\n")
		if adv != "" && rest != "" {
			adv += "\n"
		}
		adv += rest
	}
	if !on {
		return adv
	}
	block := edgeBegin + "\n" + edgeRule + "\n" + edgeEnd
	if strings.TrimSpace(adv) == "" {
		return block + "\n"
	}
	return block + "\n" + adv
}

// planEdgeBlock turns blocking by real visitor address on or off.
func (s *Service) planEdgeBlock(ctx context.Context, npm *NPMRead, managed map[int]managedHost, a Action, p *Plan) error {
	on := a.On != nil && *a.On
	if on {
		if s.Edge == nil {
			return invalid("blokkeren op echt bezoekersadres vraagt de plugin CrowdSec")
		}
		if ready, why := s.Edge(ctx); !ready {
			return invalid("blokkeren op echt bezoekersadres is nog niet klaar op alle NPM-nodes (%s); zet het eerst aan op de pagina CrowdSec", why)
		}
	}
	ids := a.Hosts
	if a.HostID != 0 {
		ids = append(slices.Clone(ids), a.HostID)
	}
	if on {
		p.Title = "Blokkeren op echt bezoekersadres aanzetten"
	} else {
		p.Title = "Blokkeren op echt bezoekersadres uitzetten"
	}
	skipped := 0
	for _, h := range npm.Hosts {
		if len(h.DomainNames) == 0 || (len(ids) > 0 && !slices.Contains(ids, h.ID)) {
			continue
		}
		want := withEdge(h.AdvancedConfig, on)
		if want == h.AdvancedConfig {
			skipped++
			continue
		}
		name := strings.ToLower(h.DomainNames[0])
		p.Hosts = append(p.Hosts, PlannedHost{HostID: h.ID, Domain: name, Scheme: schemeOf(h),
			Body: map[string]any{"advanced_config": want}, Old: map[string]any{"advanced_config": h.AdvancedConfig}})
		if on {
			p.Lines = append(p.Lines, name+": bezoekers met een ban van CrowdSec krijgen 403")
		} else {
			p.Lines = append(p.Lines, name+": niet meer blokkeren op echt bezoekersadres")
		}
		if _, ok := managed[h.ID]; !ok {
			p.Warnings = append(p.Warnings, name+": nog niet beheerd; ClusterForge neemt hem over na de wijziging")
		}
	}
	if len(p.Hosts) == 0 {
		if on {
			return invalid("geen host om aan te passen: alle gekozen hosts blokkeren al")
		}
		return invalid("geen host om aan te passen: geen enkele gekozen host blokkeert")
	}
	if skipped > 0 {
		p.Lines = append(p.Lines, fmt.Sprintf("%d hosts blijven zoals ze zijn", skipped))
	}
	if len(p.Hosts) > 1 {
		p.Lines = append(p.Lines, fmt.Sprintf("Host voor host, elk met een eigen kopie en controle; mislukt er een, dan gaat alleen die terug en gaan de andere door (%d hosts)", len(p.Hosts)))
	}
	return nil
}

// keepEdge keeps blocking by real visitor address on every host in a plan
// that had it: only ActEdgeBlock turns it off.
func keepEdge(byID map[int]NPMHost, p *Plan) {
	for i := range p.Hosts {
		ph := &p.Hosts[i]
		h, ok := byID[ph.HostID]
		if !ok || ph.Delete || !HasEdgeBlock(h.AdvancedConfig) {
			continue
		}
		if adv, ok := ph.Body["advanced_config"].(string); ok && !HasEdgeBlock(adv) {
			ph.Body["advanced_config"] = withEdge(adv, true)
		}
	}
}
