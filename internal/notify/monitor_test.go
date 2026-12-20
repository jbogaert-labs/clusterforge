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
}
