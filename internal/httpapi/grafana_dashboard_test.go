package httpapi

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

// Backlog 229: het voorbeelddashboard voor Grafana vraagt alleen tabellen en
// kolommen die /api/v1/data echt heeft.
func TestGrafanaDashboardColumns(t *testing.T) {
	b, err := os.ReadFile("../../docs/grafana-dashboard.json")
	if errors.Is(err, fs.ErrNotExist) {
		// De interne handleiding (met het dashboard) staat niet in de
		// publieke repository; dan valt er niets te controleren.
		t.Skip("docs/grafana-dashboard.json ontbreekt")
	}
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Panels []struct {
			Title   string `json:"title"`
			Targets []struct {
				URL     string `json:"url"`
				Columns []struct {
					Selector string `json:"selector"`
				} `json:"columns"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Panels) < 5 {
		t.Fatalf("maar %d panelen", len(d.Panels))
	}
	for _, p := range d.Panels {
		for _, tg := range p.Targets {
			path, query, _ := strings.Cut(strings.TrimPrefix(tg.URL, "${cf}"), "?")
			name, ok := strings.CutPrefix(path, "/api/v1/data/")
			if !ok {
				t.Errorf("%s: geen /data-URL: %s", p.Title, tg.URL)
				continue
			}
			set, ok := dataSetByName(name)
			if !ok {
				t.Errorf("%s: tabel %q bestaat niet", p.Title, name)
				continue
			}
			// De variabelen van Grafana staan er letterlijk in; die
			// zijn geen geldige query-escapes, dus zelf splitsen.
			var cols []string
			for _, kv := range strings.Split(query, "&") {
				if v, ok := strings.CutPrefix(kv, "columns="); ok {
					cols = strings.Split(v, ",")
				}
				if strings.HasPrefix(kv, "from=") && !set.Timed {
					t.Errorf("%s: %s heeft geen periode", p.Title, name)
				}
			}
			for _, c := range cols {
				if !slices.Contains(set.Columns, c) {
					t.Errorf("%s: kolom %q niet in %s", p.Title, c, name)
				}
			}
			for _, c := range tg.Columns {
				if !slices.Contains(cols, c.Selector) {
					t.Errorf("%s: Infinity-kolom %q wordt niet opgevraagd", p.Title, c.Selector)
				}
			}
			if _, err := url.Parse(strings.ReplaceAll(tg.URL, "${cf}", "http://cf")); err != nil {
				t.Errorf("%s: %v", p.Title, err)
			}
		}
	}
}
