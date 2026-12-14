package cronjobs

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/cronexpr"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func on(host string) JobNode { return JobNode{NodeID: uuid.New(), Hostname: host, Enabled: true} }

func kinds(ws []Warning) map[string]string {
	out := map[string]string{}
	for _, w := range ws {
		out[w.Kind] = w.Level
	}
	return out
}

func TestWarnings(t *testing.T) {
	both := clusterContext{components: map[string]bool{protocol.DBMariaDB: true, protocol.DBPostgreSQL: true}}
	none := clusterContext{components: map[string]bool{}}
	cases := []struct {
		name string
		cmd  string
		cc   clusterContext
		want map[string]string
	}{
		{"galera met onderdeel", "/usr/bin/galera_new_cluster", both, map[string]string{"galera_bootstrap": LevelDanger}},
		{"galera zonder onderdeel", "sed -i s/safe_to_bootstrap: 0/1/ grastate.dat", none, map[string]string{"galera_bootstrap": LevelWarning}},
		{"mariadb herstart", "systemctl restart mariadb", both, map[string]string{"db_restart": LevelWarning}},
		{"postgres herstart zonder onderdeel", "systemctl restart postgresql@16-main", none, map[string]string{}},
		{"patroni herstart", "service patroni restart", clusterContext{components: map[string]bool{protocol.DBPostgreSQL: true}}, map[string]string{"db_restart": LevelWarning}},
		{"postgres-service met versie", "service postgresql-16 restart", both, map[string]string{"db_restart": LevelWarning}},
		{"mysql status is geen herstart", "service mysql status", both, map[string]string{}},
		{"promote", "pg_ctlcluster 16 main promote", both, map[string]string{"pg_failover": LevelDanger}},
		{"rsync naar andere host", "rsync -a /data/ backup@nas01:/srv/data/", none, map[string]string{"rsync": LevelInfo}},
		{"rsync lokaal", "rsync -a /data/ /mnt/backup/", none, map[string]string{}},
		{"gewone job", "/usr/local/bin/logrotate-extra", both, map[string]string{}},
	}
	for _, c := range cases {
		j := Job{Command: c.cmd, Nodes: []JobNode{on("db1")}}
		got := kinds(warnings(j, c.cc))
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, wil %v", c.name, got, c.want)
			continue
		}
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, wil %q", c.name, k, got[k], v)
			}
		}
	}
	// Uitgeschakeld, uit een pakket of van ClusterForge zelf: geen
	// waarschuwing.
	off := Job{Command: "galera_new_cluster", Nodes: []JobNode{{NodeID: uuid.New(), Hostname: "db1"}}}
	pkg := Job{Command: "galera_new_cluster", Package: "mariadb-server", Nodes: []JobNode{on("db1")}}
	cf := Job{Command: "galera_new_cluster", ClusterForge: true, Nodes: []JobNode{on("db1")}}
	for _, j := range []Job{off, pkg, cf} {
		if ws := warnings(j, both); len(ws) != 0 {
			t.Errorf("verwacht geen waarschuwing: %+v", ws)
		}
	}
}

