package protocol

// Een achtergebleven postmaster van PostgreSQL onder Patroni (incident 6/12
// op clusterforge-02). Patroni werd met SIGKILL gestopt (OOM en de
// stop-time-out van systemd); met KillMode=process bleef de oude
// postmaster hangen in "shutting down", met enkel de checkpointer en geen
// IO. De nieuwe Patroni bleef "starting as standby" en het cluster had geen
// leader. De agent ziet zo'n postmaster: hij draait, maar zijn ouder is
// niet de Patroni van nu. Op verzoek van de server stopt hij hem met
// "immediate" (SIGQUIT, zoals pg_ctl stop -m immediate); daarna start
// Patroni PostgreSQL zelf weer. Wanneer beslist de server
// (internal/databases/pgorphan.go).

// PGOrphanSince is de eerste protocolversie met DBPGOrphan.
const PGOrphanSince = 62

// CFUnitsSince is de eerste protocolversie die alle units cf-*.service in
// de heartbeat zet (patroon), ook cf-clusterforge-vm.
const CFUnitsSince = 62

// DBPGOrphan is het databaseverzoek voor een achtergebleven postmaster.
const DBPGOrphan = "pgorphan"

// Wat een DBPGOrphan doet.
const (
	// PGOrphanInspect leest Patroni en de postmaster.
	PGOrphanInspect = "inspect"
	// PGOrphanStop stopt de achtergebleven postmaster met PID (immediate).
	// De agent doet het alleen als die PID nog steeds de achtergebleven
	// postmaster is.
	PGOrphanStop = "stop"
)

// DBPGOrphanRequest zegt wat een DBPGOrphan doet.
type DBPGOrphanRequest struct {
	Action string `json:"action"`
	PID    int    `json:"pid,omitempty"`
}

// DBPGOrphanResult is wat de agent zag, na de actie.
type DBPGOrphanResult struct {
	// PatroniActive: patroni.service is active; PatroniPID is zijn MainPID.
	PatroniActive bool   `json:"patroni_active"`
	PatroniPID    int    `json:"patroni_pid,omitempty"`
	PatroniState  string `json:"patroni_state,omitempty"`
	// PatroniRole is de rol volgens de REST-API van Patroni (primary,
	// replica, ...), leeg bij een oudere agent of zonder antwoord.
	PatroniRole string `json:"patroni_role,omitempty"`
	DataDir     string `json:"data_dir,omitempty"`
	// PostmasterPID uit postmaster.pid, als dat proces nog draait; PPID is
	// zijn ouder.
	PostmasterPID  int `json:"postmaster_pid,omitempty"`
	PostmasterPPID int `json:"postmaster_ppid,omitempty"`
	// AgeSeconds is hoe lang de postmaster al draait.
	AgeSeconds int64 `json:"age_seconds,omitempty"`
	// Orphan: Patroni draait, de postmaster ook, maar Patroni is niet zijn
	// ouder.
	Orphan bool `json:"orphan"`
	// Processes zijn de procestitels onder de postmaster, zoals
	// "postgres: clusterforge: checkpointer".
	Processes []string `json:"processes,omitempty"`
	Done      string   `json:"done,omitempty"`
}

// PatroniStuck zegt of Patroni zijn PostgreSQL niet beheert: hij antwoordt
// op de REST-API en meldt een toestand die niet "running" is, en hij is geen
// primary. Zonder antwoord van Patroni weten we het niet en geldt het niet.
//
// Bug 8/12 (500's op CF-HA): met KillMode=process laat een herstart van
// Patroni de postmaster draaien; de nieuwe Patroni neemt hem over (toestand
// running, primary), maar zijn ouder is dan PID 1. Alleen op de ouder letten
// stopte zo de gezonde primary.
func PatroniStuck(state, role string) bool {
	if state == "" || state == "running" {
		return false
	}
	switch role {
	case "primary", "master", "standby_leader":
		return false
	}
	return true
}

// Stuck zegt of de agent een achtergebleven postmaster zag die ClusterForge
// mag stoppen: wees volgens de ouder, en Patroni beheert hem niet.
func (r *DBPGOrphanResult) Stuck() bool {
	return r != nil && r.Orphan && r.PostmasterPID > 1 && PatroniStuck(r.PatroniState, r.PatroniRole)
}
