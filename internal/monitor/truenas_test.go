package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A TrueNAS server through the engine: it gets its template by its kind,
// every critical warning is a problem of its own that closes when the
// warning is gone, and a server that cannot be read says so.
func TestShippedTrueNASProblems(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	var node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('nas1', 'node') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, node); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"truenas":{"version":"25.10"}}', now())`, node); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var st TrueNASStatus
	read, fresh := true, true
	s.SetTrueNAS(func(id uuid.UUID) (TrueNASStatus, bool) {
		if fresh {
			st.At = now
		}
		return st, read && id == node
	})
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 || strings.Join(hosts[0].Templates, ",") != TemplateTrueNAS {
		t.Fatalf("hosts: %+v %v", hosts, err)
	}
	s.eng.started = now.Add(-2 * time.Hour)
	step := func(minutes int) map[string]Problem {
		t.Helper()
		for range minutes {
			now = now.Add(time.Minute)
			if err := s.Tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		list, err := s.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Problem{}
		for _, p := range list {
			out[p.Name] = p
		}
		return out
	}
	want := func(when string, got map[string]Problem, names ...string) {
		t.Helper()
		ok := len(got) == len(names)
		for _, n := range names {
			p, has := got[n]
			ok = ok && has && p.Suppressed == ""
		}
		if !ok {
			t.Fatalf("%s: %v, want %v", when, problemNames(got), names)
		}
	}

	want("a healthy server", step(5))

	pool1 := TrueNASWarning{ID: "pool-1", Name: "pool tank is niet in orde", Text: "pool tank is DEGRADED", Critical: true}
	disk := TrueNASWarning{ID: "temp-1", Name: "schijf sda is te warm", Text: "schijf sda is 56 °C", Critical: true}
	st.Warnings = []TrueNASWarning{pool1}
	const poolName, diskName = "Kritiek op TrueNAS: pool tank is niet in orde", "Kritiek op TrueNAS: schijf sda is te warm"
	got := step(4)
	want("a broken pool", got, poolName)
	if p := got[poolName]; p.Severity != 4 {
		t.Fatalf("severity %d", p.Severity)
	}
	// The second one alerts while the first is open, and a number that
	// changes does not open it again.
	st.Warnings = []TrueNASWarning{pool1, disk}
	first := step(4)
	want("a warm disk as well", first, poolName, diskName)
	disk.Text = "schijf sda is 58 °C"
	st.Warnings = []TrueNASWarning{pool1, disk}
	if again := step(4); again[diskName].ID != first[diskName].ID {
		t.Fatal("another temperature opened the problem again")
	}
	// Gone, one after the other. A disk that is only warm is no longer
	// critical.
	disk.Critical = false
	st.Warnings = []TrueNASWarning{disk}
	want("back below critical", step(3))

	// Not read: unknown is not healthy.
	st.Warnings = []TrueNASWarning{pool1}
	want("broken again", step(4), poolName)
	st.Error, st.Warnings = "de agent op nas1 is offline", nil
	want("the agent is gone", step(20), poolName, "TrueNAS niet leesbaar")
	st.Error = ""
	want("back and healthy", step(3))
	fresh = false
	want("readings stopped", step(60), "TrueNAS niet leesbaar")
	fresh = true
	want("readings are back", step(3))

	// With the plugin off nothing is read and nothing applies.
	read = false
	want("plugin off", step(30))
}

func TestTrueNASTranslated(t *testing.T) {
	tpl := trueNASTemplate()
	texts := []string{tpl.input.Description}
	for _, it := range tpl.items {
		texts = append(texts, it.Name)
	}
	for _, tr := range append(tpl.triggers, tpl.rules[0].TriggerPrototypes...) {
		texts = append(texts, tr.Name, tr.Description)
	}
	for _, s := range texts {
		if locale.Translate("en", s) == s {
			t.Errorf("no English for %q", s)
		}
	}
	for nl, en := range map[string]string{
		"Kritiek op TrueNAS: pool tank is niet in orde": "Critical on TrueNAS: pool tank is not healthy",
		"Kritiek op TrueNAS: melding SMART":             "Critical on TrueNAS: alert SMART",
		"Kritiek op TrueNAS: schijf sda is te warm":     "Critical on TrueNAS: disk sda is too warm",
	} {
		if got := locale.Translate("en", nl); got != en {
			t.Errorf("%q: %q, want %q", nl, got, en)
		}
	}
}
