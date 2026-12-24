package kernproblemen

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestOneList goes the whole way: an event of ClusterForge and a cluster
// that is down become problems in the list of the monitoring, in the words
// of their alerts, and end when ClusterForge says so.
func TestOneList(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	ntf := notify.NewService(pool, ev, log)
	ntf.Box, ntf.Loc = box, time.UTC
	mon := monitor.NewService(pool, ev, log)

	var cl, node uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, role) VALUES ('web-1', $1, 'web') RETURNING id`, cl).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := mon.SyncNodes(ctx); err != nil {
		t.Fatal(err)
	}
	var down []notify.DownAlert
	ntf.Down = func(context.Context) ([]notify.DownAlert, error) { return down, nil }
	mon.SetCore(Source{Alerts: ntf}, func() bool { return true })

	now := time.Now()
	round := func() []monitor.Problem {
		t.Helper()
		now = now.Add(time.Minute)
		if err := mon.Tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		if err := mon.CoreRound(ctx, now); err != nil {
			t.Fatal(err)
		}
		list, err := mon.ListProblems(ctx, false, 0)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	write := func(action string, p map[string]any) {
		t.Helper()
		if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: node.String(), ClusterID: &cl, Action: action, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	find := func(list []monitor.Problem, name string) monitor.Problem {
		t.Helper()
		for _, p := range list {
			if strings.Contains(p.Name, name) {
				return p
			}
		}
		t.Fatalf("no problem %q in %+v", name, list)
		return monitor.Problem{}
	}

	// What happened before the plugin was on stays out.
	write("node.service_failed_long", map[string]any{"hostname": "web-1", "unit": "oud.service"})
	if list := round(); len(list) != 0 {
		t.Fatalf("the history was replayed: %+v", list)
	}

	write("node.service_failed_long", map[string]any{"hostname": "web-1", "unit": "nginx.service", "reason": "exit-code"})
	down = []notify.DownAlert{{Key: "cluster:" + cl.String(), Title: "Cluster Web werkt niet", Body: "Geen node antwoordt.", Cluster: cl.String()}}
	list := round()
	if len(list) != 2 {
		t.Fatalf("%d problems, want 2: %+v", len(list), list)
	}
	unit := find(list, "nginx.service")
	if unit.Name != "Dienst nginx.service op web-1 al meer dan een uur gefaald" || unit.HostName != "web-1" || unit.Severity != 5 ||
		unit.Source != monitor.SourceCore || !unit.ManualClose || unit.Suppressed != "" || !strings.Contains(unit.LastValue, "exit-code") {
		t.Fatalf("failed service: %+v", unit)
	}
	c := find(list, "Dienst plat")
	if c.Name != "Dienst plat: Cluster Web werkt niet" || c.HostID != nil || c.ClusterName != "Web" || c.Severity != 5 || c.LastValue != "Geen node antwoordt." {
		t.Fatalf("cluster down: %+v", c)
	}

	// Both are over.
	write("node.service_failed_recovered", map[string]any{"hostname": "web-1", "unit": "nginx.service"})
	down = nil
	if list := round(); len(list) != 0 {
		t.Fatalf("still open: %+v", list)
	}

	// A crash loop: ClusterForge alerts when it starts, and only writes in
	// the logbook that it is over. The list ends the problem on that.
	write("node.service_crashloop", map[string]any{"hostname": "web-1", "unit": "php-fpm.service", "restarts": 6})
	list = round()
	if len(list) != 1 || list[0].Severity != 4 || list[0].HostName != "web-1" || !strings.Contains(list[0].Name, "php-fpm.service") {
		t.Fatalf("crash loop: %+v", list)
	}
	write("node.service_crashloop_over", map[string]any{"hostname": "web-1", "unit": "php-fpm.service"})
	if list := round(); len(list) != 0 {
		t.Fatalf("crash loop over, still open: %+v", list)
	}

	// An alarm that ClusterForge never calls off: a person closes it.
	write("disk.smart_failed", map[string]any{"host": "web-1", "disk": "/dev/sda (Example SSD)", "health": "FAILED"})
	list = round()
	if len(list) != 1 || !list[0].ManualClose || list[0].Severity != 5 || list[0].HostName != "web-1" {
		t.Fatalf("disk fault: %+v", list)
	}
	if _, err := mon.AckProblem(ctx, events.System(), nil, "morgan", list[0].ID, "vervangen", true); err != nil {
		t.Fatal(err)
	}
	if list := round(); len(list) != 0 {
		t.Fatalf("not closed: %+v", list)
	}
}
