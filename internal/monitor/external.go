package monitor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Problems from outside the engine. A problem normally belongs to a trigger:
// the engine opens it when the trigger fires and ends it when it recovers.
// An external problem has a source instead: the alerts of ClusterForge
// itself (core.go), or an outage that other problems follow from (cause.go).
// The source opens it, and ends it when it is over; the evaluation of the
// triggers never touches it. In the list it is a problem like any other: it
// can be acknowledged, it counts in the SLA of a service through the tags
// of its host or cluster (the problem of an outage does not: what follows
// from it counts), and the steps of the alert actions that come after the
// first alert apply to it (escalation and reminders until someone
// acknowledges it).
//
// Who alerts depends on the source. ClusterForge itself sends the first
// alert of its own problems and the message that they are over, so nothing
// is sent twice; a maintenance window of the monitoring covers such a
// problem like any other: listed, no reminders, and outside the SLA. For an
// outage nothing else alerts, so the monitoring does (External.Alert).

// External is a problem that something outside the engine opens and ends.
type External struct {
	// Source and Key identify the problem: one is open per pair.
	Source, Key string
	// Name is what the list shows, in the words of the alert.
	Name string
	// Detail is the text of the alert, shown as the last value.
	Detail   string
	Severity int
	// Node or Cluster is what it is about; with neither it is about
	// ClusterForge itself.
	Node, Cluster *uuid.UUID
	// NoEnd: an alarm. Its source says that something happened and never
	// that it is over: it stays until a person closes it or it closes by
	// itself, and that time is not downtime in the SLA.
	NoEnd bool
	// Quiet is why the source sent no alert (muted, turned off). Such a
	// problem is only listed. Empty: the source alerted, and the later
	// steps of the alert actions follow.
	Quiet string
	// Alert: nothing else alerts about this problem, so the monitoring
	// does, through the alert actions as for a problem of a trigger: when
	// it opens, when it gets more severe, and when what kept it quiet is
	// over.
	Alert bool
}

// stored gives e as the list keeps it: the texts cut to their longest and
// the severity within its range.
func (e External) stored() External {
	e.Name = clipRunes(strings.TrimSpace(e.Name), maxExternalName)
	e.Detail = clipRunes(strings.TrimSpace(e.Detail), maxExternalDetail)
	e.Severity = min(max(e.Severity, 0), 5)
	return e
}

// ownName stands in the alerts for the host of a problem that is about
// ClusterForge itself.
const ownName = "ClusterForge"

// The longest name and detail of an external problem.
const (
	maxExternalName   = 300
	maxExternalDetail = 600
)

