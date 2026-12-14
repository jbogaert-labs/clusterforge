package notify

import (
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// Bug 13/12: de meldingen over ntfy-gebruikers tonen nooit een token, en
// drift/ok horen bij één probleem per cluster.
func TestNtfyAuthMessage(t *testing.T) {
	e := audit.Entry{Action: "ntfy.auth_synced", Cluster: &audit.Ref{ID: "c1", Name: "Mailrelay"},
		Payload: map[string]any{"nodes": []any{"relay-02", "relay-03"}, "added": []any{"token …wxyz van beheer"}}}
	m, ok := ntfyAuthMessage(e)
	if !ok || !strings.Contains(m.Body, "relay-02, relay-03") || !strings.Contains(m.Body, "…wxyz") || strings.Contains(m.Body, "tk_") {
		t.Fatalf("%+v", m)
	}
	e.Action = "ntfy.auth_drift"
	if k, res, resolve := ProblemKey(e); k != "ntfyauth:c1" || !res || resolve {
		t.Fatalf("%s %v %v", k, res, resolve)
	}
	e.Action = "ntfy.auth_ok"
	if k, _, resolve := ProblemKey(e); k != "ntfyauth:c1" || !resolve {
		t.Fatalf("%s %v", k, resolve)
	}
}
