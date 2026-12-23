// Package dbsql bevat de vaste query's waarmee cf-agent MariaDB en
// PostgreSQL leest, en de opdrachten waarmee hij een database of gebruiker
// aanmaakt of weghaalt (write.go). De agent voert geen andere SQL uit; de
// nagespeelde databases in agenttest antwoorden op precies deze query's.
package dbsql

// De query's van MariaDB. Ze lezen alleen variabelen, status en
// information_schema.
const (
	MariaVariables = "SHOW GLOBAL VARIABLES WHERE Variable_name IN " +
		"('version', 'wsrep_on', 'wsrep_cluster_name', 'max_connections', 'read_only', 'port')"
	MariaStatus = "SHOW GLOBAL STATUS WHERE Variable_name IN ('Threads_connected', 'Uptime', " +
		"'wsrep_cluster_size', 'wsrep_cluster_status', 'wsrep_cluster_state_uuid', 'wsrep_local_state', " +
		"'wsrep_local_state_comment', 'wsrep_ready', 'wsrep_incoming_addresses')"
	// MariaPosition is waar een Galera-node staat: zijn toestand en de
	// laatste transactie.
	MariaPosition = "SHOW GLOBAL STATUS WHERE Variable_name IN ('wsrep_cluster_size', 'wsrep_cluster_status', " +
		"'wsrep_cluster_state_uuid', 'wsrep_local_state', 'wsrep_local_state_comment', 'wsrep_ready', 'wsrep_last_committed', 'Uptime')"
	// MariaSource is de replicatie van een replica, met kolomnamen.
	MariaSource = "SHOW ALL SLAVES STATUS"
	// MariaReplicas zijn de replica's die nu de binlog van deze server lezen.
	MariaReplicas  = "SELECT HOST FROM information_schema.PROCESSLIST WHERE COMMAND LIKE 'Binlog Dump%'"
	MariaDatabases = "SELECT s.SCHEMA_NAME, COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0), COUNT(t.TABLE_NAME) " +
		"FROM information_schema.SCHEMATA s LEFT JOIN information_schema.TABLES t " +
		"ON t.TABLE_SCHEMA = s.SCHEMA_NAME AND t.TABLE_TYPE = 'BASE TABLE' " +
		"WHERE s.SCHEMA_NAME NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys') " +
		"GROUP BY s.SCHEMA_NAME ORDER BY s.SCHEMA_NAME"
	// MariaClients zijn de verbindingen van clients, één rij per
	// verbinding, zonder de agent zelf, de replicatie en de threads van
	// MariaDB en Galera.
	MariaClients = "SELECT USER, HOST, COALESCE(DB, '') FROM information_schema.PROCESSLIST " +
		"WHERE ID <> CONNECTION_ID() AND COMMAND NOT IN ('Daemon', 'Binlog Dump', 'Binlog Dump GTID') " +
		"AND USER NOT IN ('system user', 'event_scheduler', 'unauthenticated user')"
	// MariaMetrics zijn de tellers voor de grafieken: verbindingen,
	// query's, de buffer pool en bij Galera de wachtrij en flow control.
	MariaMetrics = "SELECT LOWER(VARIABLE_NAME), VARIABLE_VALUE FROM information_schema.GLOBAL_STATUS WHERE VARIABLE_NAME IN " +
		"('THREADS_CONNECTED', 'QUESTIONS', 'INNODB_BUFFER_POOL_BYTES_DATA', 'WSREP_LOCAL_RECV_QUEUE', " +
		"'WSREP_FLOW_CONTROL_PAUSED_NS', 'WSREP_LOCAL_STATE', 'WSREP_CLUSTER_SIZE') UNION ALL " +
		"SELECT LOWER(VARIABLE_NAME), VARIABLE_VALUE FROM information_schema.GLOBAL_VARIABLES WHERE VARIABLE_NAME IN " +
		"('MAX_CONNECTIONS', 'INNODB_BUFFER_POOL_SIZE')"
)

// De gebruikers van MariaDB en hun rechten: alleen namen, hosts en
// rechten, nooit een wachtwoord of hash.
const (
	MariaUsers        = "SELECT User, Host FROM mysql.user WHERE is_role = 'N' ORDER BY User, Host"
	MariaUserGrants   = "SELECT GRANTEE, PRIVILEGE_TYPE FROM information_schema.USER_PRIVILEGES"
	MariaSchemaGrants = "SELECT GRANTEE, TABLE_SCHEMA, PRIVILEGE_TYPE FROM information_schema.SCHEMA_PRIVILEGES"
)

