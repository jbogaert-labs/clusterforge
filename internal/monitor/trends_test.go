package monitor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestFullDays(t *testing.T) {
	for _, c := range []struct {
		avail, slope float64
		want         string
	}{
		{100, 0, "-1"},
		{100, 5, "-1"},
		{86400 * 10, -1, "10.0"},
		{1e12, -1e-6, "-1"},
	} {
		if got := fullDays(c.avail, c.slope); got != c.want {
			t.Errorf("fullDays(%v, %v) = %s; want %s", c.avail, c.slope, got, c.want)
		}
	}
}

// TestBaseline compares the last quarter hour with the same quarter hour
// on the past days, from a fake VictoriaMetrics.
func TestBaseline(t *testing.T) {
	node := uuid.New()
	// Day 0 (now) 50, the past days 10, 12, 10, 12, 10 and two days with
	// no data.
	values := map[string]string{"": "50", "1d": "10", "2d": "12", "3d": "10", "4d": "12", "5d": "10"}
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		day := ""
		if i := strings.Index(q, "offset "); i >= 0 {
			day = strings.TrimRight(strings.Fields(q[i+7:])[0], ")]")
		}
		v, ok := values[day]
		if !ok {
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,%q]}]}}`, node.String(), v)
	}))
	defer vm.Close()
	s := NewService(nil, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))
	h := &engHost{name: "web-01", nodeID: &node}
	r := s.newBuiltinRun(context.Background(), time.Now())
	// Mean 10.8, deviation ~1 but the cpu floor is 5: (50-10.8)/5 = 7.84.
	if got, err := baselineDev(r, h, []string{"cpu"}); err != nil || got != "7.84" {
		t.Errorf("baseline.dev[cpu] = %q, %v", got, err)
	}
	if got, err := baselineMean(r, h, []string{"cpu"}); err != nil || got != "10.8000" {
		t.Errorf("baseline.mean[cpu] = %q, %v", got, err)
	}
	if _, err := baselineDev(r, h, []string{"disk"}); err == nil || !strings.Contains(err.Error(), "onbekende meting") {
		t.Errorf("unknown measurement: %v", err)
	}
	delete(values, "4d")
	delete(values, "5d")
	r = s.newBuiltinRun(context.Background(), time.Now())
	if _, err := baselineDev(r, h, []string{"load"}); err == nil || !strings.Contains(err.Error(), "te weinig geschiedenis") {
		t.Errorf("too little history: %v", err)
	}
}

// TestTrendsAndGraph writes values, folds an hour into trends and reads a
// graph with markers.
func TestTrendsAndGraph(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var node, cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role, cluster_id) VALUES ('web-01', 'web', $1) RETURNING id`, cluster).Scan(&node); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	var mu sync.Mutex
	var written, trends []string
	s.SetValueWriter(func(b []byte) { mu.Lock(); written = append(written, string(b)); mu.Unlock() })

	var rangeQueries []string
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if strings.HasSuffix(r.URL.Path, "query_range") {
			mu.Lock()
			rangeQueries = append(rangeQueries, q)
			mu.Unlock()
			_, _ = fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[1000,"1.5"],[1060,"NaN"],[1120,"2"]]}]}}`)
			return
		}
		agg := strings.SplitN(q, "_", 2)[0]
		v := map[string]string{"min": "1", "avg": "2", "max": "3"}[agg]
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"host_id":"h1","key":"system.cpu.util"},"value":[0,%q]}]}}`, v)
	}))
	defer vm.Close()
	s.SetMetrics(metrics.NewClient(vm.URL))

	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	var host uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM mon_hosts WHERE node_id = $1`, node).Scan(&host); err != nil {
		t.Fatal(err)
	}
	at := time.UnixMilli(1_700_000_000_000)
	s.Record(ctx, host, `system.cpu.util`, at, "42.5", "")
	s.Record(ctx, host, `agent.version`, at, "1.2 beta", "")
	s.Record(ctx, host, `vfs.fs.size[/"x,pused]`, at, "7", "")
	s.Record(ctx, host, `system.cpu.num`, at, "", "geen meetwaarde")
	want := []string{
		`cfmon_value{host_id="` + host.String() + `",key="system.cpu.util"} 42.5 1700000000000` + "\n",
		`cfmon_value{host_id="` + host.String() + `",key="vfs.fs.size[/\"x,pused]"} 7 1700000000000` + "\n",
	}
	if fmt.Sprint(written) != fmt.Sprint(want) {
		t.Errorf("written %q\nwant %q", written, want)
	}

	// Trends: not before the hour is 2 minutes old, then once.
	hour := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	if err := s.maybeTrends(ctx, hour.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.SetTrends(func(b []byte) { trends = append(trends, string(b)) }, metrics.NewClient(vm.URL))
	if err := s.maybeTrends(ctx, hour.Add(time.Minute)); err != nil || len(trends) != 0 {
		t.Fatalf("too early: %v %q", err, trends)
	}
	if err := s.maybeTrends(ctx, hour.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.maybeTrends(ctx, hour.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	ts := fmt.Sprint(hour.Add(-time.Hour).UnixMilli())
	wantTrend := `cfmon_trend{host_id="h1",key="system.cpu.util",agg="min"} 1 ` + ts + "\n" +
		`cfmon_trend{host_id="h1",key="system.cpu.util",agg="avg"} 2 ` + ts + "\n" +
		`cfmon_trend{host_id="h1",key="system.cpu.util",agg="max"} 3 ` + ts + "\n"
	if len(trends) != 1 || trends[0] != wantTrend {
		t.Errorf("trends %q\nwant %q", trends, wantTrend)
	}

	// Markers: a change to the node and one to its cluster, an info event
	// that is no change, a change elsewhere and a problem of the host.
	now := time.Now()
	for _, e := range []struct {
		subjType, subj string
		cluster        *uuid.UUID
		action         string
	}{
		{"node", node.String(), nil, "node.software_updated"},
		{"cluster", cluster.String(), &cluster, "cluster.deployed"},
		{"cluster", cluster.String(), &cluster, "cluster.created"},
		{"node", uuid.NewString(), nil, "node.rebooted"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action) VALUES ($1, 'system', $2, $3, $4, $5)`,
			now.Add(-time.Hour), e.subjType, e.subj, e.cluster, e.action); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity, opened_at) VALUES ($1, 'CPU-gebruik hoog', 3, $2)`, host, now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}

	g, err := s.HostGraph(ctx, host, "system.cpu.util", "6h", now)
	if err != nil {
		t.Fatal(err)
	}
	if g.Source != "raw" || g.Step != 72 || len(g.Points) != 2 || g.Points[1].V != 2 || len(g.Min) != 0 {
		t.Errorf("graph 6h: %+v", g)
	}
	kinds := map[string]int{}
	for _, m := range g.Markers {
		kinds[m.Kind+":"+m.Action]++
	}
	if kinds["change:node.software_updated"] != 1 {
		t.Errorf("node marker: %+v", g.Markers)
	}
	if kinds["change:cluster.deployed"] != 1 || kinds["change:cluster.created"] != 0 || kinds["problem:"+EventProblemOpened] != 1 {
		t.Errorf("markers: %+v", g.Markers)
	}

	// 30 days reads the hourly trends, with a band.
	rangeQueries = nil
	g, err = s.HostGraph(ctx, host, "system.cpu.util", "30d", now)
	if err != nil {
		t.Fatal(err)
	}
	if g.Source != "trends" || g.Step != 8640 || len(g.Min) != 2 || len(g.Max) != 2 {
		t.Errorf("graph 30d: %+v", g)
	}
	for _, q := range rangeQueries {
		if !strings.Contains(q, "cfmon_trend{") || !strings.Contains(q, `agg="`) {
			t.Errorf("trend query %s", q)
		}
	}
	if _, err := s.HostGraph(ctx, host, "system.cpu.util", "5y", now); err == nil {
		t.Error("unknown range accepted")
	}
	if _, err := s.HostGraph(ctx, uuid.New(), "system.cpu.util", "1d", now); err != ErrNotFound {
		t.Errorf("unknown host: %v", err)
	}
}
