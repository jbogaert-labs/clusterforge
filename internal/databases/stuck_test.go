package databases

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

var (
	n1 = uuid.MustParse("00000000-0000-0000-0000-000000000001")
	n2 = uuid.MustParse("00000000-0000-0000-0000-000000000002")
	n3 = uuid.MustParse("00000000-0000-0000-0000-000000000003")
)

const stuckUUID = "5c3a1e0e-0000-11f0-9a3b-7e1c2d3f4a5b"

func synced(id uuid.UUID, host string, size int) stuckObs {
	return stuckObs{NodeID: id, Hostname: host, Mode: SelfHealAuto, Res: &protocol.DBStuckResult{
		Running: true, Galera: true, State: "Synced", StateCode: 4, Ready: true, ClusterStatus: "Primary", ClusterSize: size,
		ClusterUUID: stuckUUID, UptimeSeconds: 86400, Threads: []protocol.DBThread{},
	}}
}

// De toestand van zabbix-server-01 op 1/12: Joined, een wachtrij van 71, en
// de mariadb-upgrade van procs_priv die al uren op een metadata lock wacht,
// vastgehouden door de applier van Galera.
func zabbixStuck(queue int64) stuckObs {
	o := synced(n1, "zabbix-server-01", 3)
	o.Res.State, o.Res.StateCode, o.Res.Ready, o.Res.RecvQueue = "Joined", 3, false, queue
	o.Res.Threads = []protocol.DBThread{
		{ID: 2, User: "system user", Command: "Sleep", Time: 18000, State: "Waiting for table metadata lock", Info: ""},
		{ID: 14, User: "root", Host: "localhost", Command: "Query", Time: 18000, State: "Waiting for table metadata lock",
			Info: "alter table procs_priv modify Grantor varchar(384) COLLATE utf8mb3_bin not null default ''"},
	}
	return o
}

func certWaiting(o stuckObs) stuckObs {
	o.Res.Threads = append(o.Res.Threads, protocol.DBThread{ID: 900, User: "zabbix", Command: "Query", Time: 1200,
		State: "Waiting for certification commit", Info: "insert into history ..."})
	return o
}

func kinds(acts []stuckAction) string {
	var k []string
	for _, a := range acts {
		k = append(k, a.Kind+"@"+a.Node.Hostname)
	}
	return strings.Join(k, ",")
}

func TestStuckZabbixEscalation(t *testing.T) {
	tracks := map[uuid.UUID]*stuckTrack{}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	group := func(queue int64) []stuckObs {
		return []stuckObs{zabbixStuck(queue), certWaiting(synced(n2, "zabbix-server-02", 3)), synced(n3, "zabbix-server-03", 3)}
	}
	// 1. Vastgesteld en de query afgebroken; nooit de applier (thread 2).
	acts := stuckStep(tracks, group(71), t0)
	if kinds(acts) != "detected@zabbix-server-01,kill@zabbix-server-01" || acts[1].Thread.ID != 14 {
		t.Fatalf("ronde 1: %s %+v", kinds(acts), acts)
	}
	if !strings.Contains(acts[0].Reason, "metadata lock") {
		t.Fatalf("reden: %s", acts[0].Reason)
	}
	// 2. Een halve minuut later: wachten.
	if acts := stuckStep(tracks, group(71), t0.Add(30*time.Second)); len(acts) != 0 {
		t.Fatalf("ronde 2: %s", kinds(acts))
	}
	// 3. Na een minuut nog vast: herstarten, de andere twee zijn Synced.
	acts = stuckStep(tracks, group(71), t0.Add(61*time.Second))
	if kinds(acts) != "restart@zabbix-server-01" {
		t.Fatalf("ronde 3: %s", kinds(acts))
	}
	// 4. Tijdens de herstart wachten.
	if acts := stuckStep(tracks, group(71), t0.Add(5*time.Minute)); len(acts) != 0 {
		t.Fatalf("ronde 4: %s", kinds(acts))
	}
	// 5. Tien minuten na de herstart nog vast: alarm, één keer.
	acts = stuckStep(tracks, group(71), t0.Add(12*time.Minute))
	if kinds(acts) != "alarm@zabbix-server-01" || !strings.Contains(acts[0].Reason, "na de herstart") {
		t.Fatalf("ronde 5: %s %+v", kinds(acts), acts)
	}
	if acts := stuckStep(tracks, group(71), t0.Add(13*time.Minute)); len(acts) != 0 {
		t.Fatalf("na het alarm niets meer: %s", kinds(acts))
	}
	// 6. Weer Synced: opgelost, met wat ClusterForge deed.
	acts = stuckStep(tracks, []stuckObs{synced(n1, "zabbix-server-01", 3), synced(n2, "zabbix-server-02", 3), synced(n3, "zabbix-server-03", 3)}, t0.Add(20*time.Minute))
	if kinds(acts) != "resolved@zabbix-server-01" || len(acts[0].Did) != 3 {
		t.Fatalf("opgelost: %s %+v", kinds(acts), acts)
	}
	// 7. Binnen het uur opnieuw vast: geen nieuwe ingreep, meteen alarm.
	acts = stuckStep(tracks, group(71), t0.Add(30*time.Minute))
	if kinds(acts) != "detected@zabbix-server-01,alarm@zabbix-server-01" || !strings.Contains(acts[1].Reason, "niet opnieuw binnen het uur") {
		t.Fatalf("cooldown: %s %+v", kinds(acts), acts)
	}
}

