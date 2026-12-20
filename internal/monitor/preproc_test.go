package monitor

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestPreprocessSteps(t *testing.T) {
	prom := "# HELP http_requests_total Requests.\n# TYPE http_requests_total counter\n" +
		"http_requests_total{code=\"200\",method=\"get\"} 1027\nhttp_requests_total{code=\"500\",method=\"get\"} 3\nup 1\n"
	cases := []struct {
		st        Step
		in, want  string
		wantError string
	}{
		{Step{Type: "MULTIPLIER", Parameters: []string{"8"}}, "2.5", "20", ""},
		{Step{Type: "RTRIM", Parameters: []string{" \n"}}, "ok \n", "ok", ""},
		{Step{Type: "REGEX", Parameters: []string{`version (\d+)\.(\d+)`, `\1\2`}}, "nginx version 1.25", "125", ""},
		{Step{Type: "BOOL_TO_DECIMAL"}, "Running", "1", ""},
		{Step{Type: "HEX_TO_DECIMAL"}, "0xff", "255", ""},
		{Step{Type: "OCTAL_TO_DECIMAL"}, "17", "15", ""},
		{Step{Type: "STR_REPLACE", Parameters: []string{`\n`, ","}}, "a\nb", "a,b", ""},
		{Step{Type: "JSONPATH", Parameters: []string{"$.a.b"}}, `{"a":{"b":7}}`, "7", ""},
		{Step{Type: "IN_RANGE", Parameters: []string{"0", "100"}}, "150", "", "ligt boven"},
		{Step{Type: "MATCHES_REGEX", Parameters: []string{"^ok"}}, "fail", "", "past niet"},
		{Step{Type: "CHECK_JSON_ERROR", Parameters: []string{"$.error"}}, `{"error":"bad token"}`, "", "bad token"},
		{Step{Type: "JAVASCRIPT", Parameters: []string{"return JSON.parse(value).n * 2;"}}, `{"n":21}`, "42", ""},
		{Step{Type: "JAVASCRIPT", Parameters: []string{"throw 'nope';"}}, "x", "", "nope"},
		{Step{Type: "JAVASCRIPT", Parameters: []string{"while (true) {}"}}, "x", "", "5 s"},
		{Step{Type: "PROMETHEUS_PATTERN", Parameters: []string{`http_requests_total{code="200"}`, "value", ""}}, prom, "1027", ""},
		{Step{Type: "PROMETHEUS_PATTERN", Parameters: []string{`http_requests_total{code=~"[25]00"}`, "function", "sum"}}, prom, "1030", ""},
		{Step{Type: "PROMETHEUS_PATTERN", Parameters: []string{`http_requests_total`, "value", ""}}, prom, "", "2 regels"},
		{Step{Type: "PROMETHEUS_PATTERN", Parameters: []string{`{__name__="up"}`, "", ""}}, prom, "1", ""},
		{Step{Type: "CSV_TO_JSON", Parameters: []string{",", `"`, "1"}}, "name,size\nroot,10\n", `[{"name":"root","size":"10"}]`, ""},
		{Step{Type: "XMLPATH"}, "<a/>", "", "niet ondersteund"},
	}
	for _, c := range cases {
		got, _, err := stepValue(c.st, c.in, &ppState{}, time.Now())
		if c.wantError != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantError) {
				t.Errorf("%s: error %v, want %q", c.st.Type, err, c.wantError)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got %q %v, want %q", c.st.Type, got, err, c.want)
		}
	}
	js, err := promToJSON(prom, `up`)
	if err != nil || !strings.Contains(js, `"name":"up"`) || strings.Contains(js, "http_requests") {
		t.Errorf("prometheus to json %s %v", js, err)
	}
}

