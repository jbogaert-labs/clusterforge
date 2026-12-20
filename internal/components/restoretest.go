package components

// Monthly restore test of the nightly dumps. A dump that was never restored
// is only a hope: once a month ClusterForge restores the newest good dump
// of every database into a temporary copy (<database>_herstel_test_<date>),
// counts the rows of every table, checks that no table is missing, and drops
// the copy again. The outcome is an event and the job log; a template can
// name a marker file (database.restore_test_marker) that ClusterForge then
// writes on the app nodes with the time of the last successful test, so the
// app can show it, as cssthema does for /var/lib/cssthema/laatste-controle.
//
// The test reuses the restore of a dump (runRestore with Test set), so the
// same agents, the temporary login on the PostgreSQL primary and the same
// lock against parallel dump jobs apply. It runs at night only, after the
// nightly dump, one database at a time.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	// RestoreTestEvery is how often each database gets a restore test.
	RestoreTestEvery = 30 * 24 * time.Hour
	// restoreTestRetry: after a failed or skipped test, the next try comes
	// the following night.
	restoreTestRetry = 20 * time.Hour
	// restoreTestInfix keeps "_herstel_", so the copy never gets a
	// nightly dump of its own (restoredCopy).
	restoreTestInfix = "_herstel_test_"
	// restoreTestBatch is how many tables one count query reads.
	restoreTestBatch = 40
)

// restoreTestWindow is when tests may start: at night, local time, after
// the nightly dumps.
func restoreTestWindow(now time.Time) bool {
	h := now.Local().Hour()
	return h >= 1 && h < 7
}

// RestoreTestName is the name of the temporary copy of database.
func RestoreTestName(database string, at time.Time) string {
	suffix := restoreTestInfix + at.Local().Format("20060102")
	return database[:min(len(database), 63-len(suffix))] + suffix
}

// restoreTestDue says whether a database needs a test now, from the last
// successful test and the last attempt (zero if none).
func restoreTestDue(now, lastOK, lastTry time.Time) bool {
	if !lastOK.IsZero() && now.Sub(lastOK) < RestoreTestEvery {
		return false
	}
	return lastTry.IsZero() || now.Sub(lastTry) >= restoreTestRetry
}

// RunRestoreTests starts at most one restore test per component: for the
// first database whose newest good dump is fresh and whose last successful
// test is older than RestoreTestEvery.
func (s *Service) RunRestoreTests(ctx context.Context, now time.Time) error {
	if !restoreTestWindow(now) {
		return nil
	}
	rows, err := s.q.ListBackupComponents(ctx)
	if err != nil {
		return err
	}
	all, err := s.DatabaseBackups(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !r.BackupOn || r.AppliedRevision == nil {
			continue
		}
		for _, b := range all {
			if b.ComponentID != r.ID || b.Latest == nil || b.Latest.NodeID == nil || restoredCopy(b.Database) {
				continue
			}
			d := *b.Latest
			if d.FinishedAt == nil || now.Sub(*d.FinishedAt) > DumpStaleAfter {
				continue
			}
			lastOK, lastTry, err := s.lastRestoreTest(ctx, r.ID, d.Database)
			if err != nil {
				return err
			}
			if !restoreTestDue(now, lastOK, lastTry) {
				continue
			}
			_, err = s.enqueueRestoreTest(ctx, r.ClusterID, r.ID, d, now)
			var ce *ConflictError
			if errors.As(err, &ce) {
				s.log.Info("proefterugzetting wacht", "cluster", r.ClusterName, "database", d.Database, "reason", ce.Msg)
				break
			}
			if err != nil {
				return err
			}
			break
		}
	}
	return nil
}

// lastRestoreTest gives when the last test of database succeeded and when
// the last one started.
func (s *Service) lastRestoreTest(ctx context.Context, componentID uuid.UUID, database string) (ok, try time.Time, err error) {
	var okAt, tryAt *time.Time
	err = s.pool.QueryRow(ctx, `SELECT max(created_at) FILTER (WHERE status = 'succeeded'), max(created_at)
		FROM jobs WHERE kind = $1 AND params->>'test' = 'true' AND params->>'component_id' = $2 AND params->>'database' = $3`,
		RestoreKind, componentID.String(), database).Scan(&okAt, &tryAt)
	if okAt != nil {
		ok = *okAt
	}
	if tryAt != nil {
		try = *tryAt
	}
	return ok, try, err
}

