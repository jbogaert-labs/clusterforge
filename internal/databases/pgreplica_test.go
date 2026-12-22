package databases

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestPGReplicaStep(t *testing.T) {
	lag := func(n int64) *int64 { return &n }
	leader := pgMember{NodeID: uuid.New(), Hostname: "cf-02", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "primary", State: "running", Timeline: 6}}
	// Zoals op 6/12: cf-01 op tijdlijn 2 met 30 GB achterstand, cf-03 op
	// een afgesplitste tijdlijn.
	r1 := pgMember{NodeID: uuid.New(), Hostname: "cf-01", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "replica", State: "running", Timeline: 2, Replication: "in archive recovery", LagBytes: lag(30 << 30)}}
	r3 := pgMember{NodeID: uuid.New(), Hostname: "cf-03", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "replica", State: "running", Timeline: 5}}
	members := []pgMember{leader, r1, r3}
	var st pgReplicaState
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	kinds := func(acts []pgReplicaAction) (out []string) {
		for _, a := range acts {
			out = append(out, a.Kind+":"+a.Member.Hostname)
		}
		return out
	}
	if acts := st.step("k", members, t0); len(acts) != 0 {
		t.Fatalf("meteen: %v", kinds(acts))
	}
	if got := kinds(st.step("k", members, t0.Add(5*time.Minute))); len(got) != 2 || got[0] != "alarm:cf-01" || got[1] != "alarm:cf-03" {
		t.Fatalf("na 5 min: %v", got)
	}
	// Na 10 minuten: één heropbouw, de eerste replica.
	if got := kinds(st.step("k", members, t0.Add(10*time.Minute))); len(got) != 1 || got[0] != "reinit:cf-01" {
		t.Fatalf("na 10 min: %v", got)
	}
	// cf-01 is nog bezig: geen tweede.
	if got := kinds(st.step("k", members, t0.Add(15*time.Minute))); len(got) != 0 {
		t.Fatalf("tijdens de heropbouw: %v", got)
	}
	// cf-01 streamt weer: opgelost, en nu cf-03.
	members[1].Patroni = protocol.DBPatroni{Role: "replica", State: "streaming", Timeline: 6, Replication: "streaming", LagBytes: lag(0)}
	if got := kinds(st.step("k", members, t0.Add(20*time.Minute))); len(got) != 2 || got[0] != "resolved:cf-01" || got[1] != "reinit:cf-03" {
		t.Fatalf("na herstel cf-01: %v", got)
	}
	// Nooit de leader, en zonder gezonde leader niets.
	members[0].Patroni.State = "starting"
	if got := st.step("k", members, t0.Add(9*time.Hour)); len(got) != 0 {
		t.Fatalf("zonder leader: %v", kinds(got))
	}
	// Stand notify: alleen een alarm.
	var st2 pgReplicaState
	r3.Mode = SelfHealNotify
	for _, d := range []time.Duration{0, 5 * time.Minute, 20 * time.Minute} {
		for _, a := range st2.step("k", []pgMember{leader, r3}, t0.Add(d)) {
			if a.Kind == "reinit" {
				t.Fatal("heropbouw in stand notify")
			}
		}
	}
	// Alleen achterlopen maar wel streamen: alarm, geen heropbouw.
	var st3 pgReplicaState
	slow := pgMember{NodeID: uuid.New(), Hostname: "cf-04", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "replica", State: "streaming", Timeline: 6, Replication: "streaming", LagBytes: lag(2 << 30)}}
	for _, d := range []time.Duration{0, 5 * time.Minute, 30 * time.Minute} {
		for _, a := range st3.step("k", []pgMember{leader, slow}, t0.Add(d)) {
			if a.Kind == "reinit" {
				t.Fatal("heropbouw van een replica die nog streamt")
			}
		}
	}
}

