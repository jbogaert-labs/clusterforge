package audit

import (
	"testing"
	"time"
)

func TestCSVRow(t *testing.T) {
	ip := "10.0.0.1"
	e := Entry{Ts: time.Date(2026, 11, 30, 19, 5, 0, 0, time.UTC), Action: "cluster.updated", Category: "inventory", Summary: "=HYPERLINK(\"x\")",
		Actor: Actor{Name: "morgan"}, Subject: Subject{Type: "cluster", Name: "-web"}, Cluster: &Ref{Name: "web"}, IP: &ip,
		Changes: []Change{{Label: "Nodes", From: "1", To: "2"}, {Label: "VIP", From: "", To: "10.0.0.5"}}}
	got := csvRow(e, time.UTC)
	if len(got) != len(CSVHeader) || got[0] != "2026-11-30 19:05:00" || got[3] != "'=HYPERLINK(\"x\")" || got[7] != "'-web" ||
		got[8] != "web" || got[9] != "" || got[11] != ip || got[12] != "Nodes: 1 → 2; VIP:  → 10.0.0.5" {
		t.Fatalf("%q", got)
	}
}
