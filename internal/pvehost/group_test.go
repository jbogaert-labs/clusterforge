package pvehost

import (
	"testing"

	"github.com/google/uuid"
)

func TestPlanGroup(t *testing.T) {
	a, b, c, app := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	hosts := []Host{
		{NodeID: b, Hostname: "pve-b", PVENode: "b", Online: true},
		{NodeID: a, Hostname: "pve-a", PVENode: "a", Online: true},
		{NodeID: c, Hostname: "pve-c", PVENode: "c"},
	}
	appCluster := GroupCluster{ID: uuid.New(), Slug: "media", Name: "Media", Type: "generic", Template: "media-platform", Nodes: []uuid.UUID{app, c}}

	// No group yet: a new cluster, hosts without a cluster join, a host in
	// an app cluster stays there.
	p := PlanGroup(hosts, []Missing{{PVENode: "d"}}, []GroupCluster{appCluster}, map[uuid.UUID]uuid.UUID{c: appCluster.ID, app: appCluster.ID})
	if !p.Create || p.Convert || p.ClusterID != nil || p.Slug != GroupSlug || !p.Changes {
		t.Fatalf("new group: %+v", p)
	}
	if got := states(p); got != "a:add b:add c:other" {
		t.Errorf("states = %s", got)
	}
	if p.Members[2].OtherCluster != "Media" {
		t.Errorf("other cluster = %q", p.Members[2].OtherCluster)
	}
	if len(p.Missing) != 1 || p.MissingError() == "" {
		t.Errorf("missing = %v", p.Missing)
	}

	// A cluster made by hand with only Proxmox hosts and no template
	// becomes the group (type proxmox).
	hand := GroupCluster{ID: uuid.New(), Slug: "hosts", Name: "Hosts", Type: "generic", Nodes: []uuid.UUID{a}}
	p = PlanGroup(hosts, nil, []GroupCluster{appCluster, hand}, map[uuid.UUID]uuid.UUID{a: hand.ID, c: appCluster.ID})
	if p.Create || !p.Convert || p.ClusterID == nil || *p.ClusterID != hand.ID || p.MissingError() != "" {
		t.Fatalf("hand-made group: %+v", p)
	}
	if got := states(p); got != "a:member b:add c:other" {
		t.Errorf("states = %s", got)
	}

	// A group of type proxmox with every free host in it changes nothing.
	group := GroupCluster{ID: uuid.New(), Slug: "proxmox-hosts", Name: "Proxmox-hosts", Type: GroupType, Nodes: []uuid.UUID{a, b}}
	p = PlanGroup(hosts, nil, []GroupCluster{group, appCluster}, map[uuid.UUID]uuid.UUID{a: group.ID, b: group.ID, c: appCluster.ID})
	if p.Create || p.Convert || p.Changes {
		t.Fatalf("complete group: %+v", p)
	}
}

func states(p GroupPlan) string {
	out := ""
	for i, m := range p.Members {
		if i > 0 {
			out += " "
		}
		out += m.PVENode + ":" + m.State
	}
	return out
}
