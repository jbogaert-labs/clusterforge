package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The rule for the graphics cards: what it asks of the agent, how heavy
// its two alerts are, and what a container that borrows a card leaves to
// the machine the card sits in.
func TestGPURules(t *testing.T) {
	const ln = "ClusterForge Linux-node"
	rule := shippedRule(t, ln, "cf.gpu.discovery")
	if rule.Type != "agent" || rule.Lifetime != "7d" {
		t.Fatalf("the cards are read by the agent and kept for a week: %q %q", rule.Type, rule.Lifetime)
	}
	const lost, hot = "GPU {#GPU} is niet meer zichtbaar", "GPU {#GPU}: temperatuur hoog"
	triggers := map[string]TriggerInput{}
	for _, tr := range rule.TriggerPrototypes {
		triggers[tr.Name] = tr
	}
	if len(triggers) != 2 || *triggers[lost].Severity != 4 || *triggers[hot].Severity != 2 {
		t.Fatalf("rules: %+v", triggers)
	}
	// A card that was taken out on purpose can be closed by hand.
	if !triggers[lost].ManualClose {
		t.Errorf("lost: %+v", triggers[lost])
	}
	if shippedMacro(ln, "{$GPU.TEMP.MAX}") != "85" || shippedMacro(ln, "{$GPU.LOST.CONTROL}") != "1" {
		t.Errorf("macros: %q %q", shippedMacro(ln, "{$GPU.TEMP.MAX}"), shippedMacro(ln, "{$GPU.LOST.CONTROL}"))
	}
	items := map[string]string{}
	for _, it := range rule.ItemPrototypes {
		_, params := protocol.ParseItemKey(it.Key)
		if it.Type != "agent" || len(params) != 2 || params[0] != "{#GPUID}" {
			t.Errorf("item %+v", it)
			continue
		}
		items[it.Name] = params[1]
	}
	if len(items) != 8 {
		t.Fatalf("items: %v", items)
	}
	// What is left out where: nothing on the machine, the numbers and the
	// temperature rule in a container. There a card that is gone weighs a
	// step less: the machine it sits in is where it hurts everyone.
	for where, want := range map[string][]string{
		"machine":   {},
		"container": {"temperature", "util", "memory.used", "memory.total", "power", "users", hot},
	} {
		out := map[string]bool{}
		severity := *triggers[lost].Severity
		for _, o := range rule.Overrides {
			if ok, err := o.Filter.matches(map[string]string{"{#GPU}": "0", "{#GPUWHERE}": where}, func(s string) string { return s }); err != nil {
				t.Fatal(err)
			} else if !ok {
				continue
			}
			for _, op := range o.Operations {
				if op.Object == "trigger_prototype" && op.Value == lost && op.Operator == "EQUAL" && op.Discover == nil && op.Severity != nil {
					severity = *op.Severity
					continue
				}
				if op.Discover == nil || *op.Discover || op.Operator != "EQUAL" {
					t.Errorf("%s: operation %+v", o.Name, op)
					continue
				}
				switch op.Object {
				case "item_prototype":
					what, ok := items[op.Value]
					if !ok {
						t.Errorf("%s leaves out the item %q, which the rule does not have", o.Name, op.Value)
					}
					out[what] = true
				case "trigger_prototype":
					if _, ok := triggers[op.Value]; !ok {
						t.Errorf("%s leaves out the trigger %q, which the rule does not have", o.Name, op.Value)
					}
					out[op.Value] = true
				}
			}
		}
		if len(out) != len(want) {
			t.Errorf("a card in a %s leaves out %v, want %v", where, out, want)
		}
		if want := map[string]int{"machine": 4, "container": 3}[where]; severity != want {
			t.Errorf("a card that is gone from a %s has severity %d, want %d", where, severity, want)
		}
		for _, w := range want {
			if !out[w] {
				t.Errorf("a card in a %s keeps %q", where, w)
			}
		}
		// No rule that is kept reads an item that is left out.
		for name, tr := range triggers {
			if out[name] {
				continue
			}
			for what := range out {
				if strings.Contains(tr.Expression, "cf.gpu[{#GPUID},"+what+"]") {
					t.Errorf("a card in a %s: %s reads %s, which is left out there", where, name, what)
				}
			}
		}
	}
}

