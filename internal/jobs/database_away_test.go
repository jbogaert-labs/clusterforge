package jobs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// blockJobs makes every query on the tasks wait, as in a takeover of the
// database, until the returned function is called.
func blockJobs(t *testing.T, pool *pgxpool.Pool) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `LOCK TABLE jobs, job_steps IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	return func() { _ = tx.Rollback(ctx) }
}

func shortSaves(t *testing.T) {
	old := saveTimeout
	saveTimeout = 200 * time.Millisecond
	t.Cleanup(func() { saveTimeout = old })
}

// The database hangs just when a step and its task are done, longer than one
// try and than StaleAfter: the step still runs once.
func TestStepRunsOnceWhenDatabaseHangs(t *testing.T) {
	ctx := context.Background()
	pool := storetest.DB(t)
	q := store.New(pool)
	shortSaves(t)
	started, goOn := make(chan struct{}), make(chan struct{})
	var runs atomic.Int32
	r := newRunner(pool)
	r.Register("test.once", func(ctx context.Context, j *Job) error {
		return j.Step(ctx, "work", func(context.Context, *Step) error {
			if runs.Add(1) == 1 {
				close(started)
				<-goOn
			}
			return nil
		})
	})
	stop := start(r)
	defer stop()
	j, err := r.Enqueue(ctx, Spec{Kind: "test.once", Title: "Once", Actor: events.System()})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	release := blockJobs(t, pool)
	close(goOn)
	time.Sleep(3 * r.StaleAfter)
	release()
	done := waitStatus(t, q, j.ID, store.JobStatusSucceeded)
	if runs.Load() != 1 || done.Attempts != 1 {
		t.Fatalf("the step ran %d times in %d attempts", runs.Load(), done.Attempts)
	}
	if got := actionsAfter(t, pool, j.ID, 2); len(got) != 2 || got[1] != "job.succeeded" {
		t.Fatalf("events: %v", got)
	}
}

// When the heartbeat fails too long another server may take the task, so
// this one stops. The handler sees an interruption, not a cancellation, and
// the next attempt skips the steps that were done.
func TestStopsWithoutHeartbeat(t *testing.T) {
	ctx := context.Background()
	pool := storetest.DB(t)
	q := store.New(pool)
	shortSaves(t)
	started := make(chan struct{})
	var first, second atomic.Int32
	var interrupted atomic.Bool
	r := newRunner(pool)
	r.LostAfter = 300 * time.Millisecond
	r.Register("test.away", func(ctx context.Context, j *Job) error {
		if err := j.Step(ctx, "first", func(context.Context, *Step) error { first.Add(1); return nil }); err != nil {
			return err
		}
		return j.Step(ctx, "second", func(ctx context.Context, _ *Step) error {
			if second.Add(1) > 1 {
				return nil
			}
			close(started)
			select {
			case <-ctx.Done():
				interrupted.Store(Interrupted(ctx) && !Canceled(ctx))
				return context.Cause(ctx)
			case <-time.After(10 * time.Second):
				return errors.New("was not stopped")
			}
		})
	})
	stop := start(r)
	defer stop()
	j, err := r.Enqueue(ctx, Spec{Kind: "test.away", Title: "Away", Actor: events.System()})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	release := blockJobs(t, pool)
	time.Sleep(time.Second)
	release()
	done := waitStatus(t, q, j.ID, store.JobStatusSucceeded)
	if !interrupted.Load() || first.Load() != 1 || second.Load() != 2 || done.Attempts != 2 {
		t.Fatalf("interrupted %v, first %d, second %d, attempts %d", interrupted.Load(), first.Load(), second.Load(), done.Attempts)
	}
}

// An error about the data is not tried again.
func TestDatabaseAway(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{context.DeadlineExceeded, true},
		{errors.New("conn closed"), true},
		{&pgconn.PgError{Code: "57P01"}, true},
		{&pgconn.PgError{Code: "25006"}, true},
		{&pgconn.PgError{Code: "22021"}, false},
		{&pgconn.PgError{Code: "23503"}, false},
		{pgx.ErrNoRows, false},
		{errLost, false},
	} {
		if got := databaseAway(c.err); got != c.want {
			t.Errorf("%v: %v", c.err, got)
		}
	}
}
