package protocol

// Verbindingen van PostgreSQL bewaken en zelf herstellen (backlog 368-369,
// opdracht Jonas 1/12): Authentik 2025.10+ houdt per node ~100 idle
// verbindingen open, max_connections (300) liep vol en Authentik gaf fout
// 500. De agent leest de verbindingen per rol, breekt op verzoek idle
// verbindingen af en zet idle_session_timeout op een rol. De server beslist
// wanneer (internal/databases/pgconns.go).

// PGConnsSince is de eerste protocolversie met DBPGConns en
// DBEnsureRequest.RoleSettings.
const PGConnsSince = 60

// DBPGConns is het databaseverzoek voor de verbindingen van PostgreSQL.
const DBPGConns = "pgconns"

// Wat een DBPGConns doet.
const (
	// PGConnsInspect leest de verbindingen per rol.
	PGConnsInspect = "inspect"
	// PGConnsTerminateIdle breekt client-verbindingen af die langer dan
	// MinIdleSeconds idle zijn; nooit van een superuser, replicatie of de
	// agent zelf.
	PGConnsTerminateIdle = "terminate_idle"
	// PGConnsRoleTimeout zet idle_session_timeout = Seconds op Role (geen
	// superuser), alleen op de primary.
	PGConnsRoleTimeout = "role_timeout"
)

// PGRoleSettingKeys zijn de rolinstellingen die een recept mag zetten.
var PGRoleSettingKeys = []string{"idle_session_timeout", "idle_in_transaction_session_timeout", "statement_timeout"}

// DBPGConnsRequest zegt wat een DBPGConns doet.
type DBPGConnsRequest struct {
	Action         string `json:"action"`
	MinIdleSeconds int    `json:"min_idle_seconds,omitempty"`
	Role           string `json:"role,omitempty"`
	Seconds        int    `json:"seconds,omitempty"`
}

// DBPGConnsResult is de toestand na de actie.
type DBPGConnsResult struct {
	Unit           string       `json:"unit"`
	Running        bool         `json:"running"`
	Version        int          `json:"version,omitempty"` // server_version_num / 10000
	Primary        bool         `json:"primary"`
	MaxConnections int          `json:"max_connections"`
	Reserved       int          `json:"reserved"` // superuser_reserved_connections
	Total          int          `json:"total"`    // client backends
	Roles          []PGRoleConn `json:"roles"`
	// Terminated is hoeveel verbindingen PGConnsTerminateIdle afbrak.
	Terminated int    `json:"terminated,omitempty"`
	Done       string `json:"done,omitempty"`
}

// PGRoleConn zijn de verbindingen van één rol.
type PGRoleConn struct {
	Role  string `json:"role"`
	Total int    `json:"total"`
	Idle  int    `json:"idle"`
	// OldestIdleSeconds is de langste idle tijd.
	OldestIdleSeconds int64 `json:"oldest_idle_seconds,omitempty"`
	// IdleTimeout is idle_session_timeout van de rol ("" = niet gezet).
	IdleTimeout string `json:"idle_timeout,omitempty"`
	Superuser   bool   `json:"superuser,omitempty"`
}