func TestQueryText(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "",
		"alter table history\n  add x int": "alter table history add x int",
		"ALTER USER 'app'@'%' IDENTIFIED BY 'nepwachtwoord1234'":   "ALTER USER …",
		`UPDATE oc_users SET password="1|hash" WHERE uid=5`:        "UPDATE oc_users SET password=…",
		"/* don't */ ALTER USER app IDENTIFIED BY 'nepwachtwoord'": "/* don…",
		"UPDATE t SET token=0xDEADBEEF":                            "UPDATE t SET token=…",
		"SELECT a FROM t WHERE id = 10":                            "SELECT a FROM t WHERE id = 10",
	} {
		if got := queryText(in, 80); got != want {
			t.Errorf("queryText(%q) = %q, wil %q", in, got, want)
		}
	}
}

// Het afbreken hielp: na de wachttijd geen herstart, en opgelost.
func TestStuckKillHelps(t *testing.T) {
	tracks := map[uuid.UUID]*stuckTrack{}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	stuckStep(tracks, []stuckObs{zabbixStuck(71), synced(n2, "b", 3), synced(n3, "c", 3)}, t0)
	// De node haalt in: nog Joined, de wachtrij daalt, geen query meer.
	catching := zabbixStuck(10)
	catching.Res.Threads = nil
	if acts := stuckStep(tracks, []stuckObs{catching, synced(n2, "b", 3), synced(n3, "c", 3)}, t0.Add(2*time.Minute)); len(acts) != 0 {
		t.Fatalf("inhalen: %s", kinds(acts))
	}
	acts := stuckStep(tracks, []stuckObs{synced(n1, "zabbix-server-01", 3), synced(n2, "b", 3), synced(n3, "c", 3)}, t0.Add(3*time.Minute))
	if kinds(acts) != "resolved@zabbix-server-01" || acts[0].Did[0] != "query 14 afgebroken" {
		t.Fatalf("opgelost: %s %+v", kinds(acts), acts)
	}
}

// Nooit de laatste Synced node herstarten, nooit twee tegelijk, nooit met
// minder dan drie nodes.
func TestStuckRestartSafety(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		group func() []stuckObs
		want  string
	}{
		{"nog een node niet Synced", func() []stuckObs {
			o2 := synced(n2, "b", 3)
			o2.Res.StateCode, o2.Res.State = 2, "Donor/Desynced"
			return []stuckObs{zabbixStuck(71), o2, synced(n3, "c", 3)}
		}, "b is ook niet Synced"},
		{"twee nodes", func() []stuckObs {
			a := zabbixStuck(71)
			a.Res.ClusterSize = 2
			return []stuckObs{a, synced(n2, "b", 2)}
		}, "kan pas vanaf 3"},
		{"node antwoordt niet", func() []stuckObs {
			return []stuckObs{zabbixStuck(71), synced(n2, "b", 3), {NodeID: n3, Hostname: "c", Mode: SelfHealAuto}}
		}, "c is ook niet Synced"},
		{"vijf nodes, twee weg", func() []stuckObs {
			a := zabbixStuck(71)
			a.Res.ClusterSize = 5
			return []stuckObs{a, synced(n2, "b", 5), synced(n3, "c", 5)}
		}, "geen meerderheid"},
	} {
		tracks := map[uuid.UUID]*stuckTrack{}
		stuckStep(tracks, c.group(), t0)
		acts := stuckStep(tracks, c.group(), t0.Add(2*time.Minute))
		if kinds(acts) != "alarm@zabbix-server-01" || !strings.Contains(acts[0].Reason, c.want) {
			t.Errorf("%s: %s %+v", c.name, kinds(acts), acts)
		}
	}
}

