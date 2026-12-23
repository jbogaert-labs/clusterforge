package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

type hook struct {
	mu  sync.Mutex
	got []map[string]any
}

func (h *hook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	h.mu.Lock()
	h.got = append(h.got, m)
	h.mu.Unlock()
}

func (h *hook) take() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.got
	h.got = nil
	return out
}

// TestNotify: na een start komt het oude logboek niet; daarna geeft een
// incident op prod een melding, lab en lage ernst niet, een mislukte taak
// wel; stille uren laten alleen kritiek door; certificaten één keer per dag.
func TestNotify(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &hook{}
	srv := httptest.NewServer(h)
	defer srv.Close()

	clock := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, srv.Client()
	s.Now = func() time.Time { return clock }
	var certCalls int
	s.Certs = func(context.Context) ([]CertAlert, error) {
		certCalls++
		return []CertAlert{{Name: "web.example.be", Where: "web-01", Days: -1}, {Name: "npm", Where: "npm-01", Days: 3}}, nil
	}

	write := func(action string, cluster *uuid.UUID, p map[string]any) {
		t.Helper()
		if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "incident", SubjectID: uuid.NewString(), ClusterID: cluster, Action: action, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	write("job.failed", nil, map[string]any{"name": "oud"})
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Update(ctx, events.System(), nil, Rules{Incidents: "elk"}, nil, nil); err == nil {
		t.Fatal("ongeldige drempel aanvaard")
	}
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "webhook", URL: "ftp://x"}}, nil); err == nil {
		t.Fatal("ongeldig adres aanvaard")
	}
	rules := DefaultRules
	rules.Link = "https://cf.example.be/"
	st, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", Name: "test", URL: srv.URL, Token: "geheim"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Channels) != 1 || strings.Contains(st.Channels[0].Target, "geheim") || st.Rules.Link != "https://cf.example.be" {
		t.Fatalf("instellingen: %+v", st)
	}
	// Opnieuw bewaren zonder adres houdt het geheim.
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{ID: st.Channels[0].ID, Kind: "webhook", Name: "test"}}, nil); err != nil {
		t.Fatal(err)
	}

	var prod, lab uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'prod') RETURNING id`).Scan(&prod); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('proef', 'Proef', 'generic', 'lab') RETURNING id`).Scan(&lab); err != nil {
		t.Fatal(err)
	}
	write("incident.opened", &prod, map[string]any{"number": 7, "title": "Web ligt plat", "severity": "critical"})
	write("incident.opened", &lab, map[string]any{"number": 8, "title": "Proef ligt plat", "severity": "critical"})
	write("incident.opened", &prod, map[string]any{"number": 9, "title": "Iets kleins", "severity": "low"})
	write("job.failed", &prod, map[string]any{"name": "uitrol"})
	write("cluster.updated", &prod, map[string]any{"name": "Web"})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got := h.take()
	if len(got) != 2 {
		t.Fatalf("meldingen: %d %+v", len(got), got)
	}
	if got[0]["title"] != "Incident #7 (kritiek): Web ligt plat" || got[0]["level"] != "critical" || !strings.HasPrefix(got[0]["link"].(string), "https://cf.example.be/incidenten/detail?id=") {
		t.Errorf("incident: %+v", got[0])
	}
	if got[1]["title"] != "Mislukt: Web" || got[1]["event"] != "job.failed" {
		t.Errorf("mislukt: %+v", got[1])
	}
	// Niets nieuws: niets opnieuw.
	if err := s.Tick(ctx); err != nil || len(h.take()) != 0 {
		t.Fatalf("tweede ronde: %v", err)
	}

	// Stille uren (22-9): alleen kritiek.
	rules.QuietFrom, rules.QuietTo = 22, 9
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{ID: st.Channels[0].ID, Kind: "webhook", Name: "test"}}, nil); err != nil {
		t.Fatal(err)
	}
	write("incident.escalated", &prod, map[string]any{"number": 7, "title": "Web", "severity": "high", "from": "low"})
	write("incident.resolved", &prod, map[string]any{"number": 7, "title": "Web", "severity": "critical", "duration_seconds": 60})
	write("incident.opened", &prod, map[string]any{"number": 10, "title": "DB weg", "severity": "critical"})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 1 || got[0]["title"] != "Incident #10 (kritiek): DB weg" {
		t.Fatalf("stille uren: %+v", got)
	}
	if certCalls != 0 {
		t.Fatal("certificaten voor 9 uur gestuurd")
	}

	// Om 9 uur: de certificaten, één keer per dag.
	clock = clock.Add(90 * time.Minute)
	for range 2 {
		if err := s.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	got = h.take()
	if len(got) != 1 || got[0]["title"] != "2 certificaten verlopen binnen een week" || got[0]["level"] != "critical" ||
		!strings.Contains(got[0]["message"].(string), "web.example.be op web-01: verlopen") || certCalls != 1 {
		t.Fatalf("certificaten: %d %+v", certCalls, got)
	}

	// Test stuurt naar elk kanaal.
	res, err := s.Test(ctx, "")
	if err != nil || len(res) != 1 || res["test"] != "" || len(h.take()) != 1 {
		t.Fatalf("test: %v %v", res, err)
	}
	// Backlog 78: één kanaal, of een fout bij een onbekend kanaal.
	st, _ = s.Settings(ctx)
	if res, err := s.Test(ctx, st.Channels[0].ID); err != nil || len(res) != 1 || len(h.take()) != 1 {
		t.Fatalf("één kanaal: %v %v", res, err)
	}
	if _, err := s.Test(ctx, "bestaat-niet"); err == nil || len(h.take()) != 0 {
		t.Fatalf("onbekend kanaal: %v", err)
	}
	// Backlog 92: de laatste aflevering staat bij het kanaal.
	st, _ = s.Settings(ctx)
	if l, ok := st.Status[st.Channels[0].ID]; !ok || !l.OK || !l.Test || !l.At.Equal(clock) {
		t.Fatalf("status: %+v", st.Status)
	}
	if st.Status[st.Channels[0].ID].Fails != 0 {
		t.Fatalf("fails na gelukt: %+v", st.Status)
	}
}