// De query's van PostgreSQL. Ze lezen alleen instellingen, statistieken en
// de catalogus.
const (
	PGInfo = "SELECT current_setting('server_version'), pg_is_in_recovery(), current_setting('max_connections'), " +
		"(SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend'), " +
		"extract(epoch FROM now() - pg_postmaster_start_time())::bigint, current_setting('default_transaction_read_only')"
	PGDatabases = "SELECT datname, pg_database_size(oid) FROM pg_database WHERE datallowconn AND NOT datistemplate ORDER BY datname"
	PGTables    = "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace " +
		"WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%'"
	PGReplicas = "SELECT coalesce(host(client_addr), ''), coalesce(state, ''), coalesce(sync_state, ''), " +
		"coalesce(pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn), 0)::bigint FROM pg_stat_replication ORDER BY 1"
	PGSource = "SELECT coalesce(sender_host, ''), status, " +
		"CASE WHEN pg_last_wal_receive_lsn() = pg_last_wal_replay_lsn() THEN 0 " +
		"ELSE coalesce(extract(epoch FROM now() - pg_last_xact_replay_timestamp()), -1) END::bigint FROM pg_stat_wal_receiver"
	// PGClients zijn de verbindingen van clients per gebruiker, adres en
	// database, zonder de agent zelf en zonder walsenders en de processen
	// van PostgreSQL.
	PGClients = "SELECT usename, coalesce(host(client_addr), ''), coalesce(datname, ''), count(*) FROM pg_stat_activity " +
		"WHERE backend_type = 'client backend' AND pid <> pg_backend_pid() AND usename IS NOT NULL GROUP BY 1, 2, 3 ORDER BY 1, 2, 3"
	// PGMetrics zijn de tellers voor de grafieken, in één rij: verbindingen,
	// het maximum, transacties, blokken uit de cache en van schijf, de
	// shared buffers in bytes, of het een replica is, en hoeveel seconden
	// een replica achterloopt (-1 op de primary of als het niet te zeggen
	// is).
	// PGTimeline is the timeline of the node from PostgreSQL itself, for when
	// Patroni does not report it: a replica reports it only when it may open
	// a local replication connection. A streaming replica takes the timeline
	// it receives; otherwise the one of the last checkpoint or restartpoint.
	PGTimeline = "SELECT CASE WHEN pg_is_in_recovery() THEN coalesce((SELECT received_tli FROM pg_stat_wal_receiver WHERE received_tli > 0 LIMIT 1), " +
		"(SELECT timeline_id FROM pg_control_checkpoint())) ELSE (SELECT timeline_id FROM pg_control_checkpoint()) END"
	// PGReceiver zegt of een replica WAL ontvangt: de status van de
	// ontvanger, none als er geen is, leeg op de primary. Wat de primary al
	// opruimde, krijgt een replica niet meer: de ontvanger begint dan
	// telkens opnieuw en komt niet verder.
	PGReceiver = "SELECT CASE WHEN NOT pg_is_in_recovery() THEN '' ELSE coalesce((SELECT status FROM pg_stat_wal_receiver LIMIT 1), 'none') END"
	// PGOpenTransactions lists the open transactions PGActivity chooses
	// from: when each started, its user, database, program, address, state
	// and pid. A prepared transaction counts too, with its name as the
	// program. Without the agent itself, the processes of PostgreSQL and a
	// dump, which is one long transaction by design. The agent only runs it
	// as a part of PGActivity.
	PGOpenTransactions = "SELECT xact_start AS since, usename::text AS usename, datname::text AS datname, application_name AS app, " +
		"coalesce(host(client_addr), '') AS addr, state, pid FROM pg_stat_activity " +
		"WHERE xact_start IS NOT NULL AND backend_type = 'client backend' AND pid <> pg_backend_pid() " +
		"AND application_name NOT IN ('pg_dump', 'pg_dumpall') " +
		"UNION ALL SELECT prepared, owner::text, database::text, gid, '', 'prepared', 0 FROM pg_prepared_xacts"
	// PGActivity is what the monitoring asks about the work in PostgreSQL,
	// in one row: whether this is a replica, the open transaction that
	// started first (its age in seconds and what PGOpenTransactions says
	// about it), the deadlocks since the statistics were reset, and the age
	// of the oldest transaction id that is not frozen yet.
	PGActivity = "SELECT pg_is_in_recovery(), coalesce(t.age, 0), coalesce(t.usename, ''), coalesce(t.datname, ''), coalesce(t.app, ''), " +
		"coalesce(t.addr, ''), coalesce(t.state, ''), coalesce(t.pid, 0), " +
		"(SELECT coalesce(sum(deadlocks), 0) FROM pg_stat_database), (SELECT coalesce(max(age(datfrozenxid)), 0) FROM pg_database) " +
		"FROM (SELECT 1) one LEFT JOIN LATERAL (SELECT greatest(extract(epoch FROM now() - x.since), 0)::bigint AS age, x.* FROM (" +
		PGOpenTransactions + ") x ORDER BY x.since LIMIT 1) t ON true"
	PGMetrics = "SELECT (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend'), current_setting('max_connections'), " +
		"coalesce(sum(xact_commit + xact_rollback), 0), coalesce(sum(blks_hit), 0), coalesce(sum(blks_read), 0), " +
		"(SELECT setting::bigint * pg_size_bytes(unit) FROM pg_settings WHERE name = 'shared_buffers'), pg_is_in_recovery(), " +
		"CASE WHEN NOT pg_is_in_recovery() THEN -1 WHEN pg_last_wal_receive_lsn() = pg_last_wal_replay_lsn() THEN 0 " +
		"ELSE coalesce(extract(epoch FROM now() - pg_last_xact_replay_timestamp()), -1) END::bigint FROM pg_stat_database"
)

// All zijn alle query's die de agent ooit uitvoert. Tests en de
// nagespeelde databases in agenttest gebruiken de lijst.
var All = []string{
	MariaVariables, MariaStatus, MariaPosition, MariaSource, MariaReplicas, MariaDatabases, MariaClients, MariaMetrics,
	MariaUsers, MariaUserGrants, MariaSchemaGrants,
	PGInfo, PGDatabases, PGTables, PGReplicas, PGSource, PGClients, PGMetrics, PGTimeline, PGReceiver, PGActivity,
	PGRoles, PGDatabaseGrants, PGDumpTables,
}

// Scheidingstekens voor de uitvoer van psql: unit separator tussen velden,
// record separator tussen rijen, zodat een naam met een tab of een
// regeleinde de uitvoer niet breekt.
const (
	PGFieldSep  = "\x1f"
	PGRecordSep = "\x1e"
)
