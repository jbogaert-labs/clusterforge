package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// What an expression looks back on: a period in time, a number of values,
// or nothing when the last value is enough.
func TestLookbacks(t *testing.T) {
	macros := func(name, _ string) (string, bool) {
		if name == "{$PERIOD}" {
			return "15m", true
		}
		return "", false
	}
	for expr, want := range map[string][]lookback{
		`last(/T/a)>1`:                                   nil,
		`last(/T/a,#3)>1`:                                {{"a", 0, 3}},
		`avg(/T/a,1h)>1 and max(/T/b,#3)=0`:              {{"a", time.Hour, 0}, {"b", 0, 3}},
		`avg(/T/a,{$PERIOD})>1`:                          {{"a", 15 * time.Minute, 0}},
		`avg(/T/a,{$NOT.SET})>1`:                         nil,
		`change(/T/a)<>0 or prev(/T/b)=1`:                {{"a", 0, 2}, {"b", 0, 2}},
		`nodata(/T/a,5m)=1 and hasdata(/T/b,5m)=1`:       nil,
		`find(/T/a,,"like","x")=1`:                       nil,
		`find(/T/a,10m,"like","x")=1`:                    {{"a", 10 * time.Minute, 0}},
		`timeleft(/T/a,6h,100)<3600`:                     {{"a", 6 * time.Hour, 0}},
		`not (count(/T/a,5m)>=3) and -min(/T/b,2m)<0`:    {{"a", 5 * time.Minute, 0}, {"b", 2 * time.Minute, 0}},
		`count(max_foreach(/T/a,3m))>=2`:                 {{"a", 3 * time.Minute, 0}},
		`count(last_foreach(/T/a,3m))>=2`:                nil,
		`abs(avg(/T/a,10m)-last(/T/a))>5 and info(/T/a)`: {{"a", 10 * time.Minute, 0}},
	} {
		e, err := ParseExpression(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if got := e.lookbacks(macros); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", expr, got, want)
		}
	}
}

// fakeStore answers /api/v1/export from the samples it was given, as
// VictoriaMetrics does: one JSON line per series that has samples in the
// period.
type fakeStore struct {
	mu      sync.Mutex
	samples map[itemRef][]metricSample
	// asked is, per item, the periods that were asked for.
	asked map[itemRef][]time.Duration
	calls int
	down  bool
	at    time.Time
}

type metricSample struct {
	at time.Time
	v  float64
}

var selectorRe = regexp.MustCompile(`^cfmon_value\{host_id="([0-9a-f-]+)",key=(".*")\}$`)

