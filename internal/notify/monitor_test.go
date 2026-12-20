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
	if m, ok := monitorMessage(e); !ok || m.Level != "info" {
		t.Fatalf("resolved: %+v", m)
	}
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
	if k, _, _ := ProblemKey(e); k != "" {
		t.Fatalf("an escalation is no new problem: %q", k)
	}
	e = audit.Entry{Action: "monitor.problem_acked", Payload: map[string]any{
		"name": "db down", "host": "db-1", "severity": float64(4), "notify": true, "by": "jonas",
	}}
	if m, ok := monitorMessage(e); !ok || m.Level != "info" || m.Channels != nil {
		t.Fatalf("acked: %+v %v", m, ok)
	}
}
