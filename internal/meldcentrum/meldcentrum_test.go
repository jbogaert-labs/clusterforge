package meldcentrum

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/mailrelay"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
)

// ntfyFake is een ntfy-server: hij onthoudt elk bericht en antwoordt op
// /v1/health.
type ntfyFake struct {
	mu      sync.Mutex
	got     []map[string]any
	healthy atomic.Bool
	refuse  atomic.Bool
}

func (f *ntfyFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/health" {
		_, _ = io.WriteString(w, `{"healthy":`+map[bool]string{true: "true", false: "false"}[f.healthy.Load()]+`}`)
		return
	}
	if f.refuse.Load() {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	f.mu.Lock()
	f.got = append(f.got, m)
	f.mu.Unlock()
}

func (f *ntfyFake) take() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.got
	f.got = nil
	return out
}

type relayFake struct{ c mailrelay.Central }

func (r relayFake) CentralNtfy(context.Context) (mailrelay.Central, bool, error) {
	return r.c, true, nil
}

type zabbixFake struct {
	mu   sync.Mutex
	snap *zabbixmon.Snapshot
}

func (z *zabbixFake) Current() (*zabbixmon.Snapshot, zabbixmon.State, bool) {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.snap, zabbixmon.State{}, true
}

func (z *zabbixFake) MessageActions(context.Context) ([]zabbixmon.MessageAction, error) {
	return []zabbixmon.MessageAction{{ID: "3", Name: "Report problems to Admins"}}, nil
}

type mailFake struct {
	mu   sync.Mutex
	got  []string
	fail atomic.Bool
}

func (m *mailFake) send(_ context.Context, addr, from string, to []string, msg []byte) error {
	if m.fail.Load() {
		return io.ErrUnexpectedEOF
	}
	m.mu.Lock()
	m.got = append(m.got, addr+" "+from+" "+strings.Join(to, ",")+"\n"+string(msg))
	m.mu.Unlock()
	return nil
}

func (m *mailFake) take() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.got
	m.got = nil
	return out
}

