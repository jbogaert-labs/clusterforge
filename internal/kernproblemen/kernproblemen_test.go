package kernproblemen

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

type fakeAlerts struct {
	since, down []notify.ProblemAlert
	next        int64
	told        bool
	err         error
}

func (f fakeAlerts) ProblemsSince(context.Context, int64) ([]notify.ProblemAlert, int64, error) {
	return f.since, f.next, f.err
}

func (f fakeAlerts) DownNow(context.Context) ([]notify.ProblemAlert, bool, error) {
	return f.down, f.told, f.err
}

// TestAlert turns the alerts of ClusterForge into what the monitoring
// follows: the severity from the priority table, who ends the problem, and
// why ClusterForge sent no alert.
func TestAlert(t *testing.T) {
	node, cluster := uuid.New(), uuid.New()
	msg := func(m notify.Message) notify.ProblemAlert { return notify.ProblemAlert{Message: m} }
	off, on := func() bool { return false }, func() bool { return true }
	for _, c := range []struct {
		name    string
		central func() bool
		in      notify.ProblemAlert
		want    monitor.CoreAlert
		skip    bool
	}{
		{name: "a cluster that is down is a disaster that ClusterForge ends", central: off,
			in: msg(notify.Message{Key: "cluster:1", Resolvable: true, Title: "Dienst plat: cluster Web", Body: "Geen node antwoordt.",
				Level: "critical", Event: "service.down", Cluster: cluster.String()}),
			want: monitor.CoreAlert{Key: "cluster:1", Name: "Dienst plat: cluster Web", Detail: "Geen node antwoordt.", Severity: 5, Cluster: &cluster}},
		{name: "a worn disk is average and only a person ends it", central: off,
			in:   msg(notify.Message{Key: "disk.wear_high:n:sda", Title: "SSD versleten", Level: "warning", Event: "disk.wear_high", Node: node.String()}),
			want: monitor.CoreAlert{Key: "disk.wear_high:n:sda", NoEnd: true, Name: "SSD versleten", Severity: 3, Node: &node}},
		{name: "a replica that does not replicate is high", central: off,
			in:   msg(notify.Message{Key: "replica:c:db-2", Resolvable: true, Title: "Replica db-2 repliceert niet", Level: "warning", Event: "cluster.database_replica_alarm"}),
			want: monitor.CoreAlert{Key: "replica:c:db-2", Name: "Replica db-2 repliceert niet", Severity: 4}},
		{name: "a high incident", central: off,
			in:   msg(notify.Message{Key: "incident:7", Resolvable: true, Title: "Incident #7 (hoog): web-1 plat", Level: "warning", Event: "incident.opened"}),
			want: monitor.CoreAlert{Key: "incident:7", Name: "Incident #7 (hoog): web-1 plat", Severity: 4}},
		{name: "a critical incident", central: off,
			in:   msg(notify.Message{Key: "incident:7", Resolvable: true, Title: "Incident #7 erger (kritiek): web-1 plat", Level: "critical", Event: "incident.escalated"}),
			want: monitor.CoreAlert{Key: "incident:7", Name: "Incident #7 erger (kritiek): web-1 plat", Severity: 5}},
		{name: "the end of a problem has no severity", central: off,
			in:   msg(notify.Message{Key: "incident:7", Resolvable: true, Resolve: true, Title: "Opgelost #7: web-1 plat", Level: "info", Event: "incident.resolved"}),
			want: monitor.CoreAlert{Key: "incident:7", Resolve: true, Name: "Opgelost #7: web-1 plat"}},
		{name: "the end that ClusterForge does not send", central: off,
			in: notify.ProblemAlert{Message: notify.Message{Key: "incident:7", Resolvable: true, Resolve: true, Title: "Opgelost #7: web-1 plat", Level: "info", Event: "incident.resolved"},
				Off: notify.OffByRule},
			want: monitor.CoreAlert{Key: "incident:7", Resolve: true, Name: "Opgelost #7: web-1 plat", Quiet: notify.OffByRule}},
		{name: "the end that is muted", central: off,
			in: notify.ProblemAlert{Message: notify.Message{Key: "incident:7", Resolvable: true, Resolve: true, Title: "Opgelost #7: web-1 plat", Level: "info", Event: "incident.resolved"},
				Muted: true},
			want: monitor.CoreAlert{Key: "incident:7", Resolve: true, Name: "Opgelost #7: web-1 plat", Quiet: notify.OffMuted}},
		{name: "the end that is in the logbook only", central: off,
			in: notify.ProblemAlert{Message: notify.Message{Key: "node.service_crashloop:n:nginx.service", Resolvable: true, Resolve: true, Level: "info", Event: "node.service_crashloop_over"},
				Off: notify.OffNoAlert},
			want: monitor.CoreAlert{Key: "node.service_crashloop:n:nginx.service", Resolve: true, Quiet: notify.OffNoAlert}},
		{name: "a rule that is off", central: off,
			in:   notify.ProblemAlert{Message: notify.Message{Key: "incident:8", Resolvable: true, Title: "Incident #8 (laag): traag", Level: "warning", Event: "incident.opened"}, Off: notify.OffByRule},
			want: monitor.CoreAlert{Key: "incident:8", Name: "Incident #8 (laag): traag", Severity: 3, Quiet: notify.OffByRule}},
		{name: "a mute holds back what is not critical", central: off,
			in:   notify.ProblemAlert{Message: notify.Message{Key: "disk.wear_high:n:sda", Title: "SSD versleten", Level: "warning", Event: "disk.wear_high"}, Muted: true},
			want: monitor.CoreAlert{Key: "disk.wear_high:n:sda", NoEnd: true, Name: "SSD versleten", Severity: 3, Quiet: notify.OffMuted}},
		{name: "a mute does not hold back a critical alert", central: off,
			in:   notify.ProblemAlert{Message: notify.Message{Key: "vip.flapping:c:", Title: "VIP wisselt vaak", Level: "critical", Event: "vip.flapping"}, Muted: true},
			want: monitor.CoreAlert{Key: "vip.flapping:c:", NoEnd: true, Name: "VIP wisselt vaak", Severity: 4}},
		{name: "with the central notifications the table says what is critical", central: on,
			in:   notify.ProblemAlert{Message: notify.Message{Key: "vip.flapping:c:", Title: "VIP wisselt vaak", Level: "critical", Event: "vip.flapping"}, Muted: true},
			want: monitor.CoreAlert{Key: "vip.flapping:c:", NoEnd: true, Name: "VIP wisselt vaak", Severity: 4, Quiet: notify.OffMuted}},
		{name: "the monitoring has its own list", central: off, skip: true,
			in: msg(notify.Message{Key: "monitor:" + uuid.NewString(), Resolvable: true, Title: "x", Event: "monitor.problem_opened"})},
		{name: "a group of the monitoring", central: off, skip: true,
			in: msg(notify.Message{Key: "monitorgroup:x", Resolvable: true, Title: "x", Event: "monitor.problem_grouped"})},
		{name: "Zabbix has its own list", central: off, skip: true,
			in: msg(notify.Message{Key: "zabbix:12", Resolvable: true, Title: "x", Event: "zabbix.problem_started"})},
		{name: "an alert without a key is no problem", central: off, skip: true,
			in: msg(notify.Message{Title: "Taak mislukt", Event: "job.failed"})},
	} {
		got, ok := Source{Central: c.central}.alert(c.in)
		if ok == c.skip {
			t.Errorf("%s: kept %v, want %v", c.name, ok, !c.skip)
			continue
		}
		if c.skip {
			continue
		}
		if got.Key != c.want.Key || got.Resolve != c.want.Resolve || got.NoEnd != c.want.NoEnd || got.Name != c.want.Name ||
			got.Detail != c.want.Detail || got.Severity != c.want.Severity || got.Quiet != c.want.Quiet ||
			!same(got.Node, c.want.Node) || !same(got.Cluster, c.want.Cluster) {
			t.Errorf("%s:\n got  %+v\n want %+v", c.name, got, c.want)
		}
	}
}

