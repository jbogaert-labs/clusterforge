package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Backlog 166: nieuwe kritieke en hoge bevindingen in het dagoverzicht.
func TestDailySecurity(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	now := time.Now()
	if got := e.api.dailySecurity(ctx, now); len(got) != 0 {
		t.Fatalf("leeg: %v", got)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO security_findings (kind, subject, key, severity, title, status, first_seen) VALUES
		('port', '10.0.0.5', 'a', 'hoog', 'Telnet open', 'open', now() - interval '2 hours'),
		('port', '10.0.0.6', 'b', 'kritiek', 'Database zonder wachtwoord', 'open', now() - interval '1 hour'),
		('port', '10.0.0.7', 'c', 'middel', 'Oude TLS', 'open', now() - interval '1 hour'),
		('port', '10.0.0.8', 'd', 'kritiek', 'Al bekend', 'open', now() - interval '3 days'),
		('port', '10.0.0.9', 'e', 'hoog', 'Aanvaard', 'aanvaard', now() - interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	got := e.api.dailySecurity(ctx, now)
	want := []string{"kritiek: Database zonder wachtwoord (10.0.0.6)", "hoog: Telnet open (10.0.0.5)"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
	for i := range 6 {
		if _, err := e.pool.Exec(ctx, `INSERT INTO security_findings (kind, subject, key, severity, title) VALUES ('port', 'x', $1, 'hoog', 'Meer')`, string(rune('k'+i))); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.api.dailySecurity(ctx, now); len(got) != dailySecurityMax+1 || got[dailySecurityMax] != "… en nog 3" {
		t.Fatalf("%q", got)
	}
}
