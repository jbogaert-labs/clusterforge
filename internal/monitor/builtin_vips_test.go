package monitor

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// A ClusterForge HA cluster with the application VIP on one node and the
// database VIP on another is healthy: no split-brain, and the server and
// its Compose project only count on the node with the application VIP.
func TestVIPItems(t *testing.T) {
	cluster := uuid.New()
	n1, n2, n3 := uuid.New(), uuid.New(), uuid.New()
	ka := func(vips ...string) *protocol.Keepalived { return &protocol.Keepalived{Active: "active", VIPs: vips} }
	server := func(status string) *protocol.Docker {
		return &protocol.Docker{Projects: []protocol.ComposeProject{{Name: "cf-clusterforge", Status: status}}}
	}
	facts := map[uuid.UUID]*protocol.Facts{
		n1: {Keepalived: ka("192.0.2.154/24"), Docker: server("running(1)")},
		n2: {Keepalived: ka(), Docker: server("exited(1)")},
		n3: {Keepalived: ka("192.0.2.155/24"), Docker: server("created(1)")},
	}
	r := &builtinRun{s: &Service{}, now: time.Now(), factsCache: facts,
		vipCache: map[uuid.UUID]*clusterVIPs{cluster: {main: "192.0.2.154", nodes: []uuid.UUID{n1, n2, n3}}}}
	host := func(id uuid.UUID) *engHost { return &engHost{nodeID: &id, clusterID: &cluster} }
	check := func(id uuid.UUID, key, want string) {
		t.Helper()
		if got, err := r.value(host(id), key); err != nil || got != want {
			t.Errorf("%s on %s = %q (%v), want %q", key, id, got, err, want)
		}
	}
	for _, id := range []uuid.UUID{n1, n2, n3} {
		check(id, "cf.vrrp.vip.nodes.max", "1")
	}
	check(n1, "cf.vip.main", "1")
	check(n2, "cf.vip.main", "0")
	check(n3, "cf.vip.main", "0") // carries the database VIP, not the main one
	check(n1, "cf.docker.project.standby[cf-clusterforge]", "0")
	check(n2, "cf.docker.project.standby[cf-clusterforge]", "1")
	check(n3, "cf.docker.project.standby[cf-clusterforge]", "1")

	// The same VIP on two nodes is a split-brain.
	facts[n2].Keepalived = ka("192.0.2.154")
	r.factsCache = facts
	check(n1, "cf.vrrp.vip.nodes.max", "2")

	// A partly running project on a standby node still counts as down.
	facts[n2].Docker = server("running(1), exited(1)")
	check(n2, "cf.docker.project.standby[cf-clusterforge]", "0")

	// Outside a cluster nothing is standby.
	solo := uuid.New()
	facts[solo] = &protocol.Facts{Docker: server("exited(1)")}
	if got, _ := r.value(&engHost{nodeID: &solo}, "cf.vip.main"); got != "1" {
		t.Errorf("standalone cf.vip.main = %q", got)
	}
	if got, _ := r.value(&engHost{nodeID: &solo}, "cf.docker.project.standby[cf-clusterforge]"); got != "0" {
		t.Errorf("standalone standby = %q", got)
	}

	// A container reads the sensors of its host: no temperature.
	ct := uuid.New()
	facts[ct] = &protocol.Facts{Virtualization: "lxc"}
	if _, err := r.value(&engHost{nodeID: &ct}, "sensor.temp.max"); err == nil {
		t.Error("sensor.temp.max in an LXC container gave a value")
	}
}

func TestShippedTriggersParse(t *testing.T) {
	for _, st := range shippedTemplates() {
		for _, tr := range st.triggers {
			if _, err := ParseExpression(tr.Expression); err != nil {
				t.Errorf("%s: %s: %v", st.input.Name, tr.Name, err)
			}
		}
		for _, rule := range st.rules {
			for _, tr := range rule.TriggerPrototypes {
				if _, err := ParseExpression(tr.Expression); err != nil {
					t.Errorf("%s: %s: %v", st.input.Name, tr.Name, err)
				}
			}
		}
	}
}
