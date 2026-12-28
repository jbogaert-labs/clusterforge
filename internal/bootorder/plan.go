// Package bootorder proposes the order in which the guests of a Proxmox host
// start when that host boots (plugin opstartvolgorde).
//
// After a power cut or a reboot Proxmox starts the guests that have "start at
// boot" on. Without a start order it starts them by VMID, so an application
// can come up before the database it needs and stay broken until someone
// restarts it. Proxmox has a setting for this per guest (startup:
// order=N,up=S): a lower order starts first, and up is how long Proxmox waits
// after that guest before it starts the next one.
//
// ClusterForge knows which service needs which (package deps) and on which
// guest every node runs. From that it works out the order per host: what
// others wait for starts first. It only proposes; an administrator applies
// the order with a button.
//
// What Proxmox does with the setting, and what this package relies on:
//   - the order only counts between guests on the same host;
//   - guests with the same order start by VMID;
//   - a guest without an order starts after every guest that has one;
//   - a guest under Proxmox HA is started by the HA manager and skips all of
//     this.
package bootorder

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Startup is the startup setting of a guest in Proxmox.
type Startup struct {
	// Order: a lower number starts first; 0 is no order, which starts after
	// every guest that has one.
	Order int `json:"order"`
	// Up is how many seconds Proxmox waits after this guest before it starts
	// the next one; 0 is no wait.
	Up int `json:"up"`
	// Down is how many seconds Proxmox waits for this guest at shutdown; 0 is
	// the default of Proxmox.
	Down int `json:"down"`
}

// ParseStartup reads the value of startup in a guest configuration, such as
// "order=2,up=30" or the older "2,up=30". What it cannot read counts as not
// set.
func ParseStartup(s string) Startup {
	var out Startup
	for i, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			// The first part may be the bare order.
			if i == 0 {
				k, v = "order", k
			} else {
				continue
			}
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 {
			continue
		}
		switch strings.TrimSpace(k) {
		case "order":
			out.Order = n
		case "up":
			out.Up = n
		case "down":
			out.Down = n
		}
	}
	return out
}

// String gives the value for the configuration; empty when nothing is set.
func (s Startup) String() string {
	var parts []string
	if s.Order > 0 {
		parts = append(parts, "order="+strconv.Itoa(s.Order))
	}
	if s.Up > 0 {
		parts = append(parts, "up="+strconv.Itoa(s.Up))
	}
	if s.Down > 0 {
		parts = append(parts, "down="+strconv.Itoa(s.Down))
	}
	return strings.Join(parts, ",")
}

// same says whether two settings start a guest at the same moment. The wait
// at shutdown is not part of the order.
func (s Startup) same(o Startup) bool { return s.Order == o.Order && s.Up == o.Up }

// How an administrator can fix the place of one guest.
const (
	// PinAuto: ClusterForge works out the place.
	PinAuto = ""
	// PinFirst: before everything else on the host, such as a router or a
	// DNS server that the dependencies do not know.
	PinFirst = "first"
	// PinKeep: ClusterForge leaves the setting of this guest alone.
	PinKeep = "keep"
)

// KnownPin says whether p is a pin.
func KnownPin(p string) bool { return p == PinAuto || p == PinFirst || p == PinKeep }

// States of a guest in the plan.
const (
	// StateOK: the setting in Proxmox is what the plan proposes.
	StateOK = "ok"
	// StateChange: applying the plan changes the setting.
	StateChange = "change"
	// StateFree: nothing on this host waits for the guest and it waits for
	// nothing here, so its setting stays as it is.
	StateFree = "free"
	// StateKeep: an administrator said to leave this guest alone.
	StateKeep = "keep"
	// StateOff: the guest does not start at boot.
	StateOff = "off"
	// StateHA: Proxmox HA starts the guest; the order does not count.
	StateHA = "ha"
	// StateUnread: the configuration of the guest has not been read yet.
	StateUnread = "unread"
)

