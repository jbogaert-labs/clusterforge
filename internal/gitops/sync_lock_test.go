package gitops

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestSyncMissedKicks (backlog 20): vindt een Sync het slot bezet, dan
// krijgt de lus een nieuwe ronde zodra het slot vrij is. Zonder dat bleef
// de stand van een bestand soms hangen (TestGitOpsApply, "niet toegepast").
func TestSyncMissedKicks(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	// Zonder deploy en rollout: Sync heeft ze niet nodig zonder koppeling.
	s := &Service{pool: pool, q: store.New(pool), ev: events.NewWriter(store.New(pool), log), log: log, box: box,
		kick: make(chan struct{}, 1), blobs: map[string][]byte{}, l2: map[string][]FieldError{}}
	// Iemand anders heeft het slot.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockID); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.missed.Load() {
		t.Fatal("overgeslagen Sync niet onthouden")
	}
	select {
	case <-s.kick:
		t.Fatal("kick terwijl het slot nog bezet is")
	default:
	}
	_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", lockID)
	conn.Release()
	// De volgende Sync (met het slot) laat de lus nog een ronde doen.
	if err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.kick:
	default:
		t.Fatal("geen nieuwe ronde na het vrijgeven")
	}
	if s.missed.Load() {
		t.Fatal("missed niet gewist")
	}
}
