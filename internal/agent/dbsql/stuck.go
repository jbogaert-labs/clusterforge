package dbsql

import "fmt"

// De query's voor een vastgelopen MariaDB (protocol.DBStuck).
const (
	// MariaStuckStatus is de toestand van Galera met de wachtrij en de
	// teller van flow control.
	MariaStuckStatus = "SHOW GLOBAL STATUS WHERE Variable_name IN ('Uptime', 'wsrep_cluster_size', 'wsrep_cluster_status', " +
		"'wsrep_cluster_state_uuid', 'wsrep_local_state', 'wsrep_local_state_comment', 'wsrep_ready', " +
		"'wsrep_local_recv_queue', 'wsrep_flow_control_paused_ns')"
	// MariaThreads zijn de threads die niet slapen, zonder de agent zelf,
	// de oudste eerst. Info is ingekort.
	MariaThreads = "SELECT ID, USER, COALESCE(HOST, ''), COALESCE(DB, ''), COMMAND, TIME, COALESCE(STATE, ''), " +
		"LEFT(COALESCE(INFO, ''), 300) FROM information_schema.PROCESSLIST " +
		"WHERE ID <> CONNECTION_ID() AND COMMAND <> 'Sleep' ORDER BY TIME DESC LIMIT 200"
)

// Kill breekt thread id af. Bij Galera eerst wsrep_on=OFF voor deze
// sessie: anders weigert MariaDB de KILL met ERROR 1047 zolang de node niet
// Synced is.
func Kill(id int64, galera bool) string {
	if galera {
		return fmt.Sprintf("SET SESSION wsrep_on=OFF; KILL %d", id)
	}
	return fmt.Sprintf("KILL %d", id)
}