// FirstOrder is the order of the pinned guests; the layers follow from
// FirstOrder+1. The numbers are fixed, so a pin or a new guest does not move
// every other guest.
const FirstOrder = 1

// Guest is a VM or container as the plan sees it.
type Guest struct {
	Conn uuid.UUID
	VMID int
	Type string
	// Label is the name shown: the hostname of the node, or the name in
	// Proxmox, with the VMID.
	Label string
	Host  string
	// NodeID is the ClusterForge node on this guest; nil without one.
	NodeID *uuid.UUID
	// Cluster is the name of the cluster of that node; empty without one.
	Cluster string
	OnBoot  bool
	HA      bool
	// Read is false while the configuration has not been read.
	Read    bool
	Current Startup
	Pin     string
}

// Edge says that the node Consumer needs the node Provider: a service on the
// first uses a service that runs on the second.
type Edge struct {
	Consumer, Provider uuid.UUID
	// Service is the service that is needed. A service of a cluster runs on
	// every node of that cluster, so one need gives an edge per node.
	Service uuid.UUID
	// What says which service needs which, such as "nextcloud → mariadb".
	What string
}

// Link is a guest on the same host that a guest waits for, or that waits for
// it.
type Link struct {
	VMID  int    `json:"vmid"`
	Guest string `json:"guest"`
	// What are the needs behind the link, such as "nextcloud → mariadb".
	What []string `json:"what"`
}

// Item is one guest in the plan of its host.
type Item struct {
	Guest
	State string
	// Proposed is the setting after applying; equal to Current when the plan
	// leaves the guest alone.
	Proposed Startup
	// SetsUp says that the plan decides the wait after this guest: others
	// wait for it. Without it the guest keeps the wait it has.
	SetsUp bool
	// Needs are the guests on this host that this one waits for, NeededBy
	// the ones that wait for it.
	Needs    []Link
	NeededBy []Link
	// Notes say what the order cannot do for this guest.
	Notes []string
}

// HostPlan is the plan for the guests of one host.
type HostPlan struct {
	Conn uuid.UUID
	Host string
	// Items are in the order Proxmox starts them once the plan is applied;
	// the guests that do not start at boot come last.
	Items []Item
	// Changes is how many guests get another setting.
	Changes int
}

// Plan works out the start order per host. delay is the wait in seconds after
// a guest that others wait for. The result is sorted by connection and host.
func Plan(guests []Guest, edges []Edge, delay int) []HostPlan {
	type hostKey struct {
		conn uuid.UUID
		host string
	}
	byHost := map[hostKey][]Guest{}
	var keys []hostKey
	for _, g := range guests {
		k := hostKey{g.Conn, g.Host}
		if _, ok := byHost[k]; !ok {
			keys = append(keys, k)
		}
		byHost[k] = append(byHost[k], g)
	}
	slices.SortFunc(keys, func(a, b hostKey) int {
		return cmp.Or(cmp.Compare(a.conn.String(), b.conn.String()), cmp.Compare(a.host, b.host))
	})
	// Where every node runs, to say what the order cannot reach.
	where := map[uuid.UUID]Guest{}
	for _, g := range guests {
		if g.NodeID != nil {
			where[*g.NodeID] = g
		}
	}
	out := make([]HostPlan, 0, len(keys))
	for _, k := range keys {
		out = append(out, planHost(k.conn, k.host, byHost[k], edges, where, delay))
	}
	return out
}

// inGraph says whether the dependencies decide the place of this guest.
func inGraph(g Guest) bool { return g.OnBoot && !g.HA && g.Read && g.Pin == PinAuto }

// whyNot says why the order cannot make a guest wait for g.
func whyNot(g Guest) string {
	switch {
	case g.HA:
		return "die wordt door Proxmox HA gestart"
	case !g.Read:
		return "zijn configuratie is nog niet gelezen"
	case !g.OnBoot:
		return "die start niet bij het opstarten"
	case g.Pin == PinKeep:
		return "die laat ClusterForge met rust"
	}
	return ""
}