// gpuLab is one node with a graphics card, the stand-in for its agent and
// the engine that watches it, minute by minute.
type gpuLab struct {
	t     *testing.T
	ctx   context.Context
	s     *Service
	db    *pgxpool.Pool
	admin events.Actor
	host  uuid.UUID
	now   time.Time
	where string

	mu    sync.Mutex
	agent map[string]string
	asked map[string]int
}

const (
	gpuCard     = "GPU-5f6c1d4e-0000-4000-8000-000000000001"
	gpuMismatch = "Failed to initialize NVML: Driver/library version mismatch"
	gpuLost     = "GPU 0 is niet meer zichtbaar"
	gpuHot      = "GPU 0: temperatuur hoog"
)

func gpuKey(what string) string { return "cf.gpu[" + gpuCard + "," + what + "]" }

// newGPULab makes the node with the template ClusterForge Linux-node and a
// card that is fine. where is what the agent says of the card: machine, or
// container for a node that borrows it from its host.
func newGPULab(t *testing.T, where string) *gpuLab {
	t.Helper()
	pool := storetest.DB(t)
	ctx := context.Background()
	l := &gpuLab{t: t, ctx: ctx, db: pool, where: where, agent: map[string]string{}, asked: map[string]int{},
		admin: events.Actor{Type: "user", ID: uuid.NewString()}}
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('gpu1', 'node') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	facts, _ := json.Marshal(protocol.Facts{Hostname: "gpu1", Mounts: &protocol.MountFacts{Other: []string{}}})
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, []any{node}},
		{`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, []any{node, facts}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	l.see("60")
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"node_id":%q},"value":[0,"1"]}]}}`, node.String())
	}))
	t.Cleanup(vm.Close)

	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	s.SetMetrics(metrics.NewClient(vm.URL))
	// A key of the card that is not in the list does not apply, as the
	// agent says of a card it does not see.
	s.SetAgentItems(func(_ context.Context, _ uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		res := protocol.ItemsResponse{}
		for _, q := range req.Items {
			l.asked[q.Key]++
			v, ok := l.agent[q.Key]
			switch {
			case ok:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Value: v})
			case strings.HasPrefix(q.Key, "cf.gpu["):
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "de node ziet deze kaart nu niet", NotApplicable: true})
			default:
				res.Results = append(res.Results, protocol.ItemValue{Key: q.Key, Error: "niet ondersteund in deze test"})
			}
		}
		return res, nil
	})
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	templates, err := s.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	l.host = hosts[0].ID
	for _, tpl := range templates {
		if tpl.Name == "ClusterForge Linux-node" {
			if _, err := s.CreateLink(ctx, l.admin, tpl.ID, LinkInput{HostID: &l.host}); err != nil {
				t.Fatal(err)
			}
		}
	}
	l.s, l.now = s, time.Now()
	s.eng.started = l.now.Add(-2 * time.Hour)
	return l
}

// see is a card the node sees, with this temperature.
func (l *gpuLab) see(temperature string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.agent["cf.gpu.discovery"] = `[{"{#GPUID}":"` + gpuCard + `","{#GPU}":"0","{#GPUNAME}":"NVIDIA GeForce RTX 4060","{#GPUWHERE}":"` + l.where + `"}]`
	for what, v := range map[string]string{"visible": "1", "state": "ok", "temperature": temperature, "util": "35",
		"memory.used": "4530896896", "memory.total": "8589934592", "power": "120.50", "users": "CT 210 llm: ollama 5.2 GiB"} {
		l.agent[gpuKey(what)] = v
	}
}

// lose is a card the node no longer sees.
func (l *gpuLab) lose() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k := range l.agent {
		delete(l.agent, k)
	}
	l.agent["cf.gpu.discovery"] = "[]"
	l.agent[gpuKey("visible")], l.agent[gpuKey("state")] = "0", gpuMismatch
}

// step lets the minutes pass and gives the open problems of the card.
func (l *gpuLab) step(minutes int) map[string]Problem {
	l.t.Helper()
	for range minutes {
		l.now = l.now.Add(time.Minute)
		if err := l.s.Tick(l.ctx, l.now); err != nil {
			l.t.Fatal(err)
		}
	}
	list, err := l.s.ListProblems(l.ctx, false, 0)
	if err != nil {
		l.t.Fatal(err)
	}
	out := map[string]Problem{}
	for _, p := range list {
		if strings.HasPrefix(p.Name, "GPU") {
			out[p.Name] = p
		}
	}
	return out
}

