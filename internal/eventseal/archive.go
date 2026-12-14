package eventseal

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Backlog 90: gezegelde regels die met het archief uit het logboek gingen,
// worden nagekeken tegen de inhoud van het archief. Zo valt ook een
// aangepaste of weggelaten regel in een gearchiveerde maand op.

type archiveRange struct {
	month       time.Time
	first, last int64
}

func loadArchiveRanges(ctx context.Context, pool *pgxpool.Pool) ([]archiveRange, error) {
	rows, err := pool.Query(ctx, `SELECT month, first_id, last_id FROM events_archive ORDER BY first_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []archiveRange
	for rows.Next() {
		var a archiveRange
		if err := rows.Scan(&a.month, &a.first, &a.last); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

type archivedDigest struct {
	digest []byte
	action string
}

type archiveMonth struct {
	month   time.Time
	digests map[int64]archivedDigest
}

// archiveLine is een regel uit het archief (zie eventarchive).
type archiveLine struct {
	ID          int64           `json:"id"`
	TS          time.Time       `json:"ts"`
	ActorType   string          `json:"actor_type"`
	ActorID     string          `json:"actor_id"`
	SubjectType string          `json:"subject_type"`
	SubjectID   string          `json:"subject_id"`
	ClusterID   *uuid.UUID      `json:"cluster_id,omitempty"`
	Action      string          `json:"action"`
	Payload     json.RawMessage `json:"payload"`
}

// loadArchiveMonth pakt een maand uit en rekent per regel de digest. De
// payload gaat eerst door jsonb, zodat de tekst dezelfde is als bij het
// zegelen (payload::text).
func loadArchiveMonth(ctx context.Context, pool *pgxpool.Pool, month time.Time) (*archiveMonth, error) {
	var data []byte
	if err := pool.QueryRow(ctx, `SELECT data FROM events_archive WHERE month = $1`, month).Scan(&data); err != nil {
		return nil, err
	}
	m := &archiveMonth{month: month, digests: map[int64]archivedDigest{}}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		// Onleesbaar: geen digests, dus elke regel telt als ontbrekend.
		return m, nil
	}
	var lines []archiveLine
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
	for sc.Scan() {
		var l archiveLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return m, nil
	}
	payloads := make([]*string, len(lines))
	for i, l := range lines {
		if json.Valid(l.Payload) {
			p := string(l.Payload)
			payloads[i] = &p
		}
	}
	rows, err := pool.Query(ctx, `SELECT v::jsonb::text FROM unnest($1::text[]) WITH ORDINALITY AS t(v, n) ORDER BY n`, payloads)
	if err != nil {
		return nil, err
	}
	i := 0
	for rows.Next() {
		var p *string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return nil, err
		}
		if p != nil {
			l := lines[i]
			m.digests[l.ID] = archivedDigest{action: l.Action, digest: Digest(Row{ID: l.ID, TS: l.TS, ActorType: l.ActorType,
				ActorID: l.ActorID, SubjectType: l.SubjectType, SubjectID: l.SubjectID, ClusterID: l.ClusterID, Action: l.Action, Payload: *p})}
		}
		i++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if i != len(lines) {
		return nil, fmt.Errorf("archief %s: %d van %d regels", month.Format("2006-01"), i, len(lines))
	}
	return m, nil
}
