package protocol

import "time"

// Vastgelopen MariaDB (opdracht Jonas 1/12): de agent leest de toestand
// van Galera en de processlist, breekt op verzoek één query af (met
// wsrep_on=OFF voor die sessie, anders geeft KILL ERROR 1047), herstart
// MariaDB, draait mariadb-upgrade met een timeout, en zet de automatische
// mariadb-upgrade bij het starten uit (de ExecStartPost debian-start). De
// server beslist wanneer; de agent controleert alleen dat het veilig is
// op zijn eigen node.

// StuckSince is de eerste protocolversie met DBStuck.
const StuckSince = 59

// StuckStartSince is de eerste protocolversie die een gefaalde start van
// MariaDB leest en herstelt (StuckFixStart, StuckRootDropIn; 6/12).
const StuckStartSince = 61

// DBStuck is het databaseverzoek voor een vastgelopen MariaDB.
const DBStuck = "stuck"

// Wat een DBStuck doet.
const (
	// StuckInspect leest de toestand van Galera en de processlist.
	StuckInspect = "inspect"
	// StuckKill breekt ThreadID af. Nooit een thread van MariaDB of Galera
	// zelf (system user, event_scheduler, Daemon, replicatie).
	StuckKill = "kill"
	// StuckRestart herstart de unit van MariaDB op deze node.
	StuckRestart = "restart"
	// StuckUpgrade draait mariadb-upgrade --skip-write-binlog met een
	// timeout, alleen als de node Synced is (of geen Galera heeft).
	StuckUpgrade = "upgrade"
	// StuckNoAutoUpgrade zet de automatische mariadb-upgrade bij het
	// starten uit met een systemd drop-in, als de unit debian-start
	// draait. Werkt bij de volgende start; MariaDB herstart niet.
	StuckNoAutoUpgrade = "no_auto_upgrade"
	// StuckRootDropIn schrijft de drop-in StuckRootDropInName (of werkt
	// hem bij) zodat de regels met systemctl als root lopen.
	StuckRootDropIn = "root_dropin"
	// StuckFixStart herstelt een MariaDB die gefaald is bij het starten:
	// de bekende oorzaak oplossen (FailCause), reset-failed en starten.
	StuckFixStart = "fix_start"
)

// StuckTimeout is hoe lang een herstart of mariadb-upgrade mag duren op de
// agent.
const StuckTimeout = 12 * time.Minute

// StuckUpgradeSeconds is de timeout rond mariadb-upgrade.
const StuckUpgradeSeconds = 600

// StuckDropIn is de drop-in die de automatische mariadb-upgrade uitzet,
// onder /etc/systemd/system/<unit>.service.d/.
const StuckDropIn = "cf-geen-auto-upgrade.conf"

// StuckRootDropInName is de drop-in die ExecStartPre= en ExecStartPost= van
// de unit van MariaDB opnieuw zet, met '+' (als root) voor de regels met
// systemctl. In een unprivileged LXC weigert systemd een systemctl
// set-environment van de gebruiker mysql ("Access denied"), en dan start
// MariaDB niet (HomeAssistant3, 6/12). De naam begint met zz zodat hij na
// elke andere drop-in komt.
const StuckRootDropInName = "zz-cf-systemctl-als-root.conf"

// Bekende oorzaken van een gefaalde start (DBStuckResult.FailCause).
const (
	// FailSystemctlDenied: systemctl set-/unset-environment als mysql
	// geweigerd (unprivileged LXC). Herstel: StuckRootDropInName.
	FailSystemctlDenied = "systemctl_denied"
	// FailRunDir: /run/mysqld ontbreekt of is niet van mysql. Herstel:
	// de map maken.
	FailRunDir = "run_dir"
	// FailSST: de state transfer naar deze joiner mislukte. Herstel: één
	// keer opnieuw starten (een nieuwe SST).
	FailSST = "sst"
	// FailDiskFull: de schijf is vol. Geen herstel: alarm.
	FailDiskFull = "disk_full"
)