func (l *gpuLab) count(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.asked[key]
}

// lostAt says whether the server no longer finds the card, and whether it
// still knows the card at all.
func (l *gpuLab) lostAt() (marked, known bool) {
	l.t.Helper()
	var n, m int
	if err := l.db.QueryRow(l.ctx, `SELECT count(*), count(lost_at) FROM mon_items WHERE host_id = $1 AND key = $2`, l.host, gpuKey("visible")).Scan(&n, &m); err != nil {
		l.t.Fatal(err)
	}
	return m == 1, n == 1
}

// list names what the discovery made of the card in a table.
func (l *gpuLab) list(table string) string {
	l.t.Helper()
	rows, err := l.db.Query(l.ctx, `SELECT name FROM `+table+` WHERE host_id = $1 AND discovered_by IS NOT NULL AND name LIKE 'GPU%' ORDER BY name`, l.host)
	if err != nil {
		l.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			l.t.Fatal(err)
		}
		out = append(out, n)
	}
	return "\n" + strings.Join(out, "\n") + "\n"
}

func problemNames(m map[string]Problem) []string {
	var out []string
	for n, p := range m {
		if p.Suppressed != "" {
			n += " (stil)"
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// A card on the machine it sits in, through the engine: found and quiet,
// gone and back, hot, closed by hand, switched off, and forgotten after a
// week.
func TestShippedGPUProblems(t *testing.T) {
	l := newGPULab(t, "machine")
	if got := l.step(8); len(got) != 0 {
		t.Fatalf("a card that is fine: %v", problemNames(got))
	}
	if got, want := l.list("mon_items"), `
GPU 0: belasting
GPU 0: geheugen
GPU 0: geheugen in gebruik
GPU 0: in gebruik door
GPU 0: temperatuur
GPU 0: toestand
GPU 0: verbruik
GPU 0: zichtbaar
`; got != want {
		t.Fatalf("items of the card:%s", got)
	}
	if got, want := l.list("mon_triggers"), "\n"+gpuLost+"\n"+gpuHot+"\n"; got != want {
		t.Fatalf("triggers of the card:%s", got)
	}

	// The card goes away. Four minutes is not yet five; then there is one
	// alert, which says what nvidia-smi said.
	l.lose()
	if got := l.step(4); len(got) != 0 {
		t.Fatalf("gone for four minutes: %v", problemNames(got))
	}
	got := l.step(3)
	if p, ok := got[gpuLost]; len(got) != 1 || !ok || p.Severity != 4 || !strings.Contains(p.LastValue, gpuMismatch) || !p.ManualClose {
		t.Fatalf("gone for seven minutes: %v %+v", problemNames(got), got[gpuLost])
	}
	// More than an hour later the discovery ran without the card: the
	// server marked it as lost and still asks for it, and the alert stays.
	before := l.count(gpuKey("visible"))
	got = l.step(70)
	marked, known := l.lostAt()
	if len(got) != 1 || !marked || !known || l.count(gpuKey("visible")) < before+60 {
		t.Fatalf("an hour later: %v, marked %v, known %v, asked %d times more", problemNames(got), marked, known, l.count(gpuKey("visible"))-before)
	}
	// It comes back: the alert closes with the first answer, and the next
	// discovery finds the card again.
	l.see("60")
	if got := l.step(2); len(got) != 0 {
		t.Fatalf("back: %v", problemNames(got))
	}
	l.step(65)
	if marked, known := l.lostAt(); marked || !known {
		t.Fatalf("found again: marked %v, known %v", marked, known)
	}

	// Hot for five minutes: a warning that shows the temperature and who
	// uses the card.
	l.see("91")
	if got := l.step(4); len(got) != 0 {
		t.Fatalf("hot for four minutes: %v", problemNames(got))
	}
	got = l.step(3)
	if p, ok := got[gpuHot]; len(got) != 1 || !ok || p.Severity != 2 || !strings.Contains(p.LastValue, "91") || !strings.Contains(p.LastValue, "ollama 5.2 GiB") {
		t.Fatalf("hot for seven minutes: %v %+v", problemNames(got), got[gpuHot])
	}
	// A hot card that then goes away has no temperature any more: its
	// warning closes, and the one alert left says the card is gone.
	l.lose()
	got = l.step(8)
	if _, ok := got[gpuLost]; !ok || len(got) != 1 {
		t.Fatalf("hot and then gone: %v", problemNames(got))
	}
	l.see("60")
	if got := l.step(7); len(got) != 0 {
		t.Fatalf("back and cool: %v", problemNames(got))
	}

	// Taken out on purpose: closed by hand, it stays closed while the card
	// is away, and counts again once the card was back.
	l.lose()
	got = l.step(8)
	if _, ok := got[gpuLost]; !ok {
		t.Fatalf("gone again: %v", problemNames(got))
	}
	if _, err := l.s.AckProblem(l.ctx, l.admin, nil, "morgan", got[gpuLost].ID, "bewust weggehaald", true); err != nil {
		t.Fatal(err)
	}
	if got := l.step(15); len(got) != 0 {
		t.Fatalf("closed by hand: %v", problemNames(got))
	}
	l.see("60")
	l.step(2)
	l.lose()
	if got := l.step(8); len(got) != 1 {
		t.Fatalf("gone after it was back: %v", problemNames(got))
	}
	// The switch on the host turns the rule off.
	if _, err := l.s.UpdateHost(l.ctx, l.admin, l.host, HostInput{Name: "gpu1", Mode: "cf",
		Macros: []Macro{{Macro: "{$GPU.LOST.CONTROL}", Value: "0"}}}); err != nil {
		t.Fatal(err)
	}
	if got := l.step(2); len(got) != 0 {
		t.Fatalf("switched off: %v", problemNames(got))
	}
	if _, err := l.s.UpdateHost(l.ctx, l.admin, l.host, HostInput{Name: "gpu1", Mode: "cf", Macros: []Macro{}}); err != nil {
		t.Fatal(err)
	}
	if got := l.step(7); len(got) != 1 {
		t.Fatalf("switched on again: %v", problemNames(got))
	}

	// A week without the card: the server forgets it, stops asking and
	// closes what was open. The rule still fires in the round that removes
	// it, and that round goes on.
	l.step(60)
	l.now = l.now.Add(7 * 24 * time.Hour)
	if got := l.step(3); len(got) != 0 {
		t.Fatalf("a week later: %v", problemNames(got))
	}
	if _, known := l.lostAt(); known {
		t.Fatal("the card is still known after a week")
	}
	before = l.count(gpuKey("visible"))
	l.step(5)
	if n := l.count(gpuKey("visible")); n != before {
		t.Errorf("a forgotten card was asked %d times more", n-before)
	}
}

// A card as a container sees it, which borrows it from its host: the
// numbers are for the host to measure, so a hot card raises nothing here,
// and a card that is gone weighs a step less than where it sits.
func TestShippedGPUInContainer(t *testing.T) {
	l := newGPULab(t, "container")
	l.see("95")
	if got := l.step(12); len(got) != 0 {
		t.Fatalf("a hot card seen from a container: %v", problemNames(got))
	}
	if got, want := l.list("mon_items"), "\nGPU 0: toestand\nGPU 0: zichtbaar\n"; got != want {
		t.Fatalf("items of the card:%s", got)
	}
	if got, want := l.list("mon_triggers"), "\n"+gpuLost+"\n"; got != want {
		t.Fatalf("triggers of the card:%s", got)
	}
	for _, what := range []string{"temperature", "util", "memory.used", "memory.total", "power", "users"} {
		if n := l.count(gpuKey(what)); n != 0 {
			t.Errorf("%s was asked %d times", what, n)
		}
	}
	l.lose()
	got := l.step(8)
	if p, ok := got[gpuLost]; len(got) != 1 || !ok || p.Severity != 3 || !strings.Contains(p.LastValue, gpuMismatch) {
		t.Fatalf("gone: %v %+v", problemNames(got), got[gpuLost])
	}
	l.see("60")
	if got := l.step(2); len(got) != 0 {
		t.Fatalf("back: %v", problemNames(got))
	}
}
