package publish

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestCssTargets(t *testing.T) {
	n1 := uuid.New()
	n2 := uuid.New()
	nodes := []nodeRow{
		{ID: n1, Hostname: "npm1", Online: true, Protocol: protocol.PageSince},
		{ID: n2, Hostname: "oud", Online: true, Protocol: protocol.PageSince - 1},
	}
	ov := &Overview{
		Services: []ServiceRow{
			{Key: "npm", Port: 81, Kind: protocol.WebKindHTTP, Web: true, Image: "jc21/nginx-proxy-manager:2.12.3", Nodes: []NodeShort{{ID: n1, Hostname: "npm1"}}},
			{Key: "oud", Port: 80, Kind: protocol.WebKindHTTPS, Web: true, Unit: "cf-grafana.service", Nodes: []NodeShort{{ID: n2, Hostname: "oud"}}},
		},
		Hosts: []HostView{
			{ID: 1, Domains: []string{"Nginx.jbogaert.be"}, Enabled: true, ServiceKey: "npm"},
			{ID: 2, Domains: []string{"grafana.jbogaert.be"}, Enabled: true, ServiceKey: "oud"},
			{ID: 3, Domains: []string{"vault.jbogaert.be"}, Enabled: true, ServiceKey: "npm"},
			{ID: 4, Domains: []string{"uit.jbogaert.be"}, Enabled: false, ServiceKey: "npm"},
			{ID: 5, Domains: []string{"*.jbogaert.be"}, Enabled: true, ServiceKey: "npm"},
			{ID: 6, Domains: []string{"elders.jbogaert.be"}, Enabled: true},
		},
	}
	got := cssTargets(ov, nodes, []string{"vault"}, nil, nil)
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	g := got[0]
	if g.HostID != 1 || g.Domain != "nginx.jbogaert.be" || g.Node != "npm1" || g.Port != 81 || g.HTTPS || g.App != "nginx-proxy-manager" || g.Version != "2.12.3" {
		t.Fatalf("%+v", g)
	}
	if len(cssTargets(ov, nodes, []string{"vault"}, []int{1}, nil)) != 0 {
		t.Fatal("host uit")
	}
	// grafana draait alleen op een node met een te oude agent.
	waiting := cssOldAgents(ov, nodes, []string{"vault"}, nil)
	if len(waiting) != 1 || waiting[0].Domain != "grafana.jbogaert.be" || waiting[0].Node != "oud" || waiting[0].Protocol != protocol.PageSince-1 {
		t.Fatalf("oud: %+v", waiting)
	}
	// Uitgezet of offline: niet melden.
	if o := cssOldAgents(ov, nodes, nil, []int{2}); len(o) != 0 {
		t.Fatalf("uitgezet: %+v", o)
	}
	offline := slices.Clone(nodes)
	offline[1].Online = false
	if o := cssOldAgents(ov, offline, nil, nil); len(o) != 0 {
		t.Fatalf("offline: %+v", o)
	}
	if len(cssTargets(ov, nodes, nil, nil, []int{3})) != 1 {
		t.Fatal("only")
	}
	if a, v := appOf(ServiceRow{Unit: "cf-grafana.service"}); a != "grafana" || v != "" {
		t.Fatalf("%s %s", a, v)
	}
	if a, v := appOf(ServiceRow{Image: "ghcr.io/x/immich-server:v1.120@sha256:abc"}); a != "immich-server" || v != "v1.120" {
		t.Fatalf("%s %s", a, v)
	}

	now := time.Now()
	old := now.Add(-7 * time.Hour)
	recent := now.Add(-time.Hour)
	if !cssDue(g, CssthemaPage{}, false, now) || cssDue(g, CssthemaPage{CheckedAt: &recent, Version: "2.12.3", Node: "npm1"}, true, now) ||
		!cssDue(g, CssthemaPage{CheckedAt: &recent, Version: "2.12.2", Node: "npm1"}, true, now) ||
		!cssDue(g, CssthemaPage{CheckedAt: &old, Version: "2.12.3", Node: "npm1"}, true, now) {
		t.Fatal("due")
	}
	// Een fout: na een half uur opnieuw, niet pas na zes uur.
	short := now.Add(-10 * time.Minute)
	if !cssDue(g, CssthemaPage{CheckedAt: &recent, Version: "2.12.3", Node: "npm1", Status: CSSError}, true, now) ||
		cssDue(g, CssthemaPage{CheckedAt: &short, Version: "2.12.3", Node: "npm1", Status: CSSError}, true, now) {
		t.Fatal("opnieuw na fout")
	}
}

type pageBus struct {
	res   protocol.WebResponse
	calls int
}

