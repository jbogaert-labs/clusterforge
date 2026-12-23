package eventarchive

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestCutoff(t *testing.T) {
	now := time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	if got := Cutoff(now, 12); !got.Equal(time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("cutoff = %s", got)
	}
}

func TestArchive(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	s := NewService(pool, ev, log)

	now := time.Now().UTC()
	old := monthStart(now).AddDate(0, -20, 0) // ruim voorbij 12 maanden
	insert := func(ts time.Time, action string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
			VALUES ($1, 'system', 'node', $2, $3, '{"x":1}')`, ts, uuid.NewString(), action); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		insert(old.Add(time.Duration(i)*time.Hour), "node.heartbeat_lost")
	}
	insert(old.Add(10*time.Hour), "node.deleted")                      // blijft altijd
	insert(old.AddDate(0, 1, 0).Add(time.Hour), "node.heartbeat_lost") // volgende maand
	insert(now.Add(-time.Hour), "node.heartbeat_lost")                 // recent

	// Zonder archief weigert de database elke verwijdering, ook met de vlag.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tx.Exec(ctx, `SET LOCAL cf.events_archive = 'on'`)
	if _, err := tx.Exec(ctx, `DELETE FROM events WHERE ts < $1`, old.AddDate(0, 1, 0)); err == nil {
		t.Fatal("verwijderen zonder archief lukte")
	}
	_ = tx.Rollback(ctx)

	// Uit: niets. A new installation starts at 12 months, so switch it off
	// first.
	if _, err := pool.Exec(ctx, `UPDATE events_archive_settings SET keep_months = 0 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Tick(ctx); err != nil || n != 0 {
		t.Fatalf("uit: %d %v", n, err)
	}
	if _, err := s.Update(ctx, uuid.Nil, 6); err != ErrMonths {
		t.Fatalf("6 maanden: %v", err)
	}
	var user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('arch', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, user, 12); err != nil {
		t.Fatal(err)
	}
	n, err := s.Tick(ctx)
	if err != nil || n != 2 {
		t.Fatalf("tick: %d %v", n, err)
	}
	st, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Months) != 2 || st.Months[1].Rows != 5 || st.Months[0].Rows != 1 {
		t.Fatalf("maanden: %+v", st.Months)
	}
	var left int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'node.heartbeat_lost'`).Scan(&left)
	if left != 1 {
		t.Fatalf("over in het logboek: %d", left)
	}
	var kept int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'node.deleted'`).Scan(&kept)
	if kept != 1 {
		t.Fatal("node.deleted is gearchiveerd")
	}

	data, meta, err := s.Download(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != meta.SHA256 {
		t.Fatal("sha256 klopt niet")
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	lines := 0
	for sc.Scan() {
		var l line
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil || l.Action != "node.heartbeat_lost" || string(l.Payload) != `{"x": 1}` && string(l.Payload) != `{"x":1}` {
			t.Fatalf("regel %q: %v", sc.Text(), err)
		}
		lines++
	}
	if lines != 5 {
		t.Fatalf("%d regels", lines)
	}
	if _, _, err := s.Download(ctx, now); err != ErrNotFound {
		t.Fatalf("niet gearchiveerde maand: %v", err)
	}

	// Het archief zelf is append-only.
	if _, err := pool.Exec(ctx, `DELETE FROM events_archive`); err == nil {
		t.Fatal("archief verwijderen lukte")
	}
	// Een volgende ronde vindt niets meer.
	if n, err := s.Tick(ctx); err != nil || n != 0 {
		t.Fatalf("tweede ronde: %d %v", n, err)
	}
}
