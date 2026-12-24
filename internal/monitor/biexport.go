package monitor

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/odata"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Scheduled exports write a table of the BI feed as a CSV or Parquet file
// every hour, day or week. Trend tables export only the period since the
// previous run, so each file stays small; the other tables are a snapshot.
// Files are kept in the database (every server node can serve them) and
// only the last few per export.

const (
	EventBIExportSaved   = "monitor.bi_export_saved"
	EventBIExportDeleted = "monitor.bi_export_deleted"
)

// Limits of the exports.
const (
	maxBIExports    = 50
	maxBIExportFile = 64 << 20
	biExportTimeout = 5 * time.Minute
)

var (
	BIExportFormats   = []string{"csv", "parquet"}
	BIExportSchedules = []string{"hourly", "daily", "weekly"}
)

// BIExport is a scheduled export.
type BIExport struct {
	ID        uuid.UUID      `json:"id"`
	Name      string         `json:"name"`
	Table     string         `json:"table"`
	Format    string         `json:"format"`
	Schedule  string         `json:"schedule"`
	Filter    string         `json:"filter"`
	Keep      int            `json:"keep"`
	Enabled   bool           `json:"enabled"`
	CreatedAt time.Time      `json:"created_at"`
	NextRunAt *time.Time     `json:"next_run_at"`
	LastRunAt *time.Time     `json:"last_run_at"`
	LastError string         `json:"last_error"`
	Files     []BIExportFile `json:"files"`
}

// BIExportFile is one file an export wrote.
type BIExportFile struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	PeriodFrom *time.Time `json:"period_from"`
	PeriodTo   *time.Time `json:"period_to"`
	Rows       int        `json:"rows"`
	Size       int        `json:"size"`
}

// BIExportInput is what a user sends to add or change an export.
type BIExportInput struct {
	Name     string `json:"name"`
	Table    string `json:"table"`
	Format   string `json:"format"`
	Schedule string `json:"schedule"`
	Filter   string `json:"filter"`
	Keep     int    `json:"keep"`
	Enabled  bool   `json:"enabled"`
}