// FailFixable zegt of ClusterForge een oorzaak zelf oplost.
func FailFixable(cause string) bool {
	return cause == FailSystemctlDenied || cause == FailRunDir || cause == FailSST
}

// DBStuckRequest zegt wat een DBStuck doet.
type DBStuckRequest struct {
	Action string `json:"action"`
	// ThreadID is bij StuckKill de query die afgebroken wordt.
	ThreadID int64 `json:"thread_id,omitempty"`
}

// DBStuckResult is de toestand van MariaDB op de node, na de actie.
type DBStuckResult struct {
	Unit    string `json:"unit"`
	Running bool   `json:"running"`
	Version string `json:"version,omitempty"`
	// UptimeSeconds is hoe lang MariaDB draait.
	UptimeSeconds int64 `json:"uptime_seconds,omitempty"`
	// Galera: wsrep staat aan. State is wsrep_local_state_comment en
	// StateCode wsrep_local_state (4 = Synced).
	Galera        bool   `json:"galera"`
	State         string `json:"state,omitempty"`
	StateCode     int    `json:"state_code,omitempty"`
	Ready         bool   `json:"ready,omitempty"`
	ClusterStatus string `json:"cluster_status,omitempty"`
	ClusterSize   int    `json:"cluster_size,omitempty"`
	ClusterUUID   string `json:"cluster_uuid,omitempty"`
	// RecvQueue is wsrep_local_recv_queue; FlowPausedNs is
	// wsrep_flow_control_paused_ns, een teller sinds de start.
	RecvQueue    int64 `json:"recv_queue,omitempty"`
	FlowPausedNs int64 `json:"flow_paused_ns,omitempty"`
	// Threads zijn de threads die niet slapen, zonder de agent zelf.
	Threads []DBThread `json:"threads"`
	// AutoUpgrade: de unit draait bij het starten nog debian-start (en dus
	// mariadb-upgrade), zonder de drop-in van ClusterForge.
	AutoUpgrade bool `json:"auto_upgrade,omitempty"`
	// Vanaf StuckStartSince. Failed: de unit staat op failed.
	// FailedSince is wanneer (unix, 0 als onbekend), FailReason de regel
	// uit de journal die het zegt, FailCause een bekende oorzaak (leeg
	// als onbekend). RootDropIn: de drop-in StuckRootDropInName ontbreekt
	// of is verouderd terwijl een regel met systemctl niet als root loopt.
	Failed      bool   `json:"failed,omitempty"`
	FailedSince int64  `json:"failed_since,omitempty"`
	FailReason  string `json:"fail_reason,omitempty"`
	FailCause   string `json:"fail_cause,omitempty"`
	RootDropIn  bool   `json:"root_dropin,omitempty"`
	// Done zegt wat de actie deed; Output zijn de laatste regels van
	// mariadb-upgrade.
	Done   string `json:"done,omitempty"`
	Output string `json:"output,omitempty"`
}

// DBThread is een rij uit de processlist. Info is ingekort.
type DBThread struct {
	ID      int64  `json:"id"`
	User    string `json:"user"`
	Host    string `json:"host,omitempty"`
	DB      string `json:"db,omitempty"`
	Command string `json:"command"`
	Time    int64  `json:"time"`
	State   string `json:"state,omitempty"`
	Info    string `json:"info,omitempty"`
}

// System is true voor een thread van MariaDB of Galera zelf, die
// ClusterForge nooit afbreekt.
func (t DBThread) System() bool {
	switch t.User {
	case "system user", "event_scheduler", "unauthenticated user", "":
		return true
	}
	switch t.Command {
	case "Daemon", "Binlog Dump", "Binlog Dump GTID", "Slave_IO", "Slave_SQL", "Slave_worker":
		return true
	}
	return false
}
