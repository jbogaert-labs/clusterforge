// Package eventseal legt een hashketen over het logboek (backlog 75). Het
// logboek is al append-only via triggers, maar wie de database beheert kan
// die uitzetten. Met de keten valt een gewijzigde of verwijderde regel op:
// elke regel krijgt een zegel met zijn eigen sha256 (digest) en de sha256
// van het vorige zegel plus die digest (hash). Wie ook de zegels herrekent,
// verandert de kop van de keten; die kop kun je elders noteren.
package eventseal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lockKey is het advisory lock: met twee servers zegelt er één.
const lockKey = 0x63667365 // "cfse"

// settle: een event wordt pas gezegeld als het zo oud is, zodat een
// transactie die een lager id kreeg maar later commit, niet overgeslagen
// wordt. Wie toch later komt, wordt in een volgende ronde gezegeld.
const settle = 30 * time.Second

// batch is hoeveel events één ronde hoogstens zegelt.
const batch = 5000

// Row is wat van een event in de digest gaat.
type Row struct {
	ID          int64
	TS          time.Time
	ActorType   string
	ActorID     string
	SubjectType string
	SubjectID   string
	ClusterID   *uuid.UUID
	Action      string
	Payload     string // payload::text; jsonb maakt dat eenduidig
}

// Digest is de sha256 van een event, velden gescheiden door een newline;
// tekstvelden staan met hun lengte ervoor, zodat geen veld in een ander
// kan overlopen.
func Digest(r Row) []byte {
	var b bytes.Buffer
	b.WriteString("cf-event-v1\n")
	b.WriteString(strconv.FormatInt(r.ID, 10))
	b.WriteByte('\n')
	b.WriteString(strconv.FormatInt(r.TS.UnixMicro(), 10))
	cluster := ""
	if r.ClusterID != nil {
		cluster = r.ClusterID.String()
	}
	for _, f := range []string{r.ActorType, r.ActorID, r.SubjectType, r.SubjectID, cluster, r.Action, r.Payload} {
		b.WriteByte('\n')
		b.WriteString(strconv.Itoa(len(f)))
		b.WriteByte(':')
		b.WriteString(f)
	}
	sum := sha256.Sum256(b.Bytes())
	return sum[:]
}

// Chain is de volgende schakel: sha256(vorige hash || digest).
func Chain(prev, digest []byte) []byte {
	h := sha256.New()
	h.Write(prev)
	h.Write(digest)
	return h.Sum(nil)
}

const selectRow = `e.id, e.ts, e.actor_type::text, e.actor_id, e.subject_type, e.subject_id, e.cluster_id, e.action, e.payload::text`

func scanRow(rows pgx.Rows) (Row, error) {
	var r Row
	err := rows.Scan(&r.ID, &r.TS, &r.ActorType, &r.ActorID, &r.SubjectType, &r.SubjectID, &r.ClusterID, &r.Action, &r.Payload)
	return r, err
}

// Service zegelt het logboek en kijkt het na.
type Service struct {
	pool *pgxpool.Pool
	log  *slog.Logger

	mu   sync.Mutex
	last *Result
}

func NewService(pool *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, log: log}
}

// Seal zegelt de events die nog geen zegel hebben, in rondes van batch.
func (s *Service) Seal(ctx context.Context) (int, error) {
	total := 0
	for {
		n, err := s.sealBatch(ctx)
		total += n
		if err != nil || n < batch {
			return total, err
		}
	}
}

// candidates reads the two groups apart: the new events by id and the late
// ones by time. In one condition with OR, PostgreSQL reads the whole table.
const candidates = `WITH late AS MATERIALIZED (
		SELECT id FROM events WHERE ts > $2::timestamptz - interval '1 hour' AND ts < now() - $3::interval AND id <= $1
	), fresh AS MATERIALIZED (
		SELECT e.id FROM events e WHERE e.id > $1 AND e.ts < now() - $3::interval
		  AND NOT EXISTS (SELECT 1 FROM event_seals s WHERE s.event_id = e.id)
		ORDER BY e.id LIMIT $4
	), todo AS MATERIALIZED (
		SELECT id FROM fresh
		UNION ALL
		SELECT late.id FROM late WHERE NOT EXISTS (SELECT 1 FROM event_seals s WHERE s.event_id = late.id)
		ORDER BY id LIMIT $4
	)
	SELECT ` + selectRow + ` FROM todo JOIN events e USING (id) ORDER BY id`

