package cloudflare

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

type fakeRun struct {
	mu      sync.Mutex
	scripts map[uuid.UUID]string
}

func (f *fakeRun) DoWith(_ context.Context, log noderun.Log, _ noderun.StepState, node uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scripts[node] = spec.Script
	log.Logf("CFRI ok herladen in npm")
	return protocol.RunStatus{State: protocol.RunOK}, nil
}

// fakeCF speelt de API van Cloudflare na met een lijst records.
type fakeCF struct {
	mu      sync.Mutex
	records []Record
	posts   int
	minTLS  string
	// tlsDenied: het token mag de zone-instellingen niet wijzigen.
	tlsDenied bool
}

func (f *fakeCF) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ok := func(res any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": res}) }
	switch {
	case r.URL.Path == "/ips":
		ok(map[string]any{"ipv4_cidrs": FallbackV4[1:], "ipv6_cidrs": FallbackV6})
	case r.URL.Path == "/zones":
		ok([]any{map[string]any{"id": "z1", "name": r.URL.Query().Get("name")}})
	case r.URL.Path == "/zones/z1/dns_records" && r.Method == http.MethodGet:
		out := []Record{}
		for _, x := range f.records {
			if x.Name == r.URL.Query().Get("name") {
				out = append(out, x)
			}
		}
		ok(out)
	case r.URL.Path == "/zones/z1/dns_records" && r.Method == http.MethodPost:
		var x Record
		_ = json.NewDecoder(r.Body).Decode(&x)
		x.ID = uuid.NewString()
		f.records = append(f.records, x)
		f.posts++
		ok(x)
	case r.URL.Path == "/zones/z1/settings/min_tls_version" && r.Method == http.MethodGet:
		if f.minTLS == "" {
			f.minTLS = "1.0"
		}
		ok(map[string]any{"id": "min_tls_version", "value": f.minTLS})
	case r.URL.Path == "/zones/z1/settings/min_tls_version" && r.Method == http.MethodPatch:
		if f.tlsDenied {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Unauthorized to access requested resource"}]}`))
			return
		}
		var x struct{ Value string }
		_ = json.NewDecoder(r.Body).Decode(&x)
		f.minTLS = x.Value
		ok(map[string]any{"id": "min_tls_version", "value": f.minTLS})
	case strings.HasPrefix(r.URL.Path, "/zones/z1/dns_records/") && r.Method == http.MethodPatch:
		id := strings.TrimPrefix(r.URL.Path, "/zones/z1/dns_records/")
		for i := range f.records {
			if f.records[i].ID == id {
				f.records[i].Proxied = true
				ok(f.records[i])
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

func TestService(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	cf := &fakeCF{records: []Record{{ID: "r-oud", Type: "A", Name: "oud.jbogaert.be", Content: "81.1.2.3"}}}
	srv := httptest.NewServer(cf)
	defer srv.Close()
	run := &fakeRun{scripts: map[uuid.UUID]string{}}
	s := NewService(pool, ev, log, box, run)
	s.API, s.HTTP = srv.URL, srv.Client()

	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('npm', 'NPM', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	var nodes []uuid.UUID
	for _, h := range []string{"npm1", "npm2"} {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, lifecycle, cluster_id) VALUES ($1, 'active', $2) RETURNING id`, h, cluster).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, id); err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, id)
	}
	other := uuid.New()
	if _, err := pool.Exec(ctx, `UPDATE publish_settings SET domain = 'jbogaert.be', npm_cluster_id = $1`, cluster); err != nil {
		t.Fatal(err)
	}

	// Zonder token: publiceren stopt met een duidelijke fout.
	if err := s.Ensure(ctx, events.System(), "app.jbogaert.be", t.Logf); err == nil || !strings.Contains(err.Error(), "API-token") {
		t.Errorf("zonder token: %v", err)
	}
	// Buiten de zone: overgeslagen.
	if err := s.Ensure(ctx, events.System(), "app.andere.be", t.Logf); err != nil {
		t.Errorf("buiten de zone: %v", err)
	}
	if _, err := s.SaveSettings(ctx, events.System(), nil, SettingsInput{RealIP: true, Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	// Nieuwe naam: CNAME naar de zone, proxied. Tweede keer: niets nieuws.
	for range 2 {
		if err := s.Ensure(ctx, events.System(), "App.jbogaert.be", t.Logf); err != nil {
			t.Fatal(err)
		}
	}
	if cf.posts != 1 || cf.records[1].Type != "CNAME" || cf.records[1].Content != "jbogaert.be" || !cf.records[1].Proxied {
		t.Fatalf("record: %d %+v", cf.posts, cf.records)
	}
	// Bestaand record zonder oranje wolk: alleen nakijken meldt het.
	if _, err := pool.Exec(ctx, `INSERT INTO publish_hosts (npm_host_id, domain) VALUES (1, 'oud.jbogaert.be'), (2, 'app.jbogaert.be')`); err != nil {
		t.Fatal(err)
	}
	s.Tick(ctx, true)
	ns := s.Notices(ctx)
	if len(ns) != 2 || ns[0].ID != "cloudflare-min-tls" || ns[1].ID != "cloudflare-not-proxied" || ns[1].Names[0] != "oud.jbogaert.be" {
		t.Fatalf("melding: %+v", ns)
	}
	if cf.records[0].Proxied || cf.minTLS != "1.0" {
		t.Fatal("nakijken mag niets veranderen")
	}
	// Herstellen: oranje wolk en minimum TLS 1.2 (webcheck 14/12).
	if n, err := s.CheckRecords(ctx, events.System(), true); err != nil || n != 2 || !cf.records[0].Proxied || cf.minTLS != "1.2" {
		t.Fatalf("proxied zetten: %v %d %+v %s", err, n, cf.records[0], cf.minTLS)
	}
	if ns := s.Notices(ctx); len(ns) != 0 {
		t.Errorf("na herstel: %+v", ns)
	}
	// Een token zonder Zone Settings: Edit: een melding met wat je zelf doet.
	cf.minTLS, cf.tlsDenied = "1.0", true
	if _, err := s.CheckRecords(ctx, events.System(), true); err != nil {
		t.Fatal(err)
	}
	if ns := s.Notices(ctx); len(ns) != 1 || !strings.Contains(strings.Join(ns[0].Names, " "), "Zone Settings: Edit") {
		t.Errorf("token zonder recht: %+v", ns)
	}
	cf.tlsDenied = false
	if _, err := s.CheckRecords(ctx, events.System(), true); err != nil {
		t.Fatal(err)
	}
	if ns := s.Notices(ctx); len(ns) != 0 {
		t.Errorf("na herstel: %+v", ns)
	}
	// real_ip op beide NPM-nodes, met de opgehaalde reeksen.
	v, err := s.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.Ranges.Fallback || len(v.Ranges.V4) != len(FallbackV4)-1 || len(v.RealIP) != 2 || !v.RealIP[0].Current || !v.RealIP[1].Current {
		t.Fatalf("view: %+v", v)
	}
	for _, n := range nodes {
		if !strings.Contains(run.scripts[n], "CONF_B64='") || strings.Contains(run.scripts[n], "CONF_B64=''") {
			t.Errorf("script op %s", n)
		}
	}
	// CrowdSec: de reeksen alleen op de NPM-nodes.
	if wl := s.Whitelist(ctx, nodes[0]); len(wl) != len(v.Ranges.All()) {
		t.Errorf("whitelist NPM: %v", wl)
	}
	if wl := s.Whitelist(ctx, other); wl != nil {
		t.Errorf("whitelist andere node: %v", wl)
	}
	// Plugin uit: de real_ip gaat weg.
	s.Enabled = func() bool { return false }
	run.scripts = map[uuid.UUID]string{}
	s.CleanupIfOff()
	for _, n := range nodes {
		if !strings.Contains(run.scripts[n], "CONF_B64=''") {
			t.Errorf("weghalen op %s: %q", n, run.scripts[n][:40])
		}
	}
	if s.Whitelist(ctx, nodes[0]) != nil {
		t.Error("whitelist met plugin uit")
	}
}

// Without a zone of its own the plugin follows the domain of the publication,
// also after that changes.
func TestZoneFollowsDomain(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"id": "id-" + name, "name": name}}})
	}))
	defer api.Close()
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, box, nil)
	s.API, s.HTTP = api.URL, api.Client()
	s.Enabled = func() bool { return false }
	if _, err := s.SaveSettings(ctx, events.System(), nil, SettingsInput{Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []string{"example.com", "example.net"} {
		if _, err := pool.Exec(ctx, `UPDATE publish_settings SET domain = $1`, zone); err != nil {
			t.Fatal(err)
		}
		st, err := s.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, id, err := s.client(ctx, st); err != nil || id != "id-"+zone {
			t.Errorf("domain %s: ID %s %v", zone, id, err)
		}
	}
}
