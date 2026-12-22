package monitor

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestMatchProblems(t *testing.T) {
	cpu := ProblemMap{ID: uuid.New(), Zabbix: "Linux: High CPU utilization (over * for 5m)", CF: "CPU*"}
	restart := ProblemMap{ID: uuid.New(), Zabbix: "*: cf-agent.service has been restarted", Ignore: true}
	disk := ProblemMap{ID: uuid.New(), Zabbix: "Linux: FS [*]: Space is critically low*", CF: "* schijf bijna vol"}
	mapper := newProblemMapper([]ProblemMap{cpu, restart, disk})

	c := CompareHost{Problems: []CompareProblem{
		{Name: "Linux: High CPU utilization (over 90% for 5m)", Severity: 3, Zabbix: true},
		{Name: "web-01: cf-agent.service has been restarted", Severity: 2, Zabbix: true},
		{Name: "Linux: FS [/var]: Space is critically low (used > 95%)", Severity: 4, Zabbix: true},
		{Name: "Linux: Number of installed packages has been changed", Severity: 0, Zabbix: true},
		{Name: "High ICMP ping loss", Severity: 3, Zabbix: true},
		{Name: "web-01: Zabbix agent is not available (for 3m)", Severity: 3, Zabbix: true},
	}}
	cf := []Problem{
		{Name: "CPU hoog"},
		{Name: "/var: schijf bijna vol"},
		{Name: "high icmp ping loss"},
		{Name: "Back-ups te oud"},
	}
	matchProblems(&c, cf, mapper, "web-01")

	by := map[string]CompareProblem{}
	for _, p := range c.Problems {
		by[p.Name] = p
	}
	if p := by["Linux: High CPU utilization (over 90% for 5m)"]; !p.CF || p.CFName != "CPU hoog" || p.MapID == nil || *p.MapID != cpu.ID {
		t.Errorf("cpu: %+v", p)
	}
	if p := by["web-01: cf-agent.service has been restarted"]; !p.Ignored || p.CF || p.MapID == nil || *p.MapID != restart.ID {
		t.Errorf("restart: %+v", p)
	}
	if p := by["Linux: FS [/var]: Space is critically low (used > 95%)"]; !p.CF || p.CFName != "/var: schijf bijna vol" {
		t.Errorf("disk: %+v", p)
	}
	if p := by["Linux: Number of installed packages has been changed"]; !p.Ignored || p.MapID != nil {
		t.Errorf("information must not block: %+v", p)
	}
	if p := by["High ICMP ping loss"]; !p.CF || p.CFName != "" || p.MapID != nil {
		t.Errorf("same name: %+v", p)
	}
	if p := by["web-01: Zabbix agent is not available (for 3m)"]; p.CF || p.Ignored || p.Suggest != "*: Zabbix agent is not available (for *m)" {
		t.Errorf("unmatched: %+v", p)
	}
	// Each ClusterForge problem is used once; the rest shows as only CF.
	if c.OnlyZabbix != 1 || c.OnlyCF != 1 || len(c.Problems) != 7 {
		t.Errorf("counts: zabbix %d cf %d problems %d", c.OnlyZabbix, c.OnlyCF, len(c.Problems))
	}
}

func TestSuggestZabbixPattern(t *testing.T) {
	for in, want := range map[string]string{
		"web-01: cf-agent.service has been restarted":     "*: cf-agent.service has been restarted",
		"Linux: Load average is too high (per CPU > 1.5)": "Linux: Load average is too high (per CPU > *)",
		"WEB-01 has been restarted (uptime < 10m)":        "* has been restarted (uptime < *m)",
	} {
		if got := SuggestZabbixPattern(in, "web-01"); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestProblemMapsCompare(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	s.SetZabbixAPI(func(context.Context) (ZabbixCaller, error) { return compareZabbix{}, nil })

	for _, in := range []ProblemMapInput{{Zabbix: " "}, {Zabbix: "*", Ignore: true}, {Zabbix: "Toner low"}} {
		if _, err := s.SaveProblemMap(ctx, admin, nil, in); err == nil {
			t.Errorf("%+v must fail", in)
		}
	}
	pr, err := s.CreateHost(ctx, admin, HostInput{Name: "printer", Address: "192.0.2.2", Mode: "both"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_item_values (host_id, key, value) VALUES ($1, 'icmpping', '1')`, pr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity) VALUES ($1, 'Toner bijna op', 2)`, pr.ID); err != nil {
		t.Fatal(err)
	}
	compare := func() CompareHost {
		t.Helper()
		rep, err := s.CompareWithZabbix(ctx, HostSelection{HostIDs: []uuid.UUID{pr.ID}})
		if err != nil || len(rep.Hosts) != 1 {
			t.Fatalf("compare: %v %+v", err, rep)
		}
		return rep.Hosts[0]
	}
	if c := compare(); c.Ready || c.OnlyZabbix != 1 || c.OnlyCF != 1 {
		t.Fatalf("before the rule: %+v", c)
	}

	m, err := s.SaveProblemMap(ctx, admin, nil, ProblemMapInput{Zabbix: "toner   LOW", CF: "Toner *"})
	if err != nil || m.Zabbix != "toner LOW" {
		t.Fatalf("save: %v %+v", err, m)
	}
	if _, err := s.SaveProblemMap(ctx, admin, nil, ProblemMapInput{Zabbix: "toner LOW", Ignore: true}); !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate: %v", err)
	}
	if c := compare(); !c.Ready || c.OnlyZabbix != 0 || c.OnlyCF != 0 || len(c.Problems) != 1 || c.Problems[0].CFName != "Toner bijna op" {
		t.Fatalf("mapped: %+v", c)
	}

	// Ignore instead: the Zabbix problem no longer blocks, the CF problem
	// stands alone.
	if _, err := s.SaveProblemMap(ctx, admin, &m.ID, ProblemMapInput{Zabbix: "Toner low", CF: "x", Ignore: true}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ProblemMaps(ctx)
	if len(list) != 1 || !list[0].Ignore || list[0].CF != "" {
		t.Fatalf("list: %+v", list)
	}
	if c := compare(); !c.Ready || c.OnlyCF != 1 || len(c.Problems) != 2 || !c.Problems[1].Ignored {
		t.Fatalf("ignored: %+v", c)
	}

	if err := s.DeleteProblemMap(ctx, admin, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProblemMap(ctx, admin, m.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	if _, err := s.SaveProblemMap(ctx, admin, &m.ID, ProblemMapInput{Zabbix: "x", Ignore: true}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update gone: %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action LIKE 'monitor.problem_map_%'`).Scan(&n)
	if n != 3 {
		t.Errorf("audit events: %d", n)
	}
}
