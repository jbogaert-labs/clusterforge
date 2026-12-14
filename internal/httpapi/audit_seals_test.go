package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/eventseal"
)

// Backlog 99: de zegels als CSV, en de keten is daaruit na te rekenen.
func TestAuditSealsCSV(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	e.api.seal = eventseal.NewService(e.pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for i := range 3 {
		if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload)
			VALUES ($1, 'system', 'node', 'n', 'node.created', '{}')`, time.Now().Add(-time.Hour+time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.api.seal.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	resp, err := c.http.Get(c.base + "/api/v1/audit/integrity/seals")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "clusterforge-zegels-") {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	r := csv.NewReader(resp.Body)
	r.Comma = ';'
	recs, err := r.ReadAll()
	if err != nil || len(recs) < 4 || strings.Join(recs[0], ";") != "seq;event_id;digest;hash;sealed_at" {
		t.Fatalf("%v %v", recs, err)
	}
	var prev []byte
	for _, rec := range recs[1:] {
		d, _ := hex.DecodeString(rec[2])
		h := sha256.New()
		h.Write(prev)
		h.Write(d)
		prev = h.Sum(nil)
		if hex.EncodeToString(prev) != rec[3] {
			t.Fatalf("keten klopt niet bij zegel %s", rec[0])
		}
	}
}