func (f *fakeStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.down {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path != "/api/v1/export" || r.ParseForm() != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	start, err1 := strconv.ParseFloat(r.PostForm.Get("start"), 64)
	end, err2 := strconv.ParseFloat(r.PostForm.Get("end"), 64)
	if err1 != nil || err2 != nil {
		http.Error(w, "bad period", http.StatusBadRequest)
		return
	}
	from, to := time.UnixMilli(int64(start*1000)), time.UnixMilli(int64(end*1000))
	enc := json.NewEncoder(w)
	for _, sel := range r.PostForm["match[]"] {
		m := selectorRe.FindStringSubmatch(sel)
		if m == nil {
			http.Error(w, "bad selector "+sel, http.StatusBadRequest)
			return
		}
		key, err := strconv.Unquote(m[2])
		if err != nil {
			http.Error(w, "bad selector "+sel, http.StatusBadRequest)
			return
		}
		ref := itemRef{uuid.MustParse(m[1]), key}
		f.asked[ref] = append(f.asked[ref], f.at.Sub(from).Round(time.Second))
		var ts []int64
		var vs []float64
		for _, s := range f.samples[ref] {
			if !s.at.Before(from) && !s.at.After(to) {
				ts, vs = append(ts, s.at.UnixMilli()), append(vs, s.v)
			}
		}
		if len(ts) == 0 {
			continue
		}
		_ = enc.Encode(map[string]any{"metric": map[string]string{"__name__": valueMetric, "host_id": m[1], "key": key}, "values": vs, "timestamps": ts})
	}
}

// After a start the engine reads back, from the metrics store, the values
// its triggers and calculated items look back on: a rule over a period
// decides in the first round instead of waiting for the period to pass.
func TestReadBackHistory(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	sev := func(n int) *int { return &n }
	newService := func() *Service { return NewService(pool, events.NewWriter(store.New(pool), log), log) }
	s := newService()

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "T", Macros: []Macro{{Macro: "{$CPU.PERIOD}", Value: "1h"}}})
	if err != nil {
		t.Fatal(err)
	}
	const disk = `vfs.fs.size["/data \"x\"",pused]`
	for _, it := range []ItemInput{
		{Key: "cpu", Type: "trap", ValueType: "float"},
		{Key: "ping", Type: "trap", ValueType: "unsigned", Delay: "30s"},
		{Key: disk, Type: "trap", ValueType: "float"},
		{Key: "state", Type: "trap", ValueType: "text"},
		{Key: "idle", Type: "trap", ValueType: "float"},
		{Key: "cpu.avg", Type: "calculated", ValueType: "float", Params: map[string]any{"params": "avg(//cpu,30m)"}},
	} {
		if _, err := s.CreateItem(ctx, admin, tpl.ID, it); err != nil {
			t.Fatalf("%s: %v", it.Key, err)
		}
	}
	for _, tr := range []TriggerInput{
		{Name: "CPU high", Expression: "avg(/T/cpu,{$CPU.PERIOD})>90", Severity: sev(3)},
		{Name: "No answer", Expression: "max(/T/ping,#3)=0", Severity: sev(4)},
		{Name: "Disk fills up", Expression: "min(/T/" + disk + ",6h)>80", RecoveryExpression: "max(/T/" + disk + ",10m)<70", Severity: sev(3)},
		{Name: "Error in state", Expression: `find(/T/state,10m,"like","error")=1`, Severity: sev(2)},
		{Name: "Average high", Expression: "last(/T/cpu.avg)>90", Severity: sev(2)},
		{Name: "Idle", Expression: "last(/T/idle)>0", Severity: sev(1)},
		{Name: "State changed", Expression: "change(/T/state)<>0", Severity: sev(1)},
	} {
		if _, err := s.CreateTrigger(ctx, admin, tpl.ID, tr); err != nil {
			t.Fatalf("%s: %v", tr.Name, err)
		}
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "web-1", Address: "192.0.2.10", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Truncate(time.Millisecond)
	vm := &fakeStore{samples: map[itemRef][]metricSample{}, asked: map[itemRef][]time.Duration{}, at: now}
	srv := httptest.NewServer(vm)
	defer srv.Close()
	// What the store holds from before the restart: CPU at 95 every
	// minute for two hours, ping failing, the disk above 80%.
	for i := 120; i >= 1; i-- {
		at := now.Add(-time.Duration(i) * time.Minute)
		vm.samples[itemRef{h.ID, "cpu"}] = append(vm.samples[itemRef{h.ID, "cpu"}], metricSample{at, 95})
		vm.samples[itemRef{h.ID, disk}] = append(vm.samples[itemRef{h.ID, disk}], metricSample{at, 85.5})
	}
	for i := 6; i >= 1; i-- {
		vm.samples[itemRef{h.ID, "ping"}] = append(vm.samples[itemRef{h.ID, "ping"}], metricSample{now.Add(-time.Duration(i) * 30 * time.Second), 0})
	}
	// A value of an item nothing looks back on is not asked for.
	vm.samples[itemRef{h.ID, "idle"}] = []metricSample{{now.Add(-time.Minute), 1}}

	openNames := func(s *Service) []string {
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list {
			out = append(out, p.Name)
		}
		sort.Strings(out)
		return out
	}

	// Without a metrics store the engine starts as before: nothing over a
	// period is known, so nothing opens.
	s.eng.started = now
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got := openNames(s); len(got) != 0 || !s.eng.readBack || len(s.eng.reach) != 0 {
		t.Fatalf("without a store: open %v, done %v, reach %v", got, s.eng.readBack, s.eng.reach)
	}

	// A store that does not answer: asked in three rounds, then no more.
	s = newService()
	s.SetMetrics(metrics.NewClient(srv.URL))
	s.eng.started = now
	vm.down = true
	for i := range 5 {
		if err := s.Tick(ctx, now.Add(time.Duration(i)*Round)); err != nil {
			t.Fatal(err)
		}
	}
	if got := openNames(s); len(got) != 0 || !s.eng.readBack || len(s.eng.reach) != 0 || vm.calls != readBackTries {
		t.Fatalf("store down: open %v, done %v, reach %v, asked %d times", got, s.eng.readBack, s.eng.reach, vm.calls)
	}

	// The store answers. One value came in since the start; it is in the
	// store as well and must not count twice.
	s = newService()
	s.SetMetrics(metrics.NewClient(srv.URL))
	s.eng.started = now
	vm.down, vm.calls, vm.asked = false, 0, map[itemRef][]time.Duration{}
	fresh := now.Add(-time.Second)
	s.Record(ctx, h.ID, "cpu", fresh, "95", "")
	s.Record(ctx, h.ID, "state", fresh, "all fine", "")
	vm.samples[itemRef{h.ID, "cpu"}] = append(vm.samples[itemRef{h.ID, "cpu"}], metricSample{fresh, 95})
	if err := s.Tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	// The three numeric items a period is asked of, in one request with
	// the longest of their periods. The text item, the item nothing looks
	// back on and the calculated item (its trigger reads the last value)
	// are not asked for.
	longest := []time.Duration{6*time.Hour + historySlack}
	wantAsked := map[itemRef][]time.Duration{{h.ID, "cpu"}: longest, {h.ID, "ping"}: longest, {h.ID, disk}: longest}
	if !reflect.DeepEqual(vm.asked, wantAsked) || vm.calls != 1 {
		t.Errorf("asked %v in %d calls, want %v in one", vm.asked, vm.calls, wantAsked)
	}
	hist := s.eng.history[h.ID]
	if n := len(hist["cpu"]); n != 121 || !hist["cpu"][0].At.Equal(fresh) || hist["cpu"][0].Value != "95" || !hist["cpu"][120].At.Equal(now.Add(-120*time.Minute)) {
		t.Errorf("cpu: %d values, newest %+v", n, hist["cpu"][0])
	}
	if !sort.SliceIsSorted(hist["cpu"], func(i, j int) bool { return hist["cpu"][i].At.After(hist["cpu"][j].At) }) {
		t.Error("cpu: not newest first")
	}
	if n := len(hist[disk]); n != 120 || hist[disk][0].Value != "85.5" {
		t.Errorf("disk: %d values, newest %+v", n, hist[disk])
	}
	if len(hist["ping"]) != 6 || len(hist["state"]) != 1 || len(hist["idle"]) != 0 {
		t.Errorf("ping %d, state %d, idle %d", len(hist["ping"]), len(hist["state"]), len(hist["idle"]))
	}
	from := now.Add(-6*time.Hour - historySlack)
	wantReach := map[itemRef]time.Time{{h.ID, "cpu"}: from, {h.ID, "ping"}: from, {h.ID, disk}: from}
	if !reflect.DeepEqual(s.eng.reach, wantReach) || !s.eng.readBack {
		t.Errorf("reach %v, done %v", s.eng.reach, s.eng.readBack)
	}
	// The first round decides: the rules over a period on what was read
	// back, the calculated item on its average over half an hour.
	want := []string{"Average high", "CPU high", "Disk fills up", "No answer"}
	if got := openNames(s); !reflect.DeepEqual(got, want) {
		t.Errorf("open after the first round: %v, want %v", got, want)
	}
	// The next round asks nothing.
	if err := s.Tick(ctx, now.Add(Round)); err != nil {
		t.Fatal(err)
	}
	if vm.calls != 1 {
		t.Errorf("asked again: %d calls", vm.calls)
	}

	// A restart without a metrics store: the last value of every item a
	// trigger reads comes back from the database, so a change that came
	// with the restart is seen. A period is not known.
	old := s
	s = newService()
	later := now.Add(10 * time.Minute)
	s.eng.started = later
	if err := s.Tick(ctx, later); err != nil {
		t.Fatal(err)
	}
	hist = s.eng.history[h.ID]
	if len(hist["state"]) != 1 || hist["state"][0].Value != "all fine" || !hist["state"][0].At.Equal(fresh) ||
		len(hist["cpu"]) != 1 || hist["cpu"][0].Value != "95" || len(hist["cpu.avg"]) != 1 || len(hist["idle"]) != 0 || len(s.eng.reach) != 0 {
		t.Errorf("last values after a restart: state %+v, cpu %+v, cpu.avg %+v, idle %+v, reach %v", hist["state"], hist["cpu"], hist["cpu.avg"], hist["idle"], s.eng.reach)
	}
	// Read back once: a second round adds nothing.
	if err := s.Tick(ctx, later.Add(Round)); err != nil {
		t.Fatal(err)
	}
	if len(s.eng.history[h.ID]["state"]) != 1 {
		t.Errorf("state after a second round: %+v", s.eng.history[h.ID]["state"])
	}
	s.Record(ctx, h.ID, "state", later.Add(2*Round), "error: disk", "")
	if err := s.Tick(ctx, later.Add(2*Round)); err != nil {
		t.Fatal(err)
	}
	if got := openNames(s); !slices.Contains(got, "State changed") || !slices.Contains(got, "Error in state") {
		t.Errorf("open after a change over the restart: %v", got)
	}
	s = old

	// A host that started over after a maintenance window without data
	// collection counts its periods from then, whatever was read back.
	if s.reachOf(h.ID, now) == nil {
		t.Fatal("no reach for the host")
	}
	s.eng.collectFrom = map[uuid.UUID]time.Time{h.ID: now.Add(time.Minute)}
	if s.reachOf(h.ID, now) != nil {
		t.Error("reach for a host that started over")
	}
	s.eng.collectFrom = nil

	// More values than the engine keeps: the newest stay, and the history
	// reaches as far as the oldest of them.
	var many []metricSample
	for i := historyMaxRows + 500; i >= 1; i-- {
		many = append(many, metricSample{now.Add(-time.Duration(i) * 5 * time.Second), float64(i)})
	}
	ref := itemRef{h.ID, "busy"}
	added := s.mergeHistory([]itemRef{ref}, []metrics.Stored{toStored(ref, many)}, now.Add(-6*time.Hour), now)
	busy := s.eng.history[h.ID]["busy"]
	if added != historyMaxRows || len(busy) != historyMaxRows || busy[0].Value != "1" || !s.eng.reach[ref].Equal(busy[len(busy)-1].At) {
		t.Errorf("many values: added %d, kept %d, newest %+v, reach %v", added, len(busy), busy[0], s.eng.reach[ref])
	}
	// Nothing stored: the history is known to be empty that far back.
	none := itemRef{h.ID, "none"}
	if added := s.mergeHistory([]itemRef{none}, nil, from, now); added != 0 || !s.eng.reach[none].Equal(from) || len(s.eng.history[h.ID]["none"]) != 0 {
		t.Errorf("nothing stored: added %d, reach %v", added, s.eng.reach[none])
	}
}