func TestSendNtfy(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	err := Send(context.Background(), srv.Client(), "ntfy", Secret{URL: srv.URL + "/mijn-topic", Token: "tk"},
		Message{Title: "T", Body: "B", Level: "critical", Tags: []string{"x"}, Link: "https://cf/x"})
	if err != nil || got["topic"] != "mijn-topic" || got["priority"] != float64(5) || got["click"] != "https://cf/x" || auth != "Bearer tk" {
		t.Fatalf("ntfy: %v %+v %s", err, got, auth)
	}
	if Target("ntfy", "https://ntfy.sh/geheimtopic") != "ntfy.sh/geh…" {
		t.Errorf("target: %s", Target("ntfy", "https://ntfy.sh/geheimtopic"))
	}
}

// TestNotifyDown: wat plat ligt, geeft één kritieke melding, ook in de
// stille uren; opnieuw kijken geeft niets; voorbij geeft "werkt weer";
// lab alleen met de regel Lab.
func TestNotifyDown(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &hook{}
	srv := httptest.NewServer(h)
	defer srv.Close()
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, srv.Client()
	s.Now = func() time.Time { return time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC) }
	down := []DownAlert{{Key: "cluster:1", Title: "Cluster Media ligt plat", Path: "/clusters"}, {Key: "cluster:2", Title: "Proef", Lab: true}}
	s.Down = func(context.Context) ([]DownAlert, error) { return down, nil }
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	rules := DefaultRules
	rules.QuietFrom, rules.QuietTo = 22, 7
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", Name: "test", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got := h.take()
	if len(got) != 1 || !strings.Contains(got[0]["title"].(string), "Dienst plat: Cluster Media ligt plat") {
		t.Fatalf("melding: %+v", got)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 0 {
		t.Fatalf("tweede keer: %+v", got)
	}
	// Voorbij, buiten de stille uren: "werkt weer".
	s.Now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	down = down[1:]
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 1 || got[0]["title"] != "Werkt weer" {
		t.Fatalf("voorbij: %+v", got)
	}
}

