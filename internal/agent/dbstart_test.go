package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/agent/agenttest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestRootDropIn(t *testing.T) {
	cat := `# /usr/lib/systemd/system/mariadb.service
[Unit]
Description=MariaDB
ExecStartPre=/bin/false systemctl
[Service]
User=mysql
ExecStartPre=+/usr/bin/install -m 755 -o mysql -g root -d /var/run/mysqld
ExecStartPre=/bin/sh -c "systemctl unset-environment _WSREP_START_POSITION"
ExecStartPre=/bin/sh -c "[ ! -e /usr/bin/galera_recovery ] && VAR= || \
 VAR=` + "`cd /usr/bin/..; /usr/bin/galera_recovery`" + `; [ $? -eq 0 ] \
 && systemctl set-environment _WSREP_START_POSITION=$VAR || exit 1"
ExecStartPost=-/bin/sh -c "systemctl unset-environment _WSREP_START_POSITION"
ExecStartPost=/etc/mysql/debian-start

# /etc/systemd/system/mariadb.service.d/cf-geen-auto-upgrade.conf
[Service]
ExecStartPost=
ExecStartPost=!/bin/sh -c "systemctl unset-environment X"

# /etc/systemd/system/mariadb.service.d/zz-cf-systemctl-als-root.conf
[Service]
ExecStartPre=
ExecStartPre=/bin/oud
`
	got, needed := rootDropIn(cat, "")
	if !needed {
		t.Fatal("needed")
	}
	want := rootDropInHead + `[Service]
ExecStartPre=
ExecStartPre=+/usr/bin/install -m 755 -o mysql -g root -d /var/run/mysqld
ExecStartPre=+/bin/sh -c "systemctl unset-environment _WSREP_START_POSITION"
ExecStartPre=+/bin/sh -c "[ ! -e /usr/bin/galera_recovery ] && VAR= ||  VAR=` + "`cd /usr/bin/..; /usr/bin/galera_recovery`" + `; [ $? -eq 0 ]  && systemctl set-environment _WSREP_START_POSITION=$VAR || exit 1"
ExecStartPost=
ExecStartPost=!/bin/sh -c "systemctl unset-environment X"
`
	if got != want {
		t.Fatalf("drop-in:\n%s\nverwacht:\n%s", got, want)
	}
	// Alles al als root: niets nodig.
	if _, needed := rootDropIn("# /usr/lib/systemd/system/mariadb.service\n[Service]\nExecStartPre=+/bin/sh -c \"systemctl x\"\n", ""); needed {
		t.Fatal("al als root")
	}
	if v, ok := execAsRoot("-@/bin/systemctl x"); !ok || v != "+-@/bin/systemctl x" {
		t.Fatalf("prefix: %q", v)
	}
}

func TestFailCause(t *testing.T) {
	for _, c := range []struct{ journal, cause, reason string }{
		{"Starting mariadb.service - MariaDB 11.8.6 database server...\nWSREP_SST: [INFO] Joiner cleanup done\nFailed to set environment: Access denied\nmariadb.service: Control process exited, code=exited, status=1/FAILURE\nmariadb.service: Failed with result 'exit-code'.\nFailed to start mariadb.service - MariaDB 11.8.6 database server.\n",
			protocol.FailSystemctlDenied, "Failed to set environment: Access denied"},
		// Een oude fout vóór de laatste startpoging telt niet.
		{"Starting MariaDB...\nWSREP_SST: [ERROR] Cleanup after exit with status:32\nStarting MariaDB...\n[ERROR] Can't start server : Bind on unix socket: No such file or directory\nFailed to start MariaDB.\n",
			protocol.FailRunDir, "[ERROR] Can't start server : Bind on unix socket: No such file or directory"},
		{"Starting MariaDB...\n[ERROR] mariadbd: Error writing file 'binlog' (Errcode: 28 \"No space left on device\")\n", protocol.FailDiskFull, ""},
		{"Starting MariaDB...\nWSREP_SST: [ERROR] Cleanup after exit with status:32\nFailed to start MariaDB.\n", protocol.FailSST, ""},
		{"Starting MariaDB...\n[ERROR] InnoDB: Plugin initialization aborted with error Generic error\nmariadb.service: Failed with result 'exit-code'.\nFailed to start MariaDB.\n", "",
			"[ERROR] InnoDB: Plugin initialization aborted with error Generic error"},
	} {
		reason, cause := failCause(c.journal)
		if cause != c.cause || c.reason != "" && reason != c.reason || reason == "" {
			t.Errorf("%q: %q %q", c.journal, reason, cause)
		}
	}
}

