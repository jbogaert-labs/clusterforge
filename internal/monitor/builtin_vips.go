package monitor

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// VIP-aware items. A ClusterForge HA cluster can carry more than one VIP
// (the application VIP and the database VIP, often on different nodes),
// and some services run only on the node with the main VIP. These items
// let triggers count per VIP and skip standby nodes.

// clusterVIPs is what a round knows about the VIPs of one cluster.
type clusterVIPs struct {
	// main is the VIP the cluster is reached on: the template parameter
	// vip, or the only VIP of the cluster; empty when there is none.
	main string
	// nodes are the active nodes of the cluster.
	nodes []uuid.UUID
}

func (r *builtinRun) clusterVIPs(clusterID uuid.UUID) (*clusterVIPs, error) {
	r.mu.Lock()
	if c, ok := r.vipCache[clusterID]; ok {
		r.mu.Unlock()
		return c, nil
	}
	r.mu.Unlock()
	c := &clusterVIPs{}
	var param string
	var addrs []string
	if err := r.s.pool.QueryRow(r.ctx, `SELECT coalesce(c.spec->'params'->>'vip', ''),
			coalesce((SELECT array_agg(host(v.address) ORDER BY v.address) FROM vips v WHERE v.cluster_id = c.id), '{}')
		FROM clusters c WHERE c.id = $1`, clusterID).Scan(&param, &addrs); err != nil {
		return nil, err
	}
	c.main = mainVIP(param, addrs)
	rows, err := r.s.pool.Query(r.ctx, `SELECT id FROM nodes WHERE cluster_id = $1 AND lifecycle = 'active' ORDER BY id`, clusterID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		c.nodes = append(c.nodes, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.vipCache == nil {
		r.vipCache = map[uuid.UUID]*clusterVIPs{}
	}
	r.vipCache[clusterID] = c
	r.mu.Unlock()
	return c, nil
}

// mainVIP gives the VIP a cluster is reached on: the template parameter
// vip, or else the only VIP the cluster has. A cluster with several VIPs
// and no such parameter has no main one.
func mainVIP(param string, addrs []string) string {
	if a := vipAddr(param); a != "" {
		return a
	}
	if len(addrs) == 1 {
		return vipAddr(addrs[0])
	}
	return ""
}

// vipAddr gives the address of a VIP as keepalived or the inventory writes
// it ("192.0.2.10/24", "192.0.2.10 dev eth0"), or "" when it is none.
func vipAddr(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "/ "); i >= 0 {
		s = s[:i]
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return ""
	}
	return a.Unmap().String()
}

// carried gives the VIP addresses a node carries now: the VIPs in its
// keepalived configuration that are on one of its interfaces. Every node of
// a cluster has all VIPs in its configuration; only the node that is MASTER
// for a VIP has the address.
func carried(f *protocol.Facts) []string {
	var out []string
	if f == nil || f.Keepalived == nil {
		return out
	}
	configured := map[string]bool{}
	for _, v := range f.Keepalived.VIPs {
		if a := vipAddr(v); a != "" {
			configured[a] = true
		}
	}
	for _, in := range f.Keepalived.Instances {
		for _, v := range in.VIPs {
			if a := vipAddr(v); a != "" {
				configured[a] = true
			}
		}
	}
	for _, iface := range f.Interfaces {
		for _, addr := range iface.Addresses {
			if a := vipAddr(addr); a != "" && configured[a] && !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

// holdsMain says whether the node of h carries the main VIP of its
// cluster. A node outside a cluster, or in a cluster without a main VIP,
// counts as holding it: nothing there is standby.
func (r *builtinRun) holdsMain(h *engHost) (bool, error) {
	f, err := r.facts(h)
	if err != nil {
		return false, err
	}
	if h.clusterID == nil {
		return true, nil
	}
	c, err := r.clusterVIPs(*h.clusterID)
	if err != nil {
		return false, err
	}
	if c.main == "" {
		return true, nil
	}
	return slices.Contains(carried(f), c.main), nil
}

// fullyStopped says whether no container of a Compose project runs.
func fullyStopped(p protocol.ComposeProject) bool {
	for _, part := range strings.Split(p.Status, ",") {
		if strings.HasPrefix(strings.TrimSpace(part), "running") {
			return false
		}
	}
	return true
}

// projectsDown names the Compose projects of a node that do not fully run
// and should.
func (r *builtinRun) projectsDown(h *engHost) ([]string, error) {
	f, err := r.facts(h)
	if err != nil || f.Docker == nil {
		return nil, err
	}
	var out []string
	for _, p := range f.Docker.Projects {
		if !composeDown(p) {
			continue
		}
		if fullyStopped(p) && len(p.Missing) == 0 {
			main, err := r.holdsMain(h)
			if err != nil {
				return nil, err
			}
			if !main {
				continue
			}
		}
		out = append(out, p.Name+" ("+p.Status+")")
	}
	return out, nil
}

func init() {
	const g = "Agentgegevens"
	addBuiltin("cf.vip.main", "cf.vip.main", g, "1 als deze node de hoofd-VIP van zijn cluster draagt (of in geen cluster met een VIP zit)", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			ok, err := r.holdsMain(h)
			if err != nil {
				return "", err
			}
			return boolStr(ok), nil
		})
	addBuiltin("cf.vrrp.vip.nodes.max", "cf.vrrp.vip.nodes.max", g, "Hoeveel nodes van het cluster dezelfde VIP tegelijk dragen, voor de VIP waarvoor dat het hoogst is (meer dan 1 = split-brain)", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			f, err := r.facts(h)
			if err != nil {
				return "", err
			}
			if h.clusterID == nil {
				return boolStr(len(carried(f)) > 0), nil
			}
			c, err := r.clusterVIPs(*h.clusterID)
			if err != nil {
				return "", err
			}
			count := map[string]int{}
			for _, id := range c.nodes {
				nf, err := r.facts(&engHost{nodeID: &id})
				if err != nil {
					continue // no facts: carries nothing we know of
				}
				for _, a := range carried(nf) {
					count[a]++
				}
			}
			best := 0
			for _, n := range count {
				best = max(best, n)
			}
			return itoa(best), nil
		})
	addBuiltin("cf.docker.projects.down", "cf.docker.projects.down", g, "Aantal Compose-projecten dat niet helemaal draait; een stand-by telt niet", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			down, err := r.projectsDown(h)
			return itoa(len(down)), err
		})
	addBuiltin("cf.docker.projects.down.list", "cf.docker.projects.down.list", g, "Compose-projecten die niet helemaal draaien, met hun status; een stand-by telt niet", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			down, err := r.projectsDown(h)
			return strings.Join(down, ", "), err
		})
	addBuiltin("cf.docker.project.standby", "cf.docker.project.standby[<project>]", g, "1 als dit Compose-project helemaal stilstaat op een node zonder de hoofd-VIP: een stand-by die bewust niet draait", "", "unsigned",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			f, err := r.facts(h)
			if err != nil {
				return "", err
			}
			if f.Docker == nil {
				return "0", nil
			}
			for _, pr := range f.Docker.Projects {
				if pr.Name == param(p, 0) && (!fullyStopped(pr) || len(pr.Missing) > 0) {
					return "0", nil
				}
			}
			// Stopped, or removed with "docker compose down".
			main, err := r.holdsMain(h)
			if err != nil {
				return "", err
			}
			return boolStr(!main), nil
		})
}

// errInContainer: a container reads the sensors of its host.
var errInContainer = notApplicable("een container leest de sensoren van zijn host: de temperatuur hoort bij de host zelf")

// containerVirt are the virtualization types (systemd-detect-virt) of a
// container, which sees the hardware sensors of its host.
var containerVirt = []string{"lxc", "lxc-libvirt", "openvz", "systemd-nspawn", "docker", "podman", "wsl"}

func inContainer(f *protocol.Facts) bool {
	return f != nil && slices.Contains(containerVirt, f.Virtualization)
}