func TestAnalyzeVariants(t *testing.T) {
	a, b := on("web1"), on("web2")
	g := &Group{Jobs: []Job{
		{Source: protocol.CronSourceCronD, File: "/etc/cron.d/backup", User: "root", Schedule: "0 2 * * *", Command: "backup", Nodes: []JobNode{a}},
		{Source: protocol.CronSourceCronD, File: "/etc/cron.d/backup", User: "root", Schedule: "0 3 * * *", Command: "backup", Nodes: []JobNode{b}},
		// Twee regels in hetzelfde bestand op dezelfde node: geen afwijking.
		{Source: protocol.CronSourceCronD, File: "/etc/cron.d/two", User: "root", Schedule: "0 1 * * *", Command: "x", Nodes: []JobNode{a}},
		{Source: protocol.CronSourceCronD, File: "/etc/cron.d/two", User: "root", Schedule: "0 4 * * *", Command: "y", Nodes: []JobNode{a}},
		// Periodieke scripts vergelijkt de sleutel al.
		{Source: protocol.CronSourcePeriodic, File: "/etc/cron.daily/x", Schedule: "daily", Command: "x", Nodes: []JobNode{a}},
		{Source: protocol.CronSourcePeriodic, File: "/etc/cron.daily/x", Schedule: "daily", Command: "y", Nodes: []JobNode{b}},
	}}
	analyze(g, clusterContext{components: map[string]bool{}})
	if len(g.Jobs[0].Differs) != 1 || g.Jobs[0].Differs[0].Hostname != "web2" || g.Jobs[0].Differs[0].Schedule != "0 3 * * *" {
		t.Fatalf("afwijking job 0: %+v", g.Jobs[0].Differs)
	}
	if len(g.Jobs[1].Differs) != 1 || g.Jobs[1].Differs[0].Hostname != "web1" {
		t.Fatalf("afwijking job 1: %+v", g.Jobs[1].Differs)
	}
	for i := 2; i < len(g.Jobs); i++ {
		if len(g.Jobs[i].Differs) != 0 {
			t.Fatalf("job %d hoort geen afwijking te hebben: %+v", i, g.Jobs[i].Differs)
		}
	}
}

func TestDescribe(t *testing.T) {
	cases := map[[2]string]string{
		{protocol.CronSourcePeriodic, "daily"}:                           "elke dag (cron.daily)",
		{protocol.CronSourceTimer, "OnCalendar=daily"}:                   "elke dag om 00:00",
		{protocol.CronSourceTimer, "OnBootSec=5min; OnUnitActiveSec=6h"}: "5min na het opstarten, elke 6h",
		{protocol.CronSourceTimer, "OnCalendar=Sat *-*-* 03:00:00"}:      "volgens Sat *-*-* 03:00:00",
		{protocol.CronSourceCronD, "geen schema"}:                        "",
	}
	for in, want := range cases {
		if got := Describe(in[0], in[1]); got != want {
			t.Errorf("Describe(%q, %q) = %q, wil %q", in[0], in[1], got, want)
		}
	}
	if Describe(protocol.CronSourceCronD, "*/5 * * * *") == "" {
		t.Error("een gewoon cronschema hoort een beschrijving te krijgen")
	}
}

func TestNextRunAndLastScheduled(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 7, 0, 0, time.UTC)
	next := NextRun("*/15 * * * *", now)
	if next == nil || !next.Equal(time.Date(2026, 11, 30, 10, 15, 0, 0, time.UTC)) {
		t.Fatalf("volgende run: %v", next)
	}
	if NextRun("onzin", now) != nil {
		t.Fatal("onleesbaar schema hoort nil te geven")
	}
	sc, err := cronexpr.Parse("0 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	last := lastScheduled(sc, now.Add(-3*time.Hour), now)
	if !last.Equal(time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("laatste geplande run: %v", last)
	}
	if got := lastScheduled(sc, now, now.Add(time.Minute)); !got.IsZero() {
		t.Fatalf("geen run in het venster: %v", got)
	}
}

func TestKeyAndBytes(t *testing.T) {
	e := protocol.CronEntry{Source: "cron.d", File: "/etc/cron.d/a", User: "root", Schedule: "* * * * *", Command: "true"}
	k := Key(e)
	if len(k) != 24 || Key(e) != k {
		t.Fatalf("sleutel: %q", k)
	}
	e.Command = "false"
	if Key(e) == k {
		t.Fatal("ander commando hoort een andere sleutel te geven")
	}
	for in, want := range map[int64]string{5 << 20: "5 MiB", 3 << 30: "3.0 GiB", 2 << 40: "2.0 TiB"} {
		if got := humanBytes(in); got != want {
			t.Errorf("humanBytes(%d) = %q, wil %q", in, got, want)
		}
	}
}