// OpenExternal opens the problem of e, or brings the open one up to date
// when its alert came again (a new text, a higher severity). It says
// whether a problem was opened.
func (s *Service) OpenExternal(ctx context.Context, e External) (uuid.UUID, bool, error) {
	e = e.stored()
	if e.Source == "" || e.Key == "" || e.Name == "" {
		return uuid.Nil, false, fmt.Errorf("monitoring: an external problem needs a source, a key and a name")
	}
	h, err := s.externalSubject(ctx, e.Node, e.Cluster)
	if err != nil {
		return uuid.Nil, false, err
	}
	var host *uuid.UUID
	if !h.isCluster && h.id != uuid.Nil {
		host = &h.id
	}
	sub := alertSubject{host: host, clusterID: h.clusterID, tags: h.allTags(), name: e.Name, severity: e.Severity}
	var id uuid.UUID
	opened := false
	at := s.roundTime()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO mon_problems (host_id, cluster_id, name, severity, suppressed, source_quiet, last_value, value_changed_at, source, source_key, no_end)
			VALUES ($1, $2, $3, $4, $5, $5, $6, $10, $7, $8, $9)
			ON CONFLICT (source, source_key) WHERE resolved_at IS NULL AND source <> '' DO NOTHING RETURNING id`,
			host, h.clusterID, e.Name, e.Severity, e.Quiet, e.Detail, e.Source, e.Key, e.NoEnd, at).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			// It is open already and its alert came again. One that got
			// worse can match an action that it did not match before, and
			// one that only now alerts starts with the actions from here.
			// Maintenance keeps it quiet for as long as it lasts.
			// A source that alerts by itself says in Quiet all there is to
			// say; for the others a maintenance window of the monitoring
			// (externalContext) stays on top of it.
			var was int16
			var quiet string
			if err := tx.QueryRow(ctx, `UPDATE mon_problems p SET name = $3, severity = $4, last_value = $5, value_changed_at = $6, source_quiet = $7,
					suppressed = CASE WHEN p.suppressed LIKE $8 AND NOT $9 THEN p.suppressed ELSE $7 END
				FROM (SELECT id, severity, source_quiet FROM mon_problems WHERE source = $1 AND source_key = $2 AND resolved_at IS NULL FOR UPDATE) old
				WHERE p.id = old.id RETURNING p.id, old.severity, old.source_quiet`,
				e.Source, e.Key, e.Name, e.Severity, e.Detail, at, e.Quiet, suppressMaint+"%", e.Alert).Scan(&id, &was, &quiet); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				return err
			}
			if e.Alert {
				// It alerts again when it got worse, and when what kept it
				// quiet is over and it is still there.
				why := ""
				switch {
				case !notifies(e.Severity, e.Quiet):
					return nil
				case quiet != "":
					why = "nog steeds na " + strings.TrimSpace(quiet[strings.Index(quiet, ":")+1:])
				case e.Severity > int(was):
					why = "het werd ernstiger"
				default:
					return nil
				}
				return s.externalEvent(ctx, tx, EventProblemOpened, id, e.Source, e.Key, h, e.Name, e.Severity, e.Detail, "", why, "", s.routeOpened(ctx, tx, id, sub))
			}
			if e.Quiet == "" && (quiet != "" || e.Severity > int(was)) {
				s.trackExternal(ctx, tx, id, sub, at)
			}
			return nil
		}
		if err != nil {
			return err
		}
		opened = true
		var r route
		switch {
		case e.Alert && notifies(e.Severity, e.Quiet):
			r = s.routeOpened(ctx, tx, id, sub)
		case e.Alert:
			// Listed only: too light to alert, or quiet for now.
		case e.Quiet == "":
			s.trackExternal(ctx, tx, id, sub, at)
		}
		return s.externalEvent(ctx, tx, EventProblemOpened, id, e.Source, e.Key, h, e.Name, e.Severity, e.Detail, e.Quiet, "", "", r)
	})
	return id, opened, err
}

// ResolveExternal ends the open problem of source and key, if there is one.
// why goes in the event; closed is set when it did not end because its
// source said so (closed by itself, the plugin turned off). tell: the
// source sends no message that it is over, so the channels that heard of
// the problem through an alert action hear it from the monitoring.
func (s *Service) ResolveExternal(ctx context.Context, source, key, why, closed string, tell bool) (bool, error) {
	// The source says that it is over, to everyone it alerted. Only when it
	// stays silent, whoever got a reminder or an escalation through an
	// alert action hears it from here: never both.
	var follow func(context.Context, pgx.Tx, uuid.UUID, int) route
	if tell {
		follow = func(ctx context.Context, tx pgx.Tx, id uuid.UUID, _ int) route {
			return s.externalFollowUp(ctx, tx, id)
		}
	}
	return s.resolveExternal(ctx, source, key, why, closed, "", follow)
}

// resolveExternal ends the open problem of source and key. follow gives who
// hears that it is over, from its id and severity; nil: nobody. A problem
// that was quiet when it ended tells nobody either. note is a sentence of
// the source about how it ended, for the message that it is over.
func (s *Service) resolveExternal(ctx context.Context, source, key, why, closed, note string, follow func(context.Context, pgx.Tx, uuid.UUID, int) route) (bool, error) {
	done := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		var name, supp string
		var sev int16
		var node, cluster *uuid.UUID
		err := tx.QueryRow(ctx, `UPDATE mon_problems p SET resolved_at = now(), closed_reason = $3
			WHERE p.source = $1 AND p.source_key = $2 AND p.resolved_at IS NULL
			RETURNING p.id, p.name, p.severity, p.suppressed, (SELECT h.node_id FROM mon_hosts h WHERE h.id = p.host_id), p.cluster_id`,
			source, key, closed).Scan(&id, &name, &sev, &supp, &node, &cluster)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		done = true
		h, err := s.externalSubject(ctx, node, cluster)
		if err != nil {
			return err
		}
		var r route
		if follow != nil && supp == "" {
			r = follow(ctx, tx, id, int(sev))
		}
		return s.externalEvent(ctx, tx, EventProblemResolved, id, source, key, h, name, int(sev), "", supp, why, note, r)
	})
	return done, err
}

// ExternalOpen is an open external problem.
type ExternalOpen struct {
	ID  uuid.UUID
	Key string
	// Name, Detail and Severity as the list has them now; Quiet is why
	// its source sent no alert, whatever maintenance says meanwhile.
	Name, Detail string
	Severity     int
	Quiet        string
	NoEnd        bool
	// Changed is when its alert last came.
	Changed time.Time
}

// Same says whether the list already shows what e says: the same words,
// the same severity, and alerting or quiet for the same reason.
func (p ExternalOpen) Same(e External) bool {
	e = e.stored()
	return p.Name == e.Name && p.Detail == e.Detail && p.Severity == e.Severity && p.Quiet == e.Quiet
}

// ExternalProblems gives the open problems of a source.
func (s *Service) ExternalProblems(ctx context.Context, source string) ([]ExternalOpen, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, source_key, name, last_value, severity, source_quiet, no_end, value_changed_at FROM mon_problems
		WHERE source = $1 AND resolved_at IS NULL ORDER BY source_key`, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExternalOpen
	for rows.Next() {
		var p ExternalOpen
		var sev int16
		if err := rows.Scan(&p.ID, &p.Key, &p.Name, &p.Detail, &sev, &p.Quiet, &p.NoEnd, &p.Changed); err != nil {
			return nil, err
		}
		p.Severity = int(sev)
		out = append(out, p)
	}
	return out, rows.Err()
}

