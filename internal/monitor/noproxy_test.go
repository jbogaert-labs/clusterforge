package monitor

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// Without a proxy a device is not checked. Its items say so, instead of
// keeping their last value as if all is well.
func TestItemsWithoutProxy(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	ns, err := server.NewServer(&server.Options{Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go ns.Start()
	defer ns.Shutdown()
	if !ns.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats")
	}
	nc, err := nats.Connect(ns.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	s.SetConn(nc)

	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "tls.cert.days[http://192.0.2.20/]", Type: "simple", ValueType: "float"}); err != nil {
		t.Fatal(err)
	}
	rule, err := s.CreateDiscoveryRule(ctx, admin, tpl.ID, DiscoveryRuleInput{Key: "net.if.discovery", Name: "Interfaces", Type: "snmp", Delay: "1h",
		Params: map[string]any{"snmp_oid": "discovery[{#IFNAME},1.3.6.1.2.1.31.1.1.1.1]"}})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "switch", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.Record(ctx, h.ID, "icmpping", now, "1", "")
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	vals, err := s.LatestValues(ctx, h.ID)
	if err != nil || len(vals) == 0 || vals[0].Error == "" {
		t.Fatalf("item without a proxy: %+v %v", vals, err)
	}

	// A device that was just added has no proxy yet: its interfaces are
	// looked for again within a minute, not after the hour of the rule.
	s.eng.mu.Lock()
	due := s.eng.due[itemRef{h.ID, lldDueKey(rule.ID)}]
	s.eng.mu.Unlock()
	if wait := due.Sub(now); wait > time.Minute {
		t.Errorf("discovery runs again after %s", wait)
	}
}

// The last value of an item a host no longer has goes after a day.
func TestPruneValues(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Ping"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "icmpping", Type: "simple", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "switch", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, k := range []string{"icmpping", "gone", "fresh"} {
		s.Record(ctx, h.ID, k, now, "1", "")
	}
	if _, err := pool.Exec(ctx, `UPDATE mon_item_values SET checked_at = now() - interval '2 days' WHERE key <> 'fresh'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	vals, err := s.LatestValues(ctx, h.ID)
	if err != nil || len(vals) != 2 || vals[0].Key != "fresh" || vals[1].Key != "icmpping" {
		t.Fatalf("values: %+v %v", vals, err)
	}
}

// A new version of a template keeps its triggers: open problems and mutes
// point at them. A trigger that is no longer in the template goes.
func TestTemplateUpdateKeepsTriggers(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "switch", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	var tpl, trigger uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT t.id, r.id FROM mon_templates t JOIN mon_triggers r ON r.template_id = t.id
		WHERE t.name = 'ClusterForge ICMP-ping' AND r.name = 'Niet bereikbaar met ping'`).Scan(&tpl, &trigger); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE mon_templates SET version = '0.1' WHERE id = $1`,
		`UPDATE mon_triggers SET severity = 1 WHERE template_id = $1`,
		`INSERT INTO mon_triggers (template_id, name, expression) VALUES ($1, 'Oud', '1=0')`,
	} {
		if _, err := pool.Exec(ctx, q, tpl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (trigger_id, host_id, name, severity) VALUES ($1, $2, 'Niet bereikbaar met ping', 4)`, trigger, h.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMute(ctx, admin, "test", MuteInput{TriggerID: &trigger, Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	var problems, mutes, old, stale int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM mon_problems WHERE trigger_id = $1), (SELECT count(*) FROM mon_mutes WHERE trigger_id = $1),
		(SELECT count(*) FROM mon_triggers WHERE template_id = $2 AND name = 'Oud'),
		(SELECT count(*) FROM mon_triggers WHERE id = $1 AND severity = 1)`, trigger, tpl).Scan(&problems, &mutes, &old, &stale); err != nil {
		t.Fatal(err)
	}
	if problems != 1 || mutes != 1 || old != 0 || stale != 0 {
		t.Errorf("problems %d, mutes %d, removed trigger %d, not updated %d", problems, mutes, old, stale)
	}
}

// A device that never answered since the server started has no values at
// all, only errors. nodata() counts from the first error.
func TestNoDataWithoutAnyValue(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	h, err := s.CreateHost(ctx, events.Actor{Type: "user", ID: uuid.NewString()}, HostInput{Name: "switch", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	eval := func(src string, at time.Time) (bool, bool) {
		t.Helper()
		e, err := ParseExpression(src)
		if err != nil {
			t.Fatal(err)
		}
		fired, _, known := e.Eval(at, now.Add(-time.Hour), s.historyOf(h.ID), nil)
		return fired, known
	}
	nodata := "nodata(/x/icmpping,5m)=1"
	if _, known := eval(nodata, now); known {
		t.Error("an item that was never read is known")
	}
	s.Record(ctx, h.ID, "icmpping", now, "", "geen antwoord")
	s.Record(ctx, h.ID, "icmpping", now.Add(3*time.Minute), "", "geen antwoord")
	if _, known := eval(nodata, now.Add(4*time.Minute)); known {
		t.Error("known before the period is over")
	}
	if fired, _ := eval(nodata, now.Add(6*time.Minute)); !fired {
		t.Error("no alarm for a device that never answered")
	}
	for _, src := range []string{"last(/x/icmpping)=0", "count(/x/icmpping,5m)=0", "sum(last_foreach(/x/icmpping))=0"} {
		if _, known := eval(src, now.Add(6*time.Minute)); known {
			t.Errorf("%s is known without a value", src)
		}
	}
	s.recordNA(ctx, h.ID, "icmpping", now, "niet van toepassing")
	if _, known := eval(nodata, now.Add(6*time.Minute)); known {
		t.Error("alarm for an item that does not apply")
	}
	s.Record(ctx, h.ID, "icmpping", now.Add(6*time.Minute), "1", "")
	if fired, known := eval(nodata, now.Add(6*time.Minute)); fired || !known {
		t.Errorf("after an answer: %v %v", fired, known)
	}
}
