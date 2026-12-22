package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/odata"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/google/uuid"
)

// TestBIRows covers the tables of the BI feed: items with their last
// value, problems with their duration, and trends read per host with Time
// at the start of the hour, narrowed by the filter.
func TestBIRows(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	var queries []string
	hour := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC).Unix()
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q := r.Form.Get("query")
		queries = append(queries, q)
		v := map[string]string{"min": "10", "avg": "20", "max": "30"}[q[:3]]
		var res []string
		for _, m := range regexp.MustCompile(`[0-9a-f-]{36}`).FindAllString(q, -1) {
			res = append(res, fmt.Sprintf(`{"metric":{"host_id":%q,"key":"cpu.util"},"values":[[%d,%q],[%d,%q]]}`, m, hour, v, hour+3600, v))
			res = append(res, fmt.Sprintf(`{"metric":{"host_id":%q,"key":"not.an.item"},"values":[[%d,"1"]]}`, m, hour))
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[%s]}}`, strings.Join(res, ","))
	}))
	defer vm.Close()
	s := NewService(pool, nil, nil)
	s.SetMetrics(metrics.NewClient(vm.URL))

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "CPU"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "cpu.util", Name: "CPU", Type: "simple", ValueType: "float", Units: "%", Delay: "1m"}); err != nil {
		t.Fatal(err)
	}
	var hosts []Host
	for _, name := range []string{"web", "db"} {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.1", Mode: "cf"})
		if err != nil {
			t.Fatal(err)
		}
		hid := h.ID
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &hid}); err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_item_values (host_id, key, value, clock, error, checked_at) VALUES ($1, 'cpu.util', '12.5', now(), '', now())`, hosts[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity, opened_at, resolved_at) VALUES
		($1, 'CPU hoog', 4, now() - interval '2 hours', now() - interval '1 hour'),
		($1, 'Oud', 2, now() - interval '200 days', now() - interval '199 days')`, hosts[0].ID); err != nil {
		t.Fatal(err)
	}

	parse := func(set, qs string) *odata.Query {
		es, _ := BIFeed.Set(set)
		v, _ := url.ParseQuery(qs)
		q, err := odata.Parse(es, v)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	now := time.Now()

	items, err := s.BIRows(ctx, "Items", parse("Items", ""), nil, now)
	if err != nil || len(items) != 2 {
		t.Fatalf("items: %v %v", items, err)
	}
	for _, r := range items {
		if r[2] == "web" && (r[7] != 12.5 || r[4] != "%") {
			t.Errorf("web item: %v", r)
		}
		if r[2] == "db" && r[7] != nil {
			t.Errorf("db item has no value: %v", r)
		}
	}

	probs, err := s.BIRows(ctx, "Problems", nil, nil, now)
	if err != nil || len(probs) != 1 || probs[0][7] != "High" || probs[0][11] != false {
		t.Fatalf("problems (last 90 days): %v %v", probs, err)
	}
	if d := probs[0][10].(float64); d < 3500 || d > 3700 {
		t.Errorf("duration %v", d)
	}
	old, err := s.BIRows(ctx, "Problems", parse("Problems", "$filter=OpenedAt ge "+now.AddDate(-1, 0, 0).UTC().Format(time.RFC3339)), nil, now)
	if err != nil || len(old) != 2 {
		t.Fatalf("problems (one year): %d %v", len(old), err)
	}

	q := parse("HourlyTrends", fmt.Sprintf("$filter=HostId eq %s and Time ge 2026-12-20T00:00:00Z and Time lt 2026-12-21T00:00:00Z", hosts[0].ID))
	trends, err := s.BIRows(ctx, "HourlyTrends", q, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(trends) != 2 || trends[0][3] != "web" || trends[0][6] != 10.0 || trends[0][7] != 20.0 || trends[0][8] != 30.0 {
		t.Fatalf("trends: %v", trends)
	}
	if at := trends[0][2].(time.Time); !at.Equal(time.Unix(hour, 0).Add(-time.Hour)) {
		t.Errorf("time %v", at)
	}
	if len(queries) != 3 || !strings.Contains(queries[0], `min_over_time(cfmon_value{host_id="`+hosts[0].ID.String()+`"}[3600s])`) {
		t.Fatalf("queries %v", queries)
	}

	// Too long a range is refused.
	_, err = s.BIRows(ctx, "HourlyTrends", parse("HourlyTrends", "$filter=Time ge 2026-01-01"), nil, now)
	var be *BIError
	if !errors.As(err, &be) {
		t.Fatalf("long range: %v", err)
	}

	// The cache answers the next page without reading again.
	n := len(queries)
	for range 2 {
		if _, err := s.BIQuery(ctx, "HourlyTrends", q, nil, "token"); err != nil {
			t.Fatal(err)
		}
	}
	if len(queries) != n+3 {
		t.Errorf("cache: %d queries", len(queries)-n)
	}
}
