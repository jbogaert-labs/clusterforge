package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/agent/agenttest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// De toestand van zabbix-server-01 op 1/12: Joined, wachtrij 71, de
// mariadb-upgrade van procs_priv wacht op een metadata lock die de applier
// vasthoudt.
func stuckHost(t *testing.T) (*Agent, *agenttest.Host) {
	root := t.TempDir()
	h := agenttest.NewHost(root, "10.0.199.11")
	h.SetUnit("mariadb", agenttest.Unit{Enabled: true, Active: true})
	h.MariaDB = &agenttest.MariaDB{
		Version: "11.8.6-MariaDB-deb13", Uptime: 18000,
		Galera: &agenttest.Galera{ClusterName: "zabbix", UUID: posUUID, Status: "Primary", Size: 3, State: 3, Comment: "Joined",
			RecvQueue: 71, FlowPausedNs: 9_000_000_000},
		Threads: []protocol.DBThread{
			{ID: 2, User: "system user", Command: "Sleep", Time: 18000, State: "Waiting for table metadata lock"},
			{ID: 14, User: "root", Host: "localhost", Command: "Query", Time: 18000, State: "Waiting for table metadata lock",
				Info: "alter table procs_priv modify Grantor varchar(384) COLLATE utf8mb3_bin not null default ''"},
		},
		UpgradeOutput: "Phase 1/8: Checking and upgrading mysql database\nOK\n",
	}
	a := dbAgent(h)
	a.Root = root
	return a, h
}

func stuck(a *Agent, action string, thread int64) protocol.DBResponse {
	return a.dbOp(context.Background(), protocol.DBRequest{Op: protocol.DBStuck, Stuck: &protocol.DBStuckRequest{Action: action, ThreadID: thread}})
}

func TestDBStuckInspectAndKill(t *testing.T) {
	a, h := stuckHost(t)
	res := stuck(a, protocol.StuckInspect, 0)
	st := res.Stuck
	if res.Error != "" || st == nil || !st.Galera || st.State != "Joined" || st.RecvQueue != 71 || st.FlowPausedNs != 9_000_000_000 ||
		st.ClusterSize != 3 || len(st.Threads) != 2 || !st.AutoUpgrade || st.UptimeSeconds != 18000 {
		t.Fatalf("%+v %+v", res, st)
	}
	// De applier van Galera breekt de agent nooit af.
	if res := stuck(a, protocol.StuckKill, 2); !strings.Contains(res.Error, "van MariaDB of Galera zelf") {
		t.Fatalf("systeemthread: %+v", res)
	}
	// Met wsrep_on=OFF lukt KILL op een node die niet Synced is.
	res = stuck(a, protocol.StuckKill, 14)
	if res.Error != "" || res.Stuck.Done != "thread 14 afgebroken" || len(h.MariaDB.Threads) != 1 {
		t.Fatalf("kill: %+v", res)
	}
	if !slices.ContainsFunc(queries(h), func(q string) bool { return q == "SET SESSION wsrep_on=OFF; KILL 14" }) {
		t.Fatalf("query's: %q", queries(h))
	}
	if res := stuck(a, protocol.StuckKill, 14); !strings.Contains(res.Error, "bestaat niet meer") {
		t.Fatalf("twee keer: %+v", res)
	}
}

func TestDBStuckUpgradeAndDropIn(t *testing.T) {
	a, h := stuckHost(t)
	// Niet Synced: mariadb-upgrade wacht.
	if res := stuck(a, protocol.StuckUpgrade, 0); !strings.Contains(res.Error, "niet Synced") {
		t.Fatalf("Joined: %+v", res)
	}
	h.Locked(func() { h.MariaDB.Galera.State, h.MariaDB.Galera.Comment, h.MariaDB.Galera.Ready = 4, "Synced", true })
	res := stuck(a, protocol.StuckUpgrade, 0)
	if res.Error != "" || res.Stuck.Done != "mariadb-upgrade gedraaid" || !strings.Contains(res.Stuck.Output, "OK") {
		t.Fatalf("upgrade: %+v", res)
	}
	if !slices.Contains(h.Calls(), "timeout 600 mariadb-upgrade --skip-write-binlog") {
		t.Fatalf("aanroepen: %q", h.Calls())
	}
	// De drop-in zet debian-start uit; MariaDB herstart niet.
	res = stuck(a, protocol.StuckNoAutoUpgrade, 0)
	if res.Error != "" || res.Stuck.AutoUpgrade || !strings.Contains(res.Stuck.Done, "uitgezet") {
		t.Fatalf("drop-in: %+v", res)
	}
	b, err := os.ReadFile(filepath.Join(a.Root, "etc/systemd/system/mariadb.service.d", protocol.StuckDropIn))
	if err != nil || !strings.Contains(string(b), "ExecStartPost=\n") {
		t.Fatalf("drop-in: %q %v", b, err)
	}
	if slices.ContainsFunc(h.Calls(), func(c string) bool { return strings.HasPrefix(c, "systemctl restart") }) {
		t.Fatal("MariaDB herstart")
	}
	if res := stuck(a, protocol.StuckInspect, 0); res.Stuck.AutoUpgrade {
		t.Fatal("na de drop-in nog automatische upgrade")
	}
	// Herstarten.
	if res := stuck(a, protocol.StuckRestart, 0); res.Error != "" || res.Stuck.Done != "MariaDB herstart" {
		t.Fatalf("herstart: %+v", res)
	}
}
