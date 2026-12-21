package monitor

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// dailyLoad is a series with a daily rhythm: high during the day, low at
// night, with a little noise.
func dailyLoad(t int64) float64 {
	h := float64(t%86400) / 3600
	return 40 + 30*math.Sin((h-6)/24*2*math.Pi) + float64((t/3600)%3)
}

func TestAnalysisMath(t *testing.T) {
	if m := median([]float64{3, 1, 2}); m != 2 {
		t.Errorf("median odd: %v", m)
	}
	if m := median([]float64{4, 1, 2, 3}); m != 2.5 {
		t.Errorf("median even: %v", m)
	}
	a, b, r2, ok := linearFit([]float64{0, 1, 2, 3}, []float64{1, 3, 5, 7})
	if !ok || a != 1 || b != 2 || r2 != 1 {
		t.Errorf("fit: %v %v %v %v", a, b, r2, ok)
	}
	if left := timeLeft(a, b, 3, 11); left != 2 {
		t.Errorf("time left: %v", left)
	}
	if left := timeLeft(a, b, 3, 0); left != -1 {
		t.Errorf("time left away: %v", left)
	}
	if r, ok := pearson([]float64{1, 2, 3, 4}, []float64{8, 6, 4, 2}); !ok || math.Abs(r+1) > 1e-9 {
		t.Errorf("pearson: %v %v", r, ok)
	}
	if _, ok := pearson([]float64{1, 1, 1}, []float64{1, 2, 3}); ok {
		t.Error("flat series correlates")
	}

	// Two weeks of hourly values with a daily rhythm: the daily peaks are
	// usual, one spike at night is not.
	const step = 3600
	start := int64(1_700_000_000) / 86400 * 86400
	var pts []metrics.Point
	spike := 0
	for i := range 14 * 24 {
		ts := start + int64(i)*step
		v := dailyLoad(ts)
		if i == 10*24+3 {
			v, spike = 95, i
		}
		pts = append(pts, metrics.Point{T: ts, V: v})
	}
	if p := seasonPeriod(len(pts), step); p != 24 {
		t.Fatalf("period: %d", p)
	}
	expected, scores := seasonalScores(pts, step)
	got := anomalyWindows(scores, expected, 4)
	if len(got) != 1 || got[0].idx != spike || got[0].score < 10 {
		t.Fatalf("anomalies: %+v", got)
	}
	if math.Abs(got[0].expected-dailyLoad(pts[spike].T)) > 3 {
		t.Errorf("expected at the spike: %v", got[0].expected)
	}
	// A run of high values is one anomaly, at its strongest point.
	run := anomalyWindows([]float64{0, 5, 7, 6, 0, -9}, make([]float64, 6), 4)
	if len(run) != 2 || run[0].idx != 2 || run[1].idx != 5 {
		t.Errorf("windows: %+v", run)
	}

	// b follows a two steps later.
	var pa, pb []metrics.Point
	for i := range 200 {
		ts := start + int64(i)*step
		pa = append(pa, metrics.Point{T: ts, V: dailyLoad(ts*7+int64(i*i%17)) + float64(i%5)})
	}
	for i := range pa {
		v := 0.0
		if i >= 2 {
			v = pa[i-2].V * 3
		}
		pb = append(pb, metrics.Point{T: pa[i].T, V: v})
	}
	r, lag, n, ok := lagCorrelation(diffs(pa), diffs(pb), step, 3, 24)
	if !ok || lag != 2 || r < 0.99 || n < 190 {
		t.Errorf("lag: r=%v lag=%d n=%d ok=%v", r, lag, n, ok)
	}
}

