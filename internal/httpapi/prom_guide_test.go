package httpapi

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Backlog 185: elke metriek die /metrics kan schrijven, staat in de
// API-gids (Instellingen → API). De namen komen uit de bron: elke
// m.help("clusterforge_…") en elke m.counts("…") in de prom-bestanden.
// In de gids telt een volledige naam, of een achtervoegsel als _total na
// een volledige naam die er al staat (zoals "_problems_unacked" na
// clusterforge_zabbix_problems).
func TestPromMetricsInGuide(t *testing.T) {
	guide, err := os.ReadFile("../../web/src/app/(app)/instellingen/api/page.tsx")
	if err != nil {
		t.Fatal(err)
	}
	// De teksten van de gids staan sinds de vertaling (14/12) in de
	// vertaalbestanden: de Nederlandse telt mee.
	nl, err := os.ReadFile("../../web/src/locales/nl.json")
	if err != nil {
		t.Fatal(err)
	}
	g := string(guide) + "\n" + string(nl)
	names := promNamesInSource(t)
	var missing []string
	for n := range names {
		if inGuide(g, n) {
			continue
		}
		missing = append(missing, n)
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("niet in de API-gids (web/src/app/(app)/instellingen/api/page.tsx):\n%s", strings.Join(missing, "\n"))
	}
}

// inGuide zegt of de gids de naam noemt: voluit, of als achtervoegsel na
// een kortere naam die er voluit staat.
func inGuide(g, name string) bool {
	if regexp.MustCompile(regexp.QuoteMeta(name) + `\b`).MatchString(g) {
		return true
	}
	parts := strings.Split(strings.TrimPrefix(name, "clusterforge_"), "_")
	for i := len(parts) - 1; i > 0; i-- {
		base := "clusterforge_" + strings.Join(parts[:i], "_")
		suffix := "_" + strings.Join(parts[i:], "_")
		if strings.Contains(g, base) && regexp.MustCompile(regexp.QuoteMeta(suffix)+`\b`).MatchString(g) {
			return true
		}
	}
	return false
}

func TestInGuide(t *testing.T) {
	g := "clusterforge_zabbix_problems{severity} en _problems_unacked; clusterforge_logins_24h"
	for name, want := range map[string]bool{
		"clusterforge_zabbix_problems": true, "clusterforge_zabbix_problems_unacked": true, "clusterforge_logins_24h": true,
		"clusterforge_logins": false, "clusterforge_zabbix_hosts": false, "clusterforge_drift_findings": false, "clusterforge_zabbix_problems_open": false,
	} {
		if got := inGuide(g, name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// promNamesInSource geeft elke metriek die de prom-bestanden schrijven:
// elke m.help("clusterforge_…") en elke m.counts("…").
func promNamesInSource(t *testing.T) map[string]bool {
	t.Helper()
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	helpRe := regexp.MustCompile(`\("(clusterforge_[a-z0-9_]+)", "(?:gauge|counter|histogram)"`)
	countsRe := regexp.MustCompile(`m\.counts\("([a-z0-9_]+)"`)
	names := map[string]bool{}
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), "prom") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range helpRe.FindAllStringSubmatch(string(b), -1) {
			names[m[1]] = true
		}
		for _, m := range countsRe.FindAllStringSubmatch(string(b), -1) {
			names["clusterforge_"+m[1]] = true
		}
	}
	if len(names) < 40 {
		t.Fatalf("maar %d namen gevonden; klopt de zoekopdracht nog?", len(names))
	}
	return names
}
