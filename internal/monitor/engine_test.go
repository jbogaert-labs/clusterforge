package monitor

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestEngine feeds values, runs rounds and checks that problems open,
// resolve, respect dependencies, close by hand and write the events the
// notifications use.
func TestEngine(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	sev := func(n int) *int { return &n }

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Web", Macros: []Macro{{Macro: "{$LAT.MAX}", Value: "0.5"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []ItemInput{
		{Key: "icmpping", Type: "simple", ValueType: "unsigned"},
		{Key: "net.tcp.service.perf[https]", Type: "simple"},
	} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, it); err != nil {
			t.Fatal(err)
		}
	}
	down, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "{HOST.NAME} unreachable", Expression: "max(/Web/icmpping,#3)=0", Severity: sev(4)})
	if err != nil {
		t.Fatal(err)
	}
	slow, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "HTTPS slow (> {$LAT.MAX}s)", Expression: "last(/Web/net.tcp.service.perf[https])>{$LAT.MAX}",
		RecoveryExpression: "last(/Web/net.tcp.service.perf[https])<0.2", Severity: sev(2), DependsOn: []string{"{HOST.NAME} unreachable"}})
	if err != nil {
		t.Fatal(err)
	}
	info, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "Answered", Expression: "last(/Web/icmpping)=1", Severity: sev(1), ManualClose: true})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "web-1", Address: "192.0.2.10", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	step := func(d time.Duration, vals map[string]string) {
		now = now.Add(d)
		for k, v := range vals {
			s.Record(ctx, h.ID, k, now, v, "")
		}
		if err := s.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	openNames := func() map[string]Problem {
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			out[p.Name] = p
		}
		return out
	}
	countEvents := func(action string, notify bool) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1 AND (payload->>'notify')::boolean = $2`, action, notify).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Up and fast: only the information trigger, which does not alert.
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "0.1"})
	if p := openNames(); len(p) != 1 || p["Answered"].Severity != 1 {
		t.Fatalf("open: %+v", p)
	}
	if countEvents(EventProblemOpened, false) != 1 || countEvents(EventProblemOpened, true) != 0 {
		t.Fatal("information must not alert")
	}

	// Slow: the macro in the name is filled in, and it alerts.
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "0.9"})
	p := openNames()
	if _, ok := p["HTTPS slow (> 0.5s)"]; !ok {
		t.Fatalf("slow not open: %+v", p)
	}
	if countEvents(EventProblemOpened, true) != 1 {
		t.Fatal("slow must alert")
	}
	// Recovery expression: 0.3 is not slow any more, but not < 0.2 either.
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "0.3"})
	if _, ok := openNames()["HTTPS slow (> 0.5s)"]; !ok {
		t.Fatal("recovered before the recovery expression")
	}
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "0.1"})
	if _, ok := openNames()["HTTPS slow (> 0.5s)"]; ok {
		t.Fatal("not recovered")
	}
	if countEvents(EventProblemResolved, true) != 1 {
		t.Fatal("resolved event")
	}

	// Down three times and slow: unreachable alerts, slow is suppressed by
	// the dependency.
	for i := 0; i < 3; i++ {
		step(time.Minute, map[string]string{"icmpping": "0", "net.tcp.service.perf[https]": "0.1"})
	}
	step(time.Minute, map[string]string{"icmpping": "0", "net.tcp.service.perf[https]": "2"})
	p = openNames()
	if p["web-1 unreachable"].Severity != 4 || p["HTTPS slow (> 0.5s)"].Suppressed != "afhankelijk van {HOST.NAME} unreachable" {
		t.Fatalf("down: %+v", p)
	}

	// Answered resolved by itself when ping went 0. The slow problem cannot
	// be closed by hand, only acknowledged.
	if _, ok := p["Answered"]; ok {
		t.Fatal("Answered did not resolve")
	}
	if _, err := s.AckProblem(ctx, admin, nil, "morgan", p["HTTPS slow (> 0.5s)"].ID, "kijk ik na", true); err == nil {
		t.Fatal("closed a problem whose trigger does not allow it")
	}
	acked, err := s.AckProblem(ctx, admin, nil, "morgan", p["HTTPS slow (> 0.5s)"].ID, "kijk ik na", false)
	if err != nil || acked.AcknowledgedAt == nil || len(acked.Comments) != 1 || acked.Comments[0].User != "morgan" {
		t.Fatalf("ack: %+v %v", acked, err)
	}

	// Up again: Answered opens again; close it by hand, it stays closed
	// while ping stays 1.
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "0.1"})
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "0.1"})
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "0.1"})
	p = openNames()
	if _, ok := p["web-1 unreachable"]; ok {
		t.Fatalf("still unreachable: %+v", p)
	}
	if _, err := s.AckProblem(ctx, admin, nil, "morgan", p["Answered"].ID, "", true); err != nil {
		t.Fatal(err)
	}
	step(time.Minute, map[string]string{"icmpping": "1"})
	if _, ok := openNames()["Answered"]; ok {
		t.Fatal("closed problem opened again while the trigger stayed true")
	}

	// Deleting a trigger resolves its problem.
	step(time.Minute, map[string]string{"icmpping": "1", "net.tcp.service.perf[https]": "3"})
	if _, ok := openNames()["HTTPS slow (> 0.5s)"]; !ok {
		t.Fatal("slow not open again")
	}
	if err := s.DeleteTrigger(ctx, admin, slow.ID); err != nil {
		t.Fatal(err)
	}
	step(time.Minute, nil)
	if _, ok := openNames()["HTTPS slow (> 0.5s)"]; ok {
		t.Fatal("problem of deleted trigger still open")
	}
	_ = down
	_ = info

	// Latest values.
	vals, err := s.LatestValues(ctx, h.ID)
	if err != nil || len(vals) != 2 {
		t.Fatalf("values: %+v %v", vals, err)
	}
	// An error keeps the last good value.
	s.Record(ctx, h.ID, "icmpping", now, "", "proxy weg")
	vals, _ = s.LatestValues(ctx, h.ID)
	for _, v := range vals {
		if v.Key == "icmpping" && (v.Value != "1" || v.Error != "proxy weg") {
			t.Fatalf("error value: %+v", v)
		}
	}
}

// A Zabbix template on a host Zabbix still watches records problems but
// does not alert.
func TestEngineZabbixMode(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Imported"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE mon_templates SET source = 'zabbix' WHERE id = $1`, tpl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "x"}); err != nil {
		t.Fatal(err)
	}
	four := 4
	if _, err := s.CreateTrigger(ctx, admin, tpl.ID, TriggerInput{Name: "X high", Expression: "last(/Imported/x)>1", Severity: &four}); err != nil {
		t.Fatal(err)
	}
	h, _ := s.CreateHost(ctx, admin, HostInput{Name: "old", Address: "192.0.2.11", Mode: "zabbix"})
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.Record(ctx, h.ID, "x", now, "5", "")
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListProblems(ctx, false, 0)
	if len(list) != 1 || list[0].Suppressed != "hoststand Zabbix" {
		t.Fatalf("problems: %+v", list)
	}
}
