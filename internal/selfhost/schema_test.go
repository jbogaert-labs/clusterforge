package selfhost

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A server on a database that a newer one migrated says so once, and does
// not set the images of the other nodes to its own.
func TestServerBehindSchema(t *testing.T) {
	pool := storetest.DB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := &Service{pool: pool, log: log, ev: events.NewWriter(store.New(pool), log), Version: "v0.21.0"}
	if b, err := s.CheckSchema(ctx); err != nil || b != nil || s.SchemaBehind() != nil {
		t.Fatalf("up to date: %+v, %v", b, err)
	}
	if !s.mayAlign(ctx) {
		t.Fatal("an up-to-date server may align the standbys")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES (999999, true)`); err != nil {
		t.Fatal(err)
	}
	if s.mayAlign(ctx) {
		t.Fatal("a server that is behind sets back the other nodes")
	}
	if b := s.SchemaBehind(); b == nil || b.Schema != 999999 {
		t.Fatalf("behind: %+v", b)
	}
	reports := func() (n int) {
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1 AND payload->>'version' = 'v0.21.0'`, EventServerBehind).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	wctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.WatchSchema(wctx, 50*time.Millisecond) }()
	for reports() == 0 {
		if ctx.Err() != nil {
			t.Fatal("never reported")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	stop()
	<-done
	if n := reports(); n != 1 {
		t.Fatalf("reported %d times", n)
	}
}
