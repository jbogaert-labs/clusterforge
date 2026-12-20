package components

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestRestoreTestDue(t *testing.T) {
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	cases := []struct {
		name         string
		lastOK, last time.Time
		want         bool
	}{
		{"never tested", time.Time{}, time.Time{}, true},
		{"tested last week", now.Add(-7 * 24 * time.Hour), now.Add(-7 * 24 * time.Hour), false},
		{"tested 31 days ago", now.Add(-31 * 24 * time.Hour), now.Add(-31 * 24 * time.Hour), true},
		{"failed last night", time.Time{}, now.Add(-2 * time.Hour), false},
		{"failed two nights ago", time.Time{}, now.Add(-26 * time.Hour), true},
	}
	for _, c := range cases {
		if got := restoreTestDue(now, c.lastOK, c.last); got != c.want {
			t.Errorf("%s: due = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRestoreTestName(t *testing.T) {
	at := time.Date(2026, 12, 20, 3, 0, 0, 0, time.Local)
	if got := RestoreTestName("cssthema", at); got != "cssthema_herstel_test_20261220" {
		t.Errorf("name %q", got)
	}
	long := RestoreTestName(strings.Repeat("a", 63), at)
	if len(long) != 63 || !strings.HasSuffix(long, "_herstel_test_20261220") {
		t.Errorf("long name %q (%d)", long, len(long))
	}
	// The copy never gets a nightly dump of its own.
	if !restoredCopy(long) {
		t.Error("a restore test copy must count as a restored copy")
	}
}

func TestRestoreTestWindow(t *testing.T) {
	for h, want := range map[int]bool{0: false, 1: true, 4: true, 6: true, 7: false, 14: false} {
		now := time.Date(2026, 12, 20, h, 30, 0, 0, time.Local)
		if got := restoreTestWindow(now); got != want {
			t.Errorf("%02d:30: %v, want %v", h, got, want)
		}
	}
}

func TestRestoreTestVerdict(t *testing.T) {
	two := []tableCount{{"themes", 4}, {"users", 2}}
	if msg := restoreTestVerdict(two, nil, 2); msg != "" {
		t.Errorf("complete copy: %q", msg)
	}
	if msg := restoreTestVerdict(two, nil, 3); !strings.Contains(msg, "2 van de 3") {
		t.Errorf("missing table: %q", msg)
	}
	if msg := restoreTestVerdict(nil, nil, 0); msg == "" {
		t.Error("an empty copy must fail")
	}
	if msg := restoreTestVerdict(two, errors.New("boom"), 2); !strings.Contains(msg, "boom") {
		t.Errorf("count error: %q", msg)
	}
	if got := summarize([]tableCount{{"a", 1}, {"b", 9}, {"c", 5}}, 2); got != "b 9, c 5, en 1 meer" {
		t.Errorf("summary %q", got)
	}
}

func TestRestoreTestQuoting(t *testing.T) {
	if got := qualified("public", `we"ird`, true); got != `"public"."we""ird"` {
		t.Errorf("pg %s", got)
	}
	if got := qualified("db", "we`ird", false); got != "`we``ird`" {
		t.Errorf("mariadb %s", got)
	}
	if got := sqlString(`it's\x`, false); got != `'it''s\\x'` {
		t.Errorf("mariadb literal %s", got)
	}
	if got := sqlString(`it's\x`, true); got != `'it''s\x'` {
		t.Errorf("pg literal %s", got)
	}
}

// lastRestoreTest only looks at restore tests of the same database.
func TestLastRestoreTest(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	runner := jobs.NewRunner(pool, ev, log)
	s := &Service{pool: pool, q: store.New(pool), jobs: runner, Now: time.Now}
	comp := uuid.New()

	ok, try, err := s.lastRestoreTest(ctx, comp, "cssthema")
	if err != nil || !ok.IsZero() || !try.IsZero() {
		t.Fatalf("no tests yet: %v %v %v", ok, try, err)
	}
	enqueue := func(p restoreParams, status string) {
		t.Helper()
		j, err := runner.Enqueue(ctx, jobs.Spec{Kind: RestoreKind, Title: "test", Params: p, Actor: events.System()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE jobs SET status = $2 WHERE id = $1`, j.ID, status); err != nil {
			t.Fatal(err)
		}
	}
	enqueue(restoreParams{ComponentID: comp, Database: "cssthema", Test: true}, "succeeded")
	enqueue(restoreParams{ComponentID: comp, Database: "cssthema", Test: true}, "failed")
	enqueue(restoreParams{ComponentID: comp, Database: "other", Test: true}, "succeeded")
	enqueue(restoreParams{ComponentID: comp, Database: "cssthema"}, "succeeded") // a normal restore
	ok, try, err = s.lastRestoreTest(ctx, comp, "cssthema")
	if err != nil || ok.IsZero() || try.Before(ok) {
		t.Fatalf("after tests: ok=%v try=%v err=%v", ok, try, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE params->>'test' = 'true' AND params->>'database' = 'cssthema'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("test jobs for cssthema: %d (%v)", n, err)
	}
}
