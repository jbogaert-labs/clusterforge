package protocol

import "time"

// Databasebeheer (plugin databasebeheer, Jonas 19/12): een eigen query in
// een database van een cluster, zoals in DBeaver. De server laat de agents
// van de datanodes eerst afspreken wie uitvoert (de Synced node met het VIP
// bij Galera, de primary bij Patroni), stuurt de query naar die agent, en
// laat de andere bij een schrijfquery bevestigen dat de wijziging bij hen
// is (internal/components/dbquery.go).
//
// Dit is de enige plek waar een agent SQL uitvoert die niet uit dbsql
// komt. Alleen een admin kan het vragen, de query gaat via stdin naar
// mariadb of psql (nooit als argument), en zonder Write draait de sessie
// alleen-lezen met een tijdslimiet per statement. Alleen-lezen is een
// vangrail tegen vergissingen, geen grens: wie schrijven mag, kan het ook
// gewoon aanzetten.

// DBQuerySince is de eerste protocolversie met DBQuery.
const DBQuerySince = 70

// DBQuery voert een eigen query uit in een database op de node.
const DBQuery = "query"

// Grenzen van een DBQuery.
const (
	// DBQueryMaxSQL is de langste query in bytes.
	DBQueryMaxSQL = 256 << 10
	// DBQueryDefaultRows en DBQueryMaxRows: hoeveel rijen er hoogstens in
	// het antwoord staan; Truncated zegt dat er meer waren.
	DBQueryDefaultRows = 500
	DBQueryMaxRows     = 5000
	// DBQueryMaxBytes is hoeveel bytes aan waarden er hoogstens in het
	// antwoord staan: een bericht naar de server mag 1 MiB zijn.
	DBQueryMaxBytes = 600 << 10
	// DBQueryMaxCell is de langste waarde; een langere wordt afgekapt.
	DBQueryMaxCell = 8 << 10
	// DBQueryReadTimeout is de tijdslimiet per statement zonder Write, en
	// DBQueryWriteTimeout met Write.
	DBQueryReadTimeout  = 25 * time.Second
	DBQueryWriteTimeout = 25 * time.Second
)

// DBQueryRequest is de query. Engine staat in het DBRequest.
type DBQueryRequest struct {
	// Database is de database waarin de query draait; leeg is die van de
	// server zelf (geen bij MariaDB, postgres bij PostgreSQL).
	Database string `json:"database,omitempty"`
	SQL      string `json:"sql"`
	// Write: de sessie mag schrijven. Zonder Write is ze alleen-lezen.
	Write bool `json:"write,omitempty"`
	// MaxRows is het hoogste aantal rijen; 0 is DBQueryDefaultRows.
	MaxRows int `json:"max_rows,omitempty"`
}

// DBQueryResult is de uitkomst van het laatste statement dat rijen gaf,
// of het aantal geraakte rijen van het laatste statement.
type DBQueryResult struct {
	Columns []string `json:"columns"`
	// Rows zijn de waarden per rij; nil is NULL.
	Rows      [][]*string `json:"rows"`
	Truncated bool        `json:"truncated,omitempty"`
	// Affected is het aantal rijen dat het laatste statement raakte, of -1
	// als het niet te zeggen is (zoals na een SELECT).
	Affected   int64 `json:"affected"`
	DurationMS int64 `json:"duration_ms"`
	// Tag is de opdracht van PostgreSQL zonder rijen, zoals UPDATE 3 of
	// CREATE TABLE.
	Tag string `json:"tag,omitempty"`
}
