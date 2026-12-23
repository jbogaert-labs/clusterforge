package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestProblemActions keeps the list of problem events in step with
// ProblemKey: every event that has a fixed key is followed, except those of
// the lists that the monitoring and Zabbix keep themselves.
func TestProblemActions(t *testing.T) {
	own := func(key string) bool {
		return strings.HasPrefix(key, "monitor:") || strings.HasPrefix(key, "monitorgroup:") || strings.HasPrefix(key, "zabbix:")
	}
	for _, a := range ProblemActions {
		if k, _, _ := ProblemKey(audit.Entry{Action: a}); k == "" || own(k) {
			t.Errorf("%s is in ProblemActions but has key %q", a, k)
		}
	}
	for a := range events.Known {
		k, _, _ := ProblemKey(audit.Entry{Action: a})
		if k != "" && !own(k) && !slices.Contains(ProblemActions, a) {
			t.Errorf("%s has a fixed key (%q) but is not in ProblemActions", a, k)
		}
	}
	seen := map[string]bool{}
	for _, a := range ProblemActions {
		if seen[a] {
			t.Errorf("%s is in ProblemActions twice", a)
		}
		seen[a] = true
	}
	// An end that only the logbook has: a known event without a key of its
	// own, for an event that opens a problem and is followed.
	for end, opens := range silentEnds {
		if _, ok := events.Known[end]; !ok {
			t.Errorf("%s is not a known event", end)
		}
		if k, _, _ := ProblemKey(audit.Entry{Action: end}); k != "" {
			t.Errorf("%s ends a problem silently but has a key of its own (%q)", end, k)
		}
		if k, _, resolve := ProblemKey(audit.Entry{Action: opens}); k == "" || resolve || !slices.Contains(ProblemActions, opens) {
			t.Errorf("%s ends %s, which opens no followed problem (key %q)", end, opens, k)
		}
	}
}