func TestCentral(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	fake := &ntfyFake{}
	fake.healthy.Store(true)
	srv := httptest.NewServer(fake)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	clock := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	ntf := notify.NewService(pool, ev, log)
	ntf.Box, ntf.HTTP, ntf.Loc, ntf.Now = box, srv.Client(), time.UTC, now

	var media, db uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name) VALUES ('media', 'Media', 'generic', 'prod', 'media-platform') RETURNING id`).Scan(&media); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'Databases', 'generic', 'prod') RETURNING id`).Scan(&db); err != nil {
		t.Fatal(err)
	}
	relayID := uuid.New()
	mails := &mailFake{}
	mc := NewService(pool, ev, log)
	mc.Now, mc.Loc, mc.HTTP, mc.Mail = now, time.UTC, srv.Client(), mails.send
	zbx := &zabbixFake{}
	mc.Relay = relayFake{mailrelay.Central{Cluster: relayID, Name: "Mailrelay", Internal: srv.URL, Host: host, Topic: "clusterforge",
		Sender: "servers@example.be", TestTo: "morgan@example.be", Nodes: []string{"127.0.0.2"}}}
	mc.Zabbix, mc.Notify = zbx, ntf
	on := atomic.Bool{}
	on.Store(true)
	ntf.SetCentral(mc, on.Load)

	if _, err := ntf.Update(ctx, events.System(), nil, notify.DefaultRules, []notify.ChannelInput{{Kind: "ntfy", Name: "ntfy", URL: srv.URL + "/clusterforge", Token: "tk_cf"}}, nil); err != nil {
		t.Fatal(err)
	}
	set := DefaultSettings
	set.Fallback = "infra"
	set.Topics = map[string]string{db.String(): "databases"}
	if _, err := mc.Save(ctx, events.System(), nil, set); err != nil {
		t.Fatal(err)
	}
	bad := set
	bad.Topics = map[string]string{media.String(): "media plat"}
	if _, err := mc.Save(ctx, events.System(), nil, bad); err == nil {
		t.Fatal("topic met spatie aanvaard")
	}

	// 1. Media plat: kanaal media, prioriteit 5, probleem-ID, en mail
	// (media is de app van de meldingen).
	down := []notify.DownAlert{{Key: "cluster:" + media.String(), Title: "Cluster Media ligt plat", Cluster: media.String()}}
	var downMu sync.Mutex
	ntf.Down = func(context.Context) ([]notify.DownAlert, error) {
		downMu.Lock()
		defer downMu.Unlock()
		return down, nil
	}
	if err := ntf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got := fake.take()
	if len(got) != 1 || got[0]["topic"] != "media" || got[0]["priority"] != float64(5) || !strings.HasPrefix(got[0]["sequence_id"].(string), "cf-") {
		t.Fatalf("media plat: %+v", got)
	}
	seq := got[0]["sequence_id"].(string)
	if !strings.Contains(got[0]["message"].(string), "Probleem-ID "+seq) {
		t.Errorf("ID niet in de tekst: %q", got[0]["message"])
	}
	m := mails.take()
	if len(m) != 1 || !strings.HasPrefix(m[0], "127.0.0.1:25 servers@example.be morgan@example.be") || !strings.Contains(m[0], "P5") {
		t.Fatalf("mail media plat: %q", m)
	}

	// Weer op: Opgelost met dezelfde ID, prioriteit 2, ook via mail.
	clock = clock.Add(42 * time.Minute)
	downMu.Lock()
	down = nil
	downMu.Unlock()
	if err := ntf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || got[0]["sequence_id"] != seq || got[0]["priority"] != float64(2) || got[0]["topic"] != "media" ||
		got[0]["title"] != "Opgelost: Dienst plat: Cluster Media ligt plat" || !strings.Contains(got[0]["message"].(string), "Na 42 min") {
		t.Fatalf("opgelost: %+v", got)
	}
	if m := mails.take(); len(m) != 1 || !strings.Contains(m[0], "In-Reply-To: <"+seq+"@clusterforge>") {
		t.Fatalf("mail opgelost: %q", m)
	}

	// 2. Een alarm op het databasecluster (eigen kanaal), twee keer: de
	// herhaling telt alleen. Na Renotify één bijgewerkte melding.
	subject := uuid.NewString()
	write := func(action string, cluster uuid.UUID, p map[string]any) {
		t.Helper()
		if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: subject, ClusterID: &cluster, Action: action, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	crash := map[string]any{"hostname": "db1", "unit": "mariadb.service"}
	write("node.service_crashloop", db, crash)
	if err := ntf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || got[0]["topic"] != "databases" || got[0]["priority"] != float64(4) {
		t.Fatalf("crashlus: %+v", got)
	}
	if len(mails.take()) != 0 {
		t.Error("prioriteit 4 gaat niet via mail")
	}
	clock = clock.Add(time.Minute)
	write("node.service_crashloop", db, crash)
	if err := ntf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("herhaling ging toch: %+v", got)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count FROM notify_problems WHERE event = 'node.service_crashloop'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("telling: %d %v", count, err)
	}
	clock = clock.Add(Renotify - time.Hour)
	write("node.service_crashloop", db, crash)
	if err := ntf.Tick(ctx); err != nil || len(fake.take()) != 0 {
		t.Fatalf("binnen Renotify: %v", err)
	}
	clock = clock.Add(time.Hour)
	write("node.service_crashloop", db, crash)
	if err := ntf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || !strings.HasPrefix(got[0]["message"].(string), "Nog steeds: 4 keer") {
		t.Fatalf("na renotify: %+v", got)
	}
	// Webcheck 14/12: komt het alarm Expire lang niet terug, dan sluit
	// ClusterForge het zelf met een Opgelost onder dezelfde ID.
	clock = clock.Add(Expire + time.Minute)
	if err := mc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || got[0]["topic"] != "databases" || !strings.HasPrefix(got[0]["title"].(string), "Opgelost: ") ||
		!strings.Contains(got[0]["message"].(string), "vanzelf gesloten") {
		t.Fatalf("verlopen: %+v", got)
	}
	if err := mc.Tick(ctx); err != nil || len(fake.take()) != 0 {
		t.Fatalf("verlopen twee keer gesloten: %v", err)
	}

	// 3. Zabbix: wat ClusterForge zelf ziet (agent weg op een CF-node) gaat
	// niet; een UPS zonder agent wel (hoog = 4, kanaal infra); een oud
	// probleem wordt stil bijgehouden; weg uit Zabbix geeft Opgelost.
	node := &zabbixmon.NodeLink{NodeID: uuid.New(), Hostname: "media1", ClusterID: &media}
	zbx.mu.Lock()
	zbx.snap = &zabbixmon.Snapshot{At: clock, Problems: []zabbixmon.Problem{
		{EventID: "11", Name: "Zabbix agent is not available (for 3m)", Severity: 4, Since: clock, Hosts: []zabbixmon.HostRef{{Name: "media1", Node: node}}},
		{EventID: "12", Name: "UPS on battery", Severity: 4, Since: clock, Hosts: []zabbixmon.HostRef{{Name: "ups-kelder"}}},
		{EventID: "13", Name: "High CPU utilization", Severity: 3, Since: clock.Add(-3 * time.Hour), Hosts: []zabbixmon.HostRef{{Name: "media1", Node: node}}},
		{EventID: "14", Name: "Interface eth0: high error rate", Severity: 2, Since: clock, Hosts: []zabbixmon.HostRef{{Name: "sw1"}}},
	}}
	zbx.mu.Unlock()
	if err := mc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || got[0]["title"] != "Zabbix (hoog): UPS on battery" || got[0]["topic"] != "infra" || got[0]["priority"] != float64(4) {
		t.Fatalf("zabbix: %+v", got)
	}
	st, err := mc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Zabbix.Covered != 1 || st.Zabbix.Below != 1 || st.Zabbix.Forwarded != 2 || len(st.ZabbixActions) != 1 {
		t.Fatalf("zabbix-stand: %+v %v", st.Zabbix, st.ZabbixActions)
	}
	// Tweede ronde: niets nieuws.
	if err := mc.Tick(ctx); err != nil || len(fake.take()) != 0 {
		t.Fatalf("tweede ronde: %v", err)
	}
	zbx.mu.Lock()
	zbx.snap = &zabbixmon.Snapshot{At: clock, Problems: nil}
	zbx.mu.Unlock()
	if err := mc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || got[0]["title"] != "Opgelost: Zabbix (hoog): UPS on battery" || got[0]["topic"] != "infra" {
		t.Fatalf("zabbix opgelost (het oude probleem krijgt geen Opgelost): %+v", got)
	}
	// De gewone Zabbix-meldingen vallen weg: anders dubbel.
	if !mc.OwnsZabbix() {
		t.Fatal("OwnsZabbix")
	}

	// 4. ntfy zelf: pas na drie mislukte controles een probleem, via de
	// andere weg (mail); gezond sluit het.
	fake.healthy.Store(false)
	for i := 0; i < NtfyFailsBefore; i++ {
		if err := mc.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	m = mails.take()
	if len(m) != 1 || !strings.Contains(m[0], "ntfy op Mailrelay antwoordt niet") {
		t.Fatalf("ntfy plat via mail: %q", m)
	}
	fake.take()
	fake.healthy.Store(true)
	if err := mc.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if m := mails.take(); len(m) != 1 || !strings.Contains(m[0], "Opgelost") {
		t.Fatalf("ntfy weer op via mail: %q", m)
	}
	fake.take()

	// 5. ntfy weigert een zware melding: dan via mail.
	fake.refuse.Store(true)
	write("backup.db_dump_failed", media, map[string]any{"name": "media"})
	if err := ntf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	m = mails.take()
	if len(m) != 1 || !strings.Contains(m[0], "ntfy weigerde dit bericht") {
		t.Fatalf("vangnet na weigering: %q", m)
	}
	fake.refuse.Store(false)

	// Met de hand sluiten.
	st, _ = mc.Status(ctx)
	var dump string
	for _, p := range st.Open {
		if p.Event == "backup.db_dump_failed" {
			dump = p.ID
		}
	}
	if dump == "" {
		t.Fatalf("dump niet open: %+v", st.Open)
	}
	if err := mc.Resolve(ctx, dump); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || got[0]["sequence_id"] != dump || !strings.HasPrefix(got[0]["title"].(string), "Opgelost: ") {
		t.Fatalf("met de hand: %+v", got)
	}

	// 6. A monitoring problem: every escalation and reminder goes out under
	// the id of the problem, and the end keeps its own title. A test alarm
	// goes every time.
	mon := func(action string, want ...string) string {
		t.Helper()
		clock = clock.Add(5 * time.Minute)
		write(action, db, map[string]any{"problem_id": "p1", "name": "down", "host": "db-1", "severity": 5, "notify": true, "step": 2, "minutes": 5, "by": "morgan"})
		if err := ntf.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		got := fake.take()
		if len(got) != 1 || got[0]["title"] != want[0] || got[0]["topic"] != "databases" {
			t.Fatalf("%s: %+v, want %q", action, got, want[0])
		}
		id, _ := got[0]["sequence_id"].(string)
		return id
	}
	mails.take()
	id := mon("monitor.problem_opened", "db-1: down")
	for _, x := range [][2]string{{"monitor.problem_escalated", "Nog open: db-1: down"}, {"monitor.problem_escalated", "Nog open: db-1: down"},
		{"monitor.problem_acked", "Bevestigd: db-1: down"}, {"monitor.problem_resolved", "Opgelost: db-1: down"}} {
		if got := mon(x[0], x[1]); got != id || id == "" {
			t.Errorf("%s: id %q, want %q", x[0], got, id)
		}
	}
	for range 2 {
		mon("monitor.alert_test", "Testalarm: ClusterForge Monitoring")
	}

	// 6b. A problem that an alert of ClusterForge itself opened and that
	// the monitoring keeps in its list (plugin kernproblemen). The reminder
	// of an alert action and the acknowledgement carry the key of that
	// alert: they go out under its number, no second problem appears, and
	// the message of ClusterForge that it is over closes the one there is.
	one := func(what string) map[string]any {
		t.Helper()
		if err := ntf.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		got := fake.take()
		if len(got) != 1 {
			t.Fatalf("%s: %d messages, want 1: %+v", what, len(got), got)
		}
		return got[0]
	}
	clock = clock.Add(5 * time.Minute)
	etcd := map[string]any{"hostname": "db1", "unit": "etcd.service"}
	write("node.service_failed_long", db, etcd)
	first := one("failed service")
	number, _ := first["sequence_id"].(string)
	key := "unit:" + subject + ":etcd.service"
	about := func(action string, extra map[string]any) map[string]any {
		t.Helper()
		clock = clock.Add(5 * time.Minute)
		p := map[string]any{"problem_id": "p9", "alert_key": key, "name": first["title"], "host": "db1", "severity": 5, "notify": true,
			"step": 1, "minutes": 30, "reminder": true, "by": "morgan"}
		for k, v := range extra {
			p[k] = v
		}
		write(action, db, p)
		got := one(action)
		if got["sequence_id"] != number || number == "" {
			t.Fatalf("%s: number %v, want %q", action, got["sequence_id"], number)
		}
		return got
	}
	if got := about("monitor.problem_escalated", nil); !strings.HasPrefix(got["title"].(string), "Nog open: db1: ") {
		t.Fatalf("reminder: %+v", got)
	}
	if got := about("monitor.problem_acked", nil); !strings.HasPrefix(got["title"].(string), "Bevestigd: db1: ") {
		t.Fatalf("acknowledged: %+v", got)
	}
	clock = clock.Add(5 * time.Minute)
	write("node.service_failed_recovered", db, etcd)
	if got := one("recovered"); got["sequence_id"] != number || !strings.HasPrefix(got["title"].(string), "Opgelost: ") {
		t.Fatalf("recovered: %+v", got)
	}
	var open, mine int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE resolved_at IS NULL), count(*) FILTER (WHERE key = 'monitor:p9') FROM notify_problems WHERE key IN ($1, 'monitor:p9')`, key).Scan(&open, &mine); err != nil || open != 0 || mine != 0 {
		t.Fatalf("after the end: %d open, %d of the monitoring (%v)", open, mine, err)
	}
	// An alarm that nothing ends, closed by hand in the list of the
	// monitoring: that is its end here too.
	clock = clock.Add(5 * time.Minute)
	write("vip.flapping", db, map[string]any{"address": "10.42.0.9", "changes": 6, "minutes": 10})
	first = one("flapping VIP")
	number, _ = first["sequence_id"].(string)
	key = "vip.flapping:" + subject + ":10.42.0.9"
	if got := about("monitor.problem_acked", map[string]any{"closed": true, "message": "kabel vervangen"}); !strings.HasPrefix(got["title"].(string), "Opgelost: ") ||
		!strings.Contains(got["message"].(string), "morgan sloot het probleem op db1 met de hand. kabel vervangen") {
		t.Fatalf("closed by hand: %+v", got)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notify_problems WHERE key = $1 AND resolved_at IS NULL`, key).Scan(&open); err != nil || open != 0 {
		t.Fatalf("closed by hand: %d still open (%v)", open, err)
	}

	// A message whose first try stopped after its problem was recorded goes
	// out again; an ordinary repeat does not.
	half := notify.Message{Event: "monitor.problem_opened", Key: "monitor:p2", Resolvable: true, Title: "db-1: half", Level: "critical", At: clock}
	for _, end := range []bool{false, true} {
		half.Resolve = end
		for i, want := range []int{1, 0, 1} {
			half.Redelivered = i == 2
			if keep, _ := mc.Prepare(ctx, []notify.Message{half}); len(keep) != want {
				t.Errorf("end %v, try %d: %d kept, want %d", end, i, len(keep), want)
			}
		}
	}

	// 7. Plugin uit: zoals voorheen (geen ID, eigen topic, niveau bepaalt).
	on.Store(false)
	write("cluster.database_stuck_alarm", db, map[string]any{"hostname": "db2", "reason": "x"})
	if err := ntf.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = fake.take()
	if len(got) != 1 || got[0]["topic"] != "clusterforge" || got[0]["sequence_id"] != nil || got[0]["priority"] != float64(5) {
		t.Fatalf("plugin uit: %+v", got)
	}
}

