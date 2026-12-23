package eventseal

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/eventarchive"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestDigestFields(t *testing.T) {
	c := uuid.New()
	base := Row{ID: 1, TS: time.UnixMicro(1700000000123456), ActorType: "user", ActorID: "a", SubjectType: "node", SubjectID: "x", ClusterID: &c, Action: "node.created", Payload: `{"a": 1}`}
	d := Digest(base)
	for name, r := range map[string]Row{
		"id":      func() Row { r := base; r.ID = 2; return r }(),
		"ts":      func() Row { r := base; r.TS = r.TS.Add(time.Microsecond); return r }(),
		"payload": func() Row { r := base; r.Payload = `{"a": 2}`; return r }(),
		"cluster": func() Row { r := base; r.ClusterID = nil; return r }(),
		// Een teken van het ene veld naar het andere schuiven telt ook.
		"grens": func() Row { r := base; r.ActorID, r.SubjectType = "an", "ode"; return r }(),
	} {
		if string(Digest(r)) == string(d) {
			t.Errorf("%s: zelfde digest", name)
		}
	}
	if string(Digest(base)) != string(d) {
		t.Fatal("niet stabiel")
	}
}

// Backlog 75: zegelen, nakijken, en elke soort knoeien valt op.
func TestSealAndVerify(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	insert := func(ts time.Time, action string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
			VALUES ($1, 'system', 'node', $2, $3, '{"x": 1, "y": "z"}')`, ts, uuid.NewString(), action); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	for i := range 7 {
		insert(old.Add(time.Duration(i)*time.Second), "node.created")
	}
	insert(time.Now(), "node.created") // te vers: nog niet zegelen
	n, err := s.Seal(ctx)
	if err != nil || n < 7 {
		t.Fatalf("zegelen: %d %v", n, err)
	}
	if n2, err := s.Seal(ctx); err != nil || n2 != 0 {
		t.Fatalf("tweede keer: %d %v", n2, err)
	}
	res, err := s.Verify(ctx)
	if err != nil || len(res.Problems) != 0 || res.Sealed != int64(n) || len(res.Head) != 64 || res.Unsealed != 0 {
		t.Fatalf("nakijken: %+v %v", res, err)
	}
	if s.Last() == nil || s.Last().Head != res.Head {
		t.Fatal("Last")
	}
	// Een late regel met een lager tijdstip wordt later toch gezegeld.
	insert(old.Add(30*time.Minute), "node.late")
	if n, oldest, err := s.Lag(ctx); err != nil || n != 1 || oldest == nil {
		t.Fatalf("achterstand: %d %v %v", n, oldest, err)
	}
	if n, err := s.Seal(ctx); err != nil || n != 1 {
		t.Fatalf("laat: %d %v", n, err)
	}

	// Knoeien buiten de triggers om, zoals een beheerder van de database.
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var first, second, third int64
	if err := pool.QueryRow(ctx, `SELECT (array_agg(event_id ORDER BY seq))[1], (array_agg(event_id ORDER BY seq))[2], (array_agg(event_id ORDER BY seq))[3] FROM event_seals`).Scan(&first, &second, &third); err != nil {
		t.Fatal(err)
	}
	exec(`ALTER TABLE events DISABLE TRIGGER events_no_update`)
	exec(`UPDATE events SET payload = '{"x": 2, "y": "z"}' WHERE id = $1`, first)
	exec(`DELETE FROM events WHERE id = $1`, second)
	exec(`ALTER TABLE events ENABLE TRIGGER events_no_update`)
	exec(`ALTER TABLE event_seals DISABLE TRIGGER event_seals_no_change`)
	exec(`UPDATE event_seals SET digest = '\x00' WHERE event_id = $1`, third)
	exec(`ALTER TABLE event_seals ENABLE TRIGGER event_seals_no_change`)
	res, err = s.Verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[int64][]string{}
	for _, p := range res.Problems {
		kinds[p.EventID] = append(kinds[p.EventID], p.Kind)
	}
	if len(kinds[first]) != 1 || kinds[first][0] != "changed" ||
		len(kinds[second]) != 1 || kinds[second][0] != "deleted" ||
		len(kinds[third]) != 2 || kinds[third][0] != "chain" || kinds[third][1] != "changed" {
		t.Fatalf("problemen: %+v", res.Problems)
	}

	// De triggers houden het gewone pad tegen.
	if _, err := pool.Exec(ctx, `DELETE FROM event_seals`); err == nil {
		t.Fatal("zegels verwijderen lukte")
	}
}

// Backlog 90: gearchiveerde maanden worden nagekeken tegen hun zegels.
func TestVerifyArchive(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(pool, log)
	old := time.Now().UTC().AddDate(-2, 0, 0)
	old = time.Date(old.Year(), old.Month(), 3, 0, 0, 0, 0, time.UTC)
	for i := range 4 {
		if _, err := pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
			VALUES ($1, 'system', 'node', $2, 'node.heartbeat_lost', '{"b": [1, 2], "a": "é"}')`, old.Add(time.Duration(i)*time.Hour), uuid.NewString()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	ar := eventarchive.NewService(pool, events.NewWriter(store.New(pool), log), log)
	var user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('arch', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := ar.Update(ctx, user, 12); err != nil {
		t.Fatal(err)
	}
	if n, err := ar.Tick(ctx); err != nil || n != 1 {
		t.Fatalf("archiveren: %d %v", n, err)
	}
	res, err := s.Verify(ctx)
	if err != nil || len(res.Problems) != 0 || res.Archived != 4 || res.ArchiveVerified != 4 {
		t.Fatalf("na archiveren: %+v %v", res, err)
	}

	// Knoeien in het archief: één regel aangepast, één weggelaten.
	var data []byte
	if err := pool.QueryRow(ctx, `SELECT data FROM events_archive`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	lines[0] = strings.Replace(lines[0], `"node.heartbeat_lost"`, `"node.created"`, 1)
	lines = lines[:3]
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(strings.Join(lines, "\n") + "\n"))
	_ = zw.Close()
	for _, q := range []string{`ALTER TABLE events_archive DISABLE TRIGGER events_archive_no_change`,
		`UPDATE events_archive SET data = $1`, `ALTER TABLE events_archive ENABLE TRIGGER events_archive_no_change`} {
		var args []any
		if strings.Contains(q, "$1") {
			args = []any{buf.Bytes()}
		}
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	res, err = s.Verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	month := old.Format("2006-01")
	for _, p := range res.Problems {
		kinds[p.Kind]++
		if p.Month != month {
			t.Fatalf("maand %q, wil %q", p.Month, month)
		}
	}
	if kinds["archive_changed"] != 1 || kinds["archive_missing"] != 1 || len(res.Problems) != 2 || res.ArchiveVerified != 2 {
		t.Fatalf("na knoeien: %+v", res)
	}
}

// Finding the events to seal reads neither the whole log nor all seals.
func TestCandidatesUseIndexes(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO events (ts, actor_type, actor_id, subject_type, subject_id, action)
		SELECT now() - interval '60 days' + n * interval '1 minute', 'system', '', 'x', '', 'test.many' FROM generate_series(1, 80000) n`); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, slog.New(slog.DiscardHandler))
	if n, err := s.Seal(ctx); err != nil || n != 80000 {
		t.Fatal(n, err)
	}
	var maxID int64
	var lastAt time.Time
	if err := pool.QueryRow(ctx, `SELECT max(event_id), max(sealed_at) FROM event_seals`).Scan(&maxID, &lastAt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE events, event_seals`); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `EXPLAIN ANALYZE `+candidates, maxID, lastAt, "10 seconds", batch)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(plan, "\n"); strings.Contains(text, "Seq Scan") {
		t.Fatalf("reads a whole table:\n%s", text)
	}
}
