// Package servicedown zegt wat er nu echt plat ligt (testronde 30/11): een
// cluster dat niet werkt of split-brain heeft, en VM's of containers die bij
// het opstarten horen te starten (onboot=1) maar al een kwartier uit staan,
// en FUSE-mounts die niet meer antwoorden.
// Het overzicht zet dit bovenaan in één rode balk en de meldingen sturen
// het als push, zodat echte uitval niet tussen de rest verdrinkt.
package servicedown

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// GuestGrace is hoe lang een container met onboot=1 uit mag staan voor hij
// als plat telt: een herstart of een back-up in stopmodus duurt korter.
const GuestGrace = 15 * time.Minute

// Soorten.
const (
	KindCluster = "cluster"
	KindGuest   = "guest"
	KindMount   = "mount"
)

// StuckFresh: facts die ouder zijn, tellen niet meer voor een vastzittende
// mount (de agent stuurt meteen facts als er iets verandert).
const StuckFresh = 30 * time.Minute

// Item is één ding dat plat ligt.
type Item struct {
	// Key is vast voor dezelfde storing, voor de meldingen.
	Key    string
	Kind   string
	Title  string
	Detail string
	Href   string
	// Lab: hoort bij een labcluster.
	Lab bool
	// Cluster en Node: de id's, als bekend (centrale meldingen: kanaal per app).
	Cluster, Node string
	Since         *time.Time
	Guest         *Guest
	Mount         *Mount
	// Muted: an admin muted this item until a set time (review 20/12).
	Muted bool
}

// Mount is een FUSE-mount die niet meer antwoordt (testronde 30/11, punt
// 10), met de unit die hem bedient om te herstarten.
type Mount struct {
	NodeID    uuid.UUID
	Hostname  string
	Path      string
	Unit      string
	Container string
	// Waiting zijn de processen die erop wachten (D-state, FUSE).
	Waiting []string
}

// Guest is de VM of container, om hem te kunnen starten.
type Guest struct {
	ConnectionID uuid.UUID
	Connection   string
	VMID         int
	Type         string
	Name         string
	Host         string
}

// List geeft wat nu plat ligt: clusters eerst, dan VM's en containers.
// Gedempte regels vallen weg.
func List(ctx context.Context, q *store.Queries, now time.Time) ([]Item, error) {
	items, err := ListAll(ctx, q, now)
	return slices.DeleteFunc(items, func(it Item) bool { return it.Muted }), err
}

// ListAll is List with the muted items kept and marked Muted. The push
// notifications use it, so muting does not send a false "works again".
func ListAll(ctx context.Context, q *store.Queries, now time.Time) ([]Item, error) {
	clusters, err := q.ListClusters(ctx)
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, c := range clusters {
		cl := c.Cluster
		var title string
		switch cl.Status {
		case "down":
			title = "Cluster " + cl.Name + " ligt plat"
		case "split_brain":
			title = "Cluster " + cl.Name + " heeft split-brain (VIP op meer dan één node)"
		default:
			continue
		}
		out = append(out, Item{Key: "cluster:" + cl.ID.String(), Kind: KindCluster, Title: title, Cluster: cl.ID.String(),
			Href: "/clusters/detail?id=" + cl.ID.String(), Lab: cl.Environment == store.EnvironmentLab})
	}
	guests, err := q.ListStoppedOnbootGuests(ctx, now.Add(-GuestGrace))
	if err != nil {
		return nil, err
	}
	for _, g := range guests {
		if g.Vmid == nil {
			continue
		}
		what := "VM"
		if g.Type == "lxc" {
			what = "Container"
		}
		name := g.Name
		if g.NodeHostname != nil && *g.NodeHostname != "" {
			name = *g.NodeHostname
		}
		since := g.StatusSince
		it := Item{
			Key: fmt.Sprintf("guest:%s:%d", g.ConnectionID, *g.Vmid), Kind: KindGuest,
			Title:  fmt.Sprintf("%s %s (%d) staat uit, maar hoort bij het opstarten te starten", what, name, *g.Vmid),
			Detail: fmt.Sprintf("Op %s in %s, uit sinds %s", g.PveNode, g.ConnectionName, since.Local().Format("02/01 15:04")),
			Href:   "/proxmox/gasten", Since: &since,
			Lab: g.ClusterEnv.Valid && g.ClusterEnv.Environment == store.EnvironmentLab,
			Guest: &Guest{ConnectionID: g.ConnectionID, Connection: g.ConnectionName, VMID: int(*g.Vmid), Type: g.Type,
				Name: g.Name, Host: g.PveNode},
		}
		if g.ClusterName != nil && *g.ClusterName != "" {
			it.Detail += ", cluster " + *g.ClusterName
		}
		if g.ClusterID != nil {
			it.Cluster = g.ClusterID.String()
		}
		if g.NodeID != nil {
			it.Node = g.NodeID.String()
		}
		out = append(out, it)
	}
	stuck, err := q.ListStuckNodes(ctx, now.Add(-StuckFresh))
	if err != nil {
		return nil, err
	}
	for _, n := range stuck {
		var f protocol.StuckFacts
		if json.Unmarshal(n.Stuck, &f) != nil {
			continue
		}
		var waiting []string
		for _, p := range f.Processes {
			if IsFUSEWait(p.WChan) {
				waiting = append(waiting, fmt.Sprintf("%s (%d)", p.Comm, p.PID))
			}
		}
		for _, m := range f.Mounts {
			since := m.Since
			it := Item{
				Key: "mount:" + n.ID.String() + ":" + m.Path, Kind: KindMount,
				Title: fmt.Sprintf("Mount %s op %s antwoordt niet", m.Path, n.Hostname),
				Href:  "/nodes/detail?id=" + n.ID.String(), Since: &since,
				Lab:   n.ClusterEnv.Valid && n.ClusterEnv.Environment == store.EnvironmentLab,
				Node:  n.ID.String(),
				Mount: &Mount{NodeID: n.ID, Hostname: n.Hostname, Path: m.Path, Unit: m.Unit, Container: m.Container, Waiting: waiting},
			}
			it.Detail = fmt.Sprintf("%s hangt sinds %s", m.FSType, since.Local().Format("02/01 15:04"))
			if len(waiting) > 0 {
				it.Detail += fmt.Sprintf("; %d processen wachten erop: %s", len(waiting), strings.Join(first(waiting, 5), ", "))
			}
			switch {
			case m.Unit != "":
				it.Detail += "; dienst " + m.Unit
			case m.Container != "":
				it.Detail += "; container " + m.Container
			}
			out = append(out, it)
		}
	}
	muted, err := q.ListServiceDownMutes(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Muted = slices.Contains(muted, out[i].Key)
	}
	return out, nil
}

// IsFUSEWait: het proces wacht op een FUSE-daemon.
func IsFUSEWait(wchan string) bool {
	return wchan == "request_wait_answer" || strings.HasPrefix(wchan, "fuse_")
}

func first(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(slices.Clone(list[:n]), fmt.Sprintf("en nog %d", len(list)-n))
}