func same(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// TestSource passes the alerts and the cursor on, and an error as it is.
func TestSource(t *testing.T) {
	ctx := context.Background()
	f := fakeAlerts{next: 42,
		since: []notify.ProblemAlert{{Message: notify.Message{Key: "unit:n:nginx.service", Resolvable: true, Title: "Dienst nginx.service is al een uur gefaald", Event: "node.service_failed_long"}},
			{Message: notify.Message{Key: "monitor:1", Resolvable: true, Title: "x"}}},
		down: []notify.ProblemAlert{{Message: notify.Message{Key: "guest:101", Resolvable: true, Title: "Dienst plat: CT 101", Level: "critical", Event: "service.down"}}}}
	s := Source{Alerts: f}
	got, next, err := s.Since(ctx, 7)
	if err != nil || next != 42 || len(got) != 1 || got[0].Key != "unit:n:nginx.service" || got[0].Severity != 5 {
		t.Fatalf("since: %+v %d %v", got, next, err)
	}
	down, told, err := s.Down(ctx)
	if err != nil || len(down) != 1 || down[0].Key != "guest:101" || down[0].Severity != 5 || told {
		t.Fatalf("down: %+v %v %v", down, told, err)
	}
	f.told = true
	if _, told, err := (Source{Alerts: f}).Down(ctx); err != nil || !told {
		t.Fatalf("down, told: %v %v", told, err)
	}
	f.err = errors.New("database weg")
	s = Source{Alerts: f}
	if _, next, err := s.Since(ctx, 7); err == nil || next != 7 {
		t.Fatalf("since with an error: cursor %d, %v", next, err)
	}
	if _, _, err := s.Down(ctx); err == nil {
		t.Fatal("down with an error")
	}
}
