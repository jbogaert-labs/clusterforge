package monitor

import (
	"context"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// The engine sees that it lost its lock, such as when its connection was
// closed.
func TestLockHeld(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if lockHeld(ctx, conn) {
		t.Fatal("held before taking it")
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext('cf-monitor-engine'))`); err != nil {
		t.Fatal(err)
	}
	if !lockHeld(ctx, conn) {
		t.Fatal("not held after taking it")
	}
	var pid int
	_ = conn.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid)
	if _, err := pool.Exec(ctx, `SELECT pg_terminate_backend($1)`, pid); err != nil {
		t.Fatal(err)
	}
	if lockHeld(ctx, conn) {
		t.Fatal("held after its connection was closed")
	}
}
