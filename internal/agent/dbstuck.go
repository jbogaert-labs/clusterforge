package agent

// Een vastgelopen MariaDB (protocol.DBStuck, opdracht Jonas 1/12). De agent
// leest de toestand van Galera en de processlist, en doet op verzoek van de
// server één ingreep: een query afbreken, MariaDB herstarten,
// mariadb-upgrade draaien, of de automatische mariadb-upgrade bij het
// starten uitzetten. Wanneer beslist de server (internal/databases); hier
// staan alleen de controles op deze node.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/agent/dbsql"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// stuckDropIn is de inhoud van de drop-in die debian-start (en dus
// mariadb-upgrade) bij het starten overslaat. De eerste ExecStartPost van
// de unit van MariaDB blijft.
const stuckDropIn = `# ClusterForge: geen automatische mariadb-upgrade bij het starten.
# Die kan bij Galera blijven hangen op een metadata lock en zo het hele
# cluster stilleggen. ClusterForge draait mariadb-upgrade zelf, met een
# timeout, als de node Synced is. Weghalen: dit bestand en daemon-reload.
[Service]
ExecStartPost=
ExecStartPost=+/bin/sh -c "systemctl unset-environment _WSREP_START_POSITION"
`

func (a *Agent) dbStuck(ctx context.Context, req *protocol.DBStuckRequest) protocol.DBResponse {
	res := protocol.DBResponse{Servers: []protocol.DBServer{}}
	if req == nil {
		res.Error = "geen actie in het verzoek"
		return res
	}
	units, err := a.dbUnits(ctx)
	if err != nil {
		res.Error = "systemctl show: " + err.Error()
		return res
	}
	u, ok := mariaUnit(units)
	if !ok {
		res.Error = "geen MariaDB op deze node"
		return res
	}
	st := a.stuckInspect(ctx, u.Name)
	if dropIn, err := a.stuckAutoUpgrade(ctx, u.Name); err == nil {
		st.AutoUpgrade = dropIn
	}
	if _, _, todo, err := a.rootDropInState(ctx, u.Name); err == nil {
		st.RootDropIn = todo
	}
	if !st.Running && u.Active == "failed" {
		a.stuckFailInfo(ctx, &st)
	}
	switch req.Action {
	case protocol.StuckInspect:
	case protocol.StuckKill:
		err = a.stuckKill(ctx, &st, req.ThreadID)
	case protocol.StuckRestart:
		_, err = a.dbRun(ctx, "systemctl", "restart", u.Name+".service")
		if err == nil {
			st = a.stuckInspect(ctx, u.Name)
			st.Done = "MariaDB herstart"
		}
	case protocol.StuckUpgrade:
		err = a.stuckUpgrade(ctx, &st)
	case protocol.StuckNoAutoUpgrade:
		err = a.stuckNoAutoUpgrade(ctx, &st)
	case protocol.StuckRootDropIn:
		var changed bool
		if changed, err = a.writeRootDropIn(ctx, u.Name); err == nil {
			st.RootDropIn = false
			st.Done = "niets te doen: de regels met systemctl lopen al als root"
			if changed {
				st.Done = "drop-in " + protocol.StuckRootDropInName + " geschreven: de regels met systemctl lopen als root"
			}
		}
	case protocol.StuckFixStart:
		err = a.stuckFixStart(ctx, &st)
	default:
		err = fmt.Errorf("onbekende actie %q", req.Action)
	}
	if err != nil {
		res.Error = err.Error()
	}
	res.Stuck = &st
	return res
}

// stuckInspect leest de toestand en de threads. Antwoordt MariaDB niet,
// dan is Running false.
func (a *Agent) stuckInspect(ctx context.Context, unit string) protocol.DBStuckResult {
	st := protocol.DBStuckResult{Unit: unit, Threads: []protocol.DBThread{}}
	rows, err := a.maria(ctx, false, dbsql.MariaVariables)
	if err != nil {
		st.Done = "MariaDB antwoordt niet: " + dbError(err)
		return st
	}
	vars := keyValues(rows)
	st.Running = true
	st.Version = shortVersion(vars["version"])
	st.Galera = strings.EqualFold(vars["wsrep_on"], "ON")
	if rows, err := a.maria(ctx, false, dbsql.MariaStuckStatus); err == nil {
		s := keyValues(rows)
		st.UptimeSeconds, _ = strconv.ParseInt(s["uptime"], 10, 64)
		if st.Galera {
			st.State, st.ClusterStatus, st.ClusterUUID = s["wsrep_local_state_comment"], s["wsrep_cluster_status"], s["wsrep_cluster_state_uuid"]
			st.StateCode, _ = strconv.Atoi(s["wsrep_local_state"])
			st.ClusterSize, _ = strconv.Atoi(s["wsrep_cluster_size"])
			st.Ready = strings.EqualFold(s["wsrep_ready"], "ON")
			st.RecvQueue, _ = strconv.ParseInt(s["wsrep_local_recv_queue"], 10, 64)
			st.FlowPausedNs, _ = strconv.ParseInt(s["wsrep_flow_control_paused_ns"], 10, 64)
		}
	}
	if rows, err := a.maria(ctx, false, dbsql.MariaThreads); err == nil {
		st.Threads = threadsOf(rows)
	}
	return st
}

