package monitor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// A round writes its values together, with the same result as one by one.
func TestValueBatch(t *testing.T) {
	s := NewService(storetest.DB(t), nil, nil)
	ctx := context.Background()
	hosts := map[bool]uuid.UUID{}
	for _, together := range []bool{false, true} {
		var id uuid.UUID
		if err := s.pool.QueryRow(ctx, `INSERT INTO mon_hosts (kind, name) VALUES ('device', $1) RETURNING id`, fmt.Sprintf("batch-%v", together)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		hosts[together] = id
	}
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	record := func(ctx context.Context, host uuid.UUID) {
		s.Record(ctx, host, "value", at, "1", "")
		s.Record(ctx, host, "value", at.Add(time.Second), "2", "")
		s.Record(ctx, host, "then error", at, "1", "")
		s.Record(ctx, host, "then error", at.Add(time.Second), "", "broken")
		s.Record(ctx, host, "then error", at.Add(2*time.Second), "", "still broken")
		s.Record(ctx, host, "error", at, "", "broken")
		s.Record(ctx, host, "back", at, "", "broken")
		s.Record(ctx, host, "back", at.Add(time.Second), "3", "")
		s.Record(ctx, host, "there and back", at, "1", "")
		s.Record(ctx, host, "there and back", at.Add(time.Second), "", "broken")
		s.Record(ctx, host, "there and back", at.Add(2*time.Second), "4", "")
		s.recordNA(ctx, host, "na", at, "not here")
		s.recordNA(ctx, host, "na no more", at, "not here")
		s.Record(ctx, host, "na no more", at.Add(time.Second), "5", "")
	}
	rows := func(host uuid.UUID) string {
		t.Helper()
		var out string
		if err := s.pool.QueryRow(ctx, `SELECT coalesce(string_agg(concat_ws('|', key, value, clock AT TIME ZONE 'UTC', error, not_applicable), E'\n' ORDER BY key), '')
			FROM mon_item_values WHERE host_id = $1`, host).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for round := range 2 { // new rows, then rows that are there
		at = at.Add(time.Duration(round) * time.Minute)
		before := rows(hosts[true])
		record(ctx, hosts[false])
		bctx, save := s.batchValues(ctx)
		record(bctx, hosts[true])
		if got := rows(hosts[true]); got != before {
			t.Fatalf("written before the end of the round:\n%s", got)
		}
		save()
		if a, b := rows(hosts[false]), rows(hosts[true]); a != b || a == "" {
			t.Fatalf("round %d, one by one:\n%s\ntogether:\n%s", round, a, b)
		}
	}
	if v := s.historyFor(hosts[true], "back"); v != "3" {
		t.Fatalf("in memory: %q", v)
	}
}

func (s *Service) historyFor(host uuid.UUID, key string) string {
	if h, ok := s.historyOf(host)(key); ok && len(h) > 0 {
		return h[0].Value
	}
	return ""
}

// One value the database refuses, or a host deleted during the round, does
// not cost the other values. A stop of the server does not either.
func TestValueBatchKeepsTheRest(t *testing.T) {
	s := NewService(storetest.DB(t), nil, nil)
	ctx, stop := context.WithCancel(context.Background())
	var id uuid.UUID
	if err := s.pool.QueryRow(ctx, `INSERT INTO mon_hosts (kind, name) VALUES ('device', 'batch') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	bctx, save := s.batchValues(ctx)
	for i := range maxValueRows + 10 {
		s.Record(bctx, id, fmt.Sprintf("k%d", i), time.Now(), "1", "")
	}
	s.Record(bctx, id, "bad", time.Now(), "a\x00b", "")
	s.Record(bctx, uuid.New(), "gone", time.Now(), "1", "")
	stop()
	save()
	var n int
	if err := s.pool.QueryRow(context.Background(), `SELECT count(*) FROM mon_item_values WHERE host_id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != maxValueRows+10 {
		t.Fatalf("%d values saved", n)
	}
}