// TestAutoStoppedMessage: een gestopte automatische actie geeft één
// duidelijke melding (testronde 30/11, punt 2).
func TestAutoStoppedMessage(t *testing.T) {
	s := &Service{}
	m, ok := s.message(context.Background(), Rules{Failures: true, Link: "https://cf"}, audit.Entry{Action: "auto.stopped",
		Payload: map[string]any{"label": "Firewall toepassen", "name": "pikaosz4", "reason": "3 keer op rij mislukt"}}, nil)
	if !ok || m.Title != "Automatisch gestopt: Firewall toepassen op pikaosz4" || !strings.HasPrefix(m.Body, "3 keer op rij mislukt.") || m.Link != "https://cf/" {
		t.Fatalf("%v %+v", ok, m)
	}
	if !slices.Contains(FailureActions, "auto.stopped") {
		t.Fatal("auto.stopped ontbreekt in FailureActions")
	}
}

// TestGameModeReminder: de herinnering van de spelmodus (testronde 30/11,
// punt 13).
func TestGameModeReminder(t *testing.T) {
	s := &Service{}
	m, ok := s.message(context.Background(), Rules{Failures: true, Link: "https://cf"}, audit.Entry{Action: "game_mode.reminder",
		Payload: map[string]any{"host": "I9", "vmids": "101, 102"}}, nil)
	if !ok || m.Title != "Spelmodus op I9 loopt nog" || !strings.Contains(m.Body, "101, 102 staan nog uit") || m.Link != "https://cf/proxmox/spelmodus" {
		t.Fatalf("%v %+v", ok, m)
	}
	if !slices.Contains(FailureActions, "game_mode.reminder") {
		t.Fatal("game_mode.reminder ontbreekt in FailureActions")
	}
}

// TestZabbixMessage: Zabbix-problemen vanaf de gekozen ernst, opgelost
// alleen met Resolved; uit met 0.
func TestZabbixMessage(t *testing.T) {
	s := &Service{}
	started := audit.Entry{Action: "zabbix.problem_started", Payload: map[string]any{
		"eventid": "9", "name": "Disk full", "host": "db1", "severity": float64(4), "severity_label": "hoog"}}
	resolved := audit.Entry{Action: "zabbix.problem_resolved", Payload: map[string]any{
		"eventid": "9", "name": "Disk full", "host": "db1", "severity": float64(4), "duration_s": float64(3720)}}
	r := Rules{ZabbixFrom: 4, Resolved: true, Link: "https://cf"}
	m, ok := s.message(context.Background(), r, started, map[string]string{})
	if !ok || m.Title != "Zabbix (hoog): Disk full" || m.Level != "warning" || m.Link != "https://cf/zabbix/problemen" {
		t.Fatalf("begonnen: %v %+v", ok, m)
	}
	m, ok = s.message(context.Background(), r, resolved, map[string]string{})
	if !ok || m.Title != "Zabbix opgelost: Disk full" || m.Body != "Op db1, na 1 u 2 min." || m.Level != "info" {
		t.Fatalf("opgelost: %v %+v", ok, m)
	}
	if _, ok := s.message(context.Background(), Rules{ZabbixFrom: 5}, started, map[string]string{}); ok {
		t.Fatal("onder de drempel")
	}
	if _, ok := s.message(context.Background(), Rules{ZabbixFrom: 4}, resolved, map[string]string{}); ok {
		t.Fatal("opgelost zonder Resolved")
	}
	if _, ok := s.message(context.Background(), Rules{}, started, map[string]string{}); ok {
		t.Fatal("uit")
	}
}

