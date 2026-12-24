package notify

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

func TestMonitorMessage(t *testing.T) {
	e := audit.Entry{Action: "monitor.problem_opened", Payload: map[string]any{
		"problem_id": "p1", "name": "web-1 unreachable", "host": "web-1", "severity": float64(4), "value": "0", "notify": true,
	}}
	m, ok := monitorMessage(e)
	if !ok || m.Level != "critical" || m.Priority != 4 || m.Title != "web-1: web-1 unreachable" {
		t.Fatalf("opened: %+v %v", m, ok)
	}
	if k, res, resolve := ProblemKey(e); k != "monitor:p1" || !res || resolve {
		t.Fatalf("key: %s %v %v", k, res, resolve)
	}
	e.Action = "monitor.problem_resolved"
	if m, ok := monitorMessage(e); !ok || m.Level != "info" || m.Title != "Opgelost: web-1: web-1 unreachable" || m.Body != "Het probleem op web-1 is voorbij." {
		t.Fatalf("resolved: %+v", m)
	}
	// What its source says about how it ended comes after that.
	e.Payload["note"] = "De oefening is bevestigd door morgan na 3 min."
	if m, ok := monitorMessage(e); !ok || m.Body != "Het probleem op web-1 is voorbij. De oefening is bevestigd door morgan na 3 min." {
		t.Fatalf("resolved with a note: %+v", m)
	}
	delete(e.Payload, "note")
	if _, _, resolve := ProblemKey(e); !resolve {
		t.Fatal("resolved must resolve")
	}
	e.Payload["notify"] = false
	if _, ok := monitorMessage(e); ok {
		t.Fatal("notify=false must not alert")
	}

	g := audit.Entry{Action: "monitor.problem_grouped", Payload: map[string]any{
		"group": "t:1", "name": "ClamAV old", "severity": float64(3), "count": float64(5), "hosts": []any{"n1", "n2"}, "notify": true,
	}}
	if m, ok := monitorMessage(g); !ok || m.Title != "ClamAV old op 5 hosts" || m.Priority != 3 {
		t.Fatalf("grouped: %+v", m)
	}
	if k, _, _ := ProblemKey(g); k != "monitorgroup:t:1" {
		t.Fatalf("group key %s", k)
	}
	g.Action = "monitor.group_resolved"
	if _, _, resolve := ProblemKey(g); !resolve {
		t.Fatal("group resolved")
	}
}

// Alert actions: the escalation and acknowledgement messages, and the
// channels they chose.
func TestMonitorActionMessages(t *testing.T) {
	e := audit.Entry{Action: "monitor.problem_escalated", Payload: map[string]any{
		"problem_id": "p1", "name": "db down", "host": "db-1", "severity": float64(4), "notify": true,
		"step": float64(2), "minutes": float64(10), "channels": []any{"mail"},
	}}
	m, ok := monitorMessage(e)
	if !ok || m.Title != "Nog open: db-1: db down" || len(m.Channels) != 1 || m.Channels[0] != "mail" {
		t.Fatalf("escalated: %+v %v", m, ok)
	}
	if k, _, _ := ProblemKey(e); k != "monitor:p1" || !m.Again {
		t.Fatalf("an escalation belongs to its problem: %q %v", k, m.Again)
	}
	e = audit.Entry{Action: "monitor.problem_acked", Payload: map[string]any{
		"name": "db down", "host": "db-1", "severity": float64(4), "notify": true, "by": "morgan",
	}}
	if m, ok := monitorMessage(e); !ok || m.Level != "info" || m.Channels != nil {
		t.Fatalf("acked: %+v %v", m, ok)
	}
	if k, _, resolve := ProblemKey(e); k != "monitor:" || resolve {
		t.Fatalf("an acknowledgement does not end the problem: %q %v", k, resolve)
	}
	// Closed by hand: the problem is over, in words too.
	e.Payload["closed"], e.Payload["message"], e.Payload["problem_id"] = true, "schijf vervangen", "p1"
	if m, ok := monitorMessage(e); !ok || m.Title != "Gesloten: db-1: db down" || m.Body != "morgan sloot het probleem op db-1 met de hand. schijf vervangen" || m.Level != "info" {
		t.Fatalf("closed by hand: %+v %v", m, ok)
	}
	if k, _, resolve := ProblemKey(e); k != "monitor:p1" || !resolve {
		t.Fatalf("closing by hand ends the problem: %q %v", k, resolve)
	}
	// A problem that an alert of ClusterForge itself opened: what the
	// monitoring says about it belongs to that alert.
	for action, over := range map[string]bool{"monitor.problem_escalated": false, "monitor.problem_acked": true, "monitor.problem_resolved": true} {
		e := audit.Entry{Action: action, Payload: map[string]any{"problem_id": "p1", "alert_key": "unit:n1:nginx.service", "closed": true}}
		if k, resolvable, resolve := ProblemKey(e); k != "unit:n1:nginx.service" || !resolvable || resolve != over {
			t.Fatalf("%s of a problem of ClusterForge itself: %q %v %v", action, k, resolvable, resolve)
		}
	}
}