// Een losse MariaDB: de query afbreken, maar nooit vanzelf herstarten.
func TestStuckStandalone(t *testing.T) {
	tracks := map[uuid.UUID]*stuckTrack{}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	o := stuckObs{NodeID: n1, Hostname: "db", Mode: SelfHealAuto, Res: &protocol.DBStuckResult{Running: true, UptimeSeconds: 100, Threads: []protocol.DBThread{
		{ID: 7, User: "app", Command: "Query", Time: 3600, State: "Sending data", Info: "select * from big"},
		{ID: 8, User: "root", Command: "Query", Time: 1000, State: "Waiting for table metadata lock", Info: "ALTER TABLE big ADD x int"},
	}}}
	acts := stuckStep(tracks, []stuckObs{o}, t0)
	if kinds(acts) != "detected@db,kill@db" || acts[1].Thread.ID != 8 {
		t.Fatalf("ronde 1: %s %+v", kinds(acts), acts)
	}
	acts = stuckStep(tracks, []stuckObs{o}, t0.Add(2*time.Minute))
	if kinds(acts) != "alarm@db" || !strings.Contains(acts[0].Reason, "losse MariaDB") {
		t.Fatalf("ronde 2: %s %+v", kinds(acts), acts)
	}
}

// Alleen melden: meteen alarm, geen ingreep. Uit: niets.
func TestStuckModes(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	notify := zabbixStuck(71)
	notify.Mode = SelfHealNotify
	acts := stuckStep(map[uuid.UUID]*stuckTrack{}, []stuckObs{notify, synced(n2, "b", 3), synced(n3, "c", 3)}, t0)
	if kinds(acts) != "detected@zabbix-server-01,alarm@zabbix-server-01" || !strings.Contains(acts[1].Reason, "alleen melden") {
		t.Fatalf("melden: %s %+v", kinds(acts), acts)
	}
	off := zabbixStuck(71)
	off.Mode = SelfHealOff
	if acts := stuckStep(map[uuid.UUID]*stuckTrack{}, []stuckObs{off, synced(n2, "b", 3), synced(n3, "c", 3)}, t0); len(acts) != 0 {
		t.Fatalf("uit: %s", kinds(acts))
	}
	// Er loopt een taak in het cluster: vaststellen, maar niet ingrijpen.
	busy := zabbixStuck(71)
	busy.Busy = true
	if acts := stuckStep(map[uuid.UUID]*stuckTrack{}, []stuckObs{busy, synced(n2, "b", 3), synced(n3, "c", 3)}, t0); kinds(acts) != "detected@zabbix-server-01" {
		t.Fatalf("taak: %s", kinds(acts))
	}
}

// Niet Synced met een wachtrij die niet daalt telt pas na tien minuten;
// een donor zonder wachtrij nooit. Zonder query om af te breken volgt de
// herstart.
func TestStuckQueueAndDonor(t *testing.T) {
	tracks := map[uuid.UUID]*stuckTrack{}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	joined := func(q int64) stuckObs {
		o := zabbixStuck(q)
		o.Res.Threads = []protocol.DBThread{{ID: 2, User: "system user", Command: "Sleep", Time: 600, State: "Waiting for table metadata lock"}}
		return o
	}
	for i := 0; i < 10; i++ {
		if acts := stuckStep(tracks, []stuckObs{joined(int64(50 + i)), synced(n2, "b", 3), synced(n3, "c", 3)}, t0.Add(time.Duration(i)*time.Minute)); len(acts) != 0 {
			t.Fatalf("minuut %d: %s", i, kinds(acts))
		}
	}
	acts := stuckStep(tracks, []stuckObs{joined(60), synced(n2, "b", 3), synced(n3, "c", 3)}, t0.Add(10*time.Minute))
	if kinds(acts) != "detected@zabbix-server-01,restart@zabbix-server-01" {
		t.Fatalf("na tien minuten: %s %+v", kinds(acts), acts)
	}

	donor := synced(n2, "b", 3)
	donor.Res.StateCode, donor.Res.State = 2, "Donor/Desynced"
	tracks = map[uuid.UUID]*stuckTrack{}
	for i := 0; i <= 30; i++ {
		if acts := stuckStep(tracks, []stuckObs{synced(n1, "a", 3), donor, synced(n3, "c", 3)}, t0.Add(time.Duration(i)*time.Minute)); len(acts) != 0 {
			t.Fatalf("donor minuut %d: %s", i, kinds(acts))
		}
	}
}