func TestEscalatedMessage(t *testing.T) {
	s := &Service{}
	m, ok := s.message(context.Background(), Rules{Link: "https://cf"}, audit.Entry{Action: "zabbix.problem_escalated", Payload: map[string]any{
		"eventid": "9", "name": "Disk full", "host": "db1", "by": "morgan", "note": "kan iemand kijken?"}}, map[string]string{})
	if !ok || m.Title != "Geëscaleerd: Disk full" || m.Level != "critical" || m.Body != "morgan vraagt hulp bij dit Zabbix-probleem op db1. kan iemand kijken?" {
		t.Fatalf("%v %+v", ok, m)
	}
}

// TestChannelMinLevel (backlog 18): een kanaal dat alleen kritiek wil,
// krijgt geen waarschuwingen, wel Dienst plat en Werkt weer.
func TestChannelMinLevel(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	all, gsm := &hook{}, &hook{}
	srvAll, srvGsm := httptest.NewServer(all), httptest.NewServer(gsm)
	defer srvAll.Close()
	defer srvGsm.Close()
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, http.DefaultClient
	var down []DownAlert
	s.Down = func(context.Context) ([]DownAlert, error) { return down, nil }
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "webhook", URL: srvAll.URL, MinLevel: "zomaar"}}, nil); err == nil {
		t.Fatal("onbekend niveau aanvaard")
	}
	st, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{
		{Kind: "webhook", Name: "discord", URL: srvAll.URL, MinLevel: "all"},
		{Kind: "webhook", Name: "gsm", URL: srvGsm.URL, MinLevel: "critical"},
	}, nil)
	if err != nil || st.Channels[0].MinLevel != "" || st.Channels[1].MinLevel != "critical" {
		t.Fatalf("bewaren: %v %+v", err, st.Channels)
	}
	// Backlog 76: de keuze voor overzicht en herinneringen wordt bewaard.
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "webhook", URL: srvAll.URL, Digests: "soms"}}, nil); err == nil {
		t.Fatal("onbekende keuze aanvaard")
	}
	st, err = s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{
		{Kind: "webhook", Name: "discord", URL: srvAll.URL, MinLevel: "all", Digests: "never", Reminders: "auto"},
		{Kind: "webhook", Name: "gsm", URL: srvGsm.URL, MinLevel: "critical", Digests: "always"},
	}, nil)
	if err != nil || st.Channels[0].Digests != "never" || st.Channels[0].Reminders != "" || st.Channels[1].Digests != "always" {
		t.Fatalf("bewaren met keuze: %v %+v", err, st.Channels)
	}
	if got, err := s.Settings(ctx); err != nil || got.Channels[1].Digests != "always" {
		t.Fatalf("teruglezen: %v %+v", err, got.Channels)
	}
	// Een waarschuwing (SSD-slijtage) en een kritieke (SMART-fout).
	_ = ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: "n1", Action: "disk.wear_high",
		Payload: map[string]any{"host": "db1", "disk": "/dev/sda", "used": 72, "level": 70}})
	_ = ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: "n1", Action: "disk.smart_failed",
		Payload: map[string]any{"host": "db1", "disk": "/dev/sdb", "health": "FAILED"}})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if a, g := all.take(), gsm.take(); len(a) != 2 || len(g) != 1 {
		t.Fatalf("alles %d, gsm %d (verwacht 2 en 1)", len(a), len(g))
	}
	// Dienst plat (kritiek) naar beide; Werkt weer (info) ook naar beide.
	down = []DownAlert{{Key: "cluster:1", Title: "Cluster Media ligt plat"}}
	_ = s.Tick(ctx)
	if a, g := all.take(), gsm.take(); len(a) != 1 || len(g) != 1 {
		t.Fatalf("plat: alles %d, gsm %d", len(a), len(g))
	}
	down = nil
	_ = s.Tick(ctx)
	if a, g := all.take(), gsm.take(); len(a) != 1 || len(g) != 1 || g[0]["title"] != "Werkt weer" {
		t.Fatalf("werkt weer: alles %+v, gsm %+v", a, g)
	}
}

