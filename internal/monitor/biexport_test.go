package monitor

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/google/uuid"
)

func TestNextBIRun(t *testing.T) {
	loc := time.FixedZone("x", 3600)
	now := time.Date(2026, 12, 21, 10, 30, 0, 0, loc) // a Monday
	for sched, want := range map[string]time.Time{
		"hourly": time.Date(2026, 12, 21, 11, 5, 0, 0, loc),
		"daily":  time.Date(2026, 12, 22, 2, 15, 0, 0, loc),
		"weekly": time.Date(2026, 12, 28, 2, 15, 0, 0, loc),
	} {
		if got := nextBIRun(sched, now); !got.Equal(want) {
			t.Errorf("%s: %v, want %v", sched, got, want)
		}
	}
	if got := nextBIRun("hourly", time.Date(2026, 12, 21, 10, 2, 0, 0, loc)); got.Minute() != 5 || got.Hour() != 10 {
		t.Errorf("hourly before :05: %v", got)
	}
	from, to := biPeriod("DailyTrends", "hourly", time.Date(2026, 12, 21, 10, 30, 0, 0, time.UTC))
	if !to.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)) || to.Sub(from) != 24*time.Hour {
		t.Errorf("daily trends period %v-%v", from, to)
	}
	from, to = biPeriod("HourlyTrends", "daily", time.Date(2026, 12, 21, 2, 15, 0, 0, time.UTC))
	if !to.Equal(time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC)) || to.Sub(from) != 24*time.Hour {
		t.Errorf("hourly trends period %v-%v", from, to)
	}
}

// TestBIExports covers saving with validation, a run that writes a CSV
// and a Parquet file, keeping the last files, a failing run and the
// scheduler.
func TestBIExports(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	s := NewService(pool, nil, nil)
	for _, name := range []string{"=evil", "web"} {
		if _, err := s.CreateHost(ctx, admin, HostInput{Name: name, Address: "192.0.2.1", Mode: "cf"}); err != nil {
			t.Fatal(err)
		}
	}
	var ve *ValidationError
	for _, bad := range []BIExportInput{
		{Name: "", Table: "Hosts", Format: "csv", Schedule: "daily"},
		{Name: "x", Table: "Nope", Format: "csv", Schedule: "daily"},
		{Name: "x", Table: "Hosts", Format: "xlsx", Schedule: "daily"},
		{Name: "x", Table: "Hosts", Format: "csv", Schedule: "monthly"},
		{Name: "x", Table: "Hosts", Format: "csv", Schedule: "daily", Filter: "Nope eq 1"},
		{Name: "x", Table: "Hosts", Format: "csv", Schedule: "daily", Keep: 101},
	} {
		if _, err := s.SaveBIExport(ctx, admin, nil, bad); !errors.As(err, &ve) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	csv, err := s.SaveBIExport(ctx, admin, nil, BIExportInput{Name: "Hosts csv", Table: "Hosts", Format: "csv", Schedule: "daily", Keep: 2, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if csv.Keep != 2 || csv.NextRunAt == nil || !csv.NextRunAt.After(time.Now()) {
		t.Fatalf("saved %+v", csv)
	}
	now := time.Now()
	for i := range 3 {
		if err := s.RunBIExport(ctx, csv.ID, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.BIExport(ctx, csv.ID)
	if err != nil || len(got.Files) != 2 || got.Files[0].Rows != 2 || got.LastRunAt == nil || got.LastError != "" {
		t.Fatalf("after runs: %+v %v", got, err)
	}
	name, format, content, err := s.BIExportFileContent(ctx, csv.ID, nil)
	if err != nil || format != "csv" || !strings.HasPrefix(name, "Hosts-csv-") || !strings.HasSuffix(name, ".csv") {
		t.Fatalf("file %s %s %v", name, format, err)
	}
	if !strings.Contains(string(content), "\n") || !strings.Contains(string(content), ",'=evil,") {
		t.Fatalf("content %q", content)
	}

	pq, err := s.SaveBIExport(ctx, admin, nil, BIExportInput{Name: "Web parquet", Table: "Hosts", Format: "parquet", Schedule: "hourly",
		Filter: "Name eq 'web'", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RunBIExport(ctx, pq.ID, now); err != nil {
		t.Fatal(err)
	}
	_, _, content, err = s.BIExportFileContent(ctx, pq.ID, nil)
	if err != nil || string(content[:4]) != "PAR1" {
		t.Fatalf("parquet %v", err)
	}
	if got, _ := s.BIExport(ctx, pq.ID); got.Files[0].Rows != 1 || got.Keep != 14 {
		t.Fatalf("parquet export %+v", got)
	}

	// A trend export without VictoriaMetrics fails and says why.
	tr, err := s.SaveBIExport(ctx, admin, nil, BIExportInput{Name: "Trends", Table: "HourlyTrends", Format: "csv", Schedule: "hourly", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RunBIExport(ctx, tr.ID, now); err == nil {
		t.Fatal("trend run without VictoriaMetrics")
	}
	if got, _ := s.BIExport(ctx, tr.ID); got.LastError == "" || len(got.Files) != 0 {
		t.Fatalf("failed run: %+v", got)
	}

	// The scheduler runs what is due, in the background.
	if _, err := pool.Exec(ctx, `UPDATE mon_bi_exports SET next_run_at = now() - interval '1 minute' WHERE id = $1`, pq.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.maybeBIExports(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ := s.BIExport(ctx, pq.ID)
		if len(got.Files) == 2 && got.NextRunAt.After(time.Now()) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scheduled run did not happen: %+v", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for biRunning.Load() {
		time.Sleep(10 * time.Millisecond)
	}

	if err := s.DeleteBIExport(ctx, admin, csv.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.BIExportFileContent(ctx, csv.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("files after delete: %v", err)
	}
}

// A long error with a character on the border is still stored: without that
// the next run never moves on and the export runs again every round.
func TestBIExportLongError(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	e, err := s.SaveBIExport(ctx, events.Actor{Type: "user", ID: uuid.NewString()}, nil,
		BIExportInput{Name: "x", Table: "Hosts", Format: "csv", Schedule: "daily", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	// Two texts of which one cuts an é in two at 500 bytes.
	for _, pad := range []string{"", "a"} {
		if _, err := pool.Exec(ctx, `UPDATE mon_bi_exports SET filter = $2, last_error = '' WHERE id = $1`, e.ID, pad+strings.Repeat("é", 400)+" eq 1"); err != nil {
			t.Fatal(err)
		}
		_ = s.RunBIExport(ctx, e.ID, time.Now())
		if got, err := s.BIExport(ctx, e.ID); err != nil || got.LastError == "" || got.LastRunAt == nil {
			t.Errorf("after a failed run: %+v %v", got, err)
		}
	}
}
