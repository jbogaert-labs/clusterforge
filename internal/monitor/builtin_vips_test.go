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
	// Every node has both VIPs in its keepalived configuration; only the
	// MASTER of a VIP has its address on an interface.
	ka := &protocol.Keepalived{Active: "active", VIPs: []string{"192.0.2.154/24", "192.0.2.155/24"}}
	on := func(addrs ...string) []protocol.Interface {
		return []protocol.Interface{{Name: "eth0", Up: true, Addresses: append([]string{"192.0.2.10/24"}, addrs...)}}
	}
	server := func(status string) *protocol.Docker {
		return &protocol.Docker{Projects: []protocol.ComposeProject{{Name: "cf-clusterforge", Status: status}}}
	}
	facts := map[uuid.UUID]*protocol.Facts{
		n1: {Keepalived: ka, Interfaces: on("192.0.2.154/32"), Docker: server("running(1)")},
		n2: {Keepalived: ka, Interfaces: on(), Docker: server("exited(1)")},
		n3: {Keepalived: ka, Interfaces: on("192.0.2.155/32"), Docker: server("created(1)")},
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
	check(n1, "cf.vrrp.vips", "1")
	check(n2, "cf.vrrp.vips", "0")
	check(n1, "cf.vip.main", "1")
	check(n2, "cf.vip.main", "0")
	check(n3, "cf.vip.main", "0") // carries the database VIP, not the main one
	check(n1, "cf.docker.project.standby[cf-clusterforge]", "0")
	check(n2, "cf.docker.project.standby[cf-clusterforge]", "1")
	check(n3, "cf.docker.project.standby[cf-clusterforge]", "1")

	check(n1, "cf.docker.projects.down", "0")
	check(n2, "cf.docker.projects.down", "0")
	check(n2, "cf.docker.projects.down.list", "")
	// Removed with "docker compose down": still a standby there, but not on
	// the active node.
	check(n2, "cf.docker.project.standby[cf-gone]", "1")
	check(n1, "cf.docker.project.standby[cf-gone]", "0")

	// The same VIP on two nodes is a split-brain.
	facts[n2].Interfaces = on("192.0.2.154/32")
	r.factsCache = facts
	check(n1, "cf.vrrp.vip.nodes.max", "2")

	// A partly running project on a standby node still counts as down.
	facts[n2].Docker = server("running(1), exited(1)")
	check(n2, "cf.docker.project.standby[cf-clusterforge]", "0")

	check(n2, "cf.docker.projects.down.list", "cf-clusterforge (running(1), exited(1))")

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

// Every built-in item of a shipped template is a known key, and every
// dependency names a trigger of the same template.
func TestShippedTemplatesConsistent(t *testing.T) {
	byName := map[string]shippedTemplate{}
	for _, st := range shippedTemplates() {
		byName[st.input.Name] = st
	}
	// The triggers of the linked templates count too.
	var linked func(name string, names map[string]bool)
	linked = func(name string, names map[string]bool) {
		st := byName[name]
		for _, tr := range st.triggers {
			names[tr.Name] = true
		}
		for _, l := range st.input.Linked {
			linked(l, names)
		}
	}
	for _, st := range shippedTemplates() {
		names := map[string]bool{}
		for _, l := range st.input.Linked {
			linked(l, names)
		}
		items := append([]ItemInput{}, st.items...)
		triggers := append([]TriggerInput{}, st.triggers...)
		for _, r := range st.rules {
			if r.Type == "builtin" {
				items = append(items, ItemInput{Key: r.Key, Type: "builtin"})
			}
			items = append(items, r.ItemPrototypes...)
			triggers = append(triggers, r.TriggerPrototypes...)
		}
		for _, it := range items {
			name, _ := ParseKey(it.Key)
			if it.Type == "builtin" && builtins[name].fn == nil {
				t.Errorf("%s: unknown built-in key %s", st.input.Name, it.Key)
			}
		}
		for _, tr := range triggers {
			names[tr.Name] = true
		}
		for _, tr := range triggers {
			for _, d := range tr.DependsOn {
				if !names[d] {
					t.Errorf("%s: %s depends on unknown %q", st.input.Name, tr.Name, d)
				}
			}
		}
	}
}