// TestDailyDigest (backlog 19): één dagoverzicht per dag vanaf 8 uur, alleen
// als de regel aan staat.
func TestDailyDigest(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &hook{}
	srv := httptest.NewServer(h)
	defer srv.Close()
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, srv.Client()
	at := time.Date(2026, 12, 1, 7, 30, 0, 0, time.UTC)
	s.Now = func() time.Time { return at }
	calls := 0
	s.SetDaily(func(context.Context) (Daily, error) {
		calls++
		return Daily{Down: []string{"Cluster Media ligt plat"}, WentDown: 2, FailedJobs: 1, Incidents: 1,
			Attention: []string{"a", "b"}, AttentionTotal: 7}, nil
	})
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	rules := DefaultRules
	rules.Link = "https://cf"
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	// Uit: niets, ook na 8 uur.
	at = at.Add(time.Hour)
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 0 || calls != 0 {
		t.Fatalf("uit: %+v", got)
	}
	rules.Daily = true
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	at = time.Date(2026, 12, 2, 7, 59, 0, 0, time.UTC)
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 0 {
		t.Fatalf("voor 8 uur: %+v", got)
	}
	at = at.Add(2 * time.Minute)
	_ = s.Tick(ctx)
	got := h.take()
	if len(got) != 1 || got[0]["title"] != "Dagoverzicht ClusterForge" {
		t.Fatalf("om 8 uur: %+v", got)
	}
	body, _ := got[0]["body"].(string)
	if body == "" {
		body, _ = got[0]["message"].(string)
	}
	for _, want := range []string{"Nu plat (1): Cluster Media ligt plat", "2 keer een cluster plat, 1 mislukte taak", "1 incident staat open.", "Wat moet ik doen (7):", "- a", "… en nog 5"} {
		if !strings.Contains(body, want) {
			t.Fatalf("tekst mist %q:\n%s", want, body)
		}
	}
	at = at.Add(3 * time.Hour)
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 0 {
		t.Fatalf("tweede keer dezelfde dag: %+v", got)
	}
	at = at.Add(24 * time.Hour)
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 1 {
		t.Fatalf("volgende dag: %+v", got)
	}
	// Backlog 65: in de stille uren wacht het dagoverzicht tot erna.
	rules.QuietFrom, rules.QuietTo = 6, 10
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	at = time.Date(2026, 12, 4, 8, 30, 0, 0, time.UTC)
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 0 {
		t.Fatalf("stille uren: %+v", got)
	}
	at = time.Date(2026, 12, 4, 10, 1, 0, 0, time.UTC)
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 1 {
		t.Fatalf("na de stille uren: %+v", got)
	}
	if m := dailyText(Daily{}, "", at); m.Title != "Dagoverzicht ClusterForge: alles in orde" {
		t.Fatalf("alles in orde: %+v", m)
	}
}

