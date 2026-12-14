// Package autobrake is de rem op automatische acties (testronde 30/11,
// punt 2). "Firewall toepassen" en "CrowdSec toepassen" liepen vanzelf
// steeds opnieuw: 154 automatische acties in 24 uur. Na MaxFailed mislukte
// automatische pogingen op rij, of MaxPerDay automatische pogingen in 24
// uur, stopt de automatische actie voor die node. Dat geeft één melding;
// een beheerder zet ze weer aan (met bevestiging). Niets wordt verwijderd.
package autobrake

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

const (
	// MaxFailed mislukte automatische pogingen op rij stoppen de actie.
	MaxFailed = 3
	// MaxPerDay automatische pogingen in 24 uur zijn een lus, ook als ze
	// slagen: het plan blijft dan veranderen.
	MaxPerDay = 10
)

// Labels geven de naam van een soort actie.
var Labels = map[string]string{
	"firewall.apply": "Firewall toepassen",
	"crowdsec.apply": "CrowdSec toepassen",
}

// Label geeft de naam van een soort actie.
func Label(kind string) string {
	if l, ok := Labels[kind]; ok {
		return l
	}
	return kind
}

// Stop is een gestopte automatische actie.
type Stop struct {
	Kind       string     `json:"kind"`
	Label      string     `json:"label"`
	TargetID   uuid.UUID  `json:"target_id"`
	TargetName string     `json:"target_name"`
	Reason     string     `json:"reason"`
	JobID      *uuid.UUID `json:"job_id,omitempty"`
	StoppedAt  time.Time  `json:"stopped_at"`
}

// Brake houdt de gestopte automatische acties bij.
type Brake struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	Now  func() time.Time
}

// New maakt een rem.
func New(pool *pgxpool.Pool, ev *events.Writer) *Brake {
	return &Brake{pool: pool, ev: ev, Now: time.Now}
}

// Check zegt of de automatische actie kind op node target nu niet mag:
// ze staat al stil, of de laatste pogingen tonen een lus en ze stopt nu.
// Een nil-rem laat alles door.
func (b *Brake) Check(ctx context.Context, kind string, target uuid.UUID, name string) (bool, error) {
	if b == nil {
		return false, nil
	}
	var stopped bool
	if err := b.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auto_brakes WHERE kind = $1 AND target_id = $2)`, kind, target).Scan(&stopped); err != nil {
		return false, err
	}
	if stopped {
		return true, nil
	}
	now := b.Now()
	// Alleen automatische taken tellen (zonder aanvrager), en pas na de
	// laatste keer dat een beheerder de actie weer aanzette.
	rows, err := b.pool.Query(ctx, `SELECT id, status::text FROM jobs
		WHERE kind = $1 AND node_id = $2 AND requested_by IS NULL AND created_at > $3
		  AND created_at > coalesce((SELECT max(ts) FROM events WHERE action = 'auto.resumed'
		      AND subject_type = 'node' AND subject_id = $2::text AND payload->>'kind' = $1), '-infinity'::timestamptz)
		ORDER BY created_at DESC`, kind, target, now.Add(-24*time.Hour))
	if err != nil {
		return false, err
	}
	type run struct {
		id     uuid.UUID
		status string
	}
	var runs []run
	for rows.Next() {
		var r run
		if err := rows.Scan(&r.id, &r.status); err != nil {
			rows.Close()
			return false, err
		}
		runs = append(runs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	reason := ""
	if len(runs) >= MaxFailed {
		failed := 0
		for _, r := range runs[:MaxFailed] {
			if r.status == "failed" {
				failed++
			}
		}
		if failed == MaxFailed {
			reason = fmt.Sprintf("%d keer op rij mislukt", MaxFailed)
		}
	}
	if reason == "" && len(runs) >= MaxPerDay {
		reason = fmt.Sprintf("%d keer automatisch in 24 uur: het blijft opnieuw beginnen", len(runs))
	}
	if reason == "" {
		return false, nil
	}
	var job *uuid.UUID
	if len(runs) > 0 {
		job = &runs[0].id
	}
	return true, b.stop(ctx, kind, target, name, reason, job)
}

func (b *Brake) stop(ctx context.Context, kind string, target uuid.UUID, name, reason string, job *uuid.UUID) error {
	return pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO auto_brakes (kind, target_id, target_name, reason, job_id) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT DO NOTHING`, kind, target, name, reason, job)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		p := map[string]any{"kind": kind, "label": Label(kind), "name": name, "reason": reason}
		if job != nil {
			p["job_id"] = job.String()
		}
		return b.ev.Write(ctx, store.New(tx), events.Event{Actor: events.System(), SubjectType: "node", SubjectID: target.String(),
			Action: "auto.stopped", Payload: p})
	})
}

// List geeft de gestopte automatische acties, de nieuwste eerst.
func (b *Brake) List(ctx context.Context) ([]Stop, error) {
	rows, err := b.pool.Query(ctx, `SELECT kind, target_id, target_name, reason, job_id, stopped_at FROM auto_brakes ORDER BY stopped_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Stop{}
	for rows.Next() {
		var s Stop
		if err := rows.Scan(&s.Kind, &s.TargetID, &s.TargetName, &s.Reason, &s.JobID, &s.StoppedAt); err != nil {
			return nil, err
		}
		s.Label = Label(s.Kind)
		out = append(out, s)
	}
	return out, rows.Err()
}

// ErrNotStopped: die actie staat niet stil.
var ErrNotStopped = errors.New("die automatische actie staat niet stil")

// Resume zet een gestopte automatische actie weer aan. Wat eerder liep,
// telt daarna niet meer mee.
func (b *Brake) Resume(ctx context.Context, actor events.Actor, kind string, target uuid.UUID) error {
	return pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
		var name string
		err := tx.QueryRow(ctx, `DELETE FROM auto_brakes WHERE kind = $1 AND target_id = $2 RETURNING target_name`, kind, target).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotStopped
		}
		if err != nil {
			return err
		}
		return b.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "node", SubjectID: target.String(),
			Action: "auto.resumed", Payload: map[string]any{"kind": kind, "label": Label(kind), "name": name}})
	})
}