func planHost(conn uuid.UUID, host string, guests []Guest, edges []Edge, where map[uuid.UUID]Guest, delay int) HostPlan {
	slices.SortFunc(guests, func(a, b Guest) int { return cmp.Compare(a.VMID, b.VMID) })
	items := make([]Item, len(guests))
	idx := map[uuid.UUID]int{}
	for i, g := range guests {
		items[i] = Item{Guest: g, Proposed: g.Current, Needs: []Link{}, NeededBy: []Link{}, Notes: []string{}}
		if g.NodeID != nil {
			idx[*g.NodeID] = i
		}
	}
	// A need is one service a guest of this host uses; it can be met by
	// several guests, here and on other hosts.
	type needKey struct {
		consumer int
		service  uuid.UUID
	}
	type need struct {
		what  string
		here  []int
		there []Guest
	}
	needsOf := map[needKey]*need{}
	var order []needKey
	for _, e := range edges {
		c, ok := idx[e.Consumer]
		if !ok || !inGraph(items[c].Guest) {
			continue
		}
		k := needKey{c, e.Service}
		n := needsOf[k]
		if n == nil {
			n = &need{what: e.What}
			needsOf[k] = n
			order = append(order, k)
		}
		if p, ok := idx[e.Provider]; ok {
			if p != c && !slices.Contains(n.here, p) {
				n.here = append(n.here, p)
			}
		} else if g, ok := where[e.Provider]; ok {
			n.there = append(n.there, g)
		}
	}
	// waits[c][p] are the needs for which guest c waits for guest p.
	waits := map[int]map[int][]string{}
	for _, k := range order {
		n, c := needsOf[k], k.consumer
		if len(n.here) == 0 {
			if len(n.there) > 0 {
				hosts := []string{}
				for _, g := range n.there {
					if !slices.Contains(hosts, g.Host) {
						hosts = append(hosts, g.Host)
					}
				}
				slices.Sort(hosts)
				items[c].Notes = append(items[c].Notes, fmt.Sprintf("%s: draait op een andere host (%s); tussen hosts kan Proxmox geen volgorde afdwingen", n.what, strings.Join(hosts, ", ")))
			}
			continue
		}
		for _, p := range n.here {
			pg := items[p].Guest
			switch {
			case pg.Pin == PinFirst && pg.OnBoot && !pg.HA && pg.Read:
				// A pinned guest starts before everything anyway.
			case !inGraph(pg):
				items[c].Notes = append(items[c].Notes, fmt.Sprintf("%s: kan niet wachten op %s, want %s", n.what, pg.Label, whyNot(pg)))
			default:
				if waits[c] == nil {
					waits[c] = map[int][]string{}
				}
				if !slices.Contains(waits[c][p], n.what) {
					waits[c][p] = append(waits[c][p], n.what)
				}
			}
		}
	}
	needs := make([][]int, len(items))
	wanted := make([]bool, len(items))
	linked := make([]bool, len(items))
	for c := range items {
		ps := make([]int, 0, len(waits[c]))
		for p := range waits[c] {
			ps = append(ps, p)
		}
		slices.Sort(ps)
		for _, p := range ps {
			what := waits[c][p]
			slices.Sort(what)
			needs[c] = append(needs[c], p)
			items[c].Needs = append(items[c].Needs, Link{VMID: items[p].VMID, Guest: items[p].Label, What: what})
			items[p].NeededBy = append(items[p].NeededBy, Link{VMID: items[c].VMID, Guest: items[c].Label, What: what})
			wanted[p] = true
			linked[c], linked[p] = true, true
		}
	}
	layers := layersOf(needs, linked, items)
	hp := HostPlan{Conn: conn, Host: host}
	for i := range items {
		g := items[i].Guest
		// Proxmox HA starts its guests whatever "start at boot" says, and
		// that setting is only known once the configuration is read.
		switch {
		case g.HA:
			items[i].State = StateHA
		case !g.Read:
			items[i].State = StateUnread
		case !g.OnBoot:
			items[i].State = StateOff
		case g.Pin == PinKeep:
			items[i].State = StateKeep
		case g.Pin == PinFirst:
			// Everything else on the host waits for a pinned guest.
			items[i].Proposed, items[i].SetsUp = Startup{Order: FirstOrder, Up: delay, Down: g.Current.Down}, true
		case linked[i]:
			items[i].Proposed = Startup{Order: FirstOrder + 1 + layers[i], Up: g.Current.Up, Down: g.Current.Down}
			if wanted[i] {
				items[i].Proposed.Up, items[i].SetsUp = delay, true
			}
		default:
			items[i].State = StateFree
		}
		if items[i].State == "" {
			items[i].State = StateOK
			if !items[i].Proposed.same(g.Current) {
				items[i].State = StateChange
				hp.Changes++
			}
		}
		slices.SortFunc(items[i].NeededBy, func(a, b Link) int { return cmp.Compare(a.VMID, b.VMID) })
	}
	hp.Items = items
	slices.SortStableFunc(hp.Items, func(a, b Item) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.VMID, b.VMID))
	})
	return hp
}

