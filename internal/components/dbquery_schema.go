package components

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// QueryTarget is een database die Databasebeheer kan openen.
type QueryTarget struct {
	ClusterID   uuid.UUID
	ClusterName string
	ClusterSlug string
	Environment string
	ComponentID uuid.UUID
	Component   string
	Engine      string
	Nodes       []Node
}

// QueryTargets zijn de toegepaste onderdelen met MariaDB of PostgreSQL.
func (s *Service) QueryTargets(ctx context.Context) ([]QueryTarget, error) {
	out := []QueryTarget{}
	for _, engine := range []string{protocol.DBMariaDB, protocol.DBPostgreSQL} {
		rows, err := s.q.ListDBComponents(ctx, engine)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			c, err := s.get(ctx, s.q, r.ClusterID, r.ID, false)
			if err != nil {
				continue
			}
			spec, err := parseSpec(c.Spec)
			if err != nil {
				continue
			}
			cl, err := s.q.GetCluster(ctx, r.ClusterID)
			if err != nil {
				continue
			}
			out = append(out, QueryTarget{ClusterID: r.ClusterID, ClusterName: r.ClusterName, ClusterSlug: cl.Slug, Environment: string(cl.Environment),
				ComponentID: r.ID, Component: title(spec),
				Engine: engine, Nodes: dataNodes(spec, nil)})
		}
	}
	slices.SortFunc(out, func(a, b QueryTarget) int {
		return cmp.Or(strings.Compare(a.ClusterName, b.ClusterName), strings.Compare(a.Engine, b.Engine))
	})
	return out, nil
}

// SchemaTable is een tabel of view met zijn kolommen.
type SchemaTable struct {
	Schema  string
	Name    string
	View    bool
	Rows    int64
	Columns []SchemaColumn
}

// SchemaColumn is een kolom; Key is PRI, UNI of MUL bij MariaDB, PRI bij
// PostgreSQL.
type SchemaColumn struct {
	Name     string
	Type     string
	Nullable bool
	Key      string
}

// De catalogusquery's van het schema, met dezelfde kolommen: schema,
// tabel, soort, kolom, type, nullable, sleutel, geschat aantal rijen.
const (
	mariaSchemaSQL = "SELECT c.TABLE_SCHEMA, c.TABLE_NAME, t.TABLE_TYPE, c.COLUMN_NAME, c.COLUMN_TYPE, c.IS_NULLABLE, c.COLUMN_KEY, COALESCE(t.TABLE_ROWS, -1) " +
		"FROM information_schema.COLUMNS c JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = c.TABLE_SCHEMA AND t.TABLE_NAME = c.TABLE_NAME " +
		"WHERE c.TABLE_SCHEMA = DATABASE() ORDER BY c.TABLE_NAME, c.ORDINAL_POSITION"
	pgSchemaSQL = "SELECT c.table_schema, c.table_name, t.table_type, c.column_name, " +
		"CASE WHEN c.data_type = 'USER-DEFINED' THEN c.udt_name ELSE c.data_type END, c.is_nullable, " +
		"CASE WHEN pk.column_name IS NULL THEN '' ELSE 'PRI' END, coalesce(st.n_live_tup, -1) " +
		"FROM information_schema.columns c " +
		"JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name " +
		"LEFT JOIN (SELECT kcu.table_schema, kcu.table_name, kcu.column_name FROM information_schema.table_constraints tc " +
		"JOIN information_schema.key_column_usage kcu ON kcu.constraint_schema = tc.constraint_schema AND kcu.constraint_name = tc.constraint_name " +
		"WHERE tc.constraint_type = 'PRIMARY KEY') pk ON pk.table_schema = c.table_schema AND pk.table_name = c.table_name AND pk.column_name = c.column_name " +
		"LEFT JOIN pg_stat_user_tables st ON st.schemaname = c.table_schema AND st.relname = c.table_name " +
		"WHERE c.table_schema NOT IN ('pg_catalog', 'information_schema') AND c.table_schema NOT LIKE 'pg_toast%' " +
		"ORDER BY c.table_schema, c.table_name, c.ordinal_position"
)

// Schema geeft de tabellen en kolommen van een database, gelezen op de
// node die ook schrijft.
func (s *Service) Schema(ctx context.Context, clusterID, id uuid.UUID, database string) ([]SchemaTable, bool, error) {
	if strings.TrimSpace(database) == "" {
		return nil, false, &InvalidError{"database", "kies een database"}
	}
	t, err := s.target(ctx, clusterID, id)
	if err != nil {
		return nil, false, err
	}
	sql := mariaSchemaSQL
	if t.engine == protocol.DBPostgreSQL {
		sql = pgSchemaSQL
	}
	res, err := s.dbRequest(ctx, t, protocol.DBRequest{Op: protocol.DBQuery,
		Query: &protocol.DBQueryRequest{Database: database, SQL: sql, MaxRows: protocol.DBQueryMaxRows}})
	if err != nil {
		return nil, false, err
	}
	if res.Query == nil {
		return nil, false, &ConflictError{t.node.Hostname + ": de agent gaf geen resultaat"}
	}
	return schemaTables(res.Query.Rows), res.Query.Truncated, nil
}

func schemaTables(rows [][]*string) []SchemaTable {
	out := []SchemaTable{}
	val := func(r []*string, i int) string {
		if i < len(r) && r[i] != nil {
			return *r[i]
		}
		return ""
	}
	for _, r := range rows {
		schema, name := val(r, 0), val(r, 1)
		if n := len(out); n == 0 || out[n-1].Schema != schema || out[n-1].Name != name {
			count, err := strconv.ParseInt(val(r, 7), 10, 64)
			if err != nil {
				count = -1
			}
			out = append(out, SchemaTable{Schema: schema, Name: name, View: strings.Contains(val(r, 2), "VIEW"), Rows: count, Columns: []SchemaColumn{}})
		}
		t := &out[len(out)-1]
		t.Columns = append(t.Columns, SchemaColumn{Name: val(r, 3), Type: val(r, 4), Nullable: val(r, 5) == "YES", Key: val(r, 6)})
	}
	return out
}
