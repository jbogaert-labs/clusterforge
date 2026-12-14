package databases

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func pgKinds(acts []pgConnsAction) []string {
	out := []string{}
	for _, a := range acts {
		out = append(out, a.Kind+":"+a.Role)
	}
	return out
}

// Backlog 368-369: Authentik houdt 280 van 300 verbindingen, bijna allemaal idle.
func TestPGConnsStep(t *testing.T) {
	now := time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)
	full := &protocol.DBPGConnsResult{Running: true, Primary: true, Version: 16, MaxConnections: 300, Reserved: 3, Total: 285, Roles: []protocol.PGRoleConn{
		{Role: "authentik", Total: 280, Idle: 270, OldestIdleSeconds: 3600},
		{Role: "postgres", Total: 5, Idle: 5, OldestIdleSeconds: 9000, Superuser: true},
	}}
	o := pgConnsObs{NodeID: uuid.New(), Mode: SelfHealAuto, Res: full}
	tr := &pgConnsTrack{}
	got := pgKinds(pgConnsStep(tr, o, now))
	want := []string{"role:authentik", "terminate:", "alarm:"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("%v", got)
	}
	// Een minuut later: geen tweede rolinstelling, afbreken pas na de wachttijd, geen tweede alarm.
	if got := pgConnsStep(tr, o, now.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("%v", pgKinds(got))
	}
	if got := pgKinds(pgConnsStep(tr, o, now.Add(6*time.Minute))); len(got) != 1 || got[0] != "terminate:" {
		t.Fatalf("%v", got)
	}
	// Weer normaal: één melding.
	ok := &protocol.DBPGConnsResult{Running: true, Primary: true, Version: 16, MaxConnections: 300, Reserved: 3, Total: 40, Roles: []protocol.PGRoleConn{
		{Role: "authentik", Total: 35, Idle: 30, OldestIdleSeconds: 100, IdleTimeout: "120s"},
	}}
	if got := pgKinds(pgConnsStep(tr, pgConnsObs{Mode: SelfHealAuto, Res: ok}, now.Add(10*time.Minute))); len(got) != 1 || got[0] != "resolved:" {
		t.Fatalf("%v", got)
	}
	// Stand notify: alleen het alarm, geen ingreep.
	tr2 := &pgConnsTrack{}
	if got := pgKinds(pgConnsStep(tr2, pgConnsObs{Mode: SelfHealNotify, Res: full}, now)); len(got) != 1 || got[0] != "alarm:" {
		t.Fatalf("notify: %v", got)
	}
	// Een replica of PostgreSQL 13: geen rolinstelling.
	rep := *full
	rep.Primary = false
	if got := pgKinds(pgConnsStep(&pgConnsTrack{}, pgConnsObs{Mode: SelfHealAuto, Res: &rep}, now)); len(got) != 2 || got[0] != "terminate:" {
		t.Fatalf("replica: %v", got)
	}
}