// Backlog 26: op maandag om 8 uur één melding met de link naar het
// weekrapport; niet op andere dagen en niet twee keer.
func TestWeeklyDigest(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &hook{}
	srv := httptest.NewServer(h)
	defer srv.Close()
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, srv.Client()
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC) // zondag
	s.Now = func() time.Time { return at }
	calls := 0
	s.SetWeekly(func(context.Context, time.Time) (Weekly, error) {
		calls++
		return Weekly{Week: "2026-11-30", Lines: []string{"Uptime: alle 3 clusters zonder uitval."}}, nil
	})
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	rules := DefaultRules
	rules.Link, rules.Weekly = "https://cf", true
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 0 || calls != 0 {
		t.Fatalf("zondag: %+v", got)
	}
	at = time.Date(2026, 12, 7, 7, 59, 0, 0, time.UTC) // maandag
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 0 {
		t.Fatalf("voor 8 uur: %+v", got)
	}
	at = at.Add(2 * time.Minute)
	_ = s.Tick(ctx)
	got := h.take()
	if len(got) != 1 || got[0]["title"] != "Weekrapport ClusterForge: rustige week" {
		t.Fatalf("maandag 8 uur: %+v", got)
	}
	body, _ := got[0]["body"].(string)
	if body == "" {
		body, _ = got[0]["message"].(string)
	}
	if !strings.Contains(body, "Uptime: alle 3 clusters") || !strings.Contains(body, "https://cf/rapporten/week?week=2026-11-30") {
		t.Fatalf("tekst:\n%s", body)
	}
	at = at.Add(3 * time.Hour)
	_ = s.Tick(ctx)
	if got := h.take(); len(got) != 0 || calls != 1 {
		t.Fatalf("tweede keer: %+v (%d)", got, calls)
	}
}

func TestCombineDown(t *testing.T) {
	a := func(context.Context) ([]DownAlert, error) { return []DownAlert{{Key: "cluster:x"}}, nil }
	b := func(context.Context) ([]DownAlert, error) { return []DownAlert{{Key: "ak-outpost:1"}}, nil }
	got, err := CombineDown(a, b)(context.Background())
	if err != nil || len(got) != 2 || got[1].Key != "ak-outpost:1" {
		t.Fatalf("%+v %v", got, err)
	}
	bad := func(context.Context) ([]DownAlert, error) { return nil, errors.New("weg") }
	if _, err := CombineDown(a, bad)(context.Background()); err == nil {
		t.Fatal("fout verwacht")
	}
	if !strings.Contains(resolvedText("ak-outpost:1"), "Authentik-outpost") {
		t.Fatal("tekst")
	}
}

// Backlog 49: de langst openstaande regels in het dagoverzicht.
func TestDailyTextOldest(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	m := dailyText(Daily{AttentionTotal: 2, Attention: []string{"x", "y"},
		Oldest: []DailyOld{{Title: "Back-up van web mislukt", Since: at.Add(-75 * time.Hour)}, {Title: "Schijf vol", Since: at.Add(-25 * time.Hour)}}}, "", at)
	for _, want := range []string{"Staat het langst open:", "- Back-up van web mislukt (sinds 3 dagen)", "- Schijf vol (sinds 1 dag)"} {
		if !strings.Contains(m.Body, want) {
			t.Fatalf("mist %q:\n%s", want, m.Body)
		}
	}
	if strings.Contains(dailyText(Daily{}, "", at).Body, "langst") {
		t.Fatal("zonder oude regels geen kopje")
	}
	// Backlog 111: de kop van de logboekketen.
	if b := dailyText(Daily{ChainHead: "abc123", ChainSeq: 42}, "", at).Body; !strings.Contains(b, "Logboek: kop van de keten na zegel 42 is abc123.") {
		t.Fatalf("keten:\n%s", b)
	}
	if strings.Contains(dailyText(Daily{}, "", at).Body, "keten") {
		t.Fatal("zonder zegels geen keten")
	}
}

// Backlog 50: de tekst van een herinnering.
func TestRemindText(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	m := remindText([]Reminder{{Title: "Cluster Web ligt plat", Since: at.Add(-5 * time.Hour)}}, 4, "https://cf", at)
	if m.Title != "Nog altijd rood na 4 uur" || m.Level != "warning" || !strings.Contains(m.Body, "- Cluster Web ligt plat (al 5 uur rood)") || m.Link != "https://cf/" {
		t.Fatalf("%+v", m)
	}
	if m := remindText([]Reminder{{Title: "a", Since: at.Add(-50 * time.Hour)}, {Title: "b"}}, 2, "", at); m.Title != "2 regels nog altijd rood na 2 uur" || m.Link != "" ||
		!strings.Contains(m.Body, "- a (al 2 dagen rood)\n- b\n") {
		t.Fatalf("%+v", m)
	}
}