func TestPriorityAndCovered(t *testing.T) {
	cases := []struct {
		m    notify.Message
		want int
	}{
		{notify.Message{Event: "service.down", Level: "critical"}, 5},
		{notify.Message{Event: "service.up", Resolve: true}, 2},
		{notify.Message{Event: "backup.db_dump_failed", Level: "warning"}, 4},
		{notify.Message{Event: "disk.wear_high", Level: "warning"}, 3},
		{notify.Message{Event: "incident.opened", Level: "warning", Title: "Incident #3 (hoog): x"}, 4},
		{notify.Message{Event: "incident.opened", Level: "warning", Title: "Incident #3 (laag): x"}, 3},
		{notify.Message{Event: "iets.anders", Level: "info"}, 2},
		{notify.Message{Event: "zabbix.problem_started", Priority: 1}, 1},
	}
	for _, c := range cases {
		if got := Priority(c.m); got != c.want {
			t.Errorf("%s: %d, wil %d", c.m.Event, got, c.want)
		}
	}
	node := &zabbixmon.NodeLink{Hostname: "a"}
	on := func(name string) zabbixmon.Problem {
		return zabbixmon.Problem{Name: name, Hosts: []zabbixmon.HostRef{{Node: node}}}
	}
	for _, n := range []string{"Zabbix agent is not available (for 3m)", "/: Disk space is critically low (used > 90%)", "MySQL: Service is down", "Patroni replication lag high"} {
		if !Covered(on(n)) {
			t.Errorf("%q hoort ClusterForge zelf te melden", n)
		}
	}
	for _, n := range []string{"High CPU utilization", "High memory utilization", "Interface eth0: Link down"} {
		if Covered(on(n)) {
			t.Errorf("%q ziet ClusterForge niet", n)
		}
	}
	if Covered(zabbixmon.Problem{Name: "Zabbix agent is not available", Hosts: []zabbixmon.HostRef{{Name: "switch"}}}) {
		t.Error("een host zonder node is nooit gedekt")
	}
	if a := ProblemID("a"); a != ProblemID("a"+"") || a == ProblemID("b") || len(ProblemID("a")) != 13 {
		t.Error("ProblemID")
	}
}
