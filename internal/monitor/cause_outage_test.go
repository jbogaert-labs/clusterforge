package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestFindOutages covers what counts as an outage that other problems follow
// from, and which one is the root when two overlap: a Proxmox host with its
// guests, the firewalls with what sits behind them, and a service that a
// cluster depends on.
func TestFindOutages(t *testing.T) {
	now := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	fresh, stale := now.Add(-10*time.Second), now.Add(-5*time.Minute)
	id := func(n int) uuid.UUID {
		return uuid.MustParse("00000000-0000-0000-0000-" + strings.Repeat("0", 10) + string(rune('0'+n/10)) + string(rune('0'+n%10)))
	}
	ptr := func(u uuid.UUID) *uuid.UUID { return &u }
	web, db := id(90), id(91)

	// pve-1 carries web-1, web-2 and db-1; pve-2 carries web-3.
	base := func() []causeNode {
		return []causeNode{
			{id: id(1), name: "pve-1", pve: "pve-1", gateway: "10.42.10.1"},
			{id: id(2), name: "pve-2", pve: "pve-2", gateway: "10.42.10.1"},
			{id: id(11), name: "web-1", on: "pve-1", cluster: ptr(web), gateway: "10.42.20.1"},
			{id: id(12), name: "web-2", on: "pve-1", cluster: ptr(web), gateway: "10.42.20.1"},
			{id: id(13), name: "db-1", on: "pve-1", cluster: ptr(db), gateway: "10.42.30.1"},
			{id: id(14), name: "web-3", on: "pve-2", cluster: ptr(web), gateway: "10.42.20.1"},
			{id: id(21), name: "fw-1", firewall: true, addrs: []string{"10.42.10.2", "10.42.10.1", "10.42.20.2", "10.42.20.1", "10.42.30.1"}},
			{id: id(22), name: "fw-2", firewall: true, addrs: []string{"10.42.10.3", "10.42.10.1", "10.42.20.3", "10.42.20.1", "10.42.30.1"}},
		}
	}
	all := func(at time.Time) map[uuid.UUID]time.Time {
		out := map[uuid.UUID]time.Time{}
		for _, n := range base() {
			out[n.id] = at
		}
		return out
	}
	keys := func(c *causeRound) string {
		var out []string
		for _, o := range c.outages {
			out = append(out, o.key)
		}
		return strings.Join(out, " ")
	}
	reached := func(c *causeRound, ids ...int) string {
		var out []string
		for _, n := range ids {
			if o := c.nodes[id(n)]; o != nil {
				out = append(out, o.kind)
			} else {
				out = append(out, "-")
			}
		}
		return strings.Join(out, " ")
	}

	t.Run("nothing is out", func(t *testing.T) {
		if c := findOutages(base(), all(fresh), nil, now); len(c.outages) != 0 || len(c.nodes) != 0 {
			t.Fatalf("outages: %s", keys(c))
		}
	})

	t.Run("a host and all its guests are gone", func(t *testing.T) {
		beats := all(fresh)
		for _, n := range []int{1, 11, 12, 13} {
			beats[id(n)] = stale
		}
		c := findOutages(base(), beats, nil, now)
		if keys(c) != "host:"+id(1).String() {
			t.Fatalf("outages: %s", keys(c))
		}
		o := c.outages[0]
		if o.what != "uitval van pve-1" || o.name != causeHostName || !o.since.Equal(stale) || o.node == nil || *o.node != id(1) {
			t.Fatalf("outage: %+v", o)
		}
		// The host itself, its guests, and not the guest of the other host.
		if got := reached(c, 1, 11, 12, 13, 14, 2); got != "host host host host - -" {
			t.Fatalf("reached: %s", got)
		}
		// Both clusters lost a member to it.
		if c.clusters[web] != o || c.clusters[db] != o {
			t.Fatalf("clusters: %+v", c.clusters)
		}
		// A problem of a guest follows, whatever its template; one of the
		// cluster too; one of a node elsewhere does not.
		if got, since := c.of(false, ptr(id(11)), ptr(web), nil); got != o || !since.Equal(stale) {
			t.Fatalf("guest: %+v", got)
		}
		if got, _ := c.of(true, nil, ptr(web), nil); got != o {
			t.Fatalf("cluster: %+v", got)
		}
		if got, _ := c.of(false, ptr(id(14)), ptr(web), nil); got != nil {
			t.Fatalf("node on the other host: %+v", got)
		}
	})

	t.Run("an outage begins when the last of them was heard", func(t *testing.T) {
		// The agent of the host stopped an hour ago; its guests went quiet
		// just now, one a little after the others.
		beats := all(fresh)
		beats[id(1)] = now.Add(-time.Hour)
		beats[id(11)], beats[id(12)], beats[id(13)] = stale, stale.Add(30*time.Second), stale
		c := findOutages(base(), beats, nil, now)
		if keys(c) != "host:"+id(1).String() || !c.outages[0].since.Equal(stale.Add(30*time.Second)) {
			t.Fatalf("outages: %s since %v", keys(c), c.outages)
		}
		// Firewalls whose agents stopped long ago: the nodes behind them say
		// when the route went.
		beats = all(fresh)
		beats[id(21)], beats[id(22)] = now.Add(-time.Hour), now.Add(-2*time.Hour)
		for _, n := range []int{11, 12, 13, 14} {
			beats[id(n)] = stale
		}
		beats[id(13)] = stale.Add(time.Minute)
		c = findOutages(base(), beats, nil, now)
		if keys(c) != "firewall:"+id(21).String() || !c.outages[0].since.Equal(stale.Add(time.Minute)) {
			t.Fatalf("outages: %s since %v", keys(c), c.outages)
		}
	})

	t.Run("only the agent of the host is gone", func(t *testing.T) {
		beats := all(fresh)
		beats[id(1)] = stale
		beats[id(11)], beats[id(12)] = stale, stale // db-1 still answers
		if c := findOutages(base(), beats, nil, now); len(c.outages) != 0 {
			t.Fatalf("a guest that answers proves the host runs: %s", keys(c))
		}
	})

	t.Run("a host whose guests never reported says nothing", func(t *testing.T) {
		beats := all(fresh)
		beats[id(1)] = stale
		for _, n := range []int{11, 12, 13} {
			delete(beats, id(n))
		}
		if c := findOutages(base(), beats, nil, now); len(c.outages) != 0 {
			t.Fatalf("outages: %s", keys(c))
		}
	})

	t.Run("a host that just went quiet is not out yet", func(t *testing.T) {
		beats := all(fresh)
		for _, n := range []int{1, 11, 12, 13} {
			beats[id(n)] = now.Add(-60 * time.Second)
		}
		if c := findOutages(base(), beats, nil, now); len(c.outages) != 0 {
			t.Fatalf("outages: %s", keys(c))
		}
	})

	t.Run("two hosts with the same name in Proxmox", func(t *testing.T) {
		nodes := base()
		nodes[1].pve = "pve-1"
		beats := all(fresh)
		for _, n := range []int{1, 2, 11, 12, 13} {
			beats[id(n)] = stale
		}
		if c := findOutages(nodes, beats, nil, now); len(c.outages) != 0 {
			t.Fatalf("no telling which host the guests are on: %s", keys(c))
		}
	})

	t.Run("the firewalls and everything behind an address are gone", func(t *testing.T) {
		beats := all(fresh)
		// The web VLAN and the database VLAN are cut off; the hosts, on the
		// VLAN of ClusterForge itself, still answer.
		for _, n := range []int{21, 22, 11, 12, 13, 14} {
			beats[id(n)] = stale
		}
		beats[id(22)] = stale.Add(time.Minute)
		c := findOutages(base(), beats, nil, now)
		if keys(c) != "firewall:"+id(21).String() {
			t.Fatalf("outages: %s", keys(c))
		}
		o := c.outages[0]
		if o.what != "uitval van fw-1 en fw-2" || o.name != causeFirewallName || !o.since.Equal(stale.Add(time.Minute)) {
			t.Fatalf("outage: %+v", o)
		}
		if got := reached(c, 21, 22, 11, 12, 13, 14, 1, 2); got != "firewall firewall firewall firewall firewall firewall - -" {
			t.Fatalf("reached: %s", got)
		}
	})

	t.Run("a node behind the address still answers", func(t *testing.T) {
		beats := all(fresh)
		for _, n := range []int{21, 22, 11, 12, 13} {
			beats[id(n)] = stale
		}
		// web-3 answers through 10.42.20.1: that VLAN is not cut off, the
		// database VLAN is.
		c := findOutages(base(), beats, nil, now)
		if got := reached(c, 11, 12, 14, 13, 21); got != "- - - firewall firewall" {
			t.Fatalf("reached: %s (%s)", got, keys(c))
		}
	})

	t.Run("one firewall still answers", func(t *testing.T) {
		beats := all(fresh)
		for _, n := range []int{21, 11, 12, 13, 14} {
			beats[id(n)] = stale
		}
		if c := findOutages(base(), beats, nil, now); len(c.outages) != 0 {
			t.Fatalf("outages: %s", keys(c))
		}
	})

	t.Run("the firewalls run on the host that is out", func(t *testing.T) {
		nodes := base()
		nodes[6].on, nodes[7].on = "pve-1", "pve-1"
		// The host sits behind those firewalls itself: without the host
		// there is no firewall, so the host is the root.
		beats := all(stale)
		c := findOutages(nodes, beats, nil, now)
		if keys(c) != "host:"+id(1).String() {
			t.Fatalf("outages: %s", keys(c))
		}
		// Everything hangs below the host: its guests, the firewalls, what
		// sits behind them, and the other host with its guest.
		if got := reached(c, 1, 11, 13, 21, 22, 14, 2); got != "host host host host host host host" {
			t.Fatalf("reached: %s", got)
		}
	})

	t.Run("the host sits behind the firewalls that are out", func(t *testing.T) {
		beats := all(stale)
		c := findOutages(base(), beats, nil, now)
		if keys(c) != "firewall:"+id(21).String() {
			t.Fatalf("one outage, the firewall: %s", keys(c))
		}
		if got := reached(c, 1, 2, 11, 12, 13, 14, 21, 22); got != strings.TrimSpace(strings.Repeat("firewall ", 8)) {
			t.Fatalf("reached: %s", got)
		}
	})

	t.Run("a service that a cluster depends on is down", func(t *testing.T) {
		svc := id(70)
		since := now.Add(-3 * time.Minute)
		impacts := []serviceImpact{
			{cluster: ptr(web), since: since, service: svc, name: "postgresql", atCluster: ptr(db), clusterName: "DB", atNodes: []uuid.UUID{id(13)}},
			{node: ptr(id(2)), since: since.Add(time.Minute), service: svc, name: "postgresql", atCluster: ptr(db), clusterName: "DB", atNodes: []uuid.UUID{id(13)}},
		}
		c := findOutages(base(), all(fresh), impacts, now)
		if keys(c) != "service:"+svc.String() {
			t.Fatalf("outages: %s", keys(c))
		}
		o := c.outages[0]
		if o.what != "uitval van postgresql op DB" || o.name != "postgresql ligt plat: wat ervan afhangt valt mee uit" ||
			o.cluster == nil || *o.cluster != db || o.node != nil || !o.since.Equal(since) {
			t.Fatalf("outage: %+v", o)
		}
		infra, app := id(80), id(81)
		c.infra = map[uuid.UUID]bool{infra: true}
		// What the app says follows; what the machine says does not, nor a
		// trigger of the host itself.
		if got, at := c.of(false, ptr(id(11)), ptr(web), ptr(app)); got != o || !at.Equal(since) {
			t.Fatalf("app problem on a node: %+v", got)
		}
		if got, _ := c.of(true, nil, ptr(web), ptr(app)); got != o {
			t.Fatalf("app problem of the cluster: %+v", got)
		}
		if got, _ := c.of(false, ptr(id(11)), ptr(web), ptr(infra)); got != nil {
			t.Fatalf("a problem of the machine: %+v", got)
		}
		if got, _ := c.of(false, ptr(id(11)), ptr(web), nil); got != nil {
			t.Fatalf("a trigger of the host itself: %+v", got)
		}
		// The node that depends on it, and since when for that one.
		if got, at := c.of(false, ptr(id(2)), nil, ptr(app)); got != o || !at.Equal(since.Add(time.Minute)) {
			t.Fatalf("node that depends on it: %+v %v", got, at)
		}
		// The cluster where the service runs is the cause, not a consequence.
		if got, _ := c.of(false, ptr(id(13)), ptr(db), ptr(app)); got != nil {
			t.Fatalf("the cause itself: %+v", got)
		}
	})

	t.Run("the service is down because its host is out", func(t *testing.T) {
		svc := id(70)
		beats := all(fresh)
		for _, n := range []int{1, 11, 12, 13} {
			beats[id(n)] = stale
		}
		web2 := id(92)
		impacts := []serviceImpact{{cluster: ptr(web2), since: now.Add(-time.Minute), service: svc, name: "postgresql", atCluster: ptr(db), clusterName: "DB", atNodes: []uuid.UUID{id(13)}}}
		c := findOutages(base(), beats, impacts, now)
		if keys(c) != "host:"+id(1).String() {
			t.Fatalf("one outage, the host: %s", keys(c))
		}
		app := id(81)
		c.infra = map[uuid.UUID]bool{}
		if got, _ := c.of(true, nil, ptr(web2), ptr(app)); got != c.outages[0] {
			t.Fatalf("the app that needs the database hangs below the host: %+v", got)
		}
	})

	t.Run("a service on some nodes of the host only", func(t *testing.T) {
		svc := id(70)
		beats := all(fresh)
		for _, n := range []int{1, 11, 12, 13} {
			beats[id(n)] = stale
		}
		// The service runs on db-1 (on the host that is out) and on web-3
		// (elsewhere, and answering): the host does not explain it.
		impacts := []serviceImpact{{cluster: ptr(id(92)), since: now.Add(-time.Minute), service: svc, name: "postgresql", atCluster: ptr(db), clusterName: "DB",
			atNodes: []uuid.UUID{id(13), id(14)}}}
		c := findOutages(base(), beats, impacts, now)
		if keys(c) != "host:"+id(1).String()+" service:"+svc.String() {
			t.Fatalf("outages: %s", keys(c))
		}
	})
}

// TestCauseDetail covers the text of the problem of an outage.
func TestCauseDetail(t *testing.T) {
	for _, c := range []struct {
		problems, hosts int
		names           []string
		want            string
	}{
		{1, 1, []string{"web-1: web-1 weg"}, "1 probleem volgt hieruit: web-1: web-1 weg"},
		{2, 1, []string{"web-1: a", "web-1: b"}, "2 problemen volgen hieruit: web-1: a; web-1: b"},
		{3, 2, []string{"web-1: a", "web-2: b", "web-2: c"}, "3 problemen op 2 hosts volgen hieruit: web-1: a; web-2: b; web-2: c"},
		{7, 4, []string{"a", "b"}, "7 problemen op 4 hosts volgen hieruit: a; b en nog 5"},
	} {
		if got := causeDetail(c.problems, c.hosts, c.names); got != c.want {
			t.Errorf("%d/%d: %q, want %q", c.problems, c.hosts, got, c.want)
		}
	}
}