// Backlog 56: wat binnen een week vol zit of verloopt.
func TestDailyTextWeek(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	m := dailyText(Daily{Week: []string{"vol: /var op db1 (over 3 dagen)"}}, "", at)
	if !strings.Contains(m.Body, "Binnen een week:\n- vol: /var op db1 (over 3 dagen)") {
		t.Fatalf("%s", m.Body)
	}
}

// Backlog 101: mislukte afleveringen na elkaar tellen; één gelukte zet de
// teller terug op nul.
func TestChannelFails(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	s.Box, s.HTTP = box, srv.Client()
	st, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "webhook", Name: "kapot", URL: srv.URL}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := st.Channels[0].ID
	for range 3 {
		if res, err := s.Test(ctx, id); err != nil || res["kapot"] == "" {
			t.Fatalf("test: %v %v", res, err)
		}
	}
	st, _ = s.Settings(ctx)
	if l := st.Status[id]; l.OK || l.Fails != 3 || l.Error == "" {
		t.Fatalf("na drie fouten: %+v", l)
	}
	fail.Store(false)
	if _, err := s.Test(ctx, id); err != nil {
		t.Fatal(err)
	}
	st, _ = s.Settings(ctx)
	if l := st.Status[id]; !l.OK || l.Fails != 0 {
		t.Fatalf("na gelukt: %+v", l)
	}
}

func TestDailyTextAPI(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	m := dailyText(Daily{API: []string{"geremd: homepage (2 uur)"}}, "", at)
	if !strings.Contains(m.Body, "API:\n- geremd: homepage (2 uur)") {
		t.Fatalf("%s", m.Body)
	}
}

// Backlog 129: een login vanaf een nieuw adres geeft een melding, de
// eerste login niet.
func TestLoginNewIPMessage(t *testing.T) {
	s := &Service{}
	r := Rules{Failures: true, Link: "https://cf"}
	m, ok := s.message(context.Background(), r, audit.Entry{Action: "auth.login_new_ip",
		Payload: map[string]any{"username": "morgan", "ip": "203.0.113.5", "first": false}}, nil)
	if !ok || m.Title != "Login vanaf een nieuw adres: morgan" || !strings.Contains(m.Body, "203.0.113.5") || m.Link != "https://cf/logboek?category=security" {
		t.Fatalf("%v %+v", ok, m)
	}
	if _, ok := s.message(context.Background(), r, audit.Entry{Action: "auth.login_new_ip",
		Payload: map[string]any{"username": "morgan", "ip": "203.0.113.5", "first": true}}, nil); ok {
		t.Fatal("eerste login gaf een melding")
	}
	if !slices.Contains(FailureActions, "auth.login_new_ip") {
		t.Fatal("auth.login_new_ip ontbreekt in FailureActions")
	}
}

// Backlog 166: de nieuwe bevindingen staan in het dagoverzicht.
func TestDailyTextSecurity(t *testing.T) {
	m := dailyText(Daily{Security: []string{"kritiek: Database zonder wachtwoord (db1)"}}, "", time.Now())
	if !strings.Contains(m.Body, "Nieuwe beveiligingsbevindingen:\n- kritiek: Database zonder wachtwoord (db1)") {
		t.Fatalf("%s", m.Body)
	}
}

// Backlog 178: het blok Bewaking in het dagoverzicht.
func TestDailyTextMonitoring(t *testing.T) {
	m := dailyText(Daily{Monitoring: []string{"database db: plat"}}, "", time.Now())
	if !strings.Contains(m.Body, "Bewaking:\n- database db: plat") {
		t.Fatalf("%s", m.Body)
	}
}
