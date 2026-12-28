package bootorder

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deps"
)

func TestWhere(t *testing.T) {
	for _, tc := range []struct{ service, group, want string }{
		{"postgresql", "Database", "postgresql in Database"},
		{"nextcloud", "nextcloud", "nextcloud"},
		{"Nextcloud", "nextcloud", "Nextcloud"},
		{"app", "app01", "app in app01"},
	} {
		if got := where(tc.service, tc.group); got != tc.want {
			t.Errorf("where(%q, %q) = %q, want %q", tc.service, tc.group, got, tc.want)
		}
	}
}

// TestEdgesOf: which node waits for which, read from the dependencies.
func TestEdgesOf(t *testing.T) {
	id := func() uuid.UUID { return uuid.New() }
	db := id()
	db1, db2, db3, app1, web1 := id(), id(), id(), id(), id()
	postgresql, exporter, backup, nextcloud, nginx, extern, old := id(), id(), id(), id(), id(), id(), id()
	confirmed := func(from, to uuid.UUID) deps.Dep {
		return deps.Dep{ID: id(), From: from, To: to, State: deps.StateConfirmed}
	}
	suggested, ignored := confirmed(nginx, nextcloud), confirmed(nginx, postgresql)
	suggested.State, ignored.State = deps.StateSuggested, deps.StateIgnored
	g := deps.Build(deps.World{
		Clusters: []deps.Cluster{{ID: db, Name: "Database"}},
		Nodes: []deps.Node{
			{ID: db1, Hostname: "db01", ClusterID: &db, Active: true},
			{ID: db2, Hostname: "db02", ClusterID: &db, Active: true},
			// A node that left the cluster does not run its services.
			{ID: db3, Hostname: "db03", ClusterID: &db},
			{ID: app1, Hostname: "app01", Active: true},
			{ID: web1, Hostname: "web01", Active: true},
		},
		Services: []deps.Svc{
			{ID: postgresql, ClusterID: &db, Name: "postgresql", State: deps.StateConfirmed},
			{ID: exporter, ClusterID: &db, Name: "exporter", State: deps.StateConfirmed},
			{ID: backup, NodeID: &db1, Name: "backup", State: deps.StateConfirmed},
			{ID: nextcloud, NodeID: &app1, Name: "nextcloud", State: deps.StateConfirmed},
			{ID: nginx, NodeID: &web1, Name: "nginx", State: deps.StateConfirmed},
			{ID: extern, Name: "smtp", Address: "mail.example.com", Port: 587, State: deps.StateConfirmed},
			{ID: old, NodeID: &web1, Name: "old", State: deps.StateIgnored},
		},
		Deps: []deps.Dep{
			confirmed(nextcloud, postgresql),
			suggested,
			// Not an edge: set to ignore, within one cluster, a service of
			// the cluster on one of its own nodes, a service outside
			// ClusterForge, and a service that is set to ignore.
			ignored,
			confirmed(exporter, postgresql),
			confirmed(backup, postgresql),
			confirmed(nextcloud, extern),
			confirmed(old, nextcloud),
		},
	})
	type edge struct {
		consumer, provider string
		what               string
	}
	name := map[uuid.UUID]string{db1: "db01", db2: "db02", db3: "db03", app1: "app01", web1: "web01"}
	var got []edge
	for _, e := range EdgesOf(g) {
		got = append(got, edge{name[e.Consumer], name[e.Provider], e.What})
		if e.Consumer == app1 && e.Service != postgresql || e.Consumer == web1 && e.Service != nextcloud {
			t.Errorf("edge %s → %s is for service %s", name[e.Consumer], name[e.Provider], e.Service)
		}
	}
	want := []edge{
		{"app01", "db01", "nextcloud in app01 → postgresql in Database"},
		{"app01", "db02", "nextcloud in app01 → postgresql in Database"},
		{"web01", "app01", "nginx in web01 → nextcloud in app01 (voorgesteld)"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("edges:\n got %v\nwant %v", got, want)
	}
}
