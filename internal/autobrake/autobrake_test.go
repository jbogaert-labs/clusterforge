package autobrake

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestBrake: drie mislukte automatische pogingen op rij stoppen de actie
// met één event; een handmatige taak telt niet; weer aanzetten laat de
// oude pogingen vallen; tien pogingen in 24 uur zijn een lus.
func TestBrake(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	ev := events.NewWriter(store.New(pool), slog.New(slog.NewTextHandler(io.Discard, nil)))
	b := New(pool, ev)
	var node, user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('pikaosz4') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('morgan', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	job := func(status string, by *uuid.UUID, ago time.Duration) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, node_id, requested_by, created_at) VALUES ('firewall.apply', 't', $1, $2, $3, $4)`,
			status, node, by, time.Now().Add(-ago)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		got, err := b.Check(ctx, "firewall.apply", node, "pikaosz4")
		if err != nil || got != want {
			t.Fatalf("Check = %v, %v; wil %v", got, err, want)
		}
	}
	stopped := func() int {
		var n int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'auto.stopped'`).Scan(&n)
		return n
	}

	var nilBrake *Brake
	if stop, err := nilBrake.Check(ctx, "firewall.apply", node, "x"); stop || err != nil {
		t.Fatal("nil-rem stopt")
	}
	job("failed", nil, 3*time.Hour)
	job("failed", nil, 2*time.Hour)
	job("failed", &user, 90*time.Minute) // met de hand: telt niet
	check(false)
	job("failed", nil, time.Hour)
	check(true)
	check(true)
	if n := stopped(); n != 1 {
		t.Fatalf("auto.stopped: %d", n)
	}
	list, err := b.List(ctx)
	if err != nil || len(list) != 1 || list[0].Label != "Firewall toepassen" || list[0].TargetName != "pikaosz4" || list[0].JobID == nil {
		t.Fatalf("lijst: %+v %v", list, err)
	}

	if err := b.Resume(ctx, events.User(user), "firewall.apply", node); err != nil {
		t.Fatal(err)
	}
	if err := b.Resume(ctx, events.User(user), "firewall.apply", node); err != ErrNotStopped {
		t.Fatalf("tweede keer: %v", err)
	}
	check(false) // de oude mislukte pogingen tellen niet meer

	// Tien geslaagde pogingen in 24 uur: een lus.
	for i := range MaxPerDay {
		job("succeeded", nil, -time.Duration(i+1)*time.Second)
	}
	check(true)
	if n := stopped(); n != 2 {
		t.Fatalf("auto.stopped na lus: %d", n)
	}
}
