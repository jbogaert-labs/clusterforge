package monitor

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Alert actions decide where the alerts of problems go, like the actions
// of Zabbix. An action has conditions (severity, cluster, host, tags, a
// pattern on the problem name) and steps: each step sends to a set of
// notification channels (none = all) a number of minutes after the
// problem opened, and can repeat until someone acknowledges the problem.
// Escalation stops at the acknowledgement. When the problem is over, the
// channels that got a message hear so (on_recovery); on_ack tells them who
// acknowledged it.
//
// A problem no action matches sends nothing. Without any action at all the
// old behaviour holds (warning and up to every channel); the migration
// adds that behaviour as the action "Alle problemen".

// Action events.
const (
	EventActionSaved      = "monitor.action_saved"
	EventActionDeleted    = "monitor.action_deleted"
	EventProblemEscalated = "monitor.problem_escalated"
)

// Limits of an action.
const (
	maxActionSteps    = 10
	maxActionMinutes  = 7 * 24 * 60
	minRepeatMinutes  = 5
	actionsCacheFresh = 10 * time.Second
)

// Action is one alert action.
type Action struct {
	ID          uuid.UUID        `json:"id"`
	Name        string           `json:"name"`
	Enabled     bool             `json:"enabled"`
	Position    int              `json:"position"`
	Conditions  ActionConditions `json:"conditions"`
	Steps       []ActionStep     `json:"steps"`
	OnRecovery  bool             `json:"on_recovery"`
	OnAck       bool             `json:"on_ack"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
	OpenMatches int              `json:"open_matches"`
}

// ActionConditions select the problems of an action; all that are set
// must hold. Clusters and hosts match any of the list, tags all of them (a
// tag without value matches any value).
type ActionConditions struct {
	MinSeverity int         `json:"min_severity"`
	Clusters    []uuid.UUID `json:"clusters,omitempty"`
	Hosts       []uuid.UUID `json:"hosts,omitempty"`
	Tags        []Tag       `json:"tags,omitempty"`
	NameMatch   string      `json:"name_match,omitempty"`
}

// ActionStep sends to channels after a delay, and again every
// RepeatMinutes until the problem is acknowledged (0 = once).
type ActionStep struct {
	AfterMinutes  int      `json:"after_minutes"`
	RepeatMinutes int      `json:"repeat_minutes"`
	Channels      []string `json:"channels"`
}

// ActionInput is an action as an admin saves it.
type ActionInput struct {
	Name       string           `json:"name"`
	Enabled    *bool            `json:"enabled"`
	Position   int              `json:"position"`
	Conditions ActionConditions `json:"conditions"`
	Steps      []ActionStep     `json:"steps"`
	OnRecovery *bool            `json:"on_recovery"`
	OnAck      bool             `json:"on_ack"`
}

func (in *ActionInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 128 {
		return invalid("geef de actie een naam (hoogstens 128 tekens)")
	}
	c := &in.Conditions
	if c.MinSeverity < 0 || c.MinSeverity > 5 {
		return invalid("ernst moet tussen 0 en 5 liggen")
	}
	c.NameMatch = strings.TrimSpace(c.NameMatch)
	if c.NameMatch != "" {
		if _, err := regexp.Compile(c.NameMatch); err != nil {
			return invalid("patroon op de naam is geen geldige reguliere expressie: %v", err)
		}
	}
	if err := validTags(c.Tags); err != nil {
		return err
	}
	if len(in.Steps) == 0 {
		return invalid("een actie heeft minstens één stap")
	}
	if len(in.Steps) > maxActionSteps {
		return invalid("hoogstens %d stappen", maxActionSteps)
	}
	last := -1
	for i := range in.Steps {
		st := &in.Steps[i]
		if st.AfterMinutes < 0 || st.AfterMinutes > maxActionMinutes {
			return invalid("stap %d: minuten moeten tussen 0 en %d liggen", i+1, maxActionMinutes)
		}
		if st.AfterMinutes <= last {
			return invalid("stap %d: elke stap komt later dan de vorige", i+1)
		}
		last = st.AfterMinutes
		if st.RepeatMinutes != 0 && (st.RepeatMinutes < minRepeatMinutes || st.RepeatMinutes > maxActionMinutes) {
			return invalid("stap %d: herhalen kan om de %d tot %d minuten", i+1, minRepeatMinutes, maxActionMinutes)
		}
		st.Channels = dedupStrings(st.Channels)
		if st.Channels == nil {
			st.Channels = []string{}
		}
	}
	return nil
}

func dedupStrings(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

const actionSelect = `SELECT a.id, a.name, a.enabled, a.position, a.conditions, a.steps, a.on_recovery, a.on_ack, a.created_at, a.updated_at,
	(SELECT count(*) FROM mon_action_runs r JOIN mon_problems p ON p.id = r.problem_id WHERE r.action_id = a.id AND p.resolved_at IS NULL) +
		(SELECT count(*) FROM mon_group_runs r WHERE r.action_id = a.id)
	FROM mon_actions a`

func scanAction(row pgx.Row) (Action, error) {
	var a Action
	var cond, steps []byte
	err := row.Scan(&a.ID, &a.Name, &a.Enabled, &a.Position, &cond, &steps, &a.OnRecovery, &a.OnAck, &a.CreatedAt, &a.UpdatedAt, &a.OpenMatches)
	if err != nil {
		return a, err
	}
	unjs(cond, &a.Conditions)
	unjs(steps, &a.Steps)
	if a.Steps == nil {
		a.Steps = []ActionStep{}
	}
	return a, nil
}

// Actions lists the alert actions in their order.
func (s *Service) Actions(ctx context.Context) ([]Action, error) {
	rows, err := s.pool.Query(ctx, actionSelect+` ORDER BY a.position, a.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Action{}
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Service) action(ctx context.Context, id uuid.UUID) (Action, error) {
	a, err := scanAction(s.pool.QueryRow(ctx, actionSelect+` WHERE a.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, ErrNotFound
	}
	return a, err
}

// SaveAction adds an action, or changes the one with id.
func (s *Service) SaveAction(ctx context.Context, actor events.Actor, id *uuid.UUID, in ActionInput) (Action, error) {
	if err := in.normalize(); err != nil {
		return Action{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	recovery := in.OnRecovery == nil || *in.OnRecovery
	var aid uuid.UUID
	var err error
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_actions (name, enabled, position, conditions, steps, on_recovery, on_ack)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, in.Name, enabled, in.Position, js(in.Conditions), js(in.Steps), recovery, in.OnAck).Scan(&aid)
	} else {
		aid = *id
		ct, e := s.pool.Exec(ctx, `UPDATE mon_actions SET name = $2, enabled = $3, position = $4, conditions = $5, steps = $6,
			on_recovery = $7, on_ack = $8, updated_at = now() WHERE id = $1`, aid, in.Name, enabled, in.Position, js(in.Conditions), js(in.Steps), recovery, in.OnAck)
		err = e
		if e == nil && ct.RowsAffected() == 0 {
			return Action{}, ErrNotFound
		}
	}
	if err != nil {
		return Action{}, dbErr(err)
	}
	s.dropActionCache()
	s.audit(ctx, actor, "mon_action", aid, EventActionSaved, map[string]any{"name": in.Name, "enabled": enabled, "steps": len(in.Steps)})
	return s.action(ctx, aid)
}

// DeleteAction removes an action; problems it matched get nothing more
// from it.
func (s *Service) DeleteAction(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := s.action(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_actions WHERE id = $1`, id); err != nil {
		return err
	}
	s.dropActionCache()
	s.audit(ctx, actor, "mon_action", id, EventActionDeleted, map[string]any{"name": old.Name})
	return nil
}

// --- routing -----------------------------------------------------------------------

// actionCache keeps the actions for a few seconds: problems open in bursts.
type actionCache struct {
	mu      sync.Mutex
	at      time.Time
	any     bool // there is at least one action, also a disabled one
	enabled []compiledAction
}

type compiledAction struct {
	Action
	re *regexp.Regexp
}

func (s *Service) dropActionCache() {
	s.acts.mu.Lock()
	s.acts.at = time.Time{}
	s.acts.mu.Unlock()
}

// activeActions gives the enabled actions; defined is false when there are
// no actions at all (the old behaviour then holds).
func (s *Service) activeActions(ctx context.Context) (list []compiledAction, defined bool, err error) {
	s.acts.mu.Lock()
	defer s.acts.mu.Unlock()
	if !s.acts.at.IsZero() && time.Since(s.acts.at) < actionsCacheFresh {
		return s.acts.enabled, s.acts.any, nil
	}
	all, err := s.Actions(ctx)
	if err != nil {
		return nil, false, err
	}
	var on []compiledAction
	for _, a := range all {
		if !a.Enabled {
			continue
		}
		c := compiledAction{Action: a}
		if a.Conditions.NameMatch != "" {
			c.re, _ = regexp.Compile(a.Conditions.NameMatch)
		}
		on = append(on, c)
	}
	s.acts.enabled, s.acts.any, s.acts.at = on, len(all) > 0, time.Now()
	return on, len(all) > 0, nil
}

// alertSubject is what an action looks at.
type alertSubject struct {
	host      *uuid.UUID
	clusterID *uuid.UUID
	tags      []Tag
	name      string
	severity  int
}

func (a compiledAction) matches(sub alertSubject) bool {
	c := a.Conditions
	if sub.severity < c.MinSeverity {
		return false
	}
	if len(c.Clusters) > 0 && (sub.clusterID == nil || !slices.Contains(c.Clusters, *sub.clusterID)) {
		return false
	}
	if len(c.Hosts) > 0 && (sub.host == nil || !slices.Contains(c.Hosts, *sub.host)) {
		return false
	}
	for _, want := range c.Tags {
		ok := false
		for _, t := range sub.tags {
			if t.Tag == want.Tag && (want.Value == "" || t.Value == want.Value) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if a.re != nil && !a.re.MatchString(sub.name) {
		return false
	}
	return true
}

// route says where an alert goes: notify false sends nothing, all sends to
// every channel, otherwise to channels.
type route struct {
	notify   bool
	all      bool
	channels []string
}

func (r *route) add(chans []string) {
	r.notify = true
	if len(chans) == 0 {
		r.all = true
		return
	}
	for _, c := range chans {
		if !slices.Contains(r.channels, c) {
			r.channels = append(r.channels, c)
		}
	}
}

// apply puts the route in an event payload.
func (r route) apply(payload map[string]any) {
	payload["notify"] = r.notify
	if r.notify && !r.all {
		payload["channels"] = r.channels
	}
}

// routeOpened matches a new problem against the actions, records where it
// is in each and gives where the first alert goes.
func (s *Service) routeOpened(ctx context.Context, db store.DBTX, id uuid.UUID, sub alertSubject) route {
	acts, defined, err := s.activeActions(ctx)
	if err != nil {
		s.log.Warn("monitoring: reading actions failed", "err", err)
		return route{notify: true, all: true}
	}
	if !defined {
		return route{notify: true, all: true}
	}
	var r route
	for _, a := range acts {
		if !a.matches(sub) {
			continue
		}
		step, all, chans := -1, false, []string{}
		var sent *time.Time
		if len(a.Steps) > 0 && a.Steps[0].AfterMinutes == 0 {
			r.add(a.Steps[0].Channels)
			step, all, chans = 0, len(a.Steps[0].Channels) == 0, a.Steps[0].Channels
			now := time.Now().UTC()
			sent = &now
		}
		if _, err := db.Exec(ctx, `INSERT INTO mon_action_runs (problem_id, action_id, step, last_sent, sent_channels, sent_all, started_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`, id, a.ID, step, sent, chans, all, s.roundTime()); err != nil {
			s.log.Warn("monitoring: tracking an action failed", "err", err)
		}
	}
	return r
}

// routeFollowUp gives where the message about the end (or the
// acknowledgement) of a problem goes: the channels that heard about it,
// from the actions that want it.
func (s *Service) routeFollowUp(ctx context.Context, db store.DBTX, id uuid.UUID, ack bool) route {
	_, defined, err := s.activeActions(ctx)
	if err != nil || !defined {
		return route{notify: !ack, all: true}
	}
	col := "a.on_recovery"
	if ack {
		col = "a.on_ack"
	}
	return s.heardBy(ctx, db, `SELECT r.sent_all, r.sent_channels FROM mon_action_runs r JOIN mon_actions a ON a.id = r.action_id
		WHERE r.problem_id = $1 AND r.step >= 0 AND a.enabled AND `+col, id)
}

// heardBy adds up the channels of the action runs in query.
func (s *Service) heardBy(ctx context.Context, db store.DBTX, query string, id uuid.UUID) route {
	rows, err := db.Query(ctx, query, id)
	if err != nil {
		s.log.Warn("monitoring: reading actions failed", "err", err)
		return route{}
	}
	defer rows.Close()
	var r route
	for rows.Next() {
		var all bool
		var chans []string
		if err := rows.Scan(&all, &chans); err != nil {
			return route{}
		}
		switch {
		case all:
			r.add(nil)
		case len(chans) > 0:
			r.add(chans)
		}
		// No channel at all: the first alert did not come from this action
		// (the source of an external problem sent it), so nobody heard.
	}
	return r
}

// groupRun is where a group alert starts in one action.
type groupRun struct {
	action   uuid.UUID
	step     int
	all      bool
	channels []string
}

// routeGroup routes a group alert (one alert for many hosts). An action
// counts when it matches one of the problems of the group. Its runs are
// kept with the group, so a first step after some minutes, the next steps
// and the reminders follow for the group as for a single problem, whichever
// host recovers first.
func (s *Service) routeGroup(ctx context.Context, subjects []alertSubject) (route, []groupRun) {
	acts, defined, err := s.activeActions(ctx)
	if err != nil || !defined {
		return route{notify: true, all: true}, nil
	}
	var r route
	var runs []groupRun
	for _, a := range acts {
		if !slices.ContainsFunc(subjects, a.matches) || len(a.Steps) == 0 {
			continue
		}
		run := groupRun{action: a.ID, step: -1, channels: []string{}}
		if a.Steps[0].AfterMinutes == 0 {
			r.add(a.Steps[0].Channels)
			run.step, run.all = 0, len(a.Steps[0].Channels) == 0
			run.channels = append(run.channels, a.Steps[0].Channels...)
		}
		runs = append(runs, run)
	}
	return r, runs
}

// routeGroupEnd gives where the message about the end of a group goes: every
// channel that heard about it in any step, from the actions that want it.
func (s *Service) routeGroupEnd(ctx context.Context, g groupState) route {
	_, defined, err := s.activeActions(ctx)
	if err != nil || !defined {
		return route{notify: true, all: true}
	}
	return s.heardBy(ctx, s.pool, `SELECT r.sent_all, r.sent_channels FROM mon_group_runs r JOIN mon_actions a ON a.id = r.action_id
		WHERE r.trigger_id = $1 AND r.step >= 0 AND a.enabled AND a.on_recovery`, g.trigger)
}

// --- escalation --------------------------------------------------------------------

// escalate sends the steps that are due and the reminders, for problems
// nobody acknowledged yet. Not for a problem that hangs below the outage it
// follows from (cause.go): that outage has the reminders.
func (s *Service) escalate(ctx context.Context, now time.Time) error {
	acts, defined, err := s.activeActions(ctx)
	if err != nil || !defined {
		return err
	}
	byID := map[uuid.UUID]compiledAction{}
	for _, a := range acts {
		byID[a.ID] = a
	}
	type due struct {
		problem, action uuid.UUID
		// group is set for a group alert; problem is then empty.
		group           *groupState
		step            int
		reminder        bool
		opened, alerted time.Time
		name, host, val string
		severity        int
		hostID, cluster *uuid.UUID
		// source and key of a problem from outside the engine.
		source, key string
	}
	var list []due
	// add keeps d when its next step or a reminder is due. The steps count
	// from the first alert, which for a problem that was suppressed first
	// is later than its opening.
	add := func(d due, step int, last *time.Time) {
		a, ok := byID[d.action]
		if !ok {
			return
		}
		switch {
		case step+1 < len(a.Steps) && now.Sub(d.alerted) >= time.Duration(a.Steps[step+1].AfterMinutes)*time.Minute:
			d.step = step + 1
		case step >= 0 && step < len(a.Steps) && a.Steps[step].RepeatMinutes > 0 && last != nil &&
			now.Sub(*last) >= time.Duration(a.Steps[step].RepeatMinutes)*time.Minute:
			d.step, d.reminder = step, true
		default:
			return
		}
		list = append(list, d)
	}
	rows, err := s.pool.Query(ctx, `SELECT r.problem_id, r.action_id, r.step, r.last_sent, coalesce(r.started_at, p.opened_at), p.opened_at, p.name, p.severity, p.last_value,
		p.host_id, coalesce(h.name, c.name, $1), p.cluster_id, p.source, p.source_key
		FROM mon_action_runs r JOIN mon_problems p ON p.id = r.problem_id
		LEFT JOIN mon_hosts h ON h.id = p.host_id LEFT JOIN clusters c ON c.id = p.cluster_id
		WHERE p.resolved_at IS NULL AND p.acknowledged_at IS NULL AND p.suppressed = '' AND p.cause_id IS NULL
			AND (p.snoozed_until IS NULL OR p.snoozed_until <= $2)`, ownName, now)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d due
		var step int
		var last *time.Time
		if err := rows.Scan(&d.problem, &d.action, &step, &last, &d.alerted, &d.opened, &d.name, &d.severity, &d.val, &d.hostID, &d.host, &d.cluster, &d.source, &d.key); err != nil {
			rows.Close()
			return err
		}
		add(d, step, last)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// A group goes on as long as one of its problems is open and nobody
	// acknowledged that one.
	rows, err = s.pool.Query(ctx, `SELECT `+groupCols+`, r.action_id, r.step, r.last_sent, r.started_at, o.n, o.host
		FROM mon_group_runs r JOIN mon_groups g ON g.trigger_id = r.trigger_id
		CROSS JOIN LATERAL (SELECT count(*) AS n, coalesce(min(coalesce(h.name, c.name)), '') AS host FROM mon_problems p
			LEFT JOIN mon_hosts h ON h.id = p.host_id LEFT JOIN clusters c ON c.id = p.cluster_id
			WHERE p.trigger_id = g.trigger_id AND p.resolved_at IS NULL AND p.acknowledged_at IS NULL AND p.suppressed LIKE $1 AND p.cause_id IS NULL) o
		WHERE o.n > 0`, groupedPrefix+"%")
	if err != nil {
		return err
	}
	for rows.Next() {
		var d due
		var step, n int
		var last *time.Time
		g, err := scanGroup(rows, &d.action, &step, &last, &d.alerted, &n, &d.host)
		if err != nil {
			rows.Close()
			return err
		}
		d.group, d.opened, d.name, d.severity, d.cluster = &g, g.opened, g.name, g.severity, g.cluster
		if n > 1 {
			d.host = fmt.Sprintf("%d hosts", n)
		}
		add(d, step, last)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range list {
		st := byID[d.action].Steps[d.step]
		var r route
		r.add(st.Channels)
		payload := map[string]any{"name": d.name, "severity": d.severity, "host": d.host,
			"step": d.step + 1, "minutes": int(now.Sub(d.opened).Minutes()), "reminder": d.reminder, "action": byID[d.action].Name}
		r.apply(payload)
		e := events.Event{Actor: events.System(), ClusterID: d.cluster, Action: EventProblemEscalated, Payload: payload}
		table, id := `mon_action_runs SET step = $3, last_sent = $4,
			sent_channels = ARRAY(SELECT DISTINCT unnest(sent_channels || $5::text[])), sent_all = sent_all OR $6 WHERE problem_id`, d.problem
		if d.group != nil {
			table, id = strings.NewReplacer("mon_action_runs", "mon_group_runs", "problem_id", "trigger_id").Replace(table), d.group.trigger
			// The key of the group, so the message belongs to its alert.
			payload["group"] = d.group.key
			e.SubjectType, e.SubjectID = "mon_group", d.group.key
		} else {
			payload["problem_id"] = d.problem.String()
			e.SubjectType, e.SubjectID = "mon_problem", d.problem.String()
			joinAlert(payload, d.source, d.key)
		}
		if d.hostID != nil {
			payload["host_id"] = d.hostID.String()
		}
		if d.val != "" {
			payload["value"] = d.val
		}
		// The step and its message together: a step that is kept without a
		// message would never be sent.
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE `+table+` = $1 AND action_id = $2`, id, d.action, d.step, now, st.Channels, r.all); err != nil || s.ev == nil {
				return err
			}
			return s.ev.Write(ctx, store.New(tx), e)
		}); err != nil {
			return err
		}
	}
	return nil
}

// ActionTest says which actions a problem with these properties would
// match, and where its first alert would go; for the action page.
type ActionTest struct {
	Actions  []string `json:"actions"`
	All      bool     `json:"all"`
	Channels []string `json:"channels"`
}

// TestActions matches an open problem against the actions without
// sending anything.
func (s *Service) TestActions(ctx context.Context, problemID uuid.UUID) (ActionTest, error) {
	p, err := s.problem(ctx, problemID)
	if err != nil {
		return ActionTest{}, err
	}
	acts, defined, err := s.activeActions(ctx)
	if err != nil {
		return ActionTest{}, err
	}
	out := ActionTest{Actions: []string{}, Channels: []string{}}
	if !defined {
		out.All = true
		return out, nil
	}
	sub := alertSubject{host: p.HostID, clusterID: p.ClusterID, tags: p.Tags, name: p.Name, severity: p.Severity}
	var r route
	for _, a := range acts {
		if a.matches(sub) {
			out.Actions = append(out.Actions, a.Name)
			if len(a.Steps) > 0 && a.Steps[0].AfterMinutes == 0 {
				r.add(a.Steps[0].Channels)
			}
		}
	}
	out.All = r.all
	if r.channels != nil {
		out.Channels = r.channels
	}
	return out, nil
}
