package docs

import (
	"strings"
	"testing"
	"time"
)

func TestMonitorRunbooks(t *testing.T) {
	runbook := func(f Fleet) string {
		for _, r := range Render(f, Opts{Loc: time.UTC}) {
			if r.Kind == KindRunbooks {
				return r.Content
			}
		}
		return ""
	}
	f := fleet()
	plain := runbook(f)
	for _, h := range []string{"HAProxy-server staat DOWN", "Authentik-outpost", "syslog loopt achter"} {
		if strings.Contains(plain, h) {
			t.Fatalf("%q in een cluster zonder die dienst", h)
		}
	}
	f.Clusters[0].Services = append(f.Clusters[0].Services, Svc{Name: "haproxy", Unit: "haproxy.service"})
	f.Clusters[0].Files[0].Packages = append(f.Clusters[0].Files[0].Packages, "authentik-outpost")
	f.Clusters[0].Template.Title = "ClusterForge zelf (HA)"
	got := runbook(f)
	for _, w := range []string{"## Een HAProxy-server staat DOWN", "socat stdio /run/haproxy/admin.sock", "web-01 en web-02",
		"## Een Authentik-outpost reageert niet", "## Het doorsturen naar syslog loopt achter", "6514"} {
		if !strings.Contains(got, w) {
			t.Fatalf("%q ontbreekt", w)
		}
	}
}