// Flow control boven de helft van de tijd, tien minuten lang.
func TestStuckFlowControl(t *testing.T) {
	tracks := map[uuid.UUID]*stuckTrack{}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var acts []stuckAction
	for i := 0; i <= 11; i++ {
		o := synced(n1, "a", 3)
		o.Res.FlowPausedNs = int64(i) * int64(55*time.Second)
		acts = stuckStep(tracks, []stuckObs{o, synced(n2, "b", 3), synced(n3, "c", 3)}, t0.Add(time.Duration(i)*time.Minute))
		if i < 11 && len(acts) != 0 {
			t.Fatalf("minuut %d: %s", i, kinds(acts))
		}
	}
	if kinds(acts) != "detected@a,restart@a" || !strings.Contains(acts[0].Reason, "flow control") {
		t.Fatalf("flow control: %s %+v", kinds(acts), acts)
	}
}

// Query's die op een andere node op certification wachten: de oorzaak is
// de node met flow control, niet de node met de wachtende query's.
func TestStuckCertificationCulprit(t *testing.T) {
	tracks := map[uuid.UUID]*stuckTrack{}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	slow := func(i int) stuckObs {
		o := synced(n3, "c", 3)
		o.Res.FlowPausedNs = int64(i) * int64(50*time.Second)
		o.Res.Threads = []protocol.DBThread{{ID: 31, User: "app", Command: "Query", Time: 1000, State: "updating", Info: "update t set x=1"}}
		return o
	}
	stuckStep(tracks, []stuckObs{synced(n1, "a", 3), synced(n2, "b", 3), slow(0)}, t0)
	acts := stuckStep(tracks, []stuckObs{synced(n1, "a", 3), certWaiting(synced(n2, "b", 3)), slow(1)}, t0.Add(time.Minute))
	if kinds(acts) != "detected@c,kill@c" || acts[1].Thread.ID != 31 || !strings.Contains(acts[0].Reason, "certification") {
		t.Fatalf("%s %+v", kinds(acts), acts)
	}
}

func TestUpgradeDue(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tr := &stuckTrack{}
	o := synced(n1, "a", 3)
	if !upgradeDue(tr, o, now) {
		t.Fatal("Synced, nog niet gedraaid")
	}
	tr.upgradedStart = now.Add(-86400 * time.Second)
	if upgradeDue(tr, o, now.Add(time.Minute)) {
		t.Fatal("al gedraaid voor deze start")
	}
	o.Res.UptimeSeconds = 300
	if !upgradeDue(tr, o, now) {
		t.Fatal("na een herstart opnieuw")
	}
	for name, change := range map[string]func(o *stuckObs){
		"niet Synced":   func(o *stuckObs) { o.Res.StateCode = 3 },
		"auto-upgrade":  func(o *stuckObs) { o.Res.AutoUpgrade = true },
		"net gestart":   func(o *stuckObs) { o.Res.UptimeSeconds = 30 },
		"alleen melden": func(o *stuckObs) { o.Mode = SelfHealNotify },
		"taak":          func(o *stuckObs) { o.Busy = true },
	} {
		x := synced(n1, "a", 3)
		change(&x)
		if upgradeDue(&stuckTrack{}, x, now) {
			t.Errorf("%s: toch mariadb-upgrade", name)
		}
	}
}

func TestStuckGroups(t *testing.T) {
	alone := stuckObs{NodeID: n3, Res: &protocol.DBStuckResult{Running: true}}
	g := stuckGroups([]stuckObs{synced(n1, "a", 2), synced(n2, "b", 2), alone, {NodeID: uuid.New()}})
	if len(g) != 3 || len(g["galera:"+stuckUUID]) != 2 {
		t.Fatalf("%+v", g)
	}
}

func TestStuckNow(t *testing.T) {
	s := &Service{}
	a, b := uuid.New(), uuid.New()
	since := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.stuck.tracks = map[uuid.UUID]*stuckTrack{a: {since: since, reason: "Joined"}, b: {}}
	got := s.StuckNow()
	if len(got) != 1 || got[a].Since != since || got[a].Reason != "Joined" {
		t.Fatalf("%+v", got)
	}
}
