package publish

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Every NPM node must reach the target of a published app, not only the
// node that runs NPM right now: after a failover another node proxies, and
// a firewall rule that only allows the shared address (or one node) breaks
// the app then. ClusterForge names the connection each node needs, tests
// it from every node and says which one cannot get there.

// ReachNode is the result of one NPM node.
type ReachNode struct {
	Node    string `json:"node"`
	Address string `json:"address,omitempty"`
	// Active: this node runs NPM now (it has the VIP, or it is the only one).
	Active bool   `json:"active,omitempty"`
	OK     bool   `json:"ok"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
	// Skipped: why this node was not tested (offline, old agent).
	Skipped string `json:"skipped,omitempty"`
}

// Reach is what a published host needs and what every NPM node saw.
type Reach struct {
	Domain string      `json:"domain"`
	Target string      `json:"target"`
	Proto  string      `json:"proto"`
	Host   string      `json:"host"`
	Port   int         `json:"port"`
	Nodes  []ReachNode `json:"nodes"`
}

// npmNodes are the nodes that run NPM: every node of the NPM cluster, or the
// single NPM node.
func (s *Service) npmNodes(ctx context.Context, st Settings) ([]nodeRow, error) {
	all, err := s.nodes(ctx)
	if err != nil {
		return nil, err
	}
	var out []nodeRow
	for _, n := range all {
		switch {
		case st.NPMNodeID != nil && n.ID == *st.NPMNodeID:
			out = append(out, n)
		case st.NPMNodeID == nil && st.NPMClusterID != nil && n.ClusterID != nil && *n.ClusterID == *st.NPMClusterID:
			out = append(out, n)
		}
	}
	return out, nil
}

// reachFrom tests the target from every NPM node at once.
func (s *Service) reachFrom(ctx context.Context, nodes []nodeRow, scheme, host string, port int) []ReachNode {
	u := targetURL(scheme, host, port)
	out := make([]ReachNode, len(nodes))
	var wg sync.WaitGroup
	for i, n := range nodes {
		out[i] = ReachNode{Node: n.Hostname, Address: n.PrimaryIP, Active: len(n.VIPs) > 0 || len(nodes) == 1}
		if why := n.Ready(); why != "" {
			out[i].Skipped = why
			continue
		}
		wg.Go(func() {
			res, err := s.web(ctx, n, protocol.WebRequest{Op: protocol.WebOpCheckURL, Check: checkFor(u)})
			switch {
			case err != nil:
				out[i].Error = err.Error()
			case res.Check == nil:
				out[i].Error = "geen antwoord"
			case res.Check.Error != "":
				out[i].Error = res.Check.Error
			case res.Check.Status == 0:
				out[i].Error = "geen HTTP-antwoord"
			default:
				out[i].OK, out[i].Status = true, res.Check.Status
			}
		})
	}
	wg.Wait()
	return out
}

// reachNeed is the plan line that names the connection every NPM node needs.
func reachNeed(nodes []nodeRow, domain, host string, port int) string {
	if host == "" || port <= 0 || len(nodes) == 0 {
		return ""
	}
	var from []string
	for _, n := range nodes {
		f := n.Hostname
		if n.PrimaryIP != "" {
			f += " (" + n.PrimaryIP + ")"
		}
		from = append(from, f)
	}
	return fmt.Sprintf("%s: elke NPM-node moet %s poort %d (TCP) bereiken: %s", domain, host, port, strings.Join(from, ", "))
}

// ReachHost tests the target of one proxy host from every NPM node.
func (s *Service) ReachHost(ctx context.Context, hostID int) (Reach, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Reach{}, err
	}
	ov, err := s.Overview(ctx)
	if err != nil {
		return Reach{}, err
	}
	i := slices.IndexFunc(ov.Hosts, func(h HostView) bool { return h.ID == hostID })
	if i < 0 {
		return Reach{}, invalid("host %d bestaat niet in NPM", hostID)
	}
	h := ov.Hosts[i]
	if h.ForwardHost == "" || h.ForwardPort <= 0 {
		return Reach{}, invalid("deze host heeft geen doel")
	}
	nodes, err := s.npmNodes(ctx, st)
	if err != nil {
		return Reach{}, err
	}
	if len(nodes) == 0 {
		return Reach{}, invalid("NPM is niet gekoppeld")
	}
	r := Reach{Target: targetURL(h.ForwardScheme, h.ForwardHost, h.ForwardPort), Proto: "TCP", Host: h.ForwardHost, Port: h.ForwardPort,
		Nodes: s.reachFrom(ctx, nodes, h.ForwardScheme, h.ForwardHost, h.ForwardPort)}
	if len(h.Domains) > 0 {
		r.Domain = h.Domains[0]
	}
	return r, nil
}

// checkReachOthers tests the target from the NPM nodes other than the one
// that applied the change. A node that cannot get there does not undo the
// change (the app works now), but the job says clearly which node and what
// to open, before a failover finds out.
func (s *Service) checkReachOthers(ctx context.Context, step *jobs.Step, st Settings, applied nodeRow, scheme, host string, port int) {
	nodes, err := s.npmNodes(ctx, st)
	if err != nil {
		step.Logf("! andere NPM-nodes niet getest: %v", err)
		return
	}
	others := slices.DeleteFunc(slices.Clone(nodes), func(n nodeRow) bool { return n.ID == applied.ID })
	if len(others) == 0 {
		return
	}
	u := targetURL(scheme, host, port)
	for _, r := range s.reachFrom(ctx, others, scheme, host, port) {
		switch {
		case r.Skipped != "":
			step.Logf("! doel %s niet getest vanaf %s: %s", u, r.Node, r.Skipped)
		case r.OK:
			step.Logf("✓ doel %s antwoordt ook vanaf NPM-node %s (HTTP %d)", u, r.Node, r.Status)
		default:
			src := r.Address
			if src == "" {
				src = r.Node
			}
			step.Logf("! doel %s onbereikbaar vanaf NPM-node %s: %s. Na een failover werkt de app dan niet: sta %s toe naar %s poort %d (TCP)",
				u, r.Node, trimText(r.Error, 120), src, host, port)
		}
	}
}