func (in *BIExportInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Filter = strings.TrimSpace(in.Filter)
	if in.Name == "" || len(in.Name) > 100 {
		return invalid("geef een naam van hoogstens 100 tekens")
	}
	set, ok := BIFeed.Set(in.Table)
	if !ok {
		return invalid("onbekende tabel %q", in.Table)
	}
	if !contains(BIExportFormats, in.Format) {
		return invalid("formaat is csv of parquet")
	}
	if !contains(BIExportSchedules, in.Schedule) {
		return invalid("planning is hourly, daily of weekly")
	}
	if in.Keep == 0 {
		in.Keep = 14
	}
	if in.Keep < 1 || in.Keep > 100 {
		return invalid("bewaar 1 tot 100 bestanden")
	}
	if in.Filter != "" {
		if _, err := odata.Parse(set, url.Values{"$filter": {in.Filter}}); err != nil {
			return invalid("ongeldige filter: %s", err.Error())
		}
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// nextBIRun is the next run after now: hourly at five past the hour, daily
// at 02:15 server time, weekly on Monday at 02:15.
func nextBIRun(schedule string, now time.Time) time.Time {
	switch schedule {
	case "hourly":
		t := now.Truncate(time.Hour).Add(5 * time.Minute)
		if !t.After(now) {
			t = t.Add(time.Hour)
		}
		return t
	case "weekly":
		t := time.Date(now.Year(), now.Month(), now.Day(), 2, 15, 0, 0, now.Location())
		for t.Weekday() != time.Monday || !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t
	default:
		t := time.Date(now.Year(), now.Month(), now.Day(), 2, 15, 0, 0, now.Location())
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t
	}
}

// biPeriod is the range of trends a run at now exports: the schedule's
// period before now, in whole steps of the table, at least one step.
func biPeriod(table, schedule string, now time.Time) (time.Time, time.Time) {
	step := trendWindows[table].step
	span := map[string]time.Duration{"hourly": time.Hour, "daily": 24 * time.Hour, "weekly": 7 * 24 * time.Hour}[schedule]
	span = max(span, step)
	to := now.UTC().Truncate(step)
	return to.Add(-span), to
}

const biExportCols = `id, name, table_name, format, schedule, filter, keep, enabled, created_at, next_run_at, last_run_at, last_error`

func scanBIExport(row pgx.Row) (BIExport, error) {
	var e BIExport
	err := row.Scan(&e.ID, &e.Name, &e.Table, &e.Format, &e.Schedule, &e.Filter, &e.Keep, &e.Enabled, &e.CreatedAt, &e.NextRunAt, &e.LastRunAt, &e.LastError)
	e.Files = []BIExportFile{}
	return e, err
}

// BIExports lists the exports with their files, newest first.
func (s *Service) BIExports(ctx context.Context) ([]BIExport, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+biExportCols+` FROM mon_bi_exports ORDER BY name`)
	if err != nil {
		return nil, err
	}
	out := []BIExport{}
	idx := map[uuid.UUID]int{}
	for rows.Next() {
		e, err := scanBIExport(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		idx[e.ID] = len(out)
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	frows, err := s.pool.Query(ctx, `SELECT export_id, id, name, created_at, period_from, period_to, rows, size
		FROM mon_bi_export_files ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer frows.Close()
	for frows.Next() {
		var eid uuid.UUID
		var f BIExportFile
		if err := frows.Scan(&eid, &f.ID, &f.Name, &f.CreatedAt, &f.PeriodFrom, &f.PeriodTo, &f.Rows, &f.Size); err != nil {
			return nil, err
		}
		if i, ok := idx[eid]; ok {
			out[i].Files = append(out[i].Files, f)
		}
	}
	return out, frows.Err()
}

// BIExport gives one export with its files.
func (s *Service) BIExport(ctx context.Context, id uuid.UUID) (BIExport, error) {
	list, err := s.BIExports(ctx)
	if err != nil {
		return BIExport{}, err
	}
	for _, e := range list {
		if e.ID == id {
			return e, nil
		}
	}
	return BIExport{}, ErrNotFound
}

// SaveBIExport adds an export, or changes the one with id.
func (s *Service) SaveBIExport(ctx context.Context, actor events.Actor, id *uuid.UUID, in BIExportInput) (BIExport, error) {
	if err := in.normalize(); err != nil {
		return BIExport{}, err
	}
	next := nextBIRun(in.Schedule, time.Now())
	var eid uuid.UUID
	var err error
	if id == nil {
		var n int
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM mon_bi_exports`).Scan(&n); err != nil {
			return BIExport{}, err
		}
		if n >= maxBIExports {
			return BIExport{}, invalid("hoogstens %d exports", maxBIExports)
		}
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_bi_exports (name, table_name, format, schedule, filter, keep, enabled, next_run_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
			in.Name, in.Table, in.Format, in.Schedule, in.Filter, in.Keep, in.Enabled, next).Scan(&eid)
	} else {
		eid = *id
		ct, e := s.pool.Exec(ctx, `UPDATE mon_bi_exports SET name = $2, table_name = $3, format = $4, schedule = $5, filter = $6,
			keep = $7, enabled = $8, next_run_at = $9 WHERE id = $1`,
			eid, in.Name, in.Table, in.Format, in.Schedule, in.Filter, in.Keep, in.Enabled, next)
		err = e
		if e == nil && ct.RowsAffected() == 0 {
			return BIExport{}, ErrNotFound
		}
	}
	if err != nil {
		return BIExport{}, dbErr(err)
	}
	if err := s.pruneBIFiles(ctx, eid, in.Keep); err != nil {
		return BIExport{}, err
	}
	s.audit(ctx, actor, "mon_bi_export", eid, EventBIExportSaved, map[string]any{"name": in.Name, "table": in.Table, "format": in.Format, "schedule": in.Schedule})
	return s.BIExport(ctx, eid)
}

// DeleteBIExport removes an export and its files.
func (s *Service) DeleteBIExport(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name string
	err := s.pool.QueryRow(ctx, `DELETE FROM mon_bi_exports WHERE id = $1 RETURNING name`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_bi_export", id, EventBIExportDeleted, map[string]any{"name": name})
	return nil
}

// BIExportFileContent gives a file of an export; with file nil the newest.
func (s *Service) BIExportFileContent(ctx context.Context, export uuid.UUID, file *uuid.UUID) (name, format string, content []byte, err error) {
	err = s.pool.QueryRow(ctx, `SELECT f.name, e.format, f.content FROM mon_bi_export_files f JOIN mon_bi_exports e ON e.id = f.export_id
		WHERE f.export_id = $1 AND ($2::uuid IS NULL OR f.id = $2) ORDER BY f.created_at DESC LIMIT 1`, export, file).Scan(&name, &format, &content)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return name, format, content, err
}

// RunBIExport writes a file for the export now; it records the outcome on
// the export.
func (s *Service) RunBIExport(ctx context.Context, id uuid.UUID, now time.Time) error {
	e, err := scanBIExport(s.pool.QueryRow(ctx, `SELECT `+biExportCols+` FROM mon_bi_exports WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	runErr := s.writeBIFile(ctx, e, now)
	msg := ""
	if runErr != nil {
		msg = textcut.At(runErr.Error(), 500)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE mon_bi_exports SET last_run_at = $2, last_error = $3, next_run_at = $4 WHERE id = $1`,
		id, now, msg, nextBIRun(e.Schedule, now)); err != nil {
		return err
	}
	return runErr
}

func (s *Service) writeBIFile(ctx context.Context, e BIExport, now time.Time) error {
	set, ok := BIFeed.Set(e.Table)
	if !ok {
		return invalid("onbekende tabel %q", e.Table)
	}
	filter := e.Filter
	var from, to *time.Time
	if _, trend := trendWindows[e.Table]; trend {
		f, t := biPeriod(e.Table, e.Schedule, now)
		from, to = &f, &t
		bound := "Time ge " + f.Format(time.RFC3339) + " and Time lt " + t.Format(time.RFC3339)
		if filter != "" {
			filter = "(" + filter + ") and " + bound
		} else {
			filter = bound
		}
	}
	v := url.Values{}
	if filter != "" {
		v.Set("$filter", filter)
	}
	q, err := odata.Parse(set, v)
	if err != nil {
		return invalid("ongeldige filter: %s", err.Error())
	}
	ctx, cancel := context.WithTimeout(ctx, biExportTimeout)
	defer cancel()
	rows, err := s.BIRows(ctx, e.Table, q, nil, now)
	if err != nil {
		return err
	}
	rows = q.Apply(rows)
	var content []byte
	if e.Format == "parquet" {
		content, err = odata.EncodeParquet(set, rows)
	} else {
		content, err = odata.EncodeCSV(set, rows)
	}
	if err != nil {
		return err
	}
	if len(content) > maxBIExportFile {
		return invalid("het bestand wordt groter dan 64 MB: beperk de export met een filter")
	}
	name := biFileName(e, now)
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_bi_export_files (export_id, name, period_from, period_to, rows, size, content)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, e.ID, name, from, to, len(rows), len(content), content); err != nil {
		return err
	}
	return s.pruneBIFiles(ctx, e.ID, e.Keep)
}

func biFileName(e BIExport, now time.Time) string {
	base := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '-'
	}, e.Name)
	return base + "-" + now.UTC().Format("20060102-1504") + "." + e.Format
}

func (s *Service) pruneBIFiles(ctx context.Context, export uuid.UUID, keep int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM mon_bi_export_files WHERE export_id = $1 AND id NOT IN (
		SELECT id FROM mon_bi_export_files WHERE export_id = $1 ORDER BY created_at DESC LIMIT $2)`, export, keep)
	return err
}

// biRunning keeps the scheduled exports to one run at a time.
var biRunning atomic.Bool

// maybeBIExports starts the due exports in the background, one after the
// other, so the engine round is not held up.
func (s *Service) maybeBIExports(ctx context.Context, now time.Time) error {
	var due []uuid.UUID
	rows, err := s.pool.Query(ctx, `SELECT id FROM mon_bi_exports WHERE enabled AND next_run_at <= $1 ORDER BY next_run_at`, now)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		due = append(due, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(due) == 0 {
		return err
	}
	if !biRunning.CompareAndSwap(false, true) {
		return nil
	}
	go func() {
		defer biRunning.Store(false)
		for _, id := range due {
			if ctx.Err() != nil {
				return
			}
			if err := s.RunBIExport(ctx, id, time.Now()); err != nil && ctx.Err() == nil {
				s.log.Warn("monitoring: BI export failed", "export", id, "err", err)
			}
		}
	}()
	return nil
}
