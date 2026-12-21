package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestDashboards(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	host := uuid.New()

	bad := []DashboardInput{
		{Name: ""},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "chart"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "graph"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "text"}, {ID: "a", Type: "text"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "graph", Conf: WidgetConfig{HostID: &host, Key: "cpu", Range: "3d"}}}},
	}
	for i, in := range bad {
		if _, err := s.SaveDashboard(ctx, admin, nil, in); err == nil {
			t.Fatalf("bad %d accepted", i)
		}
	}
	a, err := s.SaveDashboard(ctx, admin, nil, DashboardInput{Name: "Overview", IsDefault: true, Widgets: []Widget{
		{ID: "p", Type: "problems", W: 6},
		{ID: "g", Type: "graph", W: 99, Conf: WidgetConfig{HostID: &host, Key: "system.cpu.util"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !a.IsDefault || a.Widgets[0].Conf.Limit != 20 || a.Widgets[1].W != 4 || a.Widgets[1].Conf.Range != "1d" {
		t.Fatalf("defaults: %+v", a)
	}
	b, err := s.SaveDashboard(ctx, admin, nil, DashboardInput{Name: "Network", IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.Dashboards(ctx)
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].IsDefault {
		t.Fatalf("one default: %+v %v", list, err)
	}
	if _, err := s.SaveDashboard(ctx, admin, nil, DashboardInput{Name: "Network"}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if err := s.DeleteDashboard(ctx, admin, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Dashboard(ctx, a.ID); err != ErrNotFound {
		t.Fatalf("deleted: %v", err)
	}
}

func TestDashboardPanels(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	x, y := 4, 2
	big := 11
	q := func(key string) []PanelQuery { return []PanelQuery{{Key: key, HostVar: "host"}} }
	vars := []Variable{{Name: "host", Type: "host", Multi: true, IncludeAll: true}}

	bad := []DashboardInput{
		{Name: "x", TimeRange: "5h"},
		{Name: "x", Refresh: "5s"},
		{Name: "x", Variables: []Variable{{Name: "Host", Type: "host"}}},
		{Name: "x", Variables: []Variable{{Name: "g", Type: "tag"}}},
		{Name: "x", Variables: []Variable{{Name: "c", Type: "custom"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "timeseries"}}},
		{Name: "x", Widgets: []Widget{{ID: "a", Type: "stat", Conf: WidgetConfig{Queries: q("cpu")}}}}, // unknown variable
		{Name: "x", Variables: vars, Widgets: []Widget{{ID: "a", Type: "stat", Conf: WidgetConfig{Queries: []PanelQuery{{Key: "a"}, {Key: "b", Ref: "A"}}}}}},
		{Name: "x", Variables: vars, Widgets: []Widget{{ID: "a", Type: "gauge", Conf: WidgetConfig{Queries: q("cpu"), Thresholds: []Threshold{{Value: 1, Color: "red"}}}}}},
		{Name: "x", Variables: vars, Widgets: []Widget{{ID: "a", Type: "gauge", Conf: WidgetConfig{Queries: q("cpu"), Min: ptr(10.0), Max: ptr(5.0)}}}},
		{Name: "x", Variables: vars, Widgets: []Widget{{ID: "a", Type: "table", Conf: WidgetConfig{Queries: q("cpu"), Repeat: "nope"}}}},
		{Name: "x", Variables: vars, Widgets: []Widget{{ID: "a", Type: "timeseries", Conf: WidgetConfig{Queries: q("a*b*c*d*e")}}}},
	}
	for i, in := range bad {
		if _, err := s.SaveDashboard(ctx, admin, nil, in); err == nil {
			t.Fatalf("bad %d accepted", i)
		}
	}
	d, err := s.SaveDashboard(ctx, admin, nil, DashboardInput{Name: "Nodes", Variables: vars, TimeRange: "1d", Widgets: []Widget{
		{ID: "cpu", Type: "timeseries", X: &x, Y: &y, W: 8, H: 9, Conf: WidgetConfig{Queries: q("system.cpu.util"), Stack: true, Annotations: true,
			Thresholds: []Threshold{{Value: 90, Color: "#dc2626"}, {Value: 70, Color: "#d97706"}}}},
		{ID: "disk", Type: "bargauge", X: &big, W: 6, Conf: WidgetConfig{Queries: q("vfs.fs.size[*,pused]"), Repeat: "host"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	cpu, disk := d.Widgets[0], d.Widgets[1]
	if d.TimeRange != "1d" || d.Refresh != "1m" || len(d.Variables) != 1 || *cpu.X != 4 || *cpu.Y != 2 || cpu.H != 9 ||
		cpu.Conf.Draw != "line" || cpu.Conf.Reduce != "last" || cpu.Conf.Queries[0].Ref != "A" || cpu.Conf.Queries[0].Agg != "avg" ||
		cpu.Conf.Thresholds[0].Value != 70 {
		t.Fatalf("saved: %+v", d)
	}
	// A place half given is dropped; a panel never sticks out on the right.
	if disk.X != nil || disk.Y != nil {
		t.Fatalf("half a place kept: %+v", disk)
	}
	if _, err := s.SaveDashboard(ctx, admin, &d.ID, DashboardInput{Name: "Nodes", Widgets: []Widget{{ID: "t", Type: "text", X: &big, Y: &y, W: 6}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Dashboard(ctx, d.ID); *got.Widgets[0].X != 6 || len(got.Variables) != 0 || got.TimeRange != "6h" {
		t.Fatalf("clamped: %+v", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestKeyMatcher(t *testing.T) {
	m := keyMatcher("vfs.fs.size[*,pused]")
	for k, want := range map[string]bool{
		"vfs.fs.size[/,pused]":         true,
		"vfs.fs.size[/var/lib,pused]":  true,
		"vfs.fs.size[/,pfree]":         false,
		"vfs.fs.inode[/,pused]":        false,
		"xvfs.fs.size[/,pused]":        false,
		"vfs.fs.size[/data,pused]junk": false,
	} {
		if m(k) != want {
			t.Errorf("%s: %v", k, !want)
		}
	}
	if !keyMatcher("system.cpu.util")("system.cpu.util") || keyMatcher("system.cpu.util")("system.cpu.util[,idle]") {
		t.Error("exact key")
	}
}

// DashboardQuery reads the matching items of the hosts the scope allows,
// one series per host and key, and adds the problems as annotations.
func TestDashboardQuery(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	var queries []string
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q := r.Form.Get("query")
		queries = append(queries, q)
		var res []string
		for _, m := range regexp.MustCompile(`[0-9a-f-]{36}`).FindAllString(q, -1) {
			for _, k := range []string{"vfs.fs.size[/,pused]", "vfs.fs.size[/data,pused]"} {
				res = append(res, fmt.Sprintf(`{"metric":{"host_id":%q,"key":%q},"values":[[1700000000,"41"],[1700000060,"42"]]}`, m, k))
			}
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()
	s := NewService(pool, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Disks"})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"vfs.fs.size[/,pused]", "vfs.fs.size[/data,pused]", "vfs.fs.size[/,pfree]"} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: k, Name: "Bezet " + k, Type: "simple", ValueType: "float", Units: "%", Delay: "1m"}); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(name, tag string) Host {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.1", Mode: "cf", Tags: []Tag{{Tag: "team", Value: tag}}})
		if err != nil {
			t.Fatal(err)
		}
		hid := h.ID
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &hid}); err != nil {
			t.Fatal(err)
		}
		return h
	}
	a, b := mk("db-a", "data"), mk("web-b", "web")
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity, opened_at) VALUES ($1, 'Schijf vol', 4, now() - interval '1 hour')`, a.ID); err != nil {
		t.Fatal(err)
	}

	in := DashQueryInput{Queries: []PanelQuery{{Key: "vfs.fs.size[*,pused]", Tag: "team"}}, Annotations: true}
	res, err := s.DashboardQuery(ctx, nil, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Series) != 4 || res.Series[0].Ref != "A" || res.Series[0].Units != "%" || len(res.Series[0].Points) != 2 || res.Source != "raw" {
		t.Fatalf("series: %+v", res)
	}
	if len(res.Annotations) != 1 || res.Annotations[0].Host != "db-a" || res.Annotations[0].Kind != "problem" {
		t.Fatalf("annotations: %+v", res.Annotations)
	}
	if !strings.Contains(queries[0], "avg_over_time(cfmon_value") {
		t.Fatalf("query %s", queries[0])
	}

	// A user limited to team=web sees only web-b.
	sc := &Scope{HostTags: []Tag{{Tag: "team", Value: "web"}}, restricted: true}
	res, err = s.DashboardQuery(ctx, sc, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, sr := range res.Series {
		if sr.HostID != b.ID {
			t.Fatalf("scope leaked %s", sr.Host)
		}
	}
	// By host id outside the scope: nothing.
	in.Queries[0] = PanelQuery{Key: "vfs.fs.size[/,pused]", HostIDs: []uuid.UUID{a.ID}}
	if res, err = s.DashboardQuery(ctx, sc, in); err != nil || len(res.Series) != 0 {
		t.Fatalf("other host: %+v %v", res, err)
	}
	for _, bad := range []DashQueryInput{
		{},
		{Queries: []PanelQuery{{Key: ""}}},
		{Queries: []PanelQuery{{Key: "x", Agg: "median"}}},
		{Queries: []PanelQuery{{Key: "x"}}, From: time.Now().Add(-3 * 366 * 24 * time.Hour)},
	} {
		if _, err := s.DashboardQuery(ctx, nil, bad); err == nil {
			t.Errorf("bad query accepted: %+v", bad)
		}
	}
}