func (s *Service) enqueueRestoreTest(ctx context.Context, clusterID, id uuid.UUID, d store.DbDump, now time.Time) (store.Job, error) {
	if a, err := s.q.ActiveDumpJob(ctx, id); err == nil {
		return store.Job{}, &ConflictError{"er loopt al een taak met de dumps van deze database (" + a.Title + ")"}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return store.Job{}, err
	}
	c, err := s.q.GetCluster(ctx, clusterID)
	if err != nil {
		return store.Job{}, err
	}
	target := RestoreTestName(d.Database, now)
	return s.jobs.Enqueue(ctx, jobs.Spec{
		Kind: RestoreKind, Title: fmt.Sprintf("Proefterugzetting van %s op %s", d.Database, c.Name),
		Params:    restoreParams{ComponentID: id, DumpID: d.ID, Target: target, Test: true, Database: d.Database},
		ClusterID: &clusterID, Actor: events.System(),
	})
}

// tableCount is the number of rows of one table in the restored copy.
type tableCount struct {
	Name string
	Rows int64
}

// checkRestoreTest counts the rows of the restored copy, drops it and
// writes the outcome. The copy is dropped whatever the count says.
func (s *Service) checkRestoreTest(ctx context.Context, j *jobs.Job, comp store.ClusterComponent, d store.DbDump, target string) error {
	var counts []tableCount
	err := j.Step(ctx, "Proefterugzetting van "+d.Database+" controleren", func(ctx context.Context, st *jobs.Step) error {
		t, err := s.targetOf(ctx, comp)
		if err != nil {
			return err
		}
		var cerr error
		counts, cerr = s.countTables(ctx, t, target)
		if _, err := s.dbRequest(ctx, t, protocol.DBRequest{Op: protocol.DBDrop, Drop: &protocol.DBDropRequest{Database: target, Confirm: target}}); err != nil {
			st.Logf("De kopie %s weghalen mislukte: %v. Haal ze weg bij Databases en gebruikers.", target, err)
		} else {
			st.Logf("Kopie %s weggehaald.", target)
		}
		msg := restoreTestVerdict(counts, cerr, int(d.Tables))
		if msg != "" {
			s.restoreTestEvent(ctx, comp, d, counts, msg)
			return errors.New(msg)
		}
		st.Logf("%s, %d rijen: %s.", plural(len(counts), "Eén tabel", "tabellen"), totalRows(counts), summarize(counts, 12))
		return nil
	})
	if err != nil {
		return err
	}
	s.restoreTestEvent(ctx, comp, d, counts, "")
	return j.Step(ctx, "Tijdstip van de proefterugzetting bij de app zetten", func(ctx context.Context, st *jobs.Step) error {
		s.writeRestoreMarker(ctx, st, comp.ClusterID)
		return nil
	})
}

// restoreTestVerdict is empty when the copy looks complete; otherwise why
// the test failed. expected is the number of tables in the dump (0 if not
// known).
func restoreTestVerdict(counts []tableCount, err error, expected int) string {
	switch {
	case err != nil:
		return "de teruggezette kopie tellen lukte niet: " + err.Error()
	case len(counts) == 0:
		return "de teruggezette kopie heeft geen enkele tabel"
	case expected > 0 && len(counts) < expected:
		return fmt.Sprintf("de teruggezette kopie heeft %d van de %d tabellen uit de dump", len(counts), expected)
	}
	return ""
}

func totalRows(counts []tableCount) int64 {
	var n int64
	for _, c := range counts {
		n += c.Rows
	}
	return n
}