// HomeAssistant3 op 6/12: de joiner kreeg de SST, maar mariadb.service
// faalt met "Failed to set environment: Access denied".
func TestDBStuckFixStart(t *testing.T) {
	a, h := stuckHost(t)
	h.SetUnit("mariadb", agenttest.Unit{Enabled: true, Failed: true})
	h.Locked(func() { h.MariaDB.Down, h.MariaDB.StartNeedsRoot, h.MariaDB.UpOnStart = true, true, true })
	h.SetJournal("mariadb", "Starting mariadb.service - MariaDB 11.8.6 database server...\nFailed to set environment: Access denied\n"+
		"mariadb.service: Failed with result 'exit-code'.\nFailed to start mariadb.service - MariaDB 11.8.6 database server.\n")
	res := stuck(a, protocol.StuckInspect, 0)
	st := res.Stuck
	if st == nil || st.Running || !st.Failed || st.FailCause != protocol.FailSystemctlDenied || !st.RootDropIn ||
		st.FailReason != "Failed to set environment: Access denied" {
		t.Fatalf("inspect: %+v %+v", res, st)
	}
	res = stuck(a, protocol.StuckFixStart, 0)
	if res.Error != "" || res.Stuck == nil || !res.Stuck.Running || !strings.Contains(res.Stuck.Done, "drop-in zz-cf-systemctl-als-root.conf geschreven") {
		t.Fatalf("fix: %+v %+v", res, res.Stuck)
	}
	b, err := os.ReadFile(filepath.Join(h.Root, "etc/systemd/system/mariadb.service.d", protocol.StuckRootDropInName))
	if err != nil || !strings.Contains(string(b), `ExecStartPost=+/bin/sh -c "systemctl unset-environment _WSREP_START_POSITION"`) ||
		!strings.Contains(string(b), "ExecStartPost=/etc/mysql/debian-start") || !strings.Contains(string(b), "&& systemctl set-environment") {
		t.Fatalf("drop-in: %s %v", b, err)
	}
	// Daarna is er niets meer te doen.
	if st := stuck(a, protocol.StuckInspect, 0).Stuck; st.RootDropIn || st.Failed {
		t.Fatalf("na het herstel: %+v", st)
	}
	// De drop-in tegen de automatische mariadb-upgrade werkt de drop-in
	// met root bij: debian-start valt ook daar weg.
	if res := stuck(a, protocol.StuckNoAutoUpgrade, 0); res.Error != "" {
		t.Fatalf("no auto upgrade: %+v", res)
	}
	b, _ = os.ReadFile(filepath.Join(h.Root, "etc/systemd/system/mariadb.service.d", protocol.StuckRootDropInName))
	if strings.Contains(string(b), "debian-start") || !strings.Contains(string(b), "ExecStartPost=+/bin/sh") {
		t.Fatalf("na no_auto_upgrade: %s", b)
	}
}

func TestDBStuckFixStartUnknown(t *testing.T) {
	a, h := stuckHost(t)
	h.SetUnit("mariadb", agenttest.Unit{Enabled: true, Failed: true})
	h.Locked(func() { h.MariaDB.Down = true })
	h.SetJournal("mariadb", "Starting MariaDB...\n[ERROR] InnoDB: Plugin initialization aborted with error Generic error\nFailed to start MariaDB.\n")
	res := stuck(a, protocol.StuckFixStart, 0)
	if !strings.Contains(res.Error, "geen bekende oorzaak") || res.Stuck.FailCause != "" {
		t.Fatalf("onbekend: %+v", res)
	}
	// Een gestopte (niet gefaalde) MariaDB start ClusterForge niet.
	h.SetUnit("mariadb", agenttest.Unit{Enabled: true})
	if res := stuck(a, protocol.StuckFixStart, 0); !strings.Contains(res.Error, "niet gefaald") {
		t.Fatalf("gestopt: %+v", res)
	}
}

func TestDBStuckRootDropIn(t *testing.T) {
	a, h := stuckHost(t)
	res := stuck(a, protocol.StuckRootDropIn, 0)
	if res.Error != "" || res.Stuck.RootDropIn || !strings.Contains(res.Stuck.Done, "geschreven") {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(strings.Join(h.Calls(), "\n"), "systemctl daemon-reload") {
		t.Fatalf("aanroepen: %q", h.Calls())
	}
	if res := stuck(a, protocol.StuckRootDropIn, 0); !strings.Contains(res.Stuck.Done, "niets te doen") {
		t.Fatalf("tweede keer: %+v", res)
	}
}
