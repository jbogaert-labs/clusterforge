package monitor

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

type remedyBus struct {
	mu    sync.Mutex
	nodes []uuid.UUID
}

func (b *remedyBus) Run(_ context.Context, node uuid.UUID, req protocol.RunRequest) (protocol.RunResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if req.Op == protocol.RunStart {
		b.nodes = append(b.nodes, node)
	}
	now := time.Now()
	exit := 0
	return protocol.RunResponse{Status: &protocol.RunStatus{State: protocol.RunOK, StartedAt: now, EndedAt: &now, Exit: &exit}, Output: "ok\n", Offset: 3}, nil
}

func (b *remedyBus) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.nodes)
}

// TestRemedies runs a remedy after a click and by itself, and checks the
// guardrails: prod, one cluster member at a time, the pause after
// failures.
func TestRemedies(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Poll = 50 * time.Millisecond
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)

	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	lab := one(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('lab', 'Lab', 'generic', 'test', 'healthy') RETURNING id`)
	prod := one(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'healthy') RETURNING id`)
	lab1 := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ('lab-01', 'web', $1) RETURNING id`, lab)
	lab2 := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ('lab-02', 'web', $1) RETURNING id`, lab)
	web1 := one(`INSERT INTO nodes (hostname, role, cluster_id) VALUES ('web-01', 'web', $1) RETURNING id`, prod)

	s := NewService(pool, ev, log)
	bus := &remedyBus{}
	var guest atomic.Bool
	guest.Store(true)
	s.SetRemedies(runner, bus, func(_ context.Context, l noderun.Log, node, _ uuid.UUID) (string, bool, error) {
		if !guest.Load() {
			return "", false, nil
		}
		l.Logf("snapshot")
		return "cfupd-test", true, nil
	})
	s.nodeRun.Poll = 10 * time.Millisecond
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	host := func(node uuid.UUID) uuid.UUID {
		return one(`SELECT id FROM mon_hosts WHERE node_id = $1`, node)
	}
	tpl := one(`INSERT INTO mon_templates (name) VALUES ('Web') RETURNING id`)
	trig := one(`INSERT INTO mon_triggers (template_id, name, expression) VALUES ($1, 'nginx down', 'last(/Web/x)=0') RETURNING id`, tpl)
	one(`INSERT INTO mon_triggers (template_id, name, expression, scope) VALUES ($1, 'cluster down', 'x', 'cluster') RETURNING id`, tpl)
	cmd := one(`INSERT INTO commands (name, script) VALUES ('Restart nginx', 'systemctl restart nginx') RETURNING id`)

	actor := events.System()
	if _, err := s.SaveRemedy(ctx, actor, nil, RemedyInput{TemplateID: &tpl, TriggerName: "cluster down", CommandID: cmd}); err == nil {
		t.Fatal("remedy on a cluster trigger accepted")
	}
	if _, err := s.SaveRemedy(ctx, actor, nil, RemedyInput{TemplateID: &tpl, TriggerName: "nope", CommandID: cmd}); err == nil {
		t.Fatal("remedy on an unknown trigger accepted")
	}
	rem, err := s.SaveRemedy(ctx, actor, nil, RemedyInput{TemplateID: &tpl, TriggerName: "nginx down", CommandID: cmd, Mode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if !rem.Snapshot || rem.Mode != "auto" || rem.Owner != "Web" || rem.CommandName != "Restart nginx" {
		t.Fatalf("remedy: %+v", rem)
	}

	opened := time.Now().Add(-5 * time.Minute)
	problem := func(h uuid.UUID, suppressed string) uuid.UUID {
		return one(`INSERT INTO mon_problems (trigger_id, host_id, name, severity, opened_at, suppressed) VALUES ($1, $2, 'nginx down', 3, $3, $4) RETURNING id`,
			trig, h, opened, suppressed)
	}
	pLab1, pLab2, pWeb := problem(host(lab1), ""), problem(host(lab2), ""), problem(host(web1), "")
	runs := func(p uuid.UUID) []string {
		rows, err := pool.Query(ctx, `SELECT status || ':' || reason FROM mon_remedy_runs WHERE problem_id = $1 ORDER BY created_at`, p)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			var n int
			// The run is done just before its task lets go of the cluster.
			err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM mon_remedy_runs WHERE status = 'running')
				+ (SELECT count(*) FROM jobs WHERE status IN ('queued', 'running'))`).Scan(&n)
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("remedy still running")
	}

	// Round 1: prod is skipped; in the lab cluster only one node.
	now := time.Now()
	if err := s.AutoRemedies(ctx, now); err != nil {
		t.Fatal(err)
	}
	wait()
	if r := runs(pWeb); len(r) != 1 || !strings.HasPrefix(r[0], "skipped:prod") {
		t.Fatalf("prod: %v", r)
	}
	r1, r2 := runs(pLab1), runs(pLab2)
	if len(r1)+len(r2) != 1 || bus.count() != 1 {
		t.Fatalf("lab: %v %v, bus %d", r1, r2, bus.count())
	}
	first := pLab1
	if len(r2) == 1 {
		first = pLab2
	}
	if r := runs(first); r[0] != "ok:" {
		t.Fatalf("first run: %v", r)
	}
	var snap string
	_ = pool.QueryRow(ctx, `SELECT snapshot FROM mon_remedy_runs WHERE problem_id = $1`, first).Scan(&snap)
	if snap != "cfupd-test" {
		t.Errorf("snapshot %q", snap)
	}

	// Round 2 right after: the cluster settles first; then the other node.
	if err := s.AutoRemedies(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	wait()
	if bus.count() != 1 {
		t.Fatal("second lab node ran within the settle time")
	}
	if err := s.AutoRemedies(ctx, time.Now().Add(RemedySettle+time.Minute)); err != nil {
		t.Fatal(err)
	}
	wait()
	if bus.count() != 2 || len(runs(pLab1)) != 1 || len(runs(pLab2)) != 1 {
		t.Fatalf("second round: bus %d, %v %v", bus.count(), runs(pLab1), runs(pLab2))
	}
	// Once per problem: no third run.
	if err := s.AutoRemedies(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	wait()
	if bus.count() != 2 {
		t.Fatal("ran twice for one problem")
	}

	// A click on prod works, without snapshot.
	run, err := s.StartRemedy(ctx, actor, nil, pWeb, true)
	if err != nil || run.Status != "running" {
		t.Fatalf("manual: %+v %v", run, err)
	}
	wait()
	if r := runs(pWeb); len(r) != 2 || r[1] != "ok:" || bus.count() != 3 {
		t.Fatalf("manual prod: %v", r)
	}

	// No guest: the snapshot fails, the command does not run; after three
	// failures the automatic runs pause.
	guest.Store(false)
	for i := 0; i < RemedyMaxFailures; i++ {
		if _, err := s.StartRemedy(ctx, actor, nil, pLab1, false); err != nil {
			t.Fatal(err)
		}
		wait()
	}
	if bus.count() != 3 {
		t.Fatal("command ran without its snapshot")
	}
	if r := runs(pLab1); !strings.Contains(r[len(r)-1], "geen Proxmox-gast") {
		t.Fatalf("failed run: %v", r)
	}
	rem, _ = s.remedy(ctx, rem.ID)
	if rem.PausedAt == nil || rem.Failures != RemedyMaxFailures || rem.LastStatus != "failed" {
		t.Fatalf("paused: %+v", rem)
	}
	if _, err := pool.Exec(ctx, `UPDATE mon_problems SET resolved_at = now() WHERE id IN ($1, $2)`, pLab1, pLab2); err != nil {
		t.Fatal(err)
	}
	pLab1b := problem(host(lab1), "")
	if err := s.AutoRemedies(ctx, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if r := runs(pLab1b); len(r) != 1 || !strings.Contains(r[0], "gepauzeerd") {
		t.Fatalf("paused auto: %v", r)
	}
	if rem, err = s.ResumeRemedy(ctx, actor, rem.ID); err != nil || rem.PausedAt != nil || rem.Failures != 0 {
		t.Fatalf("resume: %+v %v", rem, err)
	}

	// A suppressed problem waits without a record; a resolved one refuses
	// a click.
	pSup := problem(host(lab2), "taak")
	if err := s.AutoRemedies(ctx, time.Now().Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if r := runs(pSup); len(r) != 0 {
		t.Fatalf("suppressed: %v", r)
	}
	if _, err := pool.Exec(ctx, `UPDATE mon_problems SET resolved_at = now() WHERE id = $1`, pSup); err != nil {
		t.Fatal(err)
	}
	var busy *RemedyBusyError
	if _, err := s.StartRemedy(ctx, actor, nil, pSup, false); !errors.As(err, &busy) {
		t.Fatalf("resolved: %v", err)
	}
	if got, err := s.ProblemRemedy(ctx, pSup); err != nil || got.ID != rem.ID {
		t.Fatalf("problem remedy: %+v %v", got, err)
	}

	// Security review CF-07: a trigger on a trapper item (values without a
	// login) never starts a remedy by itself.
	one(`INSERT INTO mon_items (template_id, key, type, delay) VALUES ($1, 'x', 'trap', '0') RETURNING id`, tpl)
	one(`INSERT INTO mon_template_links (template_id, host_id) VALUES ($1, $2) RETURNING id`, tpl, host(lab2))
	pTrap := problem(host(lab2), "")
	if err := s.AutoRemedies(ctx, time.Now().Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if r := runs(pTrap); len(r) != 1 || !strings.Contains(r[0], "zonder login") {
		t.Fatalf("trapper trigger: %v", r)
	}

	var ran int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1 AND subject_type = 'node'`, EventRemedyRan).Scan(&ran)
	if ran != 6 {
		t.Errorf("remedy_ran events: %d", ran)
	}
	list, err := s.RemedyRuns(ctx, 0)
	if err != nil || len(list) < 7 {
		t.Fatalf("runs: %d %v", len(list), err)
	}
	if err := s.DeleteRemedy(ctx, actor, rem.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.RemedyRuns(ctx, 0); len(list) < 7 || list[0].RemedyID != nil {
		t.Fatalf("runs after delete: %+v", list)
	}
}

// Values made from trapper or syslog items are as untrusted as those items.
func TestUntrustedKeys(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, slog.New(slog.DiscardHandler))
	admin := events.System()
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "remedy-src", Address: "192.0.2.90", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateHost(ctx, admin, HostInput{Name: "remedy-other", Address: "192.0.2.91", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	var src, calc uuid.UUID
	for name, id := range map[string]*uuid.UUID{"Remedy sources": &src, "Remedy sums": &calc} {
		tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		*id = tpl.ID
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateLink(ctx, admin, calc, LinkInput{HostID: &other.ID}); err != nil {
		t.Fatal(err)
	}
	add := func(tpl uuid.UUID, key, typ, master, formula string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO mon_items (template_id, key, type, master_key, params) VALUES ($1, $2, $3, $4, $5)`,
			tpl, key, typ, master, js(map[string]any{"params": formula})); err != nil {
			t.Fatal(err)
		}
	}
	add(src, "raw", "trap", "", "")
	add(src, "raw.part", "dependent", "raw", "")
	add(src, "raw.part.deep", "dependent", "raw.part", "")
	add(src, "ping", "simple", "", "")
	add(src, "ping.part", "dependent", "ping", "")
	// Calculated in another template of the same host.
	add(calc, "sum", "calculated", "", "last(//ping)+last(//raw.part.deep)")
	add(calc, "sum.sum", "calculated", "", "last(//sum)*2")
	add(calc, "clean", "calculated", "", "last(//ping.part)*2")

	keys, err := s.untrustedKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for expr, want := range map[string]bool{
		"last(/T/raw)=0":                           true,
		"last(/T/raw.part.deep)=0":                 true,
		"last(/T/sum.sum)>1":                       true,
		"last(/T/ping)=0 and last(/T/sum)>1":       true,
		"last(/T/ping)=0":                          false,
		"last(/T/ping.part)=0 or last(/T/clean)=1": false,
		"not an expression":                        true,
	} {
		if got := (remedyTarget{host: h.ID, expression: expr}).readsUntrusted(keys); got != want {
			t.Errorf("%s: untrusted %v, want %v", expr, got, want)
		}
	}
	// The other host has the calculated items, but not the trapper item.
	if (remedyTarget{host: other.ID, expression: "last(/T/sum)>1"}).readsUntrusted(keys) {
		t.Error("the trapper item of one host counts for another")
	}
	if !(remedyTarget{host: uuid.New(), expression: "last(/T/ping)=0"}).readsUntrusted(keys) {
		t.Error("an unknown host is trusted")
	}
}
