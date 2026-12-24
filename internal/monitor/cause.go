package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/status"
)

// Cause above consequence (plugin oorzaakgevolg). When a Proxmox host goes
// away, every guest on it stops answering, every cluster with a member there
// loses a node and every check through one of them fails: one outage, and a
// screen full of problems that each alert on their own. ClusterForge knows
// which guest runs on which host, which firewall is the gateway of a node
// and which service depends on which. With the plugin on, the engine uses
// that:
//
//   - A Proxmox host is out when its agent is gone and no guest on it
//     answers either. A firewall is out when every firewall that holds a
//     gateway address is gone and so is every node behind that address. A
//     service is out when the dependency graph says that what a cluster or
//     node depends on is down.
//   - The outage gets one problem of its own, on the host, the firewall or
//     the cluster where it starts. What follows from it hangs below that
//     problem in the list and does not alert: the problems of the guests,
//     of the nodes behind the firewall, of the clusters that lost a member,
//     and for a service that is down the problems of the apps that need it.
//   - The problem of the outage is as severe as the worst of what follows
//     from it, and alerts through the alert actions like any problem. When
//     something worse follows later it alerts again, so a group never hides
//     a disaster.
//   - A problem that had alerted before the engine saw the outage keeps its
//     alert; its reminders wait while it hangs below the outage.
//   - Planned work on the cause (maintenance, a job of ClusterForge) keeps
//     the outage quiet, and with it everything below.
//   - When the outage is over, what followed gets a few minutes to come
//     back. What is still there after that alerts after all.

// SourceCause marks the problem of an outage that other problems follow from.
const SourceCause = "cause"

// CausePlugin is the plugin that hangs problems below their cause.
const CausePlugin = "oorzaakgevolg"

const (
	// causeWarmup: after a start the engine waits this long before it
	// believes the heartbeats: the nodes still have to report back in.
	causeWarmup = 2 * time.Minute
	// causeGrace is how long what followed from an outage gets to come back
	// after the outage is over, before it alerts on its own.
	causeGrace = 5 * time.Minute
	// causeTopologyFor: what runs where is read from the facts of every
	// node, which are large, so one answer serves this long.
	causeTopologyFor = time.Minute
	// causeNames is how many of the problems that follow the text of the
	// outage names.
	causeNames = 5
)

// The kinds of outage, as the key of the problem starts.
const (
	causeHost     = "host"
	causeFirewall = "firewall"
	causeService  = "service"
)

// outage is something that is out and takes other things with it.
type outage struct {
	// key names the outage: its kind and the node or service it starts at.
	key  string
	kind string
	// node or cluster is where it starts: its problem is about that.
	node, cluster *uuid.UUID
	// what names it in the text of a problem that follows from it:
	// "uitval van pve-1".
	what string
	// name is the name of its problem.
	name  string
	since time.Time
	// ended is when the engine last saw it, once it is over; zero while it
	// is on.
	ended time.Time
	// problem is its problem in the list, once it has one.
	problem uuid.UUID
}

func (o *outage) on() bool { return o.ended.IsZero() }

// appHit is a cluster or node whose apps need a service that is down.
type appHit struct {
	o     *outage
	since time.Time
}

// causeRound is what is out in one round, and what follows from it.
type causeRound struct {
	outages []*outage
	// nodes are the nodes that an outage makes unreachable: everything on
	// them follows from it. clusters are the clusters with such a node.
	nodes, clusters map[uuid.UUID]*outage
	// appClusters and appNodes need a service that is down: the problems of
	// their apps follow from it, those of the machine do not.
	appClusters, appNodes map[uuid.UUID]appHit
	// infra are the templates that check the machine: the ones linked to a
	// kind of node, and what they link.
	infra map[uuid.UUID]bool
}

// of gives the outage that a problem follows from, and since when, or nil.
// cluster marks a problem of the cluster itself; node and clusterID say
// where its host is, template which template its trigger belongs to.
func (c *causeRound) of(cluster bool, node, clusterID, template *uuid.UUID) (*outage, time.Time) {
	if c == nil {
		return nil, time.Time{}
	}
	if cluster {
		if clusterID != nil {
			if o := c.clusters[*clusterID]; o != nil {
				return o, o.since
			}
		}
	} else if node != nil {
		if o := c.nodes[*node]; o != nil {
			return o, o.since
		}
	}
	// A service it needs is down: only what its apps say follows.
	if template == nil || c.infra[*template] {
		return nil, time.Time{}
	}
	if clusterID != nil {
		if a, ok := c.appClusters[*clusterID]; ok {
			return a.o, a.since
		}
	}
	if !cluster && node != nil {
		if a, ok := c.appNodes[*node]; ok {
			return a.o, a.since
		}
	}
	return nil, time.Time{}
}

