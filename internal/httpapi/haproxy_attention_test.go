package httpapi

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/haproxymon"
)

func TestHAProxyAttention(t *testing.T) {
	s := &Server{haproxy: haproxymon.NewService(nil, nil, nil)}
	if got := s.haproxyAttention(); got != nil {
		t.Fatalf("leeg: %+v", got)
	}
	id := uuid.New()
	s.haproxy.Store(id, "db-01", []haproxymon.Server{{Backend: "primary", Server: "db-03", Status: "DOWN", Check: "L7TOUT"}})
	got := s.haproxyAttention()
	if len(got) != 1 || got[0].Tone != "amber" || !strings.Contains(got[0].Detail, "db-03 in primary op db-01 (DOWN, L7TOUT)") || got[0].Href != "/nodes/detail?id="+id.String() {
		t.Fatalf("%+v", got)
	}
	s.haproxy.Store(uuid.New(), "db-02", []haproxymon.Server{{Backend: "galera", Server: "db-01", Status: "DOWN", Check: "L4CON", BackendDown: true}})
	if got := s.haproxyAttention(); got[0].Tone != "red" || got[0].Count != 2 {
		t.Fatalf("rood: %+v", got)
	}

	// Webcheck 14/12: één weggevallen server in veel backends is één regel.
	s = &Server{haproxy: haproxymon.NewService(nil, nil, nil)}
	var many []haproxymon.Server
	for _, b := range []string{"app1", "app2", "app3", "app4"} {
		many = append(many, haproxymon.Server{Backend: b, Server: "trippel1", Status: "DOWN", Check: "L4TOUT"})
	}
	s.haproxy.Store(id, "dockerdubbel1", many)
	got = s.haproxyAttention()
	if len(got) != 1 || got[0].Count != 1 || got[0].Tone != "amber" || !strings.Contains(got[0].Detail, "trippel1 in 4 backends op dockerdubbel1 (DOWN, L4TOUT)") {
		t.Fatalf("gegroepeerd: %+v", got)
	}
}

// Backlog 151: HAProxy-problemen in Prometheus.
func TestPromHAProxy(t *testing.T) {
	s := &Server{haproxy: haproxymon.NewService(nil, nil, nil)}
	s.haproxy.Store(uuid.New(), "db-01", []haproxymon.Server{
		{Backend: "primary", Server: "db-03", Status: "DOWN", Check: "L7TOUT"},
		{Backend: "replica", Server: "db-02", Status: "DOWN", BackendDown: true},
		{Backend: "replica", Server: "db-03", Status: "MAINT", BackendDown: true},
	})
	s.haproxy.Store(uuid.New(), "db-02", nil)
	m := &promWriter{}
	s.promHAProxy(m)
	out := m.b.String()
	for _, want := range []string{
		"clusterforge_haproxy_nodes 2",
		`clusterforge_haproxy_server_problem{backend="primary",check="L7TOUT",node="db-01",server="db-03",status="DOWN"} 1`,
		`clusterforge_haproxy_backend_down{backend="replica",node="db-01"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "clusterforge_haproxy_backend_down{") != 1 {
		t.Errorf("backend dubbel:\n%s", out)
	}
}
