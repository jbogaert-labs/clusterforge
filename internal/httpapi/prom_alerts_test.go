package httpapi

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Backlog 194: de voorbeeldalarmen (web/src/lib/promAlerts.ts) gebruiken
// alleen metrieken die /metrics echt schrijft. Een histogram telt ook met
// _count, _sum of _bucket erachter.
func TestPromAlertsUseRealMetrics(t *testing.T) {
	b, err := os.ReadFile("../../web/src/lib/promAlerts.ts")
	if err != nil {
		t.Fatal(err)
	}
	names := promNamesInSource(t)
	// Ook namen die buiten de prom-bestanden als constante staan, zoals
	// het histogram in route_stats.go.
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	constRe := regexp.MustCompile(`const name = "(clusterforge_[a-z0-9_]+)"`)
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range constRe.FindAllStringSubmatch(string(src), -1) {
			names[m[1]] = true
		}
	}
	// Niet de vertaalsleutels (tr("l.promalerts.clusterforge_…")).
	var used []string
	for _, m := range regexp.MustCompile(`(?:^|[^.\w])(clusterforge_[a-z0-9_]+)`).FindAllStringSubmatch(string(b), -1) {
		used = append(used, m[1])
	}
	if len(used) < 20 {
		t.Fatalf("maar %d metrieken in de alarmen; klopt de zoekopdracht nog?", len(used))
	}
	var missing []string
	for _, u := range used {
		base := u
		for _, suf := range []string{"_count", "_sum", "_bucket"} {
			if b := strings.TrimSuffix(u, suf); b != u && names[b] {
				base = b
			}
		}
		if !names[base] {
			missing = append(missing, u)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("voorbeeldalarmen gebruiken metrieken die /metrics niet schrijft:\n%s", strings.Join(missing, "\n"))
	}
}
