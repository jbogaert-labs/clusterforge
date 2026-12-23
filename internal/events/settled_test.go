package events

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// An event of an open transaction has a lower number than one that is
// already visible: the cursor must stop before it, and wait for it when it
// is almost done.
func TestSettled(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	w := NewWriter(store.New(pool), slog.New(slog.NewTextHandler(io.Discard, nil)))
	write := func(q *store.Queries) {
		t.Helper()
		if err := w.Write(ctx, q, Event{Actor: System(), SubjectType: "test", SubjectID: "x", Action: "test.done"}); err != nil {
			t.Fatal(err)
		}
	}
	maxID := func() (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT coalesce(max(id), 0) FROM events`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	settled := func(after int64) int64 {
		t.Helper()
		id, err := Settled(ctx, pool, after)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	begin := func() pgx.Tx {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}

	write(nil)
	start := settled(0)
	if start != maxID() {
		t.Fatalf("without open transactions: %d, want %d", start, maxID())
	}

	// One visible event, one in an open transaction, one visible after it.
	write(nil)
	tx := begin()
	write(store.New(tx))
	write(nil)
	if got := settled(start); got != start+1 {
		t.Fatalf("with an open transaction: %d, want %d", got, start+1)
	}
	time.AfterFunc(300*time.Millisecond, func() { _ = tx.Commit(ctx) })
	if got := settled(start); got != start+3 || got != maxID() {
		t.Fatalf("after the commit: %d, want %d", got, start+3)
	}

	// A number lost in a rollback is not waited for.
	tx = begin()
	write(store.New(tx))
	_ = tx.Rollback(ctx)
	write(nil)
	if got := settled(start + 3); got != start+5 {
		t.Fatalf("after a rollback: %d, want %d", got, start+5)
	}
	if got := settled(start + 5); got != start+5 {
		t.Fatalf("nothing new: %d", got)
	}
}