func (s *Service) sealBatch(ctx context.Context) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var got bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, lockKey).Scan(&got); err != nil || !got {
		return 0, err
	}
	prev := []byte{}
	var maxID int64
	var lastAt time.Time
	err = tx.QueryRow(ctx, `SELECT s.hash, m.max_id, s.sealed_at FROM event_seals s,
		(SELECT max(event_id) AS max_id FROM event_seals) m ORDER BY s.seq DESC LIMIT 1`).Scan(&prev, &maxID, &lastAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	// Kandidaten: alles na het hoogste gezegelde id, plus wat sinds het
	// laatste zegel laat binnenkwam met een lager id.
	rows, err := tx.Query(ctx, candidates, maxID, lastAt, fmt.Sprintf("%d seconds", int(settle.Seconds())), batch)
	if err != nil {
		return 0, err
	}
	var list []Row
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}
	ids := make([]int64, len(list))
	digests := make([][]byte, len(list))
	hashes := make([][]byte, len(list))
	for i, r := range list {
		d := Digest(r)
		prev = Chain(prev, d)
		ids[i], digests[i], hashes[i] = r.ID, d, prev
	}
	if _, err := tx.Exec(ctx, `INSERT INTO event_seals (event_id, digest, hash)
		SELECT event_id, digest, hash FROM unnest($1::bigint[], $2::bytea[], $3::bytea[]) WITH ORDINALITY AS t(event_id, digest, hash, n) ORDER BY n`,
		ids, digests, hashes); err != nil {
		return 0, err
	}
	return len(list), tx.Commit(ctx)
}

// Problem is één regel waar de keten niet klopt.
type Problem struct {
	EventID int64 `json:"event_id"`
	Seq     int64 `json:"seq"`
	// changed, deleted, chain; archive_changed en archive_missing voor
	// regels in een gearchiveerde maand (backlog 90).
	Kind   string `json:"kind"`
	Action string `json:"action,omitempty"`
	// Month: bij een probleem in het archief de maand (2006-01), want de
	// regel staat niet meer in het logboek (backlog 110).
	Month string `json:"month,omitempty"`
}

// Result is de uitkomst van Verify.
type Result struct {
	CheckedAt time.Time `json:"checked_at"`
	Sealed    int64     `json:"sealed"`
	// Archived: gezegelde events die met het archief uit het logboek
	// gingen; dat hoort zo.
	Archived int64 `json:"archived"`
	// ArchiveVerified: daarvan nagekeken tegen de inhoud van het archief.
	ArchiveVerified int64 `json:"archive_verified"`
	// Unsealed: events ouder dan vijf minuten zonder zegel.
	Unsealed int64     `json:"unsealed"`
	Head     string    `json:"head"`
	HeadSeq  int64     `json:"head_seq"`
	Problems []Problem `json:"problems"`
	// More: meer problemen dan er in Problems staan.
	More int64 `json:"more"`
}

// maxProblems is hoeveel problemen Result hoogstens opsomt.
const maxProblems = 20