// rank puts the guests in the order Proxmox starts them once the plan is
// applied: by order, a guest without an order after those with one, and the
// guests Proxmox does not start at boot last.
func rank(it Item) int {
	switch {
	case it.State == StateOff:
		return 1 << 30
	case it.State == StateHA:
		return 1<<30 - 1
	case it.Proposed.Order == 0:
		return 1<<30 - 2
	}
	return it.Proposed.Order
}

// layersOf gives the layer of every linked guest: 0 for a guest that waits
// for nothing, otherwise one more than the highest layer it waits for.
// Guests that need each other in a circle share a layer, since no order can
// satisfy them, and get a note.
func layersOf(needs [][]int, linked []bool, items []Item) []int {
	n := len(needs)
	comp := components(needs)
	// The components come out with every provider before its consumers.
	groups := map[int][]int{}
	var order []int
	for i := 0; i < n; i++ {
		if _, ok := groups[comp[i]]; !ok {
			order = append(order, comp[i])
		}
		groups[comp[i]] = append(groups[comp[i]], i)
	}
	slices.Sort(order)
	layerOf := map[int]int{}
	for _, c := range order {
		layer := 0
		for _, i := range groups[c] {
			for _, p := range needs[i] {
				if comp[p] != c {
					layer = max(layer, layerOf[comp[p]]+1)
				}
			}
		}
		layerOf[c] = layer
		if len(groups[c]) > 1 {
			for _, i := range groups[c] {
				var others []string
				for _, j := range groups[c] {
					if j != i {
						others = append(others, items[j].Label)
					}
				}
				slices.Sort(others)
				items[i].Notes = append(items[i].Notes, fmt.Sprintf("hangt in een kring samen met %s: die starten in dezelfde laag", strings.Join(others, ", ")))
			}
		}
	}
	out := make([]int, n)
	for i := range out {
		if linked[i] {
			out[i] = layerOf[comp[i]]
		}
	}
	return out
}

// components numbers the strongly connected components of the graph, so that
// the component of a provider has a lower number than that of its consumer
// (Tarjan gives them in that order when an edge points at what is needed).
func components(needs [][]int) []int {
	n := len(needs)
	index := make([]int, n)
	low := make([]int, n)
	on := make([]bool, n)
	comp := make([]int, n)
	for i := range index {
		index[i] = -1
	}
	var stack []int
	next, count := 0, 0
	var visit func(v int)
	visit = func(v int) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		on[v] = true
		for _, w := range needs[v] {
			switch {
			case index[w] < 0:
				visit(w)
				low[v] = min(low[v], low[w])
			case on[w]:
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				comp[w] = count
				if w == v {
					break
				}
			}
			count++
		}
	}
	for v := 0; v < n; v++ {
		if index[v] < 0 {
			visit(v)
		}
	}
	return comp
}
