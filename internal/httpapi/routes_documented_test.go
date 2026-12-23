package httpapi

import (
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"go.yaml.in/yaml/v3"
)

// Backlog 85: de andere richting van #279. Elke route onder /api/v1 staat
// in api/openapi.yaml, of op undocumentedRoutes. Die lijst mag alleen
// korter worden: een nieuwe route hoort in openapi.yaml, zodat een script
// of de typegenerator hem kent.
func TestRoutesAreDocumented(t *testing.T) {
	e := newTestEnv(t)
	mux, ok := e.api.Handler().(*chi.Mux)
	if !ok {
		t.Fatalf("Handler is geen *chi.Mux maar %T", e.api.Handler())
	}
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	param := regexp.MustCompile(`\{[^}]+\}`)
	documented := map[string]bool{}
	for p, ops := range spec.Paths {
		for m := range ops {
			documented[strings.ToUpper(m)+" "+param.ReplaceAllString(p, "{}")] = true
		}
	}
	allowed := map[string]bool{}
	for _, r := range undocumentedRoutes {
		allowed[r] = true
	}
	var missing, stale []string
	seen := map[string]bool{}
	_ = chi.Walk(mux, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		p, ok := strings.CutPrefix(route, "/api/v1")
		if !ok || p == "/*" {
			return nil
		}
		key := method + " " + param.ReplaceAllString(p, "{}")
		seen[key] = true
		if !documented[key] && !allowed[key] {
			missing = append(missing, key)
		}
		return nil
	})
	for _, r := range undocumentedRoutes {
		if documented[r] || !seen[r] {
			stale = append(stale, r)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("routes zonder beschrijving in openapi.yaml (zet ze erin):\n%s", strings.Join(missing, "\n"))
	}
	if len(stale) > 0 {
		t.Errorf("haal weg uit undocumentedRoutes (beschreven of verdwenen):\n%s", strings.Join(stale, "\n"))
	}
	if len(seen) < 100 {
		t.Fatalf("maar %d routes gevonden; loopt chi.Walk nog goed?", len(seen))
	}
}

// undocumentedRoutes: routes die (nog) niet in openapi.yaml staan. Een
// websocket of stream hoort hier; de rest mag naar openapi.yaml verhuizen.
var undocumentedRoutes = []string{
	"GET /metrics",
	"GET /pentest/nodes",
	"POST /pentest/findings",
	// Jonas 1/12: data voor Power BI, met hetzelfde token als /metrics.
	"GET /data",
	"GET /data/{}",
	// ZFS actions for the disk management of media, behind a token with
	// the scope zfs (like the pentest routes).
	"GET /zfs/hosts",
	"GET /zfs/hosts/{}",
	"POST /zfs/hosts/{}/actions",
	// Values for trapper items, behind a token with the scope monitor.send.
	"POST /monitor/sender",
	"GET /monitor/agent/config",
	"POST /monitor/agent/values",
	// The compatible JSON-RPC API; it checks the token (scope monitor.api) itself.
	"POST /monitor/jsonrpc",
	// The read-only OData feed for BI tools (scope monitor.bi).
	"GET /monitor/odata",
	"GET /monitor/odata/",
	"GET /monitor/odata/{}",
	"GET /monitor/odata/{}/{}",
	// The newest file of a scheduled BI export (scope monitor.bi).
	"GET /monitor/bi-files/{}",
	// The LookForge fetch API, behind a token with the scope
	// lookforge.fetch; described in docs/lookforge-fetch.md.
	"GET /lookforge/apps",
	"POST /lookforge/apps/{}/fetch",
	"GET /lookforge/fetches/{}",
	"GET /lookforge/fetches/{}/bundle",
	"DELETE /lookforge/fetches/{}",
}
