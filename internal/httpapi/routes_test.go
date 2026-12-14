package httpapi

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"go.yaml.in/yaml/v3"
)

// Backlog 51: elke route uit api/openapi.yaml en elk vast pad dat de
// webinterface met call() of apiFetch() opvraagt, heeft een route in de
// server. Een tikfout in een pad of een vergeten route faalt hier, niet
// pas als iemand op de knop drukt.

// routeFinder zoekt een methode en pad in de router van de server.
func routeFinder(t *testing.T) func(method, path string) bool {
	e := newTestEnv(t)
	mux, ok := e.api.Handler().(*chi.Mux)
	if !ok {
		t.Fatalf("Handler is geen *chi.Mux maar %T", e.api.Handler())
	}
	find := func(method, path string) bool {
		return mux.Find(chi.NewRouteContext(), method, path) != ""
	}
	// De zoekfunctie zelf: een bestaande route wel, een verzonnen niet.
	if !find("GET", "/api/v1/week-report") || find("GET", "/api/v1/bestaat-niet") || find("DELETE", "/api/v1/week-report") {
		t.Fatal("routeFinder klopt niet")
	}
	return find
}

func TestOpenAPIRoutesHaveHandler(t *testing.T) {
	find := routeFinder(t)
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
	n := 0
	var missing []string
	for p, ops := range spec.Paths {
		for m := range ops {
			method := strings.ToUpper(m)
			switch method {
			case "GET", "POST", "PUT", "PATCH", "DELETE":
			default:
				continue
			}
			n++
			path := "/api/v1" + param.ReplaceAllString(p, "x")
			if !find(method, path) {
				missing = append(missing, method+" "+p)
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("routes uit openapi.yaml zonder handler:\n%s", strings.Join(missing, "\n"))
	}
	if n < 100 {
		t.Fatalf("maar %d operaties gelezen; is openapi.yaml veranderd van vorm?", n)
	}
}

var (
	// call<T>("GET", `/pad/${x}`) of call("POST", "/pad").
	webCall = regexp.MustCompile("(?s)\\bcall\\b[^(;]{0,300}?\\(\\s*\"(GET|POST|PUT|PATCH|DELETE)\",\\s*(`[^`]*`|\"[^\"]*\")")
	// apiFetch(`/api/v1/pad`, { method: "POST" }).
	webFetch = regexp.MustCompile("(?s)\\bapiFetch\\(\\s*(`/api/v1[^`]*`|\"/api/v1[^\"]*\")\\s*(?:,\\s*\\{[^}]*?method:\\s*\"(GET|POST|PUT|PATCH|DELETE)\")?")
)

// webPath maakt van een pad uit de webinterface een pad om op te zoeken:
// ${…} als heel segment wordt "x", ${…} midden in een segment (een
// optioneel stuk zoals ${fresh ? "?fresh=1" : ""}) valt weg, en de query
// gaat eraf. Een pad dat helemaal uit ${…} bestaat, geeft "".
func webPath(lit string) string {
	s := lit[1 : len(lit)-1]
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "${") {
			depth, j := 0, i+1
			for ; j < len(s); j++ {
				if s[j] == '{' {
					depth++
				} else if s[j] == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			whole := strings.HasSuffix(b.String(), "/") && (j+1 >= len(s) || s[j+1] == '/' || s[j+1] == '?')
			if whole {
				b.WriteString("x")
			}
			i = j + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	p := b.String()
	if k := strings.IndexAny(p, "?#"); k >= 0 {
		p = p[:k]
	}
	if p == "" || !strings.HasPrefix(p, "/") {
		return ""
	}
	return p
}

func TestWebPath(t *testing.T) {
	for in, want := range map[string]string{
		"\"/week-report\"":                                      "/week-report",
		"`/nodes/${nodeId}/pentest`":                            "/nodes/x/pentest",
		"`/clusters/${id}/mailrelay${fresh ? \"?f=1\" : \"\"}`": "/clusters/x/mailrelay",
		"`/replacements?cluster=${encodeURIComponent(c)}`":      "/replacements",
		"`${path}`":              "",
		"`/api/v1${path}`":       "/api/v1",
		"`/a/${o.b}/${`c${d}`}`": "/a/x/x",
	} {
		if got := webPath(in); got != want {
			t.Errorf("%s: %q, wil %q", in, got, want)
		}
	}
}

func TestWebCallsHaveRoute(t *testing.T) {
	find := routeFinder(t)
	type use struct{ method, path, file string }
	var uses []use
	err := filepath.WalkDir("../../web/src", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".ts") && !strings.HasSuffix(p, ".tsx") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range webCall.FindAllStringSubmatch(string(b), -1) {
			if path := webPath(m[2]); path != "" {
				uses = append(uses, use{m[1], "/api/v1" + path, p})
			}
		}
		for _, m := range webFetch.FindAllStringSubmatch(string(b), -1) {
			path := webPath(m[1])
			if path == "" || path == "/api/v1" {
				continue
			}
			method := m[2]
			if method == "" {
				method = "GET"
			}
			uses = append(uses, use{method, path, p})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d paden uit de webinterface", len(uses))
	if len(uses) < 50 {
		t.Fatalf("maar %d paden gevonden; zoekt de test nog goed?", len(uses))
	}
	var missing []string
	for _, u := range uses {
		if !find(u.method, u.path) {
			missing = append(missing, u.method+" "+u.path+" ("+strings.TrimPrefix(u.file, "../../")+")")
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("paden uit de webinterface zonder route:\n%s", strings.Join(missing, "\n"))
	}
}

// Backlog 155: de routes van /replacements via de OpenAPI.
func TestReplacementRoutes(t *testing.T) {
	_, c := adminClient(t)
	var out struct {
		Items []any `json:"items"`
	}
	if s := c.do("GET", "/api/v1/replacements", nil, &out); s != 200 || out.Items == nil {
		t.Fatalf("lijst: %d %+v", s, out)
	}
	if s := c.do("GET", "/api/v1/replacements?cluster=geen-uuid", nil, nil); s != 400 {
		t.Fatalf("ongeldig cluster: %d", s)
	}
	if s := c.do("PUT", "/api/v1/replacements/00000000-0000-0000-0000-000000000001", map[string]any{"keep_days": 7}, nil); s != 404 {
		t.Fatalf("onbekend: %d", s)
	}
	if s := c.do("POST", "/api/v1/replacements/geen-uuid/cleanup", map[string]any{"confirm": "x"}, nil); s != 400 {
		t.Fatalf("ongeldig id: %d", s)
	}
}