func toStored(ref itemRef, samples []metricSample) metrics.Stored {
	st := metrics.Stored{Labels: map[string]string{"host_id": ref.host.String(), "key": ref.key}}
	for _, s := range samples {
		st.Timestamps, st.Values = append(st.Timestamps, s.at.UnixMilli()), append(st.Values, s.v)
	}
	return st
}

// A cluster trigger knows a period when the history of every host that has
// the item reaches that far.
func TestReachEach(t *testing.T) {
	a, b, c := &engHost{id: uuid.New()}, &engHost{id: uuid.New()}, &engHost{id: uuid.New()}
	tpl := uuid.New()
	a.templates, b.templates = []uuid.UUID{tpl}, []uuid.UUID{tpl}
	cfg := &engConfig{hosts: []*engHost{a, b, c}, items: []engItem{{key: "up", templateID: &tpl, valueType: "unsigned"}}}
	now := time.Now()
	s := &Service{}
	s.eng.history = map[uuid.UUID]map[string][]Sample{}
	r := &evalRound{s: s, cfg: cfg, started: now}
	reach := r.reachEach([]*engHost{a, b, c})
	if got := reach("up"); !got.IsZero() {
		t.Errorf("nothing read back: %v", got)
	}
	s.eng.reach = map[itemRef]time.Time{{a.id, "up"}: now.Add(-time.Hour)}
	if got := reach("up"); !got.IsZero() {
		t.Errorf("one of two hosts read back: %v", got)
	}
	// c does not have the item and does not count; the history reaches as
	// far as that of the host with the least.
	s.eng.reach[itemRef{b.id, "up"}] = now.Add(-10 * time.Minute)
	if got := reach("up"); !got.Equal(now.Add(-10 * time.Minute)) {
		t.Errorf("both hosts read back: %v", got)
	}
	s.eng.collectFrom = map[uuid.UUID]time.Time{a.id: now.Add(time.Minute)}
	if got := reach("up"); !got.IsZero() {
		t.Errorf("a host started over: %v", got)
	}
}
