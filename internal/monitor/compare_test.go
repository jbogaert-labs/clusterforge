package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// compareZabbix answers the calls of the comparison.
type compareZabbix struct{}

func (compareZabbix) Version(context.Context) (string, error) { return "7.0.5", nil }

func (compareZabbix) Call(_ context.Context, method string, _, out any) error {
	now := time.Now().Unix()
	var v any
	switch method {
	case "host.get":
		v = []map[string]any{{"hostid": "1", "host": "switch-1", "name": "Core switch"}, {"hostid": "2", "host": "printer", "name": "printer"}}
	case "trigger.get":
		v = []map[string]any{
			{"description": "High ICMP ping loss", "priority": "3", "lastchange": strconv.FormatInt(now-600, 10), "hosts": []map[string]any{{"hostid": "1"}}},
			{"description": "Zabbix agent is not available", "priority": "3", "lastchange": strconv.FormatInt(now-60, 10), "hosts": []map[string]any{{"hostid": "1"}}},
			{"description": "Toner low", "priority": "2", "lastchange": strconv.FormatInt(now-60, 10), "hosts": []map[string]any{{"hostid": "2"}}},
		}
	case "item.get":
		v = []map[string]any{
			{"hostid": "1", "lastclock": strconv.FormatInt(now-30, 10)},
			{"hostid": "1", "lastclock": strconv.FormatInt(now-7200, 10)},
			{"hostid": "2", "lastclock": strconv.FormatInt(now-30, 10)},
		}
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func TestCompareAndSwitch(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	s.SetZabbixAPI(func(context.Context) (ZabbixCaller, error) { return compareZabbix{}, nil })

	mk := func(name, mode string, tags ...Tag) Host {
		h, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.1", Mode: mode, Tags: tags})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	net := Tag{Tag: "hostgroup", Value: "Network"}
	sw := mk("switch-1", "both", net)
	pr := mk("printer", "both", Tag{Tag: "hostgroup", Value: "Printers"})
	ap := mk("ap-1", "zabbix", net)

	for _, h := range []uuid.UUID{sw.ID, pr.ID} {
		if _, err := pool.Exec(ctx, `INSERT INTO mon_item_values (host_id, key, value) VALUES ($1, 'icmpping', '1')`, h); err != nil {
			t.Fatal(err)
		}
	}
	// ClusterForge sees the ping loss too (under its own name for the
	// agent) and one problem Zabbix does not see.
	for _, p := range []struct {
		host uuid.UUID
		name string
	}{{sw.ID, "High ICMP ping loss"}, {sw.ID, "agent is not available"}, {sw.ID, "Interface down"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO mon_problems (host_id, name, severity) VALUES ($1, $2, 3)`, p.host, p.name); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := s.CompareWithZabbix(ctx, HostSelection{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.ZabbixVersion != "7.0.5" || len(rep.Hosts) != 3 {
		t.Fatalf("report: %+v", rep)
	}
	by := map[string]CompareHost{}
	for _, h := range rep.Hosts {
		by[h.Name] = h
	}
	if c := by["switch-1"]; !c.InZabbix || c.ZabbixItems != 1 || c.CFItems != 1 || c.OnlyZabbix != 0 || c.OnlyCF != 1 || !c.Ready || len(c.Problems) != 3 {
		t.Errorf("switch-1: %+v", c)
	}
	if c := by["printer"]; c.Ready || c.OnlyZabbix != 1 {
		t.Errorf("printer must wait for the toner problem: %+v", c)
	}
	if c := by["ap-1"]; c.InZabbix || c.Ready || len(c.Reasons) != 2 {
		t.Errorf("ap-1: %+v", c)
	}
	if rep.Ready != 1 {
		t.Errorf("ready = %d", rep.Ready)
	}

	// A selection by tag.
	sel, err := s.SelectHosts(ctx, HostSelection{Tag: "hostgroup=Network"})
	if err != nil || len(sel) != 2 {
		t.Fatalf("select by tag: %v %+v", err, sel)
	}

	if _, err := s.SwitchHosts(ctx, admin, SwitchInput{Mode: "cf"}); err == nil {
		t.Error("a switch without selection must fail")
	}
	// Only ready hosts of the network group move to cf.
	dry, err := s.SwitchHosts(ctx, admin, SwitchInput{HostSelection: HostSelection{Tag: "hostgroup=Network"}, Mode: "cf", OnlyReady: true, DryRun: true})
	if err != nil || dry.Changed != 1 {
		t.Fatalf("dry run: %v %+v", err, dry)
	}
	if h, _ := s.host(ctx, sw.ID); h.Mode != "both" {
		t.Fatal("a dry run changed the mode")
	}
	done, err := s.SwitchHosts(ctx, admin, SwitchInput{HostSelection: HostSelection{Tag: "hostgroup=Network"}, Mode: "cf", OnlyReady: true})
	if err != nil || done.Changed != 1 {
		t.Fatalf("switch: %v %+v", err, done)
	}
	if h, _ := s.host(ctx, sw.ID); h.Mode != "cf" {
		t.Fatalf("switch-1 mode %q", h.Mode)
	}
	if h, _ := s.host(ctx, ap.ID); h.Mode != "zabbix" {
		t.Fatalf("ap-1 must stay: %q", h.Mode)
	}
	again, _ := s.CompareWithZabbix(ctx, HostSelection{HostIDs: []uuid.UUID{sw.ID}})
	if len(again.Hosts) != 1 || again.Hosts[0].ModeBefore != "both" {
		t.Fatalf("mode before: %+v", again.Hosts)
	}

	// And back.
	undo, err := s.SwitchHosts(ctx, admin, SwitchInput{HostSelection: HostSelection{Tag: "hostgroup=Network"}, Undo: true})
	if err != nil || undo.Changed != 1 {
		t.Fatalf("undo: %v %+v", err, undo)
	}
	if h, _ := s.host(ctx, sw.ID); h.Mode != "both" {
		t.Fatalf("after undo: %q", h.Mode)
	}
	if again, _ := s.CompareWithZabbix(ctx, HostSelection{HostIDs: []uuid.UUID{sw.ID}}); again.Hosts[0].ModeBefore != "" {
		t.Fatalf("mode before after undo: %+v", again.Hosts[0])
	}
}

// manyZabbix knows n hosts and answers per batch of host ids; slow makes
// every call wait.
type manyZabbix struct {
	n      int
	slow   time.Duration
	maxIDs *atomic.Int32
}

func (manyZabbix) Version(context.Context) (string, error) { return "7.0.5", nil }

func (z manyZabbix) Call(ctx context.Context, method string, params, out any) error {
	if z.slow > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(z.slow):
		}
	}
	now := time.Now().Unix()
	var v any
	p, _ := params.(map[string]any)
	ids, _ := p["hostids"].([]string)
	if int32(len(ids)) > z.maxIDs.Load() {
		z.maxIDs.Store(int32(len(ids)))
	}
	switch method {
	case "host.get":
		hs := []map[string]any{}
		for i := range z.n {
			hs = append(hs, map[string]any{"hostid": strconv.Itoa(i), "host": "h" + strconv.Itoa(i), "name": "h" + strconv.Itoa(i)})
		}
		v = hs
	case "trigger.get":
		v = []map[string]any{}
	case "item.get":
		its := []map[string]any{}
		for _, id := range ids {
			its = append(its, map[string]any{"hostid": id, "lastclock": strconv.FormatInt(now-30, 10)})
		}
		v = its
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

// Comparing every host (all clusters) asks Zabbix in batches and counts
// each host once; a Zabbix that does not answer in time gives a clear
// error instead of a request that never ends.
func TestCompareAllClusters(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	var maxIDs atomic.Int32
	z := manyZabbix{n: 130, maxIDs: &maxIDs}
	s.SetZabbixAPI(func(context.Context) (ZabbixCaller, error) { return z, nil })
	for i := range 130 {
		if _, err := s.CreateHost(ctx, admin, HostInput{Name: "h" + strconv.Itoa(i), Address: "192.0.2.1", Mode: "both"}); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := s.CompareWithZabbix(ctx, HostSelection{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Hosts) != 130 {
		t.Fatalf("hosts = %d", len(rep.Hosts))
	}
	for _, h := range rep.Hosts {
		if !h.InZabbix || h.ZabbixItems != 1 {
			t.Fatalf("%s: %+v", h.Name, h)
		}
	}
	if m := maxIDs.Load(); m > compareBatch {
		t.Fatalf("a call asked for %d hosts", m)
	}

	old := compareDeadline
	compareDeadline = 200 * time.Millisecond
	defer func() { compareDeadline = old }()
	slow := manyZabbix{n: 130, slow: time.Second, maxIDs: &maxIDs}
	s.SetZabbixAPI(func(context.Context) (ZabbixCaller, error) { return slow, nil })
	start := time.Now()
	if _, err := s.CompareWithZabbix(ctx, HostSelection{}); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("slow Zabbix: %v after %s", err, time.Since(start))
	}
}