func threadsOf(rows [][]string) []protocol.DBThread {
	out := []protocol.DBThread{}
	for _, r := range rows {
		if len(r) < 8 {
			continue
		}
		id, err := strconv.ParseInt(r[0], 10, 64)
		if err != nil {
			continue
		}
		t := protocol.DBThread{ID: id, User: r[1], Host: r[2], DB: r[3], Command: r[4], State: r[6], Info: r[7]}
		t.Time, _ = strconv.ParseInt(r[5], 10, 64)
		out = append(out, t)
	}
	return out
}

// stuckKill breekt één thread af, als hij er nog is en niet van MariaDB of
// Galera zelf is.
func (a *Agent) stuckKill(ctx context.Context, st *protocol.DBStuckResult, id int64) error {
	if !st.Running {
		return errors.New("MariaDB antwoordt niet")
	}
	i := slices.IndexFunc(st.Threads, func(t protocol.DBThread) bool { return t.ID == id })
	if i < 0 {
		return fmt.Errorf("thread %d bestaat niet meer", id)
	}
	if t := st.Threads[i]; t.System() {
		return fmt.Errorf("thread %d is van MariaDB of Galera zelf (%s, %s); die breekt ClusterForge nooit af", id, t.User, t.Command)
	}
	if _, err := a.maria(ctx, false, dbsql.Kill(id, st.Galera)); err != nil {
		return fmt.Errorf("KILL %d: %s", id, dbError(err))
	}
	st.Done = fmt.Sprintf("thread %d afgebroken", id)
	return nil
}

// stuckUpgrade draait mariadb-upgrade met een timeout, alleen op een node
// die Synced is (of zonder Galera). mariadb-upgrade doet niets als de
// tabellen al bij de versie passen, dus opnieuw draaien kan altijd.
func (a *Agent) stuckUpgrade(ctx context.Context, st *protocol.DBStuckResult) error {
	switch {
	case !st.Running:
		return errors.New("MariaDB antwoordt niet")
	case st.Galera && (st.StateCode != 4 || !st.Ready):
		return fmt.Errorf("deze Galera-node is %s, niet Synced; mariadb-upgrade wacht", orUnknown(st.State))
	}
	secs := strconv.Itoa(protocol.StuckUpgradeSeconds)
	out, err := a.dbRun(ctx, "timeout", secs, "mariadb-upgrade", "--skip-write-binlog")
	if err != nil && (notInstalled(err) || strings.Contains(err.Error(), "exit status 127")) {
		// timeout geeft 127 als mariadb-upgrade er niet is (MySQL, oud MariaDB).
		out, err = a.dbRun(ctx, "timeout", secs, "mysql_upgrade", "--skip-write-binlog")
	}
	st.Output = upgradeTail(string(out), 5)
	if err != nil {
		if strings.Contains(err.Error(), "exit status 124") {
			return fmt.Errorf("mariadb-upgrade duurde langer dan %s seconden en is gestopt", secs)
		}
		return fmt.Errorf("mariadb-upgrade: %w", err)
	}
	st.Done = "mariadb-upgrade gedraaid"
	return nil
}

// stuckAutoUpgrade zegt of de unit bij het starten nog debian-start draait
// zonder de drop-in van ClusterForge.
func (a *Agent) stuckAutoUpgrade(ctx context.Context, unit string) (bool, error) {
	p, err := a.path(filepath.Join("/etc/systemd/system", unit+".service.d", protocol.StuckDropIn))
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(p); err == nil {
		return false, nil
	}
	out, err := a.dbRun(ctx, "systemctl", "cat", unit+".service")
	if err != nil {
		return false, err
	}
	return strings.Contains(string(out), "debian-start"), nil
}

// stuckNoAutoUpgrade schrijft de drop-in en doet daemon-reload. MariaDB
// herstart niet; het geldt bij de volgende start.
func (a *Agent) stuckNoAutoUpgrade(ctx context.Context, st *protocol.DBStuckResult) error {
	if !st.AutoUpgrade {
		st.Done = "niets te doen: geen automatische mariadb-upgrade bij het starten"
		return nil
	}
	dir, err := a.path(filepath.Join("/etc/systemd/system", st.Unit+".service.d"))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, protocol.StuckDropIn), []byte(stuckDropIn), 0o644); err != nil {
		return err
	}
	// De drop-in met de regels als root komt na deze en zet ExecStartPost
	// opnieuw: uitrekenen met de nieuwe drop-in erbij (doet zelf
	// daemon-reload als hij wijzigt).
	if _, err := a.writeRootDropIn(ctx, st.Unit); err != nil {
		return fmt.Errorf("de drop-in %s: %w", protocol.StuckRootDropInName, err)
	}
	if _, err := a.dbRun(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	st.AutoUpgrade = false
	st.Done = "automatische mariadb-upgrade bij het starten uitgezet"
	return nil
}

func upgradeTail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