// 7/12: authentik-extern-3 en jbogaerthomepage2 bleven "running" zonder
// ooit "streaming" te worden; de andere replica streamde wel.
func TestPGReplicaRunningNotStreaming(t *testing.T) {
	lag := func(n int64) *int64 { return &n }
	t0 := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	leader := pgMember{NodeID: uuid.New(), Hostname: "authentik-extern-1", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "primary", State: "running", Timeline: 3}}
	ok := pgMember{NodeID: uuid.New(), Hostname: "authentik-extern-2", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "replica", State: "streaming", Timeline: 3, LagBytes: lag(0)}}
	bad := pgMember{NodeID: uuid.New(), Hostname: "authentik-extern-3", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "replica", State: "running", Timeline: 3}}
	var st pgReplicaState
	var got []string
	for _, d := range []time.Duration{0, 5 * time.Minute, 10 * time.Minute, 11 * time.Minute} {
		for _, a := range st.step("k", []pgMember{leader, ok, bad}, t0.Add(d)) {
			got = append(got, a.Kind+":"+a.Member.Hostname)
			if a.Kind == "reinit" && a.key != "k" {
				t.Errorf("key %q", a.key)
			}
		}
	}
	if len(got) != 2 || got[0] != "alarm:authentik-extern-3" || got[1] != "reinit:authentik-extern-3" {
		t.Fatalf("running zonder streaming: %v", got)
	}
	// Zonder een replica die "streaming" zegt (oudere Patroni) is running
	// gewoon gezond.
	var st2 pgReplicaState
	old := ok
	old.Patroni.State = "running"
	for _, d := range []time.Duration{0, 20 * time.Minute} {
		if acts := st2.step("k", []pgMember{leader, old, bad}, t0.Add(d)); len(acts) != 0 {
			t.Fatalf("oudere Patroni: %v", acts)
		}
	}
	// Kon de heropbouw niet beginnen (er loopt iets), dan de volgende ronde
	// opnieuw.
	st.retry("k", bad.NodeID)
	if acts := st.step("k", []pgMember{leader, ok, bad}, t0.Add(12*time.Minute)); len(acts) != 1 || acts[0].Kind != "reinit" {
		t.Fatalf("na retry: %v", acts)
	}
}

// Achterlopen zonder in te lopen (jbogaerthomepage2, 2,3 GB) wordt na
// PGReplicaReinitAfter ook opnieuw opgebouwd; inlopen niet.
func TestPGReplicaLagNotShrinking(t *testing.T) {
	lag := func(n int64) *int64 { return &n }
	t0 := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	leader := pgMember{NodeID: uuid.New(), Hostname: "jbogaerthomepage1", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "primary", State: "running", Timeline: 1}}
	r := pgMember{NodeID: uuid.New(), Hostname: "jbogaerthomepage2", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "replica", State: "running", Timeline: 1, LagBytes: lag(2300 << 20)}}
	var st pgReplicaState
	var kinds []string
	for i, d := range []time.Duration{0, 5 * time.Minute, 10 * time.Minute} {
		r.Patroni.LagBytes = lag(2300<<20 + int64(i)<<20)
		for _, a := range st.step("k", []pgMember{leader, r}, t0.Add(d)) {
			kinds = append(kinds, a.Kind)
		}
	}
	if len(kinds) != 2 || kinds[0] != "alarm" || kinds[1] != "reinit" {
		t.Fatalf("achterstand groeit: %v", kinds)
	}
	// Loopt ze in, dan geen heropbouw.
	var st2 pgReplicaState
	for i, d := range []time.Duration{0, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute} {
		r.Patroni.LagBytes = lag(int64(4-i) << 30)
		for _, a := range st2.step("k", []pgMember{leader, r}, t0.Add(d)) {
			if a.Kind == "reinit" {
				t.Fatal("heropbouw terwijl de replica inloopt")
			}
		}
	}
}

func TestPGOrphanStep(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 23, 50, 0, 0, time.UTC)
	o := pgOrphanObs{Mode: SelfHealAuto, Res: &protocol.DBPGOrphanResult{Orphan: true, PostmasterPID: 500, PatroniPID: 900, PatroniState: "starting", PatroniRole: "replica"}}
	var tr pgOrphanTrack
	if a := pgOrphanStep(&tr, o, t0); a != "" {
		t.Fatalf("meteen: %q", a)
	}
	if a := pgOrphanStep(&tr, o, t0.Add(time.Minute)); a != "" {
		t.Fatalf("na 1 min: %q", a)
	}
	if a := pgOrphanStep(&tr, o, t0.Add(2*time.Minute)); a != "stop" {
		t.Fatalf("na 2 min: %q", a)
	}
	if a := pgOrphanStep(&tr, o, t0.Add(3*time.Minute)); a != "" {
		t.Fatalf("tweede keer: %q", a)
	}
	// Een andere postmaster begint opnieuw te tellen.
	o.Res = &protocol.DBPGOrphanResult{Orphan: true, PostmasterPID: 600, PatroniState: "starting"}
	if a := pgOrphanStep(&tr, o, t0.Add(4*time.Minute)); a != "" {
		t.Fatalf("nieuwe pid: %q", a)
	}
	o.Mode = SelfHealNotify
	if a := pgOrphanStep(&tr, o, t0.Add(7*time.Minute)); a != "alarm" {
		t.Fatalf("notify: %q", a)
	}
}