// Verify loopt de hele keten af: elke schakel moet uit de vorige volgen, en
// elk event dat nog bestaat moet dezelfde digest geven als bij het zegelen.
func (s *Service) Verify(ctx context.Context) (Result, error) {
	res := Result{CheckedAt: time.Now(), Problems: []Problem{}}
	archives, err := loadArchiveRanges(ctx, s.pool)
	if err != nil {
		return res, err
	}
	// Zegels lopen op in id, dus de maanden komen na elkaar: één maand
	// tegelijk in het geheugen volstaat.
	var cur *archiveMonth
	archived := func(id int64) (*archiveMonth, error) {
		for i := range archives {
			a := &archives[i]
			if id < a.first || id > a.last {
				continue
			}
			if cur == nil || cur.month != a.month {
				m, err := loadArchiveMonth(ctx, s.pool, a.month)
				if err != nil {
					return nil, err
				}
				cur = m
			}
			return cur, nil
		}
		return nil, nil
	}
	problem := func(p Problem) {
		if len(res.Problems) < maxProblems {
			res.Problems = append(res.Problems, p)
		} else {
			res.More++
		}
	}
	prev := []byte{}
	after := int64(0)
	for {
		rows, err := s.pool.Query(ctx, `SELECT s.seq, s.event_id, s.digest, s.hash, (e.id IS NOT NULL), `+
			`coalesce(e.id, 0), coalesce(e.ts, 'epoch'), coalesce(e.actor_type::text, ''), coalesce(e.actor_id, ''), coalesce(e.subject_type, ''),
			coalesce(e.subject_id, ''), e.cluster_id, coalesce(e.action, ''), coalesce(e.payload::text, '')
			FROM event_seals s LEFT JOIN events e ON e.id = s.event_id
			WHERE s.seq > $1 ORDER BY s.seq LIMIT 10000`, after)
		if err != nil {
			return res, err
		}
		n := 0
		for rows.Next() {
			var seq, eventID int64
			var digest, hash []byte
			var exists bool
			var r Row
			if err := rows.Scan(&seq, &eventID, &digest, &hash, &exists, &r.ID, &r.TS, &r.ActorType, &r.ActorID, &r.SubjectType,
				&r.SubjectID, &r.ClusterID, &r.Action, &r.Payload); err != nil {
				rows.Close()
				return res, err
			}
			n++
			after = seq
			res.Sealed++
			if !bytes.Equal(Chain(prev, digest), hash) {
				problem(Problem{EventID: eventID, Seq: seq, Kind: "chain"})
			}
			prev = hash
			res.Head, res.HeadSeq = hex.EncodeToString(hash), seq
			var am *archiveMonth
			if !exists {
				if am, err = archived(eventID); err != nil {
					rows.Close()
					return res, err
				}
			}
			switch {
			case am != nil:
				res.Archived++
				d, ok := am.digests[eventID]
				switch {
				case !ok:
					problem(Problem{EventID: eventID, Seq: seq, Kind: "archive_missing", Month: am.month.Format("2006-01")})
				case !bytes.Equal(d.digest, digest):
					problem(Problem{EventID: eventID, Seq: seq, Kind: "archive_changed", Action: d.action, Month: am.month.Format("2006-01")})
				default:
					res.ArchiveVerified++
				}
			case !exists:
				problem(Problem{EventID: eventID, Seq: seq, Kind: "deleted"})
			case !bytes.Equal(Digest(r), digest):
				problem(Problem{EventID: eventID, Seq: seq, Kind: "changed", Action: r.Action})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return res, err
		}
		if n < 10000 {
			break
		}
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM events e
		WHERE e.ts < now() - interval '5 minutes' AND NOT EXISTS (SELECT 1 FROM event_seals s WHERE s.event_id = e.id)`).Scan(&res.Unsealed); err != nil {
		return res, err
	}
	s.mu.Lock()
	r := res
	s.last = &r
	s.mu.Unlock()
	return res, nil
}

// Last is de laatste uitkomst van Verify, of nil.
func (s *Service) Last() *Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return nil
	}
	r := *s.last
	return &r
}

// Loop zegelt elke minuut en kijkt de keten één keer per dag na.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var verified time.Time
	for {
		if n, err := s.Seal(ctx); err != nil {
			s.log.Warn("sealing the audit log failed", "err", err)
		} else if n > 0 {
			s.log.Debug("logboek gezegeld", "rules", n)
		}
		if time.Since(verified) >= 24*time.Hour {
			verified = time.Now()
			if res, err := s.Verify(ctx); err != nil {
				s.log.Warn("checking the audit log failed", "err", err)
			} else if len(res.Problems) > 0 {
				s.log.Error("audit log: the hash chain does not match", "problemen", len(res.Problems)+int(res.More))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Lag zegt hoeveel events na het laatste zegel al langer dan vijf minuten
// wachten, en sinds wanneer het oudste (backlog 81 en 82). Goedkoop genoeg
// voor elke scrape: alleen wat na het hoogste gezegelde id komt.
func (s *Service) Lag(ctx context.Context) (int64, *time.Time, error) {
	var n int64
	var oldest *time.Time
	err := s.pool.QueryRow(ctx, `SELECT count(*), min(ts) FROM events
		WHERE id > coalesce((SELECT max(event_id) FROM event_seals), 0) AND ts < now() - interval '5 minutes'`).Scan(&n, &oldest)
	return n, oldest, err
}

// ExportCSV schrijft alle zegels als CSV (backlog 99): seq;event_id;
// digest;hash;sealed_at. Wie de keten buiten ClusterForge narekent, heeft
// alleen dit nodig: elke hash is sha256(vorige hash || digest).
func (s *Service) ExportCSV(ctx context.Context, w io.Writer) (int64, error) {
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	if err := cw.Write([]string{"seq", "event_id", "digest", "hash", "sealed_at"}); err != nil {
		return 0, err
	}
	var n, after int64
	for {
		rows, err := s.pool.Query(ctx, `SELECT seq, event_id, digest, hash, sealed_at FROM event_seals WHERE seq > $1 ORDER BY seq LIMIT 10000`, after)
		if err != nil {
			return n, err
		}
		got := 0
		for rows.Next() {
			var seq, eventID int64
			var digest, hash []byte
			var at time.Time
			if err := rows.Scan(&seq, &eventID, &digest, &hash, &at); err != nil {
				rows.Close()
				return n, err
			}
			if err := cw.Write([]string{strconv.FormatInt(seq, 10), strconv.FormatInt(eventID, 10), hex.EncodeToString(digest),
				hex.EncodeToString(hash), at.UTC().Format(time.RFC3339Nano)}); err != nil {
				rows.Close()
				return n, err
			}
			after, got = seq, got+1
			n++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return n, err
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return n, err
		}
		if got < 10000 {
			return n, nil
		}
	}
}