// summarize lists the largest tables with their rows.
func summarize(counts []tableCount, max int) string {
	c := slices.Clone(counts)
	slices.SortStableFunc(c, func(a, b tableCount) int { return cmp.Compare(b.Rows, a.Rows) })
	parts := []string{}
	for i, t := range c {
		if i == max {
			parts = append(parts, fmt.Sprintf("en %d meer", len(c)-max))
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d", t.Name, t.Rows))
	}
	return strings.Join(parts, ", ")
}

// countTables lists the tables of database and counts the rows of each,
// with read-only queries on the node that writes.
func (s *Service) countTables(ctx context.Context, t dbTarget, database string) ([]tableCount, error) {
	pg := t.engine == protocol.DBPostgreSQL
	list := "SELECT table_schema, table_name FROM information_schema.tables WHERE table_type = 'BASE TABLE' AND table_schema = DATABASE() ORDER BY 2"
	if pg {
		list = "SELECT n.nspname, c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace " +
			"WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%' " +
			"AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e') ORDER BY 1, 2"
	}
	res, err := s.readQuery(ctx, t, database, list)
	if err != nil {
		return nil, err
	}
	if res.Truncated {
		return nil, fmt.Errorf("meer dan %d tabellen", protocol.DBQueryMaxRows)
	}
	type table struct{ schema, name string }
	var tables []table
	for _, r := range res.Rows {
		if len(r) == 2 && r[0] != nil && r[1] != nil {
			tables = append(tables, table{*r[0], *r[1]})
		}
	}
	out := make([]tableCount, 0, len(tables))
	for chunk := range slices.Chunk(tables, restoreTestBatch) {
		parts := make([]string, len(chunk))
		for i, tb := range chunk {
			label := tb.name
			if pg && tb.schema != "public" {
				label = tb.schema + "." + tb.name
			}
			parts[i] = fmt.Sprintf("SELECT %s, count(*) FROM %s", sqlString(label, pg), qualified(tb.schema, tb.name, pg))
		}
		res, err := s.readQuery(ctx, t, database, strings.Join(parts, " UNION ALL "))
		if err != nil {
			return nil, err
		}
		for _, r := range res.Rows {
			if len(r) != 2 || r[0] == nil || r[1] == nil {
				continue
			}
			n, err := strconv.ParseInt(*r[1], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("telling van %s: %w", *r[0], err)
			}
			out = append(out, tableCount{Name: *r[0], Rows: n})
		}
	}
	return out, nil
}

func (s *Service) readQuery(ctx context.Context, t dbTarget, database, sql string) (*protocol.DBQueryResult, error) {
	res, err := s.dbRequestWithin(ctx, t, protocol.DBRequest{Op: protocol.DBQuery,
		Query: &protocol.DBQueryRequest{Database: database, SQL: sql, MaxRows: protocol.DBQueryMaxRows}}, protocol.DBTimeout+5*time.Second)
	if err != nil {
		return nil, err
	}
	if res.Query == nil {
		return nil, errors.New(t.node.Hostname + ": de agent gaf geen resultaat")
	}
	return res.Query, nil
}

// qualified quotes a table name for engine.
func qualified(schema, name string, pg bool) string {
	if pg {
		return `"` + strings.ReplaceAll(schema, `"`, `""`) + `"."` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// sqlString is a string literal; MariaDB also treats a backslash as escape.
func sqlString(v string, pg bool) string {
	if !pg {
		v = strings.ReplaceAll(v, `\`, `\\`)
	}
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

// writeRestoreMarker writes the time of the test to the marker file of the
// template on every node of the cluster. Nodes that are away miss it; the
// app's own sync brings it from the VIP node.
func (s *Service) writeRestoreMarker(ctx context.Context, st *jobs.Step, clusterID uuid.UUID) {
	if s.dep == nil {
		return
	}
	d, err := s.dep.Desired(ctx, clusterID)
	if err != nil || d.Template == nil || d.Template.Database == nil || d.Template.Database.RestoreTestMarker == "" {
		if err != nil {
			st.Logf("De template lezen lukte niet: %v.", err)
		}
		return
	}
	marker := d.Template.Database.RestoreTestMarker
	stamp := s.Now().Format("2006-01-02T15:04:05-07:00") + "\n"
	written := 0
	for _, n := range d.Spec.Nodes {
		if n.NodeID == uuid.Nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		res, err := s.bus.Command(cctx, n.NodeID, protocol.Command{
			ID: uuid.NewString(), Action: protocol.CmdApply, Reason: "proefterugzetting", Deadline: time.Now().Add(30 * time.Second),
			Steps: []protocol.Step{{File: &protocol.FileStep{Path: marker, Content: stamp, Mode: "0644"}}},
		})
		cancel()
		switch {
		case err != nil:
			st.Logf("%s: %v.", n.Hostname, err)
		case !res.OK:
			st.Logf("%s: %s.", n.Hostname, res.Error)
		default:
			written++
		}
	}
	st.Logf("%s op %d van de %d nodes bijgewerkt.", marker, written, len(d.Spec.Nodes))
}

// restoreTestEvent writes the outcome of a test; with msg it failed.
func (s *Service) restoreTestEvent(ctx context.Context, comp store.ClusterComponent, d store.DbDump, counts []tableCount, msg string) {
	action := "backup.restore_test_ok"
	if msg != "" {
		action = "backup.restore_test_failed"
	}
	c, err := s.q.GetCluster(ctx, comp.ClusterID)
	if err == nil {
		err = s.ev.Write(ctx, s.q, events.Event{
			Actor: events.System(), SubjectType: "cluster", SubjectID: c.ID.String(), ClusterID: &c.ID, Action: action,
			Payload: map[string]any{
				"name": c.Name, "database": d.Database, "node": d.Hostname, "file": d.File, "dump_id": d.ID,
				"tables": len(counts), "rows": totalRows(counts), "message": msg,
			},
		})
	}
	if err != nil {
		s.log.Error("event schrijven mislukt", "action", action, "err", err)
	}
}