// causeHook is the plugin and what the engine remembers about outages.
type causeHook struct {
	mu sync.Mutex
	on func() bool
	// topo is what runs where, and when it was read.
	topo   []causeNode
	topoAt time.Time
	// recent are the outages by key: the ones that are on, and the ones that
	// ended less than causeGrace ago.
	recent map[string]*outage
	// round is what the last evaluation worked with, for the step after it;
	// unknown: the engine could not tell.
	round   *causeRound
	unknown bool
	// live: a round worked with the plugin on since the engine started;
	// checked: the engine looked once whether problems were left from
	// before.
	live, checked bool
}

// SetCauses sets whether the plugin is on.
func (s *Service) SetCauses(on func() bool) {
	s.causes.mu.Lock()
	defer s.causes.mu.Unlock()
	s.causes.on = on
}

// causeNode is a node as the outages look at it.
type causeNode struct {
	id      uuid.UUID
	name    string
	cluster *uuid.UUID
	// pve is the name in Proxmox of the host this node is (its agent runs
	// on the hypervisor); on is the Proxmox host that carries this node as
	// a guest. Both empty when unknown.
	pve, on string
	// firewall: an OPNsense firewall, with the addresses it holds (its own
	// and the virtual ones).
	firewall bool
	addrs    []string
	// gateway is the default gateway of the node.
	gateway string
}

// serviceImpact is a cluster or node that a service somewhere else takes
// down, by the dependency graph.
type serviceImpact struct {
	// cluster or node needs the service.
	cluster, node *uuid.UUID
	since         time.Time
	// The service that is down, and where it runs.
	service             uuid.UUID
	name                string
	atCluster, atNode   *uuid.UUID
	clusterName, atHost string
	atNodes             []uuid.UUID
}