// TestProblemsSince reads the alerts behind the problem events: every one
// of them whatever the rules say, oldest first, with why the rules hold an
// alert back.
func TestProblemsSince(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s := NewService(pool, ev, log)
	s.Box, s.Loc = box, time.UTC
	s.Now = func() time.Time { return clock }

	var prod, lab uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'prod') RETURNING id`).Scan(&prod); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('proef', 'Proef', 'generic', 'lab') RETURNING id`).Scan(&lab); err != nil {
		t.Fatal(err)
	}
	write := func(action, subject string, cluster *uuid.UUID, p map[string]any) {
		t.Helper()
		if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "incident", SubjectID: subject, ClusterID: cluster, Action: action, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	// Before the first call: not replayed.
	write("incident.opened", "old", &prod, map[string]any{"severity": "critical", "title": "oud", "number": 1})
	list, cursor, err := s.ProblemsSince(ctx, 0)
	if err != nil || len(list) != 0 || cursor == 0 {
		t.Fatalf("first call: %+v cursor %d %v", list, cursor, err)
	}
	if list, next, err := s.ProblemsSince(ctx, cursor); err != nil || len(list) != 0 || next != cursor {
		t.Fatalf("nothing new: %+v %d %v", list, next, err)
	}

	// The default rules: incidents from high, outside lab; failures on.
	rules := DefaultRules
	rules.Muted = []string{"disk.wear_high"}
	if _, err := s.Update(ctx, events.System(), nil, rules, nil, nil); err != nil {
		t.Fatal(err)
	}
	inc, low, labInc := uuid.NewString(), uuid.NewString(), uuid.NewString()
	write("incident.opened", inc, &prod, map[string]any{"severity": "high", "title": "web-1 plat", "number": 7})
	write("incident.opened", low, &prod, map[string]any{"severity": "low", "title": "web-2 traag", "number": 8})
	write("incident.opened", labInc, &lab, map[string]any{"severity": "critical", "title": "proef plat", "number": 9})
	write("job.failed", uuid.NewString(), &prod, map[string]any{"name": "bijwerken"})
	write("disk.wear_high", "n1", nil, map[string]any{"host": "pve-1", "disk": "/dev/sda", "used": 92, "level": 90})
	write("incident.escalated", inc, &prod, map[string]any{"severity": "critical", "title": "web-1 plat", "number": 7})
	write("incident.resolved", low, &prod, map[string]any{"severity": "low", "title": "web-2 traag", "number": 8})
	write("incident.resolved", inc, &prod, map[string]any{"severity": "critical", "title": "web-1 plat", "number": 7})
	// A crash loop: ClusterForge alerts when it starts and only writes in
	// the logbook that it is over.
	var web1 uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ('web-1', $1) RETURNING id`, prod).Scan(&web1); err != nil {
		t.Fatal(err)
	}
	loop := func(action string, p map[string]any) {
		t.Helper()
		if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: web1.String(), ClusterID: &prod, Action: action, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	loop("node.service_crashloop", map[string]any{"hostname": "web-1", "unit": "nginx.service", "restarts": 6})
	loop("node.service_crashloop_over", map[string]any{"hostname": "web-1", "unit": "nginx.service"})
	// The end of another unit's loop has another key.
	loop("node.service_crashloop_over", map[string]any{"hostname": "web-1", "unit": "php-fpm.service"})

	list, next, err := s.ProblemsSince(ctx, cursor)
	if err != nil || next <= cursor {
		t.Fatalf("since: cursor %d -> %d, %v", cursor, next, err)
	}
	type row struct {
		key, off      string
		muted, by     bool
		resolve       bool
		title, level  string
		cluster       string
		titleContains string
	}
	var got []row
	for _, a := range list {
		got = append(got, row{key: a.Key, off: a.Off, muted: a.Muted, by: !a.Resolvable, resolve: a.Resolve, title: a.Title, level: a.Level, cluster: a.Cluster})
	}
	want := []row{
		{key: "incident:" + inc, title: "Incident #7 (hoog): web-1 plat", level: "warning", cluster: prod.String()},
		{key: "incident:" + low, off: OffByRule, title: "Incident #8 (laag): web-2 traag", level: "warning", cluster: prod.String()},
		{key: "incident:" + labInc, off: OffByRule, title: "Incident #9 (kritiek): proef plat", level: "critical", cluster: lab.String()},
		{key: "disk.wear_high:incident:n1:/dev/sda", muted: true, by: true, level: "warning"},
		{key: "incident:" + inc, title: "Incident #7 erger (kritiek): web-1 plat", level: "critical", cluster: prod.String()},
		// The end of an incident that never alerted is not sent either;
		// the end of one that did, is.
		{key: "incident:" + low, off: OffByRule, resolve: true, title: "Opgelost #8: web-2 traag", level: "info", cluster: prod.String()},
		{key: "incident:" + inc, resolve: true, title: "Opgelost #7: web-1 plat", level: "info", cluster: prod.String()},
		// For the list the loop is a problem with an end, although the
		// notifications never say that it is over.
		{key: "node.service_crashloop:" + web1.String() + ":nginx.service", level: "warning", cluster: prod.String()},
		{key: "node.service_crashloop:" + web1.String() + ":nginx.service", off: OffNoAlert, resolve: true, level: "info"},
		{key: "node.service_crashloop:" + web1.String() + ":php-fpm.service", off: OffNoAlert, resolve: true, level: "info"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d alerts, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if w.title == "" {
			// The words of these alerts are not what this test is about.
			g.title = ""
		}
		if g != w {
			t.Errorf("alert %d:\n got  %+v\n want %+v", i, g, w)
		}
	}
	// With failures off the disk alert is still listed, as one that is not
	// sent; with incidents off none of the incidents is.
	rules.Failures, rules.Incidents, rules.Muted = false, IncidentsOff, []string{}
	if _, err := s.Update(ctx, events.System(), nil, rules, nil, nil); err != nil {
		t.Fatal(err)
	}
	list, _, err = s.ProblemsSince(ctx, cursor)
	if err != nil || len(list) != len(want) {
		t.Fatalf("with the rules off: %d alerts, %v", len(list), err)
	}
	for i, a := range list {
		// The crash loop is always sent, whatever the rules say, and its
		// end never.
		if a.Event == "node.service_crashloop" && a.Off == "" || a.Off == OffNoAlert {
			continue
		}
		if a.Off != OffByRule || a.Muted {
			t.Errorf("alert %d (%s) with the rules off: off %q muted %v", i, a.Key, a.Off, a.Muted)
		}
	}
	// A plugin that is off sends nothing.
	rules = DefaultRules
	if _, err := s.Update(ctx, events.System(), nil, rules, nil, nil); err != nil {
		t.Fatal(err)
	}
	s.Muted = func(action string) bool { return action == "incident.opened" }
	list, _, err = s.ProblemsSince(ctx, cursor)
	if err != nil || list[0].Off != OffByRule || list[4].Off != "" {
		t.Fatalf("with a plugin off: %+v %v", list, err)
	}
	// With "resolved" off ClusterForge does not say that a problem is over,
	// and a muted kind is held back: the list has to know both.
	s.Muted = nil
	rules.Resolved = false
	if _, err := s.Update(ctx, events.System(), nil, rules, nil, nil); err != nil {
		t.Fatal(err)
	}
	list, _, err = s.ProblemsSince(ctx, cursor)
	if err != nil || list[6].Off != OffByRule || list[4].Off != "" {
		t.Fatalf("with resolved off: %+v %v", list, err)
	}
	rules.Resolved, rules.Muted = true, []string{"incident.resolved"}
	if _, err := s.Update(ctx, events.System(), nil, rules, nil, nil); err != nil {
		t.Fatal(err)
	}
	list, _, err = s.ProblemsSince(ctx, cursor)
	if err != nil || list[6].Off != "" || !list[6].Muted || list[4].Muted {
		t.Fatalf("with the end muted: %+v %v", list, err)
	}
}

// TestDownNow lists what is down as the alerts "Dienst plat" read, with
// why one is not sent, and says whether ClusterForge itself tells when
// something works again.
func TestDownNow(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	s.Box, s.Loc = box, time.UTC
	s.Now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	if list, told, err := s.DownNow(ctx); err != nil || list != nil || told {
		t.Fatalf("without a source: %+v %v %v", list, told, err)
	}
	cl := uuid.NewString()
	s.Down = func(context.Context) ([]DownAlert, error) {
		return []DownAlert{
			{Key: "cluster:1", Title: "Cluster Media ligt plat", Body: "Geen node antwoordt.", Cluster: cl},
			{Key: "cluster:2", Title: "Proef", Lab: true},
			{Key: "guest:101", Title: "CT 101 staat uit", Muted: true},
			{Title: "zonder sleutel"},
		}, nil
	}
	// Without a channel nothing is sent, also not that it works again.
	list, told, err := s.DownNow(ctx)
	if err != nil || len(list) != 3 || told {
		t.Fatalf("down: %+v %v %v", list, told, err)
	}
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer hook.Close()
	chans := []ChannelInput{{Kind: "webhook", Name: "a", URL: hook.URL}}
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, chans, nil); err != nil {
		t.Fatal(err)
	}
	if list, told, err = s.DownNow(ctx); err != nil || len(list) != 3 || !told {
		t.Fatalf("down, with a channel: %+v %v %v", list, told, err)
	}
	a := list[0]
	if a.Key != "cluster:1" || a.Title != "Dienst plat: Cluster Media ligt plat" || a.Body != "Geen node antwoordt." || a.Level != "critical" ||
		a.Event != "service.down" || a.Cluster != cl || !a.Resolvable || a.Resolve || a.Off != "" || a.Muted {
		t.Fatalf("down: %+v", a)
	}
	if list[1].Off != OffByRule || list[2].Off != OffMuted {
		t.Fatalf("lab %q, muted %q", list[1].Off, list[2].Off)
	}
	// Lab clusters on, the alert itself off, the cluster muted.
	rules := DefaultRules
	rules.Lab, rules.ServiceDown = true, false
	rules.Muted = []string{ClusterMuteKey(cl)}
	if _, err := s.Update(ctx, events.System(), nil, rules, chans, nil); err != nil {
		t.Fatal(err)
	}
	list, told, err = s.DownNow(ctx)
	if err != nil || len(list) != 3 || list[0].Off != OffByRule || list[1].Off != OffByRule || !list[0].Muted || list[1].Muted || told {
		t.Fatalf("with the alert off: %+v %v %v", list, told, err)
	}
	rules.ServiceDown = true
	if _, err := s.Update(ctx, events.System(), nil, rules, chans, nil); err != nil {
		t.Fatal(err)
	}
	list, told, err = s.DownNow(ctx)
	if err != nil || list[0].Off != "" || list[1].Off != "" || list[2].Off != OffMuted || !told {
		t.Fatalf("with lab on: %+v %v %v", list, told, err)
	}
	// "Werkt weer" is not sent with resolved off, or when that kind is
	// muted.
	rules.Resolved = false
	if _, err := s.Update(ctx, events.System(), nil, rules, chans, nil); err != nil {
		t.Fatal(err)
	}
	if _, told, err = s.DownNow(ctx); err != nil || told {
		t.Fatalf("with resolved off: told %v %v", told, err)
	}
	rules.Resolved, rules.Muted = true, []string{"service.up"}
	if _, err := s.Update(ctx, events.System(), nil, rules, chans, nil); err != nil {
		t.Fatal(err)
	}
	if _, told, err = s.DownNow(ctx); err != nil || told {
		t.Fatalf("with works again muted: told %v %v", told, err)
	}
}