func TestPreprocessState(t *testing.T) {
	s := NewService(nil, nil, nil)
	h := uuid.New()
	t0 := time.Now()
	run := func(steps []Step, v string, at time.Time) ppResult {
		return s.preprocess(h, "k", steps, v, "", at, func(x string) string { return x })
	}
	perSec := []Step{{Type: "CHANGE_PER_SECOND"}}
	if r := run(perSec, "100", t0); !r.discard {
		t.Fatalf("first value %+v", r)
	}
	if r := run(perSec, "160", t0.Add(30*time.Second)); r.value != "2" {
		t.Fatalf("per second %+v", r)
	}
	hb := []Step{{Type: "DISCARD_UNCHANGED_HEARTBEAT", Parameters: []string{"1h"}}}
	s2 := NewService(nil, nil, nil)
	r1 := s2.preprocess(h, "x", hb, "up", "", t0, func(x string) string { return x })
	r2 := s2.preprocess(h, "x", hb, "up", "", t0.Add(time.Minute), func(x string) string { return x })
	r3 := s2.preprocess(h, "x", hb, "up", "", t0.Add(2*time.Hour), func(x string) string { return x })
	if r1.discard || !r2.discard || r3.discard {
		t.Fatalf("heartbeat %+v %+v %+v", r1, r2, r3)
	}
	// Error handlers.
	custom := []Step{{Type: "JSONPATH", Parameters: []string{"$.x"}, ErrorHandler: "CUSTOM_VALUE", ErrorHandlerParams: "0"}}
	if r := run(custom, `{}`, t0); r.value != "0" || r.err != "" {
		t.Fatalf("custom value %+v", r)
	}
	if r := run([]Step{{Type: "MULTIPLIER", Parameters: []string{"2"}, ErrorHandler: "DISCARD_VALUE"}}, "abc", t0); !r.discard {
		t.Fatalf("discard %+v", r)
	}
	ns := []Step{{Type: "CHECK_NOT_SUPPORTED", ErrorHandler: "CUSTOM_VALUE", ErrorHandlerParams: "-1"}}
	if r := s.preprocess(h, "k2", ns, "", "agent weg", t0, func(x string) string { return x }); r.value != "-1" || r.err != "" {
		t.Fatalf("not supported %+v", r)
	}
}

func TestMapValue(t *testing.T) {
	vm := ValueMap{Name: "Service state", Mappings: []ValueMapMapping{
		{Value: "0", NewValue: "Down"}, {Value: "1", NewValue: "Up"},
		{Type: "IN_RANGE", Value: "2-5,9", NewValue: "Degraded"},
		{Type: "REGEXP", Value: "^err", NewValue: "Error"},
		{Type: "DEFAULT", NewValue: "Unknown"},
	}}
	for in, want := range map[string]string{"1": "Up", "4": "Degraded", "9": "Degraded", "error x": "Error", "7": "Unknown"} {
		if got := mapValue(vm, in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// TestDependentAndCalculated reads a master item through the agent, feeds
// two dependent items through JSONPath, computes a calculated item from
// them and shows the value map in Latest data.
func TestDependentAndCalculated(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('calc-01', 'web') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "App", ValueMaps: []ValueMap{{Name: "State", Mappings: []ValueMapMapping{{Value: "1", NewValue: "Up"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []ItemInput{
		{Key: "app.stats", Type: "agent", ValueType: "text"},
		{Key: "app.used", Type: "dependent", MasterKey: "app.stats", Preprocessing: []Step{{Type: "JSONPATH", Parameters: []string{"$.used"}}}},
		{Key: "app.total", Type: "dependent", MasterKey: "app.stats", Preprocessing: []Step{{Type: "JSONPATH", Parameters: []string{"$.total"}}}},
		{Key: "app.state", Type: "dependent", MasterKey: "app.stats", ValueType: "unsigned", ValueMap: "State", Preprocessing: []Step{{Type: "JSONPATH", Parameters: []string{"$.state"}}}},
		{Key: "app.pused", Type: "calculated", Params: map[string]any{"params": "last(//app.used)/last(//app.total)*100"}},
	} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, it); err != nil {
			t.Fatal(it.Key, err)
		}
	}
	h, _ := s.CreateHost(ctx, admin, HostInput{Name: "calc-01", Address: "192.0.2.50", Mode: "cf"})
	if _, err := pool.Exec(ctx, `UPDATE mon_hosts SET node_id = $2, kind = 'node' WHERE id = $1`, h.ID, node); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: `{"used":25,"total":200,"state":1}`})
		}
		return res, nil
	})
	now := time.Now()
	s.eng.started = now.Add(-time.Hour)
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	// The calculated item may run before the dependents in the first
	// round; the next round has them.
	s.eng.mu.Lock()
	delete(s.eng.due, itemRef{h.ID, "app.pused"})
	s.eng.mu.Unlock()
	if err := s.Tick(ctx, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	vals, err := s.LatestValues(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ItemValue{}
	for _, v := range vals {
		got[v.Key] = v
	}
	if got["app.used"].Value != "25" || got["app.total"].Value != "200" || got["app.pused"].Value != "12.5000" {
		t.Fatalf("values %+v", vals)
	}
	if got["app.state"].Mapped != "Up" {
		t.Fatalf("value map %+v", got["app.state"])
	}
}