// causeTopology reads what runs where: the Proxmox host of every guest, the
// firewalls with their addresses and the gateway of every node.
func (s *Service) causeTopology(ctx context.Context, now time.Time) ([]causeNode, error) {
	s.causes.mu.Lock()
	if s.causes.topo != nil && now.Sub(s.causes.topoAt) < causeTopologyFor && !now.Before(s.causes.topoAt) {
		t := s.causes.topo
		s.causes.mu.Unlock()
		return t, nil
	}
	s.causes.mu.Unlock()
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id,
		coalesce(f.facts->'proxmox'->>'node', ''),
		coalesce((SELECT r.pve_node FROM proxmox_resources r
			WHERE r.connection_id = n.proxmox_id AND r.vmid = n.pve_vmid AND r.type <> 'node' ORDER BY r.pve_node LIMIT 1), ''),
		coalesce(f.facts->>'default_gateway', ''),
		CASE WHEN jsonb_typeof(f.facts->'opnsense') = 'object' THEN
			jsonb_build_object('interfaces', f.facts->'interfaces', 'own', f.facts->'opnsense'->'interfaces', 'vips', f.facts->'opnsense'->'vips') END
		FROM nodes n LEFT JOIN node_facts f ON f.node_id = n.id
		WHERE n.lifecycle::text <> 'decommissioned' ORDER BY n.hostname, n.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []causeNode{}
	for rows.Next() {
		var n causeNode
		var gw string
		var fw []byte
		if err := rows.Scan(&n.id, &n.name, &n.cluster, &n.pve, &n.on, &gw, &fw); err != nil {
			return nil, err
		}
		n.gateway = ipv4(gw)
		if fw != nil {
			n.firewall = true
			var f struct {
				Interfaces, Own []struct {
					Addresses []string `json:"addresses"`
				}
				VIPs []struct {
					Address string `json:"address"`
				} `json:"vips"`
			}
			_ = json.Unmarshal(fw, &f)
			add := func(a string) {
				if a = ipv4(a); a != "" && !slices.Contains(n.addrs, a) {
					n.addrs = append(n.addrs, a)
				}
			}
			for _, i := range append(f.Interfaces, f.Own...) {
				for _, a := range i.Addresses {
					add(a)
				}
			}
			for _, v := range f.VIPs {
				add(v.Address)
			}
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.causes.mu.Lock()
	s.causes.topo, s.causes.topoAt = out, now
	s.causes.mu.Unlock()
	return out, nil
}

// ipv4 gives an IPv4 address without its prefix, or "" for anything else.
func ipv4(a string) string {
	a, _, _ = strings.Cut(strings.TrimSpace(a), "/")
	ip, err := netip.ParseAddr(a)
	if err != nil || !ip.Unmap().Is4() || ip.IsLoopback() {
		return ""
	}
	return ip.Unmap().String()
}

// causeImpacts reads from the dependency graph which clusters and nodes a
// service somewhere else takes down now.
func (s *Service) causeImpacts(ctx context.Context) ([]serviceImpact, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.cluster_id, d.node_id, d.impact_since, c.id, c.name, c.cluster_id, c.node_id,
		coalesce(cc.name, ''), coalesce(cn.hostname, ''),
		coalesce((SELECT array_agg(m.id) FROM nodes m WHERE m.cluster_id = c.cluster_id AND m.lifecycle::text <> 'decommissioned'), '{}')
		FROM services d JOIN services c ON c.id = d.impact_cause_id
		LEFT JOIN clusters cc ON cc.id = c.cluster_id LEFT JOIN nodes cn ON cn.id = c.node_id
		WHERE d.state = 'confirmed' AND d.impact = 'down' AND d.impact_since IS NOT NULL
			AND (d.cluster_id IS NOT NULL OR d.node_id IS NOT NULL)
			AND (c.cluster_id IS NOT NULL OR c.node_id IS NOT NULL)
			AND (d.cluster_id IS DISTINCT FROM c.cluster_id OR d.node_id IS DISTINCT FROM c.node_id)
		ORDER BY c.name, c.id, d.impact_since`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []serviceImpact
	for rows.Next() {
		var i serviceImpact
		if err := rows.Scan(&i.cluster, &i.node, &i.since, &i.service, &i.name, &i.atCluster, &i.atNode, &i.clusterName, &i.atHost, &i.atNodes); err != nil {
			return nil, err
		}
		if i.atNode != nil {
			i.atNodes = []uuid.UUID{*i.atNode}
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Service) heartbeats(ctx context.Context) (map[uuid.UUID]time.Time, error) {
	rows, err := s.pool.Query(ctx, `SELECT node_id, heartbeat_at FROM node_status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]time.Time{}
	for rows.Next() {
		var id uuid.UUID
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// The names of the problem of an outage.
const (
	causeHostName     = "Proxmox-host niet bereikbaar: zijn gasten vallen mee uit"
	causeFirewallName = "Firewall niet bereikbaar: alles erachter valt mee uit"
)

// findOutages works out what is out now. beats is the last heartbeat of
// every node that ever sent one. A node counts as gone when its heartbeat is
// older than the age at which ClusterForge calls it offline; a node that
// never sent one says nothing either way. An outage began when the last of
// what it takes down was heard: an agent that stopped a day before its host
// went down does not make a day of problems follow from the outage.
func findOutages(nodes []causeNode, beats map[uuid.UUID]time.Time, impacts []serviceImpact, now time.Time) *causeRound {
	c := &causeRound{nodes: map[uuid.UUID]*outage{}, clusters: map[uuid.UUID]*outage{},
		appClusters: map[uuid.UUID]appHit{}, appNodes: map[uuid.UUID]appHit{}}
	gone := func(id uuid.UUID) bool {
		at, ok := beats[id]
		return ok && now.Sub(at) > status.HeartbeatDown
	}
	// lastHeard is when the last of them was heard.
	lastHeard := func(lists ...[]*causeNode) time.Time {
		var last time.Time
		for _, list := range lists {
			for _, n := range list {
				if at := beats[n.id]; at.After(last) {
					last = at
				}
			}
		}
		return last
	}
	// allGone: at least one of them ever reported, and none that did
	// answers now.
	allGone := func(list []*causeNode) bool {
		known := 0
		for _, n := range list {
			if _, ok := beats[n.id]; !ok {
				continue
			}
			known++
			if !gone(n.id) {
				return false
			}
		}
		return known > 0
	}
	byID := map[uuid.UUID]*causeNode{}
	hosts := map[string][]*causeNode{}  // Proxmox name → the nodes that are that host
	guests := map[string][]*causeNode{} // Proxmox name → its guests
	holders := map[string][]*causeNode{}
	behind := map[string][]*causeNode{}
	for i := range nodes {
		n := &nodes[i]
		byID[n.id] = n
		if n.pve != "" {
			hosts[n.pve] = append(hosts[n.pve], n)
		}
		if n.on != "" {
			guests[n.on] = append(guests[n.on], n)
		}
		for _, a := range n.addrs {
			holders[a] = append(holders[a], n)
		}
		if n.gateway != "" {
			behind[n.gateway] = append(behind[n.gateway], n)
		}
	}

	// Proxmox hosts: the agent of the host is gone and so is every guest.
	// A guest that still answers proves that the host runs: then only its
	// agent is down. Two nodes with the same name in Proxmox: no telling
	// which host a guest is on.
	hit := map[*outage][]*causeNode{}
	hostOut := map[uuid.UUID]*outage{}
	for name, hs := range hosts {
		if len(hs) != 1 {
			continue
		}
		h := hs[0]
		var gs []*causeNode
		for _, g := range guests[name] {
			if g.id != h.id {
				gs = append(gs, g)
			}
		}
		if !gone(h.id) || !allGone(gs) {
			continue
		}
		o := &outage{key: causeHost + ":" + h.id.String(), kind: causeHost, node: &h.id, cluster: h.cluster,
			what: "uitval van " + h.name, name: causeHostName, since: lastHeard([]*causeNode{h}, gs)}
		hostOut[h.id] = o
		hit[o] = append([]*causeNode{h}, gs...)
	}

	// Firewalls: every firewall that holds a gateway address is gone, and
	// so is every node behind that address. A node that still answers
	// through it proves that it routes. One outage per set of firewalls,
	// over all their addresses.
	type fwSet struct {
		fws    []*causeNode
		behind []*causeNode
	}
	sets := map[string]*fwSet{}
	for addr, fws := range holders {
		var back []*causeNode
		for _, n := range behind[addr] {
			if !slices.Contains(fws, n) {
				back = append(back, n)
			}
		}
		if slices.ContainsFunc(fws, func(f *causeNode) bool { return !gone(f.id) }) || !allGone(back) {
			continue
		}
		ids := make([]string, 0, len(fws))
		for _, f := range fws {
			ids = append(ids, f.id.String())
		}
		sort.Strings(ids)
		k := strings.Join(ids, ",")
		if sets[k] == nil {
			sets[k] = &fwSet{fws: fws}
		}
		for _, n := range back {
			if !slices.Contains(sets[k].behind, n) {
				sets[k].behind = append(sets[k].behind, n)
			}
		}
	}
	fwOut := map[*outage]*fwSet{}
	for _, set := range sets {
		fws := slices.Clone(set.fws)
		sort.Slice(fws, func(i, j int) bool {
			return fws[i].name < fws[j].name || fws[i].name == fws[j].name && fws[i].id.String() < fws[j].id.String()
		})
		names := make([]string, 0, len(fws))
		for _, f := range fws {
			names = append(names, f.name)
		}
		first := fws[0]
		o := &outage{key: causeFirewall + ":" + first.id.String(), kind: causeFirewall, node: &first.id, cluster: first.cluster,
			what: "uitval van " + strings.Join(names, " en "), name: causeFirewallName, since: lastHeard(fws, set.behind)}
		set.fws = fws
		fwOut[o] = set
	}

	// Which outage is the root. A firewall that runs as a guest on a host
	// that is out belongs to that host, with everything behind it. A host
	// behind a firewall that is out belongs to the firewall, with its
	// guests. Where both hold (the firewall runs on the host it routes
	// for), the host wins: without it there is no firewall.
	into := map[*outage]*outage{}
	find := func(o *outage) *outage {
		for o != nil && into[o] != nil {
			o = into[o]
		}
		return o
	}
	// absorb gives o the outage of every host that o reaches.
	absorb := func(o *outage) {
		for i := 0; i < len(hit[o]); i++ {
			if h := find(hostOut[hit[o][i].id]); h != nil && h != o {
				hit[o] = append(hit[o], hit[h]...)
				delete(hit, h)
				into[h] = o
			}
		}
	}
	fwList := make([]*outage, 0, len(fwOut))
	for o := range fwOut {
		fwList = append(fwList, o)
	}
	sortOutages(fwList)
	for _, o := range fwList {
		set := fwOut[o]
		var root *outage
		for n, f := range set.fws {
			var mine *outage
			if hs := hosts[f.on]; f.on != "" && len(hs) == 1 {
				mine = find(hostOut[hs[0].id])
			}
			if mine == nil || n > 0 && mine != root {
				root = nil
				break
			}
			root = mine
		}
		if root == nil {
			root = o
		}
		hit[root] = append(hit[root], append(slices.Clone(set.fws), set.behind...)...)
		absorb(root)
	}

	for o := range hit {
		c.outages = append(c.outages, o)
	}
	// A fixed order: a node that two outages reach belongs to the first.
	// Hosts go before firewalls: the machine a guest runs on says more than
	// the route to it.
	sortOutages(c.outages)
	for _, o := range c.outages {
		for _, n := range hit[o] {
			if c.nodes[n.id] == nil {
				c.nodes[n.id] = o
			}
		}
	}
	for _, o := range c.outages {
		for _, n := range hit[o] {
			if n.cluster != nil && c.nodes[n.id] == o && c.clusters[*n.cluster] == nil {
				c.clusters[*n.cluster] = o
			}
		}
	}

	// Services: what a cluster or node depends on is down. When every node
	// the service runs on is unreachable through an outage above, that
	// outage is the root. Otherwise the service is.
	bySvc := map[uuid.UUID]*outage{}
	for _, i := range impacts {
		var o *outage
		for n, id := range i.atNodes {
			x := c.nodes[id]
			if x == nil || n > 0 && x != o {
				o = nil
				break
			}
			o = x
		}
		if o == nil {
			if o = bySvc[i.service]; o == nil {
				where := i.clusterName
				if i.atNode != nil {
					where = i.atHost
				}
				o = &outage{key: causeService + ":" + i.service.String(), kind: causeService, node: i.atNode, cluster: i.atCluster,
					what: "uitval van " + i.name + " op " + where, name: fmt.Sprintf("%s ligt plat: wat ervan afhangt valt mee uit", i.name), since: i.since}
				bySvc[i.service] = o
				c.outages = append(c.outages, o)
			}
			if i.since.Before(o.since) {
				o.since = i.since
			}
		}
		a := appHit{o: o, since: i.since}
		switch {
		case i.cluster != nil:
			if _, ok := c.appClusters[*i.cluster]; !ok {
				c.appClusters[*i.cluster] = a
			}
		case i.node != nil:
			if _, ok := c.appNodes[*i.node]; !ok {
				c.appNodes[*i.node] = a
			}
		}
	}
	sortOutages(c.outages)
	return c
}

// sortOutages puts outages in a fixed order: hosts, firewalls, services,
// and by key within each.
func sortOutages(list []*outage) {
	rank := map[string]int{causeHost: 0, causeFirewall: 1, causeService: 2}
	sort.Slice(list, func(i, j int) bool {
		if a, b := rank[list[i].kind], rank[list[j].kind]; a != b {
			return a < b
		}
		return list[i].key < list[j].key
	})
}

// causeNow gives what is out in this round. unknown: the engine cannot tell
// (it just started, or reading failed): what is held back for an outage
// stays so, and new problems alert as without the plugin.
func (s *Service) causeNow(ctx context.Context, cfg *engConfig, now, started time.Time) (round *causeRound, unknown bool) {
	s.causes.mu.Lock()
	on := s.causes.on
	s.causes.mu.Unlock()
	defer func() {
		s.causes.mu.Lock()
		s.causes.round, s.causes.unknown = round, unknown
		s.causes.mu.Unlock()
	}()
	if on == nil || !on() {
		return nil, false
	}
	if now.Sub(started) < causeWarmup {
		// What this process remembers is from before it had the engine
		// (another server may have run it since): start from the list.
		s.causes.mu.Lock()
		s.causes.recent = nil
		s.causes.mu.Unlock()
		return nil, true
	}
	nodes, err := s.causeTopology(ctx, now)
	var beats map[uuid.UUID]time.Time
	var impacts []serviceImpact
	if err == nil {
		beats, err = s.heartbeats(ctx)
	}
	if err == nil {
		impacts, err = s.causeImpacts(ctx)
	}
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("monitoring: reading what is out failed", "err", err)
		}
		return nil, true
	}
	c := findOutages(nodes, beats, impacts, now)
	c.infra = cfg.infra

	// An outage that ended keeps what followed from it for a few minutes:
	// a host that is back does not have its guests back yet.
	s.causes.mu.Lock()
	defer s.causes.mu.Unlock()
	if s.causes.recent == nil {
		s.causes.recent = map[string]*outage{}
	}
	live := map[string]bool{}
	for _, o := range c.outages {
		live[o.key] = true
		if old := s.causes.recent[o.key]; old != nil {
			// The same outage as in the last round: its problem, and since
			// when. One that came back within the grace starts anew.
			o.problem = old.problem
			if old.on() && old.since.Before(o.since) {
				o.since = old.since
			}
		}
		s.causes.recent[o.key] = o
	}
	for key, old := range s.causes.recent {
		if live[key] {
			continue
		}
		if old.on() {
			old.ended = now
		}
		if now.Sub(old.ended) >= causeGrace {
			delete(s.causes.recent, key)
			continue
		}
		c.outages = append(c.outages, old)
	}
	sortOutages(c.outages)
	// What an outage that ended reached, as the last round had it, where no
	// outage of now reaches the same.
	if prev := s.causes.round; prev != nil {
		ended := func(o *outage) *outage {
			if o == nil {
				return nil
			}
			if cur := s.causes.recent[o.key]; cur != nil && !cur.on() {
				return cur
			}
			return nil
		}
		for id, o := range prev.nodes {
			if cur := ended(o); cur != nil && c.nodes[id] == nil {
				c.nodes[id] = cur
			}
		}
		for id, o := range prev.clusters {
			if cur := ended(o); cur != nil && c.clusters[id] == nil {
				c.clusters[id] = cur
			}
		}
		for id, a := range prev.appClusters {
			if cur := ended(a.o); cur != nil {
				if _, ok := c.appClusters[id]; !ok {
					c.appClusters[id] = appHit{o: cur, since: a.since}
				}
			}
		}
		for id, a := range prev.appNodes {
			if cur := ended(a.o); cur != nil {
				if _, ok := c.appNodes[id]; !ok {
					c.appNodes[id] = appHit{o: cur, since: a.since}
				}
			}
		}
	}
	return c, false
}

// causeChild is an open problem as the step below looks at it.
type causeChild struct {
	id                 uuid.UUID
	source             string
	node, cluster, tpl *uuid.UUID
	isCluster          bool
	opened             time.Time
	suppressed         string
	cause              *uuid.UUID
	severity           int
	name, host         string
	hostID             *uuid.UUID
}

// counts says whether a problem that follows from an outage would alert on
// its own without it: it alerted before (by itself or as part of a group
// alert), or the outage is all that holds it back. Only those decide how
// severe the outage is, so the outage never alerts about something that
// would not have alerted.
func (p causeChild) counts() bool {
	return p.suppressed == "" || strings.HasPrefix(p.suppressed, suppressCause) || strings.HasPrefix(p.suppressed, groupedPrefix)
}

// causeStep keeps the problems of the outages and what hangs below them up
// to date. It runs in the engine after the evaluation, with the outages
// that evaluation worked with.
func (s *Service) causeStep(ctx context.Context, now time.Time) error {
	s.causes.mu.Lock()
	on, c, unknown := s.causes.on, s.causes.round, s.causes.unknown
	s.causes.mu.Unlock()
	if on == nil || !on() {
		return s.causeOff(ctx)
	}
	if unknown || c == nil {
		return nil
	}
	s.causes.mu.Lock()
	s.causes.live, s.causes.checked = true, true
	s.causes.mu.Unlock()

	rows, err := s.pool.Query(ctx, `SELECT p.id, p.source, h.node_id, coalesce(p.cluster_id, n.cluster_id), p.host_id IS NULL AND p.cluster_id IS NOT NULL,
		t.template_id, p.opened_at, p.suppressed, p.cause_id, p.severity, p.name, coalesce(h.name, c.name, ''), p.host_id
		FROM mon_problems p LEFT JOIN mon_hosts h ON h.id = p.host_id LEFT JOIN nodes n ON n.id = h.node_id
		LEFT JOIN clusters c ON c.id = p.cluster_id LEFT JOIN mon_triggers t ON t.id = p.trigger_id
		WHERE p.resolved_at IS NULL AND p.source <> $1 ORDER BY p.severity DESC, coalesce(h.name, c.name, ''), p.name, p.id`, SourceCause)
	if err != nil {
		return err
	}
	var all []causeChild
	for rows.Next() {
		var p causeChild
		var sev int16
		if err := rows.Scan(&p.id, &p.source, &p.node, &p.cluster, &p.isCluster, &p.tpl, &p.opened, &p.suppressed, &p.cause, &sev, &p.name, &p.host, &p.hostID); err != nil {
			rows.Close()
			return err
		}
		p.severity = int(sev)
		all = append(all, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	open, err := s.ExternalProblems(ctx, SourceCause)
	if err != nil {
		return err
	}
	// What follows from what. A problem that the outage held back from the
	// start always does. One that alerted on its own, or that another
	// source alerts about, only when it opened after the outage began:
	// what was wrong before has another cause.
	children := map[*outage][]causeChild{}
	free := []uuid.UUID{}
	for _, p := range all {
		o, since := c.of(p.isCluster, p.node, p.cluster, p.tpl)
		if o != nil && !strings.HasPrefix(p.suppressed, suppressCause) && p.opened.Before(since) {
			o = nil
		}
		switch {
		case o != nil:
			children[o] = append(children[o], p)
		case p.cause != nil:
			free = append(free, p.id)
		}
	}
	jobs, err := s.runningJobs(ctx)
	if err != nil {
		return err
	}
	maint, err := s.activeMaintenances(ctx, now)
	if err != nil {
		return err
	}
	seen, still := map[string]bool{}, map[string]bool{}
	for _, o := range c.outages {
		kids := children[o]
		if !o.on() || len(kids) == 0 {
			// Over, or nothing follows from it (any more). What still
			// hangs below an outage that is over stays there until the
			// outage is forgotten.
			still[o.key] = o.on()
			if o.problem != uuid.Nil {
				if err := s.linkCause(ctx, o.problem, kids); err != nil {
					return err
				}
			}
			continue
		}
		seen[o.key] = true
		// At least information: it is in the list for what hangs below it.
		e := External{Source: SourceCause, Key: o.key, Name: o.name, Node: o.node, Cluster: o.cluster, Severity: 1, Alert: true}
		hosts := map[string]bool{}
		var names []string
		for _, p := range kids {
			if p.counts() {
				e.Severity = max(e.Severity, p.severity)
			}
			hosts[p.host] = true
			if len(names) < causeNames {
				names = append(names, strings.TrimPrefix(p.host+": ", ": ")+p.name)
			}
		}
		e.Detail = causeDetail(len(kids), len(hosts), names)
		var old *ExternalOpen
		if i := slices.IndexFunc(open, func(p ExternalOpen) bool { return p.Key == o.key }); i >= 0 {
			old = &open[i]
			// Never less severe while it is open: the alert that went out
			// stays true.
			e.Severity = max(e.Severity, old.Severity)
		}
		e.Quiet, err = s.causeQuiet(ctx, e, jobs, maint)
		if err != nil {
			return err
		}
		id := uuid.Nil
		if old != nil {
			id = old.ID
		}
		if old == nil || !old.Same(e) {
			if id, _, err = s.OpenExternal(ctx, e); err != nil {
				return err
			}
		}
		if id == uuid.Nil {
			// Ended by someone else in this very moment: the next round
			// starts it again.
			continue
		}
		o.problem = id
		if err := s.linkCause(ctx, id, kids); err != nil {
			return err
		}
	}
	// An outage that is over, or that nothing follows from any more.
	for _, p := range open {
		if seen[p.Key] {
			continue
		}
		why := "de uitval is voorbij"
		if still[p.Key] {
			why = "er volgt niets meer uit deze uitval"
		}
		if _, err := s.resolveExternal(ctx, SourceCause, p.Key, why, "", "", s.causeFollowUp); err != nil {
			return err
		}
	}
	// What no outage reaches any more goes its own way again: its reminders
	// go on.
	if len(free) > 0 {
		if _, err := s.pool.Exec(ctx, `UPDATE mon_problems SET cause_id = NULL WHERE id = ANY($1) AND resolved_at IS NULL`, free); err != nil {
			return err
		}
	}
	return nil
}

// causeDetail is the text of the problem of an outage: how much follows
// from it, and the worst of that by name.
func causeDetail(problems, hosts int, names []string) string {
	list := strings.Join(names, "; ")
	if problems > len(names) {
		list += fmt.Sprintf(" en nog %d", problems-len(names))
	}
	if problems == 1 {
		return "1 probleem volgt hieruit: " + list
	}
	if hosts <= 1 {
		return fmt.Sprintf("%d problemen volgen hieruit: %s", problems, list)
	}
	return fmt.Sprintf("%d problemen op %d hosts volgen hieruit: %s", problems, hosts, list)
}

// causeQuiet says why the problem of an outage does not alert: a job of
// ClusterForge runs on what is out, or it is in planned maintenance. Then
// the outage is expected, and so is everything that follows from it.
func (s *Service) causeQuiet(ctx context.Context, e External, jobs map[uuid.UUID]string, maint []Maintenance) (string, error) {
	h, err := s.externalSubject(ctx, e.Node, e.Cluster)
	if err != nil {
		return "", err
	}
	if e.Node != nil {
		if j := jobs[*e.Node]; j != "" {
			return suppressTask + j, nil
		}
	}
	if h.clusterID != nil {
		if j := jobs[*h.clusterID]; j != "" {
			return suppressTask + j, nil
		}
	}
	if e.Node != nil {
		// The node itself in maintenance or being drained, also when the
		// monitoring does not know it as a host.
		var life string
		if err := s.pool.QueryRow(ctx, `SELECT lifecycle::text FROM nodes WHERE id = $1`, *e.Node).Scan(&life); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if why := maintenanceReason(nil, &engHost{lifecycle: life}); why != "" {
			return why, nil
		}
	}
	if h.id == uuid.Nil {
		return "", nil
	}
	return maintenanceReason(maint, h), nil
}

// linkCause hangs problems below the problem of their outage.
func (s *Service) linkCause(ctx context.Context, cause uuid.UUID, kids []causeChild) error {
	var ids []uuid.UUID
	for _, p := range kids {
		if p.cause == nil || *p.cause != cause {
			ids = append(ids, p.id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE mon_problems SET cause_id = $1 WHERE id = ANY($2) AND resolved_at IS NULL`, cause, ids)
	return err
}

// causeFollowUp gives who hears that an outage is over: the channels that
// heard of it, as for a problem of a trigger. One that never alerted
// (information only) ends without a message.
func (s *Service) causeFollowUp(ctx context.Context, tx pgx.Tx, id uuid.UUID, severity int) route {
	if !notifies(severity, "") {
		return route{}
	}
	return s.routeFollowUp(ctx, tx, id, false)
}

// causeOff ends the problems of the outages when the plugin is off, and
// lets go of what hung below them. Without a message: nothing is over, the
// list only stops grouping. What the outage held back alerts in the next
// round, as without the plugin.
func (s *Service) causeOff(ctx context.Context) error {
	s.causes.mu.Lock()
	look := s.causes.live || !s.causes.checked
	s.causes.recent = nil
	s.causes.mu.Unlock()
	if !look {
		return nil
	}
	open, err := s.ExternalProblems(ctx, SourceCause)
	if err != nil {
		return err
	}
	const why = "de plugin Oorzaak boven gevolg staat uit"
	for _, p := range open {
		if _, err := s.resolveExternal(ctx, SourceCause, p.Key, why, why, "", nil); err != nil {
			return err
		}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE mon_problems SET cause_id = NULL WHERE cause_id IS NOT NULL AND resolved_at IS NULL`); err != nil {
		return err
	}
	s.causes.mu.Lock()
	s.causes.live, s.causes.checked = false, true
	s.causes.mu.Unlock()
	return nil
}
