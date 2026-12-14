package publish

import (
	"slices"
	"testing"
)

// Cloudflare (13/12): welke namen vóór NPM proxied moeten staan.
func TestDNSNames(t *testing.T) {
	cases := []struct {
		ph   PlannedHost
		want []string
	}{
		{PlannedHost{Domain: "app.jbogaert.be", Body: map[string]any{"domain_names": []string{"App.jbogaert.be", "www.jbogaert.be"}}}, []string{"app.jbogaert.be", "www.jbogaert.be"}},
		{PlannedHost{HostID: 3, Domain: "app.jbogaert.be", Body: map[string]any{"domain_names": []any{"nieuw.jbogaert.be"}}}, []string{"nieuw.jbogaert.be"}},
		// Een wijziging zonder namen (doel, opties) raakt Cloudflare niet.
		{PlannedHost{HostID: 3, Domain: "app.jbogaert.be", Body: map[string]any{"forward_port": 8080}}, nil},
		{PlannedHost{HostID: 3, Domain: "app.jbogaert.be", Delete: true}, nil},
		{PlannedHost{HostID: 3, Domain: "app.jbogaert.be", Disable: true, Body: map[string]any{"domain_names": []string{"app.jbogaert.be"}}}, nil},
		{PlannedHost{Domain: "app.jbogaert.be", Body: map[string]any{"forward_port": 80}}, []string{"app.jbogaert.be"}},
	}
	for i, c := range cases {
		if got := dnsNames(&c.ph); !slices.Equal(got, c.want) {
			t.Errorf("%d: %v, wil %v", i, got, c.want)
		}
	}
}