// externalContext applies the maintenance of the monitoring to the open
// problems of a source: a window that covers the host or the cluster, or a
// node that is in maintenance or being drained. Such a problem is planned:
// it stays in the list, the reminders wait and it is outside the SLA.
// When the maintenance is over and the problem is still there, it is back
// to what its source said, and the reminders go on.
func (s *Service) externalContext(ctx context.Context, source string, now time.Time) error {
	maint, err := s.activeMaintenances(ctx, now)
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.suppressed, p.source_quiet, p.host_id, p.cluster_id, coalesce(h.tags, '[]'),
		coalesce(n.role::text, ''), coalesce(n.lifecycle::text, ''), coalesce(c.name, ''), coalesce(c.environment::text, '')
		FROM mon_problems p LEFT JOIN mon_hosts h ON h.id = p.host_id LEFT JOIN nodes n ON n.id = h.node_id
		LEFT JOIN clusters c ON c.id = p.cluster_id
		WHERE p.source = $1 AND p.resolved_at IS NULL`, source)
	if err != nil {
		return err
	}
	type change struct {
		id   uuid.UUID
		want string
	}
	var list []change
	for rows.Next() {
		var id uuid.UUID
		var supp, quiet string
		var host *uuid.UUID
		var tags []byte
		h := &engHost{}
		if err := rows.Scan(&id, &supp, &quiet, &host, &h.clusterID, &tags, &h.role, &h.lifecycle, &h.clusterName, &h.env); err != nil {
			rows.Close()
			return err
		}
		want := quiet
		switch {
		case host != nil:
			h.id = *host
			unjs(tags, &h.tags)
		case h.clusterID != nil:
			h.id, h.isCluster = *h.clusterID, true
		default:
			// About ClusterForge itself: no window covers that.
			h = nil
		}
		if h != nil {
			if why := maintenanceReason(maint, h); why != "" {
				want = why
			}
		}
		if want != supp {
			list = append(list, change{id, want})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range list {
		if _, err := s.pool.Exec(ctx, `UPDATE mon_problems SET suppressed = $2 WHERE id = $1 AND resolved_at IS NULL`, c.id, c.want); err != nil {
			return err
		}
	}
	return nil
}

// externalSubject gives what an external problem is about as the engine
// knows it: the host of the node, else the stand-in of the cluster, else
// nothing (ClusterForge itself).
func (s *Service) externalSubject(ctx context.Context, node, cluster *uuid.UUID) (*engHost, error) {
	if node != nil {
		h := &engHost{nodeID: node}
		var tags []byte
		err := s.pool.QueryRow(ctx, `SELECT h.id, h.name, h.tags, n.cluster_id, coalesce(n.role::text, ''), coalesce(c.name, ''), coalesce(c.environment::text, '')
			FROM mon_hosts h JOIN nodes n ON n.id = h.node_id LEFT JOIN clusters c ON c.id = n.cluster_id
			WHERE h.node_id = $1`, *node).Scan(&h.id, &h.name, &tags, &h.clusterID, &h.role, &h.clusterName, &h.env)
		if err == nil {
			unjs(tags, &h.tags)
			return h, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		// The monitoring does not know this node (yet): its cluster then.
		if cluster == nil {
			var c *uuid.UUID
			if err := s.pool.QueryRow(ctx, `SELECT cluster_id FROM nodes WHERE id = $1`, *node).Scan(&c); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			cluster = c
		}
	}
	if cluster != nil {
		h := &engHost{id: *cluster, isCluster: true, mode: "cf"}
		h.clusterID = &h.id
		err := s.pool.QueryRow(ctx, `SELECT name, coalesce(environment::text, '') FROM clusters WHERE id = $1`, *cluster).Scan(&h.name, &h.env)
		if err == nil {
			h.clusterName = h.name
			return h, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	return &engHost{name: ownName}, nil
}

// trackExternal records where an external problem is in the actions that
// match it. Its source sent the first alert, so a first step without delay
// counts as taken; the steps after it and the reminders go out as for any
// problem, until someone acknowledges it.
func (s *Service) trackExternal(ctx context.Context, db store.DBTX, id uuid.UUID, sub alertSubject, now time.Time) {
	acts, defined, err := s.activeActions(ctx)
	if err != nil {
		s.log.Warn("monitoring: reading actions failed", "err", err)
		return
	}
	if !defined {
		return
	}
	for _, a := range acts {
		if !a.matches(sub) || len(a.Steps) == 0 {
			continue
		}
		step := -1
		var sent *time.Time
		if a.Steps[0].AfterMinutes == 0 {
			step, sent = 0, &now
		}
		if _, err := db.Exec(ctx, `INSERT INTO mon_action_runs (problem_id, action_id, step, last_sent, sent_channels, sent_all, started_at)
			VALUES ($1, $2, $3, $4, '{}', false, $5) ON CONFLICT DO NOTHING`, id, a.ID, step, sent, now); err != nil {
			s.log.Warn("monitoring: tracking an action failed", "err", err)
		}
	}
}

// externalFollowUp gives the channels that heard of an external problem
// through a step of an alert action; they hear that it is over.
func (s *Service) externalFollowUp(ctx context.Context, db store.DBTX, id uuid.UUID) route {
	if _, defined, err := s.activeActions(ctx); err != nil || !defined {
		return route{}
	}
	return s.heardBy(ctx, db, `SELECT r.sent_all, r.sent_channels FROM mon_action_runs r JOIN mon_actions a ON a.id = r.action_id
		WHERE r.problem_id = $1 AND r.step >= 0 AND a.enabled AND a.on_recovery`, id)
}

// externalEvent writes the event of a change to an external problem in the
// transaction of that change.
func (s *Service) externalEvent(ctx context.Context, tx pgx.Tx, action string, id uuid.UUID, source, key string, h *engHost, name string, severity int, detail, quiet, why, note string, r route) error {
	if s.ev == nil {
		return nil
	}
	payload := map[string]any{"problem_id": id.String(), "name": name, "severity": severity, "host": h.name, "source": source}
	joinAlert(payload, source, key)
	if h.id != uuid.Nil {
		payload["host_id"] = h.id.String()
	}
	r.apply(payload)
	if h.isCluster {
		payload["cluster"] = true
	}
	if tags := h.allTags(); len(tags) > 0 {
		payload["tags"] = tags
	}
	if detail != "" {
		payload["value"] = detail
	}
	if quiet != "" {
		payload["suppressed"] = quiet
	}
	if why != "" {
		payload["reason"] = why
	}
	if note != "" {
		payload["note"] = note
	}
	return s.ev.Write(ctx, store.New(tx), events.Event{Actor: events.System(), SubjectType: "mon_problem", SubjectID: id.String(),
		ClusterID: h.clusterID, Action: action, Payload: payload})
}

// clipRunes cuts a text to at most n characters, marking that it was cut.
func clipRunes(v string, n int) string {
	r := []rune(v)
	if len(r) <= n {
		return v
	}
	return string(r[:n-1]) + "…"
}