func (b *pageBus) Web(_ context.Context, _ uuid.UUID, req protocol.WebRequest) (protocol.WebResponse, error) {
	b.calls++
	if req.Op != protocol.WebOpPage || req.Page.Host != "nginx.jbogaert.be" || req.Page.Port != 81 {
		return protocol.WebResponse{Error: "verkeerd verzoek"}, nil
	}
	return b.res, nil
}

func TestCssthemaSaveAndPush(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	bus := &pageBus{res: protocol.WebResponse{Page: &protocol.PageResult{Status: 200, FinalPath: "/login", Zip: []byte("ZIP"), SHA256: "abc", Sheets: 2}}}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, nil, bus, box)

	if _, err := s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: "http://192.168.114.154"}); err == nil {
		t.Fatal("aan zonder key")
	}
	if _, err := s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: "http://192.168.114.154", APIKey: "geheim"}); err == nil {
		t.Fatal("key zonder ct_")
	}
	var got struct {
		auth, host, app, path string
		zip                   string
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent-snapshots" {
			http.NotFound(w, r)
			return
		}
		calls++
		got.auth = r.Header.Get("Authorization")
		got.host, got.app, got.path = r.FormValue("hostname"), r.FormValue("app"), r.FormValue("path")
		if f, _, err := r.FormFile("file"); err == nil {
			b, _ := io.ReadAll(f)
			got.zip = string(b)
		}
		_, _ = io.WriteString(w, `{"snapshot_id":"s-1","unchanged":false}`)
	}))
	defer srv.Close()
	st, err := s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL + "/api/v1/", APIKey: "ct_12345678_" + strings.Repeat("x", 40), Skip: []string{" Vault "}})
	if err != nil {
		t.Fatal(err)
	}
	if st.URL != srv.URL || !st.HasKey || st.KeyHint != "ct_12345678" || len(st.Skip) != 1 || st.Skip[0] != "vault" || st.KeyBroad {
		t.Fatalf("%+v", st)
	}
	// Een key die ook de diensten mag lezen: melding in Aandacht nodig.
	pushOnly := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/services" {
			_, _ = io.WriteString(w, "[]")
			return
		}
		pushOnly.ServeHTTP(w, r)
	})
	broadKey := "ct_breed000_" + strings.Repeat("y", 40)
	if st, err = s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL, APIKey: broadKey, Skip: []string{"vault"}}); err != nil || !st.KeyBroad {
		t.Fatalf("breed: %+v %v", st, err)
	}
	if ns := s.cssthemaNotices(ctx); len(ns) != 1 || ns[0].ID != "publish-cssthema-broad-key" {
		t.Fatalf("melding: %+v", ns)
	}
	srv.Config.Handler = pushOnly
	if st, err = s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL, APIKey: "ct_12345678_" + strings.Repeat("x", 40), Skip: []string{"vault"}}); err != nil || st.KeyBroad {
		t.Fatalf("smal: %+v %v", st, err)
	}
	// Een host uitzetten; zonder SkipHosts blijft de bewaarde lijst.
	if st, err = s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL, SkipHosts: []int{7, 7, 8}}); err != nil ||
		len(st.SkipHosts) != 2 {
		t.Fatalf("%+v %v", st.SkipHosts, err)
	}
	if st, err = s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL}); err != nil || len(st.SkipHosts) != 2 {
		t.Fatalf("%+v %v", st.SkipHosts, err)
	}
	// Startpad per domein; zonder StartPaths blijft het bewaarde.
	if st, err = s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL, StartPaths: map[string]string{"plex.jbogaert.be": "/web"}}); err != nil ||
		st.StartPaths["plex.jbogaert.be"] != "/web" {
		t.Fatalf("%+v %v", st.StartPaths, err)
	}
	if st, err = s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL}); err != nil || len(st.StartPaths) != 1 {
		t.Fatalf("%+v %v", st.StartPaths, err)
	}
	key, err := s.cssthemaKey(st)
	if err != nil || !strings.HasPrefix(key, "ct_12345678_") {
		t.Fatalf("key %q %v", key, err)
	}

	tg := cssTarget{HostID: 9, Domain: "nginx.jbogaert.be", NodeID: uuid.Nil, Node: "npm1", Port: 81, App: "nginx-proxy-manager", Version: "2.12.3"}
	job := cssJob{t: tg, page: cssthemaStart, path: "/"}
	if st := s.cssthemaOne(ctx, st.URL, key, job, CssthemaPage{}, false, false); st != CSSSent {
		t.Fatalf("stand %q", st)
	}
	if got.auth != "Bearer "+key || got.host != "nginx.jbogaert.be" || got.app != "nginx-proxy-manager" || got.path != "/login" || got.zip != "ZIP" {
		t.Fatalf("%+v", got)
	}
	pages, err := s.cssthemaPages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	k9 := cssKey{9, cssthemaStart}
	p := pages[k9]
	if p.Status != CSSSent || p.SnapshotID != "s-1" || p.sha != "abc" || p.SentAt == nil || p.Path != "/login" || p.FailingSince != nil {
		t.Fatalf("%+v", p)
	}

	// Zelfde controlesom: niets naar cssthema.
	if st := s.cssthemaOne(ctx, st.URL, key, job, p, true, false); st != CSSUnchanged {
		t.Fatalf("stand %q", st)
	}
	if calls != 1 {
		t.Fatalf("calls %d", calls)
	}
	pages, _ = s.cssthemaPages(ctx)
	if pages[k9].Status != CSSUnchanged || pages[k9].SnapshotID != "s-1" {
		t.Fatalf("%+v", pages[k9])
	}

	// Doorverwijzing naar Authentik: overgeslagen, met uitleg.
	bus.res = protocol.WebResponse{Page: &protocol.PageResult{Status: 302, OffHost: "https://auth.jbogaert.be/flows/"}}
	s.cssthemaOne(ctx, st.URL, key, job, pages[k9], true, true)
	pages, _ = s.cssthemaPages(ctx)
	if pages[k9].Status != CSSSkipped || !strings.Contains(pages[k9].Detail, "auth.jbogaert.be") || pages[k9].sha != "abc" {
		t.Fatalf("%+v", pages[k9])
	}

	// Een ingetrokken key: duidelijke fout.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"title":"Ongeldige API-key","detail":"De key bestaat niet."}`)
	})
	bus.res = protocol.WebResponse{Page: &protocol.PageResult{Status: 200, Zip: []byte("ZIP"), SHA256: "def"}}
	s.cssthemaOne(ctx, st.URL, key, job, pages[k9], true, true)
	pages, _ = s.cssthemaPages(ctx)
	if pages[k9].Status != CSSError || !strings.Contains(pages[k9].Detail, "ingetrokken") || pages[k9].FailingSince == nil {
		t.Fatalf("%+v", pages[k9])
	}

	// Begint te falen: één event, ook als de fout blijft.
	var failed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'publish.cssthema_failed' AND subject_id = 'nginx.jbogaert.be'`).Scan(&failed); err != nil || failed != 1 {
		t.Fatalf("failed-events %d %v", failed, err)
	}

	// Te veel pagina's van deze key: uitleg met de wachttijd.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"title":"Te veel pagina's"}`)
	})
	s.cssthemaOne(ctx, st.URL, key, job, pages[k9], true, true)
	pages, _ = s.cssthemaPages(ctx)
	if pages[k9].Status != CSSError || !strings.Contains(pages[k9].Detail, "over 120 s opnieuw") {
		t.Fatalf("%+v", pages[k9])
	}
	// De rest van de ronde wacht die 120 s (SyncCssthema slaat ze over als uitgesteld).
	if wait := s.cssBusyUntil.Load() - s.Now().Unix(); wait < 115 || wait > 120 {
		t.Fatalf("wacht %d s", wait)
	}
	s.cssBusyUntil.Store(0)

	// Weer gelukt: een event dat het hersteld is.
	s.saveCssthemaPage(ctx, tg, CssthemaPage{Path: "/login", Status: CSSSent}, true)
	var back, failedNow int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action = 'publish.cssthema_recovered'), count(*) FILTER (WHERE action = 'publish.cssthema_failed')
		FROM events WHERE subject_id = 'nginx.jbogaert.be'`).Scan(&back, &failedNow); err != nil || back != 1 || failedNow != 1 {
		t.Fatalf("events hersteld %d fout %d %v", back, failedNow, err)
	}

	// Te groot voor cssthema (nginx geeft HTML): uitleg met de grootte.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = io.WriteString(w, "<html><body>413 Request Entity Too Large</body></html>")
	})
	s.cssthemaOne(ctx, st.URL, key, job, pages[k9], true, true)
	pages, _ = s.cssthemaPages(ctx)
	if p := pages[k9]; p.Status != CSSError || !strings.Contains(p.Detail, "te groot") || strings.Contains(p.Detail, "<html>") {
		t.Fatalf("413: %+v", p)
	}

	// Een host die niet meer in NPM staat, verdwijnt uit de stand.
	s.saveCssthemaPage(ctx, cssTarget{HostID: 99, Domain: "weg.jbogaert.be"}, CssthemaPage{Path: "/", Status: CSSSent}, true)
	s.saveCssthemaPage(ctx, tg, CssthemaPage{Page: "oud", Path: "/oud", Status: CSSSent}, true)
	pages, _ = s.cssthemaPages(ctx)
	s.cleanCssthemaPages(ctx, map[int]bool{9: true}, CssthemaSettings{}, pages)
	pages, _ = s.cssthemaPages(ctx)
	if _, ok := pages[cssKey{99, cssthemaStart}]; ok || len(pages) != 1 {
		t.Fatalf("opruimen: %+v", pages)
	}

	// Een extra pagina: eigen rij naast de start, met de naam uit het pad.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.FormValue("page")
		_, _ = io.WriteString(w, `{"snapshot_id":"s-2","unchanged":false}`)
	})
	bus.res = protocol.WebResponse{Page: &protocol.PageResult{Status: 200, FinalPath: "/login", Zip: []byte("ZIP"), SHA256: "ghi"}}
	login := cssJob{t: tg, page: cssPageName("/login"), path: "/login"}
	s.cssthemaOne(ctx, st.URL, key, login, CssthemaPage{}, false, false)
	pages, _ = s.cssthemaPages(ctx)
	if got.path != "login" || pages[cssKey{9, "login"}].Status != CSSSent || len(pages) != 2 {
		t.Fatalf("extra: %q %+v", got.path, pages)
	}
	// Een extra pad dat de app niet heeft: overgeslagen, geen fout.
	bus.res = protocol.WebResponse{Error: "de app gaf http 404 op /beheer", Page: &protocol.PageResult{Status: 404, FinalPath: "/beheer"}}
	if st := s.cssthemaOne(ctx, st.URL, key, cssJob{t: tg, page: "beheer", path: "/beheer"}, CssthemaPage{}, false, false); st != CSSSkipped {
		t.Fatalf("stand %q", st)
	}
	pages, _ = s.cssthemaPages(ctx)
	if p := pages[cssKey{9, "beheer"}]; p.Status != CSSSkipped || !strings.Contains(p.Detail, "http 404") {
		t.Fatalf("404: %+v", p)
	}
}

func TestCssthemaHostPaths(t *testing.T) {
	got, err := cleanHostPaths(map[string][]string{" Grafana.Jbogaert.be ": {"login", "/dashboards"}, "leeg.jbogaert.be": {""}})
	if err != nil || len(got) != 1 || !slices.Equal(got["grafana.jbogaert.be"], []string{"/login", "/dashboards"}) {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := cleanHostPaths(map[string][]string{"grafana": {"/a?b"}}); err == nil {
		t.Fatal("pad met ? aanvaard")
	}
	st := CssthemaSettings{ExtraPaths: []string{"/login"}, HostPaths: got}
	names := func(pages [][2]string) []string {
		var out []string
		for _, pg := range pages {
			out = append(out, pg[0])
		}
		return out
	}
	if n := names(hostPages(st, "GRAFANA.jbogaert.be")); !slices.Equal(n, []string{"start", "login", "dashboards"}) {
		t.Fatalf("grafana: %v", n)
	}
	if n := names(hostPages(st, "npm.jbogaert.be")); !slices.Equal(n, []string{"start", "login"}) {
		t.Fatalf("npm: %v", n)
	}
}

func TestCssthemaStartPaths(t *testing.T) {
	got, err := cleanStartPaths(map[string]string{" Plex.Jbogaert.be ": "web", "weg.jbogaert.be": "/", "leeg.jbogaert.be": ""})
	if err != nil || len(got) != 1 || got["plex.jbogaert.be"] != "/web" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []map[string]string{{"plex": "/web?x=1"}, {"plex": "/../etc"}, {"pl ex": "/web"}} {
		if _, err := cleanStartPaths(bad); err == nil {
			t.Errorf("%v aanvaard", bad)
		}
	}
}

func TestCssthemaExtraPaths(t *testing.T) {
	got, err := cleanExtraPaths([]string{" /login ", "admin/settings", "", "/LOGIN"})
	if err != nil || len(got) != 2 || got[0] != "/login" || got[1] != "/admin/settings" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"/", "/a?b=1", "/a#b", "/../etc", "/a b"} {
		if _, err := cleanExtraPaths([]string{bad}); err == nil {
			t.Errorf("%q aanvaard", bad)
		}
	}
	if _, err := cleanExtraPaths([]string{"/a", "/b", "/c", "/d", "/e", "/f"}); err == nil {
		t.Error("meer dan 5 aanvaard")
	}
	for in, want := range map[string]string{"/login": "login", "/admin/Settings": "admin-settings", "/start": "pagina-start"} {
		if n := cssPageName(in); n != want {
			t.Errorf("%s → %s, wil %s", in, n, want)
		}
	}
	if p := cssPages([]string{"/login"}); len(p) != 2 || p[0][0] != "start" || p[1] != [2]string{"login", "/login"} {
		t.Errorf("%v", p)
	}
}

func TestBroadKeyNotice(t *testing.T) {
	n := broadKeyNotice("ct_12345678")
	if n.Red || !strings.Contains(n.Detail, "ct_12345678") || n.Href != "/publicatie?cssthema=1" {
		t.Fatalf("%+v", n)
	}
}

func TestSlowRoundNotice(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		r    *CssthemaRound
		want bool
	}{
		{"geen ronde", nil, false},
		{"snel", &CssthemaRound{At: now.Add(-time.Hour), Ms: 90_000}, false},
		{"precies tien minuten", &CssthemaRound{At: now.Add(-time.Hour), Ms: 600_000}, false},
		{"traag", &CssthemaRound{At: now.Add(-time.Hour), Ms: 754_000}, true},
		{"traag maar oud", &CssthemaRound{At: now.Add(-25 * time.Hour), Ms: 754_000}, false},
	}
	for _, c := range cases {
		n, ok := slowRoundNotice(c.r, now)
		if ok != c.want {
			t.Errorf("%s: ok=%v, wil %v", c.name, ok, c.want)
		}
		if ok && (n.ID != "publish-cssthema-slow" || !strings.Contains(n.Title, "12 minuten") || n.Red) {
			t.Errorf("%s: %+v", c.name, n)
		}
	}
}

func TestTestCssthema(t *testing.T) {
	status := http.StatusUnprocessableEntity
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/services":
			// Alleen ct_breed mag meer dan aanleveren.
			if r.Header.Get("Authorization") != "Bearer ct_breed" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `[]`)
		case "/api/v1/meta":
			_, _ = io.WriteString(w, `{"name":"cssthema","version":"1.0.0"}`)
		case "/api/v1/agent-snapshots":
			if a := r.Header.Get("Authorization"); a != "Bearer ct_goed" && a != "Bearer ct_breed" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(status)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if got := testCssthema(ctx, srv.URL, "ct_goed"); !got.OK || got.Version != "1.0.0" || got.Broad {
		t.Fatalf("%+v", got)
	}
	if got := testCssthema(ctx, srv.URL, "ct_breed"); !got.OK || !got.Broad || !strings.Contains(got.Detail, "alleen scope snapshots:push") {
		t.Fatalf("breed: %+v", got)
	}
	if got := testCssthema(ctx, srv.URL, "ct_fout"); got.OK || !strings.Contains(got.Detail, "ongeldig") {
		t.Fatalf("%+v", got)
	}
	status = http.StatusForbidden
	if got := testCssthema(ctx, srv.URL, "ct_goed"); got.OK || !strings.Contains(got.Detail, "snapshots:push") {
		t.Fatalf("%+v", got)
	}
	if got := testCssthema(ctx, srv.URL+"/niets", "ct_goed"); got.OK || !strings.Contains(got.Detail, "meta") {
		t.Fatalf("%+v", got)
	}
	if got := testCssthema(ctx, "http://127.0.0.1:1", "ct_goed"); got.OK || !strings.Contains(got.Detail, "niet bereikbaar") {
		t.Fatalf("%+v", got)
	}
}

// TestCssthemaRedirect: stuurt cssthema (of NPM ervoor) door, dan volgt
// ClusterForge niet met de key en zegt het welk adres in de koppeling moet.
func TestCssthemaRedirect(t *testing.T) {
	var leaked atomic.Int32
	elders := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer elders.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elders.URL+r.URL.Path, http.StatusPermanentRedirect)
	}))
	defer srv.Close()
	ctx := context.Background()
	want := "stuurt door naar " + elders.URL + ";"
	if got := testCssthema(ctx, srv.URL, "ct_goed"); got.OK || !strings.Contains(got.Detail, want) {
		t.Fatalf("test: %+v", got)
	}
	tg := cssTarget{Domain: "a.jbogaert.be"}
	_, err := pushCssthema(ctx, srv.URL, "ct_goed", tg, "start", &protocol.PageResult{Zip: []byte("ZIP")})
	if err == nil || !strings.Contains(err.Error(), "http 308: LookForge "+want) {
		t.Fatalf("push: %v", err)
	}
	c := &http.Client{CheckRedirect: noRedirect}
	if keyReadsServices(ctx, c, srv.URL, "ct_goed") {
		t.Fatal("een doorverwijzing telt niet als 'mag de diensten lezen'")
	}
	if n := leaked.Load(); n != 0 {
		t.Fatalf("de key ging %d keer naar de andere host", n)
	}
	// Zonder Location: toch een bruikbare melding.
	bare := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusFound)
	}))
	defer bare.Close()
	if got := testCssthema(ctx, bare.URL, "ct_goed"); !strings.Contains(got.Detail, "zonder nieuw adres") {
		t.Fatalf("zonder Location: %+v", got)
	}
}

func TestCssthemaNotices(t *testing.T) {
	now := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	pages := map[cssKey]CssthemaPage{
		{1, "start"}: {Domain: "a.jbogaert.be", Page: "start", Status: CSSError, FailingSince: ago(2 * time.Hour)},
		{2, "start"}: {Domain: "b.jbogaert.be", Page: "start", Status: CSSSent},
	}
	if n := cssthemaNoticesFor(pages, now); n != nil {
		t.Fatalf("te vroeg: %+v", n)
	}
	pages[cssKey{1, "start"}] = CssthemaPage{Domain: "a.jbogaert.be", Page: "start", Status: CSSError, FailingSince: ago(25 * time.Hour), Detail: "agent op n1: timeout"}
	pages[cssKey{3, "login"}] = CssthemaPage{Domain: "c.jbogaert.be", Page: "login", Status: CSSError, FailingSince: ago(30 * time.Hour)}
	n := cssthemaNoticesFor(pages, now)
	if len(n) != 1 || n[0].Red || n[0].Count != 2 || n[0].Names[0] != "a.jbogaert.be" || n[0].Names[1] != "c.jbogaert.be (login)" {
		t.Fatalf("%+v", n)
	}
	// Both the text of today and the one saved before the rename.
	for _, app := range []string{"LookForge", "cssthema"} {
		pages[cssKey{1, "start"}] = CssthemaPage{Domain: "a.jbogaert.be", Status: CSSError, FailingSince: ago(25 * time.Hour), Detail: app + ": http 401: de API-key is ongeldig"}
		if n := cssthemaNoticesFor(pages, now); len(n) != 1 || !n[0].Red || n[0].ID != "publish-cssthema-refused" {
			t.Fatalf("%s: %+v", app, n)
		}
	}
}

func TestKeyHint(t *testing.T) {
	for in, want := range map[string]string{"ct_ab12cd34_geheim": "ct_ab12cd34", "ct_geheim": "", "x_ab_c": "", "ct__x": ""} {
		if got := keyHint(in); got != want {
			t.Errorf("%s → %q, wil %q", in, got, want)
		}
	}
}

func TestCssDueJobs(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	node := uuid.New()
	plex := cssTarget{HostID: 1, Domain: "Plex.jbogaert.be", NodeID: node}
	npm := cssTarget{HostID: 2, Domain: "npm.jbogaert.be", NodeID: uuid.New(), Version: "2.12.3"}
	st := CssthemaSettings{ExtraPaths: []string{"/login"}, StartPaths: map[string]string{"plex.jbogaert.be": "/web"}}
	recent := now.Add(-time.Minute)
	pages := map[cssKey]CssthemaPage{
		{2, cssthemaStart}: {Status: CSSSent, CheckedAt: &recent, SentAt: &recent, Version: "2.12.3"},
	}
	versions := map[uuid.UUID]protocol.AppStatus{node: {App: "plex", Version: "abc123"}}

	paths := func(jobs []cssJob) []string {
		var out []string
		for _, j := range jobs {
			out = append(out, fmt.Sprintf("%d:%s=%s", j.t.HostID, j.page, j.path))
		}
		return out
	}
	// Startpad per domein (hoofdletters maken niet uit); npm-start is net gedaan.
	got := cssDueJobs([]cssTarget{plex, npm}, versions, pages, st, false, "", now)
	if want := []string{"1:start=/web", "1:login=/login", "2:login=/login"}; !slices.Equal(paths(got), want) {
		t.Fatalf("%v", paths(got))
	}
	// De versie uit de facts als het image er geen geeft.
	if got[0].t.App != "plex" || got[0].t.Version != "abc123" {
		t.Fatalf("%+v", got[0].t)
	}
	// Alleen de start, en met force ook wat net gedaan is.
	got = cssDueJobs([]cssTarget{plex, npm}, versions, pages, st, true, cssthemaStart, now)
	if want := []string{"1:start=/web", "2:start=/"}; !slices.Equal(paths(got), want) {
		t.Fatalf("force: %v", paths(got))
	}
	// Hoogstens cssthemaPerRound per ronde, met force geen grens.
	var many []cssTarget
	for i := range cssthemaPerRound + 5 {
		many = append(many, cssTarget{HostID: 100 + i, Domain: fmt.Sprintf("h%d.jbogaert.be", i)})
	}
	if n := len(cssDueJobs(many, nil, nil, CssthemaSettings{}, false, "", now)); n != cssthemaPerRound {
		t.Fatalf("ronde %d", n)
	}
	if n := len(cssDueJobs(many, nil, nil, CssthemaSettings{}, true, "", now)); n != cssthemaPerRound+5 {
		t.Fatalf("force %d", n)
	}
}

func TestCssthemaLastRound(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, nil, &pageBus{}, box)
	if _, err := s.SaveCssthema(ctx, events.System(), CssthemaInput{URL: "http://192.168.114.154"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.CssthemaOverview(ctx)
	if err != nil || v.LastRound != nil {
		t.Fatalf("nog geen ronde: %+v %v", v, err)
	}
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	s.saveCssthemaRound(ctx, CssthemaRound{At: at, Ms: 3200, Counts: map[string]int{CSSSent: 4, CSSUnchanged: 12}})
	v, err = s.CssthemaOverview(ctx)
	if err != nil || v.LastRound == nil {
		t.Fatalf("%+v %v", v, err)
	}
	if !v.LastRound.At.Equal(at) || v.LastRound.Ms != 3200 || v.LastRound.Counts[CSSSent] != 4 || v.LastRound.Counts[CSSUnchanged] != 12 {
		t.Fatalf("%+v", v.LastRound)
	}
}

func TestCssNext(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	npm := cssTarget{HostID: 2, Domain: "npm.jbogaert.be", Version: "2.12.3"}
	grafana := cssTarget{HostID: 3, Domain: "grafana.jbogaert.be", Version: "11"}
	st := CssthemaSettings{HostPaths: map[string][]string{"grafana.jbogaert.be": {"/login"}}}
	hourAgo, twentyAgo := now.Add(-time.Hour), now.Add(-20*time.Minute)

	// Een nieuwe pagina is meteen aan de beurt.
	pages := map[cssKey]CssthemaPage{
		{2, cssthemaStart}: {Status: CSSSent, CheckedAt: &hourAgo, Version: "2.12.3"},
		{3, cssthemaStart}: {Status: CSSSent, CheckedAt: &hourAgo, Version: "11"},
	}
	n := cssNext([]cssTarget{npm, grafana}, nil, pages, st, now)
	if n.Due != 1 || !slices.Equal(n.Sample, []string{"grafana.jbogaert.be · login"}) || n.At != nil {
		t.Fatalf("%+v", n)
	}
	// Niets aan de beurt: de fout komt na 30 minuten terug, vóór de rest (6 u).
	pages[cssKey{3, "login"}] = CssthemaPage{Status: CSSError, CheckedAt: &twentyAgo, Version: "11"}
	n = cssNext([]cssTarget{npm, grafana}, nil, pages, st, now)
	if n.Due != 0 || n.At == nil || !n.At.Equal(twentyAgo.Add(cssthemaRetry)) {
		t.Fatalf("%+v", n)
	}
}

// syncBus antwoordt voor elke host met dezelfde pagina; veilig bij gelijktijdige oproepen.
type syncBus struct {
	sha   atomic.Value
	calls atomic.Int32
}

func (b *syncBus) Web(_ context.Context, _ uuid.UUID, req protocol.WebRequest) (protocol.WebResponse, error) {
	b.calls.Add(1)
	sha, _ := b.sha.Load().(string)
	return protocol.WebResponse{Page: &protocol.PageResult{Status: 200, FinalPath: req.Page.Path, Zip: []byte("ZIP"), SHA256: sha, Sheets: 1}}, nil
}

// Een hele ronde: hoogstens cssthemaParallel tegelijk naar cssthema, de tellers
// en de bewaarde ronde, en na een 429 de rest van de ronde uitgesteld.
func TestCssthemaRound(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	bus := &syncBus{}
	bus.sha.Store("v1")
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, nil, bus, box)

	var busy atomic.Bool
	var inFlight, maxInFlight atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent-snapshots" {
			http.NotFound(w, r)
			return
		}
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			m := maxInFlight.Load()
			if n <= m || maxInFlight.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		if busy.Load() {
			w.Header().Set("Retry-After", "120")
			http.Error(w, `{"detail":"te veel"}`, http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, `{"snapshot_id":"s","unchanged":false}`)
	}))
	defer srv.Close()
	key := "ct_12345678_" + strings.Repeat("x", 40)
	if _, err := s.SaveCssthema(ctx, events.System(), CssthemaInput{Enabled: true, URL: srv.URL, APIKey: key}); err != nil {
		t.Fatal(err)
	}

	var due []cssJob
	for i := range 10 {
		tg := cssTarget{HostID: 500 + i, Domain: fmt.Sprintf("app%d.jbogaert.be", i), Node: "n", Port: 80, Version: "1"}
		due = append(due, cssJob{t: tg, page: cssthemaStart, path: "/"})
	}
	now := s.Now()
	counts := s.runCssJobs(ctx, srv.URL, key, due, nil, false, now)
	if counts[CSSSent] != 10 || len(counts) != 1 {
		t.Fatalf("ronde 1: %v", counts)
	}
	if m := maxInFlight.Load(); m < 2 || m > cssthemaParallel {
		t.Fatalf("tegelijk: %d", m)
	}
	if r := s.cssthemaLastRound(ctx); r == nil || r.Counts[CSSSent] != 10 || r.At.Sub(now).Abs() > time.Millisecond {
		t.Fatalf("bewaard: %+v", r)
	}

	// cssthema geeft 429: hoogstens de pagina's die al onderweg waren falen,
	// de rest wacht (uitgesteld), en een volgende ronde stuurt niets.
	busy.Store(true)
	bus.sha.Store("v2")
	pages, err := s.cssthemaPages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	counts = s.runCssJobs(ctx, srv.URL, key, due, pages, false, s.Now())
	if counts[CSSError] < 1 || counts[CSSError] > cssthemaParallel || counts[CSSError]+counts[CSSDeferred] != 10 {
		t.Fatalf("ronde 2: %v", counts)
	}
	before := bus.calls.Load()
	counts = s.runCssJobs(ctx, srv.URL, key, due, pages, false, s.Now())
	if counts[CSSDeferred] != 10 || bus.calls.Load() != before {
		t.Fatalf("ronde 3: %v, %d agent-oproepen", counts, bus.calls.Load()-before)
	}
}

// Herkende webdiensten zonder proxy host gaan ook naar cssthema, onder
// <label>.<node> (of <label>.<cluster> op elke node), met een vaste negatieve id.
func TestCssTargetsUnpublished(t *testing.T) {
	n1 := uuid.New()
	nodes := []nodeRow{{ID: n1, Hostname: "Node3", Online: true, Protocol: protocol.PageSince}}
	ov := &Overview{
		Services: []ServiceRow{
			{Key: "pub", Port: 81, Kind: protocol.WebKindHTTP, Web: true, Label: "npm", Nodes: []NodeShort{{ID: n1}}},
			{Key: "zbx", Port: 8080, Kind: protocol.WebKindHTTP, Web: true, Label: "Zabbix", Image: "zabbix/zabbix-web:8.0.0", Nodes: []NodeShort{{ID: n1}}},
			{Key: "vx", Port: 8443, Kind: protocol.WebKindHTTPS, Web: true, Label: "vaultx", OnAll: true, ClusterName: "vault-x", Nodes: []NodeShort{{ID: n1}}},
			{Key: "ssh", Port: 22, Web: false, Label: "ssh", Nodes: []NodeShort{{ID: n1}}},
		},
		Hosts: []HostView{{ID: 1, Domains: []string{"nginx.jbogaert.be"}, Enabled: true, ServiceKey: "pub"}},
	}
	got := cssTargets(ov, nodes, nil, nil, nil)
	domains := map[string]cssTarget{}
	for _, g := range got {
		domains[g.Domain] = g
	}
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	z, ok := domains["zabbix.node3"]
	if !ok || z.HostID >= 0 || z.HostID != cssUnpublishedID("zbx") || z.App != "zabbix-web" || z.Version != "8.0.0" || z.Port != 8080 {
		t.Fatalf("zabbix: %+v", z)
	}
	if v, ok := domains["vaultx.vault-x"]; !ok || !v.HTTPS {
		t.Fatalf("vault-x: %+v", domains)
	}
	// Uitzetten zoals een proxy host, en de skip-woorden gelden ook.
	if n := len(cssTargets(ov, nodes, nil, []int{z.HostID}, nil)); n != 2 {
		t.Fatalf("uit: %d", n)
	}
	if n := len(cssTargets(ov, nodes, []string{"vault"}, nil, nil)); n != 2 {
		t.Fatalf("skip: %d", n)
	}
	if only := cssTargets(ov, nodes, nil, nil, []int{z.HostID}); len(only) != 1 || only[0].Domain != "zabbix.node3" {
		t.Fatalf("only: %+v", only)
	}
	// Ze tellen als levend: hun stand blijft bij het opruimen.
	if alive := cssAlive(ov); !alive[1] || !alive[z.HostID] || alive[cssUnpublishedID("ssh")] {
		t.Fatalf("alive: %v", alive)
	}
}
