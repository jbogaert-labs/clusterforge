package store_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestReadOnlyMonitor (HA 6/12, punt 2): laat de database alleen lezen toe,
// dan ziet de monitor het; kan ze weer schrijven, dan gooit hij de oude
// verbindingen weg en draait OnWritable.
func TestReadOnlyMonitor(t *testing.T) {
	base := os.Getenv("CF_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("CF_TEST_DATABASE_URL is niet gezet")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	name := fmt.Sprintf("cf_alleenlezen_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Skipf("eigen database maken lukt niet: %v", err)
	}
	u, _ := url.Parse(base)
	u.Path = "/" + name
	pool, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	if _, err := pool.Exec(ctx, "CREATE TABLE t (x int)"); err != nil {
		t.Fatal(err)
	}
	m := store.NewReadOnlyMonitor(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	var writable atomic.Int32
	m.OnWritable(func(context.Context) { writable.Add(1) })

	m.Check(ctx)
	if m.ReadOnly() {
		t.Fatal("een gewone database geldt als alleen lezen")
	}
	set := func(on string) {
		if _, err := admin.Exec(ctx, "ALTER DATABASE "+name+" SET default_transaction_read_only = "+on); err != nil {
			t.Fatal(err)
		}
	}
	set("on")
	pool.Reset()
	_, err = pool.Exec(ctx, "INSERT INTO t VALUES (1)")
	if !store.IsReadOnly(err) {
		t.Fatalf("schrijven in alleen-lezen gaf %v, wil 25006", err)
	}
	m.Check(ctx)
	if !m.ReadOnly() || m.Since().IsZero() {
		t.Fatal("alleen lezen niet gezien")
	}
	// Terug: de oude verbindingen zijn nog alleen-lezen; de monitor ziet
	// dat een nieuwe kan schrijven en gooit ze weg.
	set("off")
	m.Check(ctx)
	if m.ReadOnly() || writable.Load() != 1 {
		t.Fatalf("na herstel: alleen-lezen=%v, OnWritable %d keer", m.ReadOnly(), writable.Load())
	}
	if _, err := pool.Exec(ctx, "INSERT INTO t VALUES (2)"); err != nil {
		t.Fatalf("schrijven na herstel: %v", err)
	}
}

// After a takeover part of the pool still hangs on the replica. As soon as
// one connection can write, the others that cannot are replaced, also when
// the check of the monitor happens to use a good one.
func TestStaleReplicaConnections(t *testing.T) {
	base := os.Getenv("CF_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("CF_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	name := fmt.Sprintf("cf_takeover_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Skipf("no database of its own: %v", err)
	}
	set := func(on string) {
		t.Helper()
		if _, err := admin.Exec(ctx, "ALTER DATABASE "+name+" SET default_transaction_read_only = "+on); err != nil {
			t.Fatal(err)
		}
	}
	set("on")
	u, _ := url.Parse(base)
	u.Path = "/" + name
	pool, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	// readers takes n connections at once and counts those that only read.
	readers := func(n int) (ro int) {
		t.Helper()
		conns := make([]*pgxpool.Conn, 0, n)
		for range n {
			c, err := pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			conns = append(conns, c)
			var v string
			if err := c.QueryRow(ctx, "SHOW transaction_read_only").Scan(&v); err != nil {
				t.Fatal(err)
			}
			if v == "on" {
				ro++
			}
		}
		for _, c := range conns {
			c.Release()
		}
		return ro
	}
	if n := readers(6); n != 6 {
		t.Fatalf("%d of 6 connections only read", n)
	}
	before := pool.Stat().NewConnsCount()
	if n := readers(6); n != 6 || pool.Stat().NewConnsCount() != before {
		t.Fatalf("connections to a read-only database are not kept: %d, %d new", n, pool.Stat().NewConnsCount()-before)
	}
	// The primary is back: the seventh connection is new and can write.
	set("off")
	if n := readers(7); n != 6 {
		t.Fatalf("%d of 7 connections only read, want the 6 old ones", n)
	}
	if n := readers(7); n != 0 {
		t.Fatalf("%d of 7 connections still only read", n)
	}
}

// The work that waits for a writable database (the migrations) gets the
// context of the caller, not the five seconds of one check.
func TestOnWritableNoDeadline(t *testing.T) {
	base := os.Getenv("CF_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("CF_TEST_DATABASE_URL is niet gezet")
	}
	ctx := context.Background()
	pool, err := store.Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	m := store.NewReadOnlyMonitor(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.MarkReadOnly()
	var ran, deadline atomic.Bool
	m.OnWritable(func(ctx context.Context) {
		_, has := ctx.Deadline()
		ran.Store(true)
		deadline.Store(has)
	})
	m.Check(ctx)
	if !ran.Load() || deadline.Load() {
		t.Fatalf("ran %v, with a deadline %v", ran.Load(), deadline.Load())
	}
}

// A database migrated by a newer server is reported as ahead.
func TestSchemaAhead(t *testing.T) {
	base := os.Getenv("CF_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("CF_TEST_DATABASE_URL is niet gezet")
	}
	ctx := context.Background()
	pool, err := store.Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	inDB, known, err := store.SchemaAhead(ctx, pool)
	if err != nil || inDB != known {
		t.Fatalf("up to date: %d %d %v", inDB, known, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)`, known+1000); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM goose_db_version WHERE version_id = $1`, known+1000) }()
	if inDB, _, err := store.SchemaAhead(ctx, pool); err != nil || inDB != known+1000 {
		t.Fatalf("ahead: %d %v", inDB, err)
	}
}
