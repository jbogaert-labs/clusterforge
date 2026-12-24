package monitor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// EventProblemSnoozed: the reminders of a problem wait until a set time.
const EventProblemSnoozed = "monitor.problem_snoozed"

// MaxSnooze is the longest a problem can be kept quiet in one go.
const MaxSnooze = 24 * time.Hour

// SnoozeProblem keeps the alert actions quiet about an open problem until
// a set time: no step and no reminder goes out for it meanwhile. It is not
// an acknowledgement. When the time is over and the problem is still open
// and nobody acknowledged it, the reminders go on. by is who asked, for the
// comment on the problem.
func (s *Service) SnoozeProblem(ctx context.Context, actor events.Actor, by string, id uuid.UUID, until time.Time) (Problem, error) {
	now := time.Now()
	if !until.After(now) {
		return Problem{}, invalid("stil houden tot een moment in de toekomst")
	}
	if until.After(now.Add(MaxSnooze + time.Hour)) {
		return Problem{}, invalid("stil houden kan hoogstens 24 uur")
	}
	// In minutes, not as a time of day: the server does not know the time
	// zone of who reads the comment.
	minutes := int(until.Sub(now).Round(time.Minute) / time.Minute)
	comment := ProblemComment{At: now.UTC(), User: by, Message: fmt.Sprintf("Herinneringen %d minuten stil", minutes)}
	tag, err := s.pool.Exec(ctx, `UPDATE mon_problems SET snoozed_until = $2, comments = comments || jsonb_build_array($3::jsonb)
		WHERE id = $1 AND resolved_at IS NULL`, id, until, js(comment))
	if err != nil {
		return Problem{}, dbErr(err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.problem(ctx, id); err != nil {
			return Problem{}, err
		}
		return Problem{}, invalid("dit probleem is al opgelost")
	}
	p, err := s.problem(ctx, id)
	if err != nil {
		return p, err
	}
	payload := map[string]any{"problem_id": id.String(), "name": p.Name, "severity": p.Severity, "host": p.HostName,
		"by": by, "until": until.UTC(), "minutes": minutes}
	if p.HostName == "" {
		payload["host"] = p.ClusterName
	}
	if payload["host"] == "" {
		payload["host"] = ownName
	}
	joinAlert(payload, p.Source, p.sourceKey)
	s.audit(ctx, actor, "mon_problem", id, EventProblemSnoozed, payload)
	return p, nil
}

// CoreListWindow is how long after an alert of ClusterForge itself the list
// may take to open its problem. The alert goes out at once; the list follows
// in a round of the engine, and a round can be late.
const CoreListWindow = 15 * time.Minute

// CoreProblem gives the problem behind an alert of ClusterForge itself that
// went out at sent, by the key of that alert. The same key alerts again
// when the same thing fails again, so the time tells the problems apart:
// the one of this alert was open at sent, or the list opened it within
// CoreListWindow after. Of those it gives the open one, else the last one
// that is over. A problem that was over before the alert went out belongs
// to an earlier alert, and one that opened long after it to a later one.
// It gives ErrNotFound when the list has no problem for this alert.
func (s *Service) CoreProblem(ctx context.Context, alertKey string, sent time.Time) (uuid.UUID, error) {
	if alertKey == "" {
		return uuid.Nil, ErrNotFound
	}
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM mon_problems WHERE source = $1 AND source_key = ANY($2)
		AND opened_at <= $3 AND (resolved_at IS NULL OR resolved_at >= $4)
		ORDER BY resolved_at IS NOT NULL, opened_at DESC LIMIT 1`,
		SourceCore, []string{coreEvent + alertKey, coreAlarm + alertKey, coreDown + alertKey}, sent.Add(CoreListWindow), sent).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

// Problem gives one problem, open or not, or ErrNotFound.
func (s *Service) Problem(ctx context.Context, id uuid.UUID) (Problem, error) {
	return s.problem(ctx, id)
}