// Bug 8/12: een oudere agent meldt een wees op de ouder alleen, maar Patroni
// nam de postmaster na een herstart over (running, primary). Nooit stoppen.
func TestPGOrphanStepPatroniOwnsPostmaster(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 3, 31, 0, 0, time.UTC)
	for _, res := range []*protocol.DBPGOrphanResult{
		{Orphan: true, PostmasterPID: 500, PatroniPID: 900, PatroniState: "running", PatroniRole: "primary"},
		{Orphan: true, PostmasterPID: 500, PatroniPID: 900, PatroniState: "running", PatroniRole: "replica"},
		{Orphan: true, PostmasterPID: 500, PatroniPID: 900, PatroniState: "starting", PatroniRole: "primary"},
		{Orphan: true, PostmasterPID: 500, PatroniPID: 900}, // Patroni antwoordt niet
	} {
		o := pgOrphanObs{Mode: SelfHealAuto, Res: res}
		var tr pgOrphanTrack
		for _, d := range []time.Duration{0, 2 * time.Minute, 10 * time.Minute} {
			if a := pgOrphanStep(&tr, o, t0.Add(d)); a != "" {
				t.Fatalf("%+v na %s: %q", res, d, a)
			}
		}
	}
}

// 22/12: de enige replica stond te lang uit en de leader ruimde de WAL op.
// Geen andere replica zegt "streaming" en de achterstand is klein, dus dit
// viel niet op. Ze komt nu vanzelf terug, en de leader blijft altijd staan.
func TestPGReplicaWALGone(t *testing.T) {
	lag := int64(200 << 20)
	t0 := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	leader := pgMember{NodeID: uuid.New(), Hostname: "db-1", Mode: SelfHealAuto, Fresh: true,
		Patroni: protocol.DBPatroni{Role: "primary", State: "running", Timeline: 2}}
	off := pgMember{NodeID: uuid.New(), Hostname: "db-2", Mode: SelfHealAuto,
		Patroni: protocol.DBPatroni{Role: "replica", State: "running", Timeline: 2, Replication: "streaming"}}
	on := off
	on.Fresh, on.Patroni.Replication, on.Patroni.LagBytes = true, protocol.DBReplicationStopped, &lag
	noLeader := leader
	noLeader.Fresh = false

	run := func(st *pgReplicaState, from, to int, members ...pgMember) (out []string) {
		for m := from; m <= to; m++ {
			for _, a := range st.step("k", members, t0.Add(time.Duration(m)*time.Minute)) {
				out = append(out, a.Kind+":"+a.Member.Hostname)
			}
		}
		return out
	}
	var st pgReplicaState
	if got := run(&st, 0, 60, leader, off); len(got) != 0 {
		t.Fatalf("node uit: %v", got)
	}
	if got := run(&st, 61, 70, leader, on); len(got) != 1 || got[0] != "alarm:db-2" {
		t.Fatalf("eerste tien minuten: %v", got)
	}
	if got := run(&st, 71, 90, leader, on); len(got) != 1 || got[0] != "reinit:db-2" {
		t.Fatalf("daarna één keer opnieuw opbouwen: %v", got)
	}
	ok := on
	ok.Patroni.Replication = "streaming"
	if got := run(&st, 91, 100, leader, ok); len(got) != 1 || got[0] != "resolved:db-2" {
		t.Fatalf("weer gezond: %v", got)
	}

	// Zonder gezonde leader nooit, en die tijd telt daarna niet mee.
	var st2 pgReplicaState
	if got := run(&st2, 0, 60, noLeader, on); len(got) != 0 {
		t.Fatalf("zonder leader: %v", got)
	}
	run(&st2, 61, 64, leader, on)
	if got := run(&st2, 65, 120, noLeader, on); len(got) != 0 {
		t.Fatalf("leader viel weg: %v", got)
	}
	if got := run(&st2, 121, 125, leader, on); len(got) != 0 {
		t.Fatalf("meteen na de terugkeer van de leader: %v", got)
	}

	// Op melden: alleen het alarm.
	var st3 pgReplicaState
	manual := on
	manual.Mode = SelfHealNotify
	if got := run(&st3, 0, 60, leader, manual); len(got) != 1 || got[0] != "alarm:db-2" {
		t.Fatalf("melden: %v", got)
	}
}