func TestAnalysisExpressions(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	// Disk 1% fuller every hour, now at 90%.
	var disk, cpu []Sample
	for i := range 12 {
		at := now.Add(-time.Duration(i) * time.Hour)
		disk = append(disk, Sample{At: at, Value: strconv.Itoa(90 - i)})
		v := "20"
		if i == 0 {
			v = "80"
		} else if i%2 == 0 {
			v = "22"
		}
		cpu = append(cpu, Sample{At: at, Value: v})
	}
	data := map[string][]Sample{"vfs.fs.size[/,pused]": disk, "system.cpu.util": cpu}
	hist := func(k string) ([]Sample, bool) { s, ok := data[k]; return s, ok }
	for _, c := range []struct {
		expr     string
		want, ok bool
	}{
		{"forecast(/L/vfs.fs.size[/,pused],12h,5h)=95", true, true},
		{"timeleft(/L/vfs.fs.size[/,pused],12h,100)=36000", true, true},
		{"timeleft(/L/vfs.fs.size[/,pused],#6,100)<11h", true, true},
		{"timeleft(/L/vfs.fs.size[/,pused],12h,50)=-1", true, true},
		{"anomaly(/L/system.cpu.util,12h)>10", true, true},
		{"anomaly(/L/vfs.fs.size[/,pused],#3)>0", false, false}, // too few values
		{"forecast(/L/missing,1h,1h)>0", false, false},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Errorf("%s: %v", c.expr, err)
			continue
		}
		got, _, ok := e.Eval(now, now.Add(-24*time.Hour), hist, func(string, string) (string, bool) { return "", false })
		if got != c.want || ok != c.ok {
			t.Errorf("%s = %v (known %v), want %v (known %v)", c.expr, got, ok, c.want, c.ok)
		}
	}
}