func TestMonitorReportMessage(t *testing.T) {
	e := audit.Entry{Action: "monitor.report", Payload: map[string]any{
		"name": "Weekly", "kind": "availability", "period": "week", "notify": true, "average": 99.5, "hosts": float64(4),
		"channels": []any{"ops"},
		"lines":    []any{map[string]any{"name": "web-1", "value": 98.25, "count": float64(2)}},
	}}
	m, ok := monitorMessage(e)
	if !ok || m.Title != "Rapport Weekly: beschikbaarheid (vorige week)" || len(m.Channels) != 1 {
		t.Fatalf("availability: %+v %v", m, ok)
	}
	if want := "Gemiddeld 99.50 % beschikbaar over 4 hosts.\nweb-1: 98.25 % beschikbaar, 2 problemen"; m.Body != want {
		t.Fatalf("body %q", m.Body)
	}
	e.Payload["kind"], e.Payload["period"] = "top", "month"
	e.Payload["lines"] = []any{map[string]any{"name": "Ping down", "value": float64(7200), "count": float64(3), "hosts": float64(2)}}
	if m, _ := monitorMessage(e); m.Body != "De problemen die het vaakst kwamen.\nPing down: 3 keer op 2 hosts, samen 120 minuten" {
		t.Fatalf("top: %q", m.Body)
	}
}

// A test alarm goes to the channels of its action and carries its
// reference; a problem message carries the problem id.
func TestMonitorAlertTestMessage(t *testing.T) {
	e := audit.Entry{Action: "monitor.alert_test", Payload: map[string]any{
		"notify": true, "ref": "test:1", "action": "Team", "name": "Testalarm", "severity": float64(3), "channels": []any{"mail"},
	}}
	m, ok := monitorMessage(e)
	if !ok || m.Ref != "test:1" || len(m.Channels) != 1 || m.Channels[0] != "mail" || m.Title != "Testalarm: ClusterForge Monitoring" {
		t.Fatalf("test alarm: %+v %v", m, ok)
	}
	if k, _, _ := ProblemKey(e); k != "" {
		t.Fatalf("a test alarm is no problem: %q", k)
	}
	p := audit.Entry{Action: "monitor.problem_opened", Payload: map[string]any{
		"problem_id": "p9", "name": "down", "host": "h", "severity": float64(4), "notify": true,
	}}
	if m, _ := monitorMessage(p); m.Ref != "p9" {
		t.Fatalf("problem ref: %q", m.Ref)
	}
}

// The escalation of a group belongs to the alert of the group, so the end
// of the group also ends it.
func TestGroupEscalationKey(t *testing.T) {
	keys := map[string]bool{}
	for _, action := range []string{"monitor.problem_grouped", "monitor.problem_escalated", "monitor.group_resolved"} {
		e := audit.Entry{Action: action, Payload: map[string]any{"group": "g1", "name": "no ping", "host": "3 hosts", "severity": 4.0, "notify": true}}
		key, _, _ := ProblemKey(e)
		m, ok := monitorMessage(e)
		if !ok || m.Ref != "group:g1" {
			t.Errorf("%s: ref %q", action, m.Ref)
		}
		keys[key] = true
	}
	if len(keys) != 1 {
		t.Errorf("keys: %v", keys)
	}
}