// Analyze, Correlate and RelatedProblems read the values of the visible
// hosts and find the spike, the disk that fills up, the item that follows
// another and the problems that come together.
func TestAnalyze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	var spikeAt int64
	value := func(host, key string, ts, start int64) (float64, bool) {
		i := (ts - start) / 3600
		switch key {
		case "system.cpu.util":
			if host == "b" && spikeAt == 0 && i == 150 {
				spikeAt = ts
			}
			if host == "b" && ts == spikeAt {
				return 99, true
			}
			return dailyLoad(ts), true
		case "vfs.fs.size[/,pused]":
			if host == "a" {
				// 7 days from 60% to 74%: full in about 13 days.
				return 60 + float64(i)/12, true
			}
			return 50, true
		case "app.queue":
			// Follows the cpu of a one hour later.
			return dailyLoad(ts-3600)*2 + float64(((ts-3600)/3600)%3), true
		}
		return 0, false
	}
	names := map[string]string{}
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q := r.Form.Get("query")
		start, _ := strconv.ParseInt(r.Form.Get("start"), 10, 64)
		end, _ := strconv.ParseInt(r.Form.Get("end"), 10, 64)
		step := int64(3600)
		if d, err := time.ParseDuration(r.Form.Get("step")); err == nil {
			step = int64(d / time.Second)
		}
		var res []string
		for _, id := range regexp.MustCompile(`[0-9a-f-]{36}`).FindAllString(q, -1) {
			for _, k := range []string{"system.cpu.util", "vfs.fs.size[/,pused]", "app.queue"} {
				var vals []string
				for ts := start; ts <= end; ts += step {
					if v, ok := value(names[id], k, ts, start); ok {
						vals = append(vals, fmt.Sprintf(`[%d,"%g"]`, ts, v))
					}
				}
				res = append(res, fmt.Sprintf(`{"metric":{"host_id":%q,"key":%q},"values":[%s]}`, id, k, strings.Join(vals, ",")))
			}
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()
	s := NewService(pool, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Analyse"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []ItemInput{
		{Key: "system.cpu.util", Name: "CPU", Type: "simple", ValueType: "float", Units: "%", Delay: "1m"},
		{Key: "vfs.fs.size[/,pused]", Name: "Schijf", Type: "simple", ValueType: "float", Units: "%", Delay: "1m"},
		{Key: "app.queue", Name: "Wachtrij", Type: "simple", ValueType: "unsigned", Delay: "1m"},
	} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, it); err != nil {
			t.Fatal(err)
		}
	}
	hosts := map[string]Host{}
	for _, n := range []string{"a", "b"} {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: n, Address: "192.0.2.1", Mode: "cf"})
		if err != nil {
			t.Fatal(err)
		}
		hid := h.ID
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &hid}); err != nil {
			t.Fatal(err)
		}
		hosts[n], names[h.ID.String()] = h, n
	}

	if _, err := s.Analyze(ctx, nil, AnalysisInput{Range: "2d"}); err == nil {
		t.Error("unknown range accepted")
	}
	res, err := s.Analyze(ctx, nil, AnalysisInput{Range: "7d"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Series != 6 || res.Step != 3600 {
		t.Fatalf("series %d step %d", res.Series, res.Step)
	}
	var spike *Anomaly
	for i, a := range res.Anomalies {
		if a.Host == "b" && a.Key == "system.cpu.util" && a.At.Unix() == spikeAt {
			spike = &res.Anomalies[i]
		}
		if a.Key == "vfs.fs.size[/,pused]" && a.Host == "b" {
			t.Errorf("flat disk is an anomaly: %+v", a)
		}
	}
	if spike == nil || spike.Score < 4 || spike.Seasonal != "daily" {
		t.Fatalf("spike not found: %+v", res.Anomalies)
	}
	if len(res.Forecasts) == 0 || res.Forecasts[0].Host != "a" || res.Forecasts[0].Key != "vfs.fs.size[/,pused]" ||
		res.Forecasts[0].DaysLeft == nil || *res.Forecasts[0].DaysLeft < 10 || *res.Forecasts[0].DaysLeft > 16 || *res.Forecasts[0].Limit != 100 {
		t.Fatalf("forecast: %+v", res.Forecasts)
	}
	// Only host b, only the cpu: no disk forecast.
	only, err := s.Analyze(ctx, nil, AnalysisInput{Range: "7d", HostIDs: []uuid.UUID{hosts["b"].ID}, Key: "system.cpu.*"})
	if err != nil || only.Series != 1 || len(only.Forecasts) != 0 {
		t.Fatalf("filtered: %+v %v", only, err)
	}

	cor, err := s.Correlate(ctx, nil, CorrelationInput{HostID: hosts["a"].ID, Key: "system.cpu.util", Range: "7d"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range cor.Items {
		if c.Key == "app.queue" && c.Host == "a" {
			found = c.Lag == 3600 && c.R > 0.9
		}
		if c.Key == "vfs.fs.size[/,pused]" {
			t.Errorf("growing disk correlates: %+v", c)
		}
	}
	if !found || cor.Compared != 5 {
		t.Fatalf("correlation: %+v", cor)
	}
	if _, err := s.Correlate(ctx, nil, CorrelationInput{HostID: hosts["a"].ID, Key: "missing", Range: "7d"}); err != ErrNotFound {
		t.Errorf("missing item: %v", err)
	}

	// Problems: each time the database goes down the app follows within a
	// minute; the disk problem is on its own.
	for i := range 4 {
		at := time.Now().Add(-time.Duration(i+1) * 24 * time.Hour)
		for _, p := range []struct {
			host uuid.UUID
			name string
			at   time.Time
		}{
			{hosts["a"].ID, "Database down", at},
			{hosts["b"].ID, fmt.Sprintf("App antwoordt %d ms", 900+i), at.Add(40 * time.Second)},
			{hosts["a"].ID, "Schijf vol", at.Add(3 * time.Hour)},
		} {
			if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity, opened_at, resolved_at) VALUES ($1, $2, 3, $3, $3)`, p.host, p.name, p.at); err != nil {
				t.Fatal(err)
			}
		}
	}
	pairs, err := s.RelatedProblems(ctx, nil, "30d", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(pairs) != 1 || pairs[0].First != "Database down" || pairs[0].SecondHost != "b" || pairs[0].Together != 4 || pairs[0].Confidence != 1 {
		t.Fatalf("pairs: %+v", pairs)
	}
	// A scope without access to any host sees no pairs.
	none, err := s.RelatedProblems(ctx, &Scope{HostTags: []Tag{{Tag: "team", Value: "x"}}, restricted: true}, "30d", 5)
	if err != nil || len(none) != 0 {
		t.Fatalf("restricted pairs: %+v %v", none, err)
	}
}
