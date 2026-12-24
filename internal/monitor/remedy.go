package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Remediation from a trigger (step 14 of the monitoring plan). A trigger
// can run one of the saved commands (Commands) on the node of its problem:
// after a click on the problem, or by itself. Every run is a ClusterForge
// task with guardrails:
//
//   - a snapshot of the Proxmox guest first (on by default);
//   - never on two members of a cluster at once: the task holds the slot
//     of the cluster, no second remedy starts while one runs there, and an
//     automatic one waits RemedySettle after the last one in the cluster;
//   - automatic runs never on prod (there every remedy asks for a click,
//     as with self-healing), never while the problem is suppressed (a task,
//     maintenance), only after the problem is open RemedyWait, once per
//     problem and at most RemedyPerDay per host;
//   - automatic runs never for a trigger that reads a trapper or syslog
//     item, or an item that is made from one: those values arrive without
//     a login;
//   - after RemedyMaxFailures failures in a row the automatic runs stop
//     until an admin resumes them.

const (
	RemedyJobKind     = "monitor.remedy"
	RemedyWait        = 2 * time.Minute
	RemedySettle      = 10 * time.Minute
	RemedyPerDay      = 3
	RemedyMaxFailures = 3
)

// Remedy events.
const (
	EventRemedySaved   = "monitor.remedy_saved"
	EventRemedyDeleted = "monitor.remedy_deleted"
	EventRemedyResumed = "monitor.remedy_resumed"
	EventRemedyRan     = "monitor.remedy_ran"
	EventRemedySkipped = "monitor.remedy_skipped"
)

// SnapshotFunc takes a snapshot of the Proxmox guest behind a node; taken
// is false when the node is no guest ClusterForge knows.
type SnapshotFunc func(ctx context.Context, log noderun.Log, node, job uuid.UUID) (name string, taken bool, err error)

// SetRemedies gives the task runner, the agent bus and the snapshot hook,
// and registers the task kind. Without it remedies cannot run.
func (s *Service) SetRemedies(r *jobs.Runner, bus noderun.Bus, snap SnapshotFunc) {
	s.jobs, s.snap = r, snap
	if bus != nil {
		s.nodeRun = &noderun.Runner{Bus: bus}
	}
	if r != nil {
		r.Register(RemedyJobKind, s.remedyJob)
	}
}

// Remedy links a trigger (by name, in a template or on a host) to a saved
// command.
type Remedy struct {
	ID          uuid.UUID  `json:"id"`
	TemplateID  *uuid.UUID `json:"template_id"`
	HostID      *uuid.UUID `json:"host_id"`
	Owner       string     `json:"owner"`
	TriggerName string     `json:"trigger_name"`
	CommandID   uuid.UUID  `json:"command_id"`
	CommandName string     `json:"command_name"`
	Mode        string     `json:"mode"`
	Snapshot    bool       `json:"snapshot"`
	// Button: the remedy may be started with a button in the notification
	// of its problem (plugin meldknoppen). That works without signing in,
	// so an administrator turns it on per remedy.
	Button       bool       `json:"button"`
	Failures     int        `json:"failures"`
	PausedAt     *time.Time `json:"paused_at"`
	PausedReason string     `json:"paused_reason"`
	Runs         int        `json:"runs"`
	LastRunAt    *time.Time `json:"last_run_at"`
	LastStatus   string     `json:"last_status"`
}

// RemedyInput is a remedy as an admin saves it.
type RemedyInput struct {
	TemplateID  *uuid.UUID `json:"template_id"`
	HostID      *uuid.UUID `json:"host_id"`
	TriggerName string     `json:"trigger_name"`
	CommandID   uuid.UUID  `json:"command_id"`
	Mode        string     `json:"mode"`
	Snapshot    *bool      `json:"snapshot"`
	Button      *bool      `json:"button"`
}

// RemedyRun is one run, also one a guardrail stopped.
type RemedyRun struct {
	ID          uuid.UUID  `json:"id"`
	RemedyID    *uuid.UUID `json:"remedy_id"`
	ProblemID   *uuid.UUID `json:"problem_id"`
	ProblemName string     `json:"problem_name"`
	HostName    string     `json:"host_name"`
	JobID       *uuid.UUID `json:"job_id"`
	Command     string     `json:"command"`
	Auto        bool       `json:"auto"`
	Status      string     `json:"status"`
	Reason      string     `json:"reason"`
	Snapshot    string     `json:"snapshot"`
	// Via says where the run was started when nobody was signed in: the
	// button of a notification, with its channel. Empty otherwise.
	Via        string     `json:"via"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

const remedySelect = `SELECT r.id, r.template_id, r.host_id, coalesce(t.name, h.name, ''), r.trigger_name, r.command_id, c.name,
	r.mode, r.snapshot, r.button, r.failures, r.paused_at, r.paused_reason,
	(SELECT count(*) FROM mon_remedy_runs x WHERE x.remedy_id = r.id AND x.status <> 'skipped'),
	(SELECT max(x.created_at) FROM mon_remedy_runs x WHERE x.remedy_id = r.id),
	coalesce((SELECT x.status FROM mon_remedy_runs x WHERE x.remedy_id = r.id ORDER BY x.created_at DESC LIMIT 1), '')
	FROM mon_remedies r
	JOIN commands c ON c.id = r.command_id
	LEFT JOIN mon_templates t ON t.id = r.template_id
	LEFT JOIN mon_hosts h ON h.id = r.host_id`

func scanRemedy(row pgx.Row) (Remedy, error) {
	var r Remedy
	err := row.Scan(&r.ID, &r.TemplateID, &r.HostID, &r.Owner, &r.TriggerName, &r.CommandID, &r.CommandName,
		&r.Mode, &r.Snapshot, &r.Button, &r.Failures, &r.PausedAt, &r.PausedReason, &r.Runs, &r.LastRunAt, &r.LastStatus)
	return r, err
}

// Remedies lists the remedies by owner and trigger.
func (s *Service) Remedies(ctx context.Context) ([]Remedy, error) {
	rows, err := s.pool.Query(ctx, remedySelect+` ORDER BY 4, r.trigger_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Remedy{}
	for rows.Next() {
		r, err := scanRemedy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) remedy(ctx context.Context, id uuid.UUID) (Remedy, error) {
	r, err := scanRemedy(s.pool.QueryRow(ctx, remedySelect+` WHERE r.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Remedy{}, ErrNotFound
	}
	return r, err
}

// SaveRemedy adds a remedy, or changes the one with id. A trigger has at
// most one remedy.
func (s *Service) SaveRemedy(ctx context.Context, actor events.Actor, id *uuid.UUID, in RemedyInput) (Remedy, error) {
	in.TriggerName = strings.TrimSpace(in.TriggerName)
	if in.Mode == "" {
		in.Mode = "confirm"
	}
	if in.Mode != "confirm" && in.Mode != "auto" {
		return Remedy{}, invalid("onbekende stand %q (confirm, auto)", in.Mode)
	}
	if (in.TemplateID == nil) == (in.HostID == nil) {
		return Remedy{}, invalid("kies een template of een host")
	}
	snap := in.Snapshot == nil || *in.Snapshot
	button := in.Button != nil && *in.Button
	var scope string
	err := s.pool.QueryRow(ctx, `SELECT scope FROM mon_triggers WHERE name = $1
		AND (template_id = $2 OR host_id = $3)`, in.TriggerName, in.TemplateID, in.HostID).Scan(&scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return Remedy{}, invalid("trigger %q bestaat daar niet", in.TriggerName)
	}
	if err != nil {
		return Remedy{}, err
	}
	if scope != "host" {
		return Remedy{}, invalid("herstel kan alleen bij een trigger per host: een clusterprobleem hoort niet bij één node")
	}
	var cmdName string
	if err := s.pool.QueryRow(ctx, `SELECT name FROM commands WHERE id = $1`, in.CommandID).Scan(&cmdName); errors.Is(err, pgx.ErrNoRows) {
		return Remedy{}, invalid("dat commando bestaat niet (meer)")
	} else if err != nil {
		return Remedy{}, err
	}
	var rid uuid.UUID
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_remedies (template_id, host_id, trigger_name, command_id, mode, snapshot, button)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, in.TemplateID, in.HostID, in.TriggerName, in.CommandID, in.Mode, snap, button).Scan(&rid)
	} else {
		rid = *id
		var tag int64
		ct, e := s.pool.Exec(ctx, `UPDATE mon_remedies SET template_id = $2, host_id = $3, trigger_name = $4, command_id = $5,
			mode = $6, snapshot = $7, button = $8, updated_at = now() WHERE id = $1`, rid, in.TemplateID, in.HostID, in.TriggerName, in.CommandID, in.Mode, snap, button)
		err = e
		if e == nil {
			tag = ct.RowsAffected()
		}
		if err == nil && tag == 0 {
			return Remedy{}, ErrNotFound
		}
	}
	if err != nil {
		return Remedy{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_remedy", rid, EventRemedySaved, map[string]any{
		"trigger": in.TriggerName, "command": cmdName, "mode": in.Mode, "snapshot": snap, "button": button})
	return s.remedy(ctx, rid)
}

// DeleteRemedy removes a remedy; its runs stay in the list.
func (s *Service) DeleteRemedy(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := s.remedy(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_remedies WHERE id = $1`, id); err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_remedy", id, EventRemedyDeleted, map[string]any{"trigger": old.TriggerName, "command": old.CommandName})
	return nil
}

// ResumeRemedy lifts the pause after failures.
func (s *Service) ResumeRemedy(ctx context.Context, actor events.Actor, id uuid.UUID) (Remedy, error) {
	ct, err := s.pool.Exec(ctx, `UPDATE mon_remedies SET paused_at = NULL, paused_reason = '', failures = 0, updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return Remedy{}, err
	}
	if ct.RowsAffected() == 0 {
		return Remedy{}, ErrNotFound
	}
	r, err := s.remedy(ctx, id)
	if err == nil {
		s.audit(ctx, actor, "mon_remedy", id, EventRemedyResumed, map[string]any{"trigger": r.TriggerName, "command": r.CommandName})
	}
	return r, err
}

// RemedyRuns lists the newest runs.
func (s *Service) RemedyRuns(ctx context.Context, limit int) ([]RemedyRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT x.id, x.remedy_id, x.problem_id, coalesce(p.name, ''), coalesce(h.name, ''), x.job_id, x.command,
		x.auto, x.status, x.reason, x.snapshot, x.via, x.created_at, x.finished_at
		FROM mon_remedy_runs x LEFT JOIN mon_problems p ON p.id = x.problem_id LEFT JOIN mon_hosts h ON h.id = x.host_id
		ORDER BY x.created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemedyRun{}
	for rows.Next() {
		var r RemedyRun
		if err := rows.Scan(&r.ID, &r.RemedyID, &r.ProblemID, &r.ProblemName, &r.HostName, &r.JobID, &r.Command,
			&r.Auto, &r.Status, &r.Reason, &r.Snapshot, &r.Via, &r.CreatedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- starting --------------------------------------------------------------------------

// remedyTarget is an open problem with its remedy, node and cluster.
type remedyTarget struct {
	remedy     Remedy
	problem    uuid.UUID
	name       string
	host       uuid.UUID
	hostName   string
	node       *uuid.UUID
	cluster    *uuid.UUID
	prod       bool
	suppressed string
	openedAt   time.Time
	resolved   bool
	// expression is that of the trigger; see untrustedKeys.
	expression string
}

const targetSelect = `SELECT r.id, p.id, p.name, h.id, h.name, h.node_id, n.cluster_id, coalesce(c.environment::text = 'prod', false),
	p.suppressed, p.opened_at, p.resolved_at IS NOT NULL,
	tr.expression
	FROM mon_problems p
	JOIN mon_triggers tr ON tr.id = p.trigger_id
	JOIN mon_hosts h ON h.id = p.host_id
	JOIN mon_remedies r ON r.trigger_name = tr.name AND (r.template_id = tr.template_id OR r.host_id = tr.host_id)
	LEFT JOIN nodes n ON n.id = h.node_id
	LEFT JOIN clusters c ON c.id = n.cluster_id`

func (s *Service) scanTargets(ctx context.Context, where string, args ...any) ([]remedyTarget, error) {
	rows, err := s.pool.Query(ctx, targetSelect+" "+where, args...)
	if err != nil {
		return nil, err
	}
	var out []remedyTarget
	var ids []uuid.UUID
	for rows.Next() {
		var t remedyTarget
		var rid uuid.UUID
		if err := rows.Scan(&rid, &t.problem, &t.name, &t.host, &t.hostName, &t.node, &t.cluster, &t.prod,
			&t.suppressed, &t.openedAt, &t.resolved, &t.expression); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
		ids = append(ids, rid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].remedy, err = s.remedy(ctx, ids[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// untrustedKeys gives, per host, the keys of the items whose value comes from
// unauthenticated network input: trapper items, SNMP traps and syslog, and
// everything that is made from them (dependent items of dependent items,
// calculated items). A device on the LAN could open a problem on such an
// item, so it never starts a remedy by itself.
func (s *Service) untrustedKeys(ctx context.Context) (map[uuid.UUID]map[string]bool, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	type source struct {
		template, host *uuid.UUID
		key            string
		untrusted      bool
		from           []string
	}
	// Items that are switched off count too: their last values stay.
	rows, err := s.pool.Query(ctx, `SELECT template_id, host_id, key, type, master_key, coalesce(params->>'params', '')
		FROM mon_items WHERE type IN ('trap', 'syslog', 'dependent', 'calculated')`)
	if err != nil {
		return nil, err
	}
	var items []source
	for rows.Next() {
		var it source
		var typ, master, formula string
		if err := rows.Scan(&it.template, &it.host, &it.key, &typ, &master, &formula); err != nil {
			rows.Close()
			return nil, err
		}
		switch typ {
		case "dependent":
			it.from = []string{master}
		case "calculated":
			if e, err := ParseExpression(formula); err == nil {
				it.from = e.Refs
			}
		default:
			it.untrusted = true
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[uuid.UUID]map[string]bool{}
	for _, h := range cfg.hosts {
		keys := map[string]bool{}
		for again := true; again; {
			again = false
			for _, it := range items {
				if keys[it.key] || !applies(h, it.template, it.host) {
					continue
				}
				if it.untrusted || slices.ContainsFunc(it.from, func(k string) bool { return keys[k] }) {
					keys[it.key], again = true, true
				}
			}
		}
		out[h.id] = keys
	}
	return out, nil
}

// readsUntrusted says whether the trigger of t reads one of the keys. What
// cannot be told counts as untrusted.
func (t remedyTarget) readsUntrusted(keys map[uuid.UUID]map[string]bool) bool {
	host, ok := keys[t.host]
	if !ok {
		return true
	}
	e, err := ParseExpression(t.expression)
	if err != nil {
		return true
	}
	return slices.ContainsFunc(e.Refs, func(k string) bool { return host[k] })
}

// ProblemRemedy gives the remedy of a problem, or ErrNotFound.
func (s *Service) ProblemRemedy(ctx context.Context, problem uuid.UUID) (Remedy, error) {
	ts, err := s.scanTargets(ctx, `WHERE p.id = $1`, problem)
	if err != nil {
		return Remedy{}, err
	}
	if len(ts) == 0 {
		return Remedy{}, ErrNotFound
	}
	return ts[0].remedy, nil
}

// RemedyBusyError: a guardrail says not now.
type RemedyBusyError struct{ Msg string }

func (e *RemedyBusyError) Error() string { return e.Msg }

// StartRemedy runs the remedy of a problem after a click.
func (s *Service) StartRemedy(ctx context.Context, actor events.Actor, user *uuid.UUID, problem uuid.UUID, withoutSnapshot bool) (RemedyRun, error) {
	return s.startRemedy(ctx, actor, user, problem, withoutSnapshot, "")
}

// StartRemedyByButton runs the remedy of a problem after a press on its
// button in a notification. The press comes without a session, so the
// remedy must allow it (Remedy.Button). The snapshot follows the remedy.
// by says where the button was; it is kept with the run.
func (s *Service) StartRemedyByButton(ctx context.Context, problem uuid.UUID, by string) (RemedyRun, error) {
	return s.startRemedy(ctx, events.System(), nil, problem, false, by)
}

// startRemedy starts the remedy of a problem by hand; button is set for a
// press on a button in a notification and says where that button was.
func (s *Service) startRemedy(ctx context.Context, actor events.Actor, user *uuid.UUID, problem uuid.UUID, withoutSnapshot bool, button string) (RemedyRun, error) {
	ts, err := s.scanTargets(ctx, `WHERE p.id = $1`, problem)
	if err != nil {
		return RemedyRun{}, err
	}
	if len(ts) == 0 {
		return RemedyRun{}, ErrNotFound
	}
	t := ts[0]
	if button != "" && !t.remedy.Button {
		return RemedyRun{}, &RemedyBusyError{"dit herstel mag niet vanuit een melding gestart worden"}
	}
	if t.resolved {
		return RemedyRun{}, &RemedyBusyError{"dit probleem is al opgelost"}
	}
	if busy, err := s.clusterRemedyBusy(ctx, t, false, time.Now()); err != nil {
		return RemedyRun{}, err
	} else if busy != "" {
		return RemedyRun{}, &RemedyBusyError{busy}
	}
	// Nobody was signed in after a press on a button: the run keeps where
	// it came from.
	return s.enqueueRemedy(ctx, actor, user, t, false, t.remedy.Snapshot && !withoutSnapshot, button)
}

// clusterRemedyBusy says why no remedy may start on the node now: one runs
// in its cluster, or (automatic) the last one there is too recent.
func (s *Service) clusterRemedyBusy(ctx context.Context, t remedyTarget, auto bool, now time.Time) (string, error) {
	if t.node == nil {
		return "dit probleem hoort niet bij een node met de ClusterForge-agent", nil
	}
	var running, recent int
	err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE x.status = 'running' AND x.created_at > $3::timestamptz - interval '2 hours'),
		count(*) FILTER (WHERE x.status IN ('ok', 'failed') AND coalesce(x.finished_at, x.created_at) > $4)
		FROM mon_remedy_runs x
		WHERE x.node_id = $1 OR ($2::uuid IS NOT NULL AND x.cluster_id = $2)`,
		*t.node, t.cluster, now, now.Add(-RemedySettle)).Scan(&running, &recent)
	switch {
	case err != nil:
		return "", err
	case running > 0 && t.cluster != nil:
		return "er loopt al een herstel in dit cluster; nooit twee clusterleden tegelijk", nil
	case running > 0:
		return "er loopt al een herstel op deze node", nil
	case auto && recent > 0:
		return "het vorige herstel hier is minder dan 10 minuten geleden", nil
	}
	return "", nil
}

type remedyParams struct {
	RunID     uuid.UUID  `json:"run_id"`
	RemedyID  uuid.UUID  `json:"remedy_id"`
	ProblemID uuid.UUID  `json:"problem_id"`
	Problem   string     `json:"problem"`
	NodeID    uuid.UUID  `json:"node_id"`
	ClusterID *uuid.UUID `json:"cluster_id,omitempty"`
	Hostname  string     `json:"hostname"`
	Command   string     `json:"command"`
	Revision  int        `json:"revision"`
	Script    string     `json:"script"`
	RunAs     string     `json:"run_as"`
	Timeout   int        `json:"timeout_seconds"`
	Snapshot  bool       `json:"snapshot"`
	Auto      bool       `json:"auto"`
	// Via: started with a button in a notification; where that button was.
	Via string `json:"via,omitempty"`
}

func (s *Service) enqueueRemedy(ctx context.Context, actor events.Actor, user *uuid.UUID, t remedyTarget, auto, snapshot bool, via string) (RemedyRun, error) {
	if s.jobs == nil || s.nodeRun == nil {
		return RemedyRun{}, errors.New("herstel is hier niet beschikbaar")
	}
	if snapshot && s.snap == nil {
		return RemedyRun{}, &RemedyBusyError{"ClusterForge kan hier geen snapshot nemen; kies zonder snapshot"}
	}
	p := remedyParams{RunID: uuid.New(), RemedyID: t.remedy.ID, ProblemID: t.problem, Problem: t.name, NodeID: *t.node,
		ClusterID: t.cluster, Hostname: t.hostName, Snapshot: snapshot, Auto: auto, Via: via}
	err := s.pool.QueryRow(ctx, `SELECT name, revision, script, run_as, timeout_seconds FROM commands WHERE id = $1`, t.remedy.CommandID).
		Scan(&p.Command, &p.Revision, &p.Script, &p.RunAs, &p.Timeout)
	if errors.Is(err, pgx.ErrNoRows) {
		return RemedyRun{}, &RemedyBusyError{"het commando van dit herstel bestaat niet meer"}
	}
	if err != nil {
		return RemedyRun{}, err
	}
	spec := jobs.Spec{Kind: RemedyJobKind, Title: fmt.Sprintf("Herstel: %s op %s", p.Command, t.hostName), Params: p,
		NodeID: t.node, ClusterID: t.cluster, Actor: actor}
	var run RemedyRun
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var j store.Job
		var err error
		if t.cluster != nil {
			j, err = s.jobs.EnqueueForClusterTx(ctx, store.New(tx), spec)
		} else {
			j, err = s.jobs.EnqueueTx(ctx, store.New(tx), spec)
		}
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO mon_remedy_runs (id, remedy_id, problem_id, host_id, node_id, cluster_id, job_id, command, auto, status, requested_by, via)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'running', $10, $11) RETURNING id, created_at`,
			p.RunID, t.remedy.ID, t.problem, t.host, t.node, t.cluster, j.ID, p.Command, auto, user, via).Scan(&run.ID, &run.CreatedAt)
	})
	var busy jobs.BusyError
	if errors.As(err, &busy) {
		return RemedyRun{}, &RemedyBusyError{busy.Error()}
	}
	if err != nil {
		return RemedyRun{}, err
	}
	s.jobs.Kick()
	run.RemedyID, run.ProblemID, run.ProblemName, run.HostName = &t.remedy.ID, &t.problem, t.name, t.hostName
	run.Command, run.Auto, run.Status, run.Via = p.Command, auto, "running", via
	return run, nil
}

// skipRemedy records an automatic run a guardrail stopped for good (for
// this problem).
func (s *Service) skipRemedy(ctx context.Context, t remedyTarget, reason string) {
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_remedy_runs (remedy_id, problem_id, host_id, node_id, cluster_id, command, auto, status, reason, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, true, 'skipped', $7, now())`,
		t.remedy.ID, t.problem, t.host, t.node, t.cluster, t.remedy.CommandName, reason); err != nil {
		s.log.Warn("monitoring: saving a skipped remedy failed", "err", err)
		return
	}
	if s.ev != nil && t.node != nil {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: t.node.String(), ClusterID: t.cluster,
			Action: EventRemedySkipped, Payload: map[string]any{"problem": t.name, "command": t.remedy.CommandName, "reason": reason}})
	}
}

// AutoRemedies starts the automatic remedies that are due; the engine
// calls it every round.
func (s *Service) AutoRemedies(ctx context.Context, now time.Time) error {
	if s.jobs == nil {
		return nil
	}
	ts, err := s.scanTargets(ctx, `WHERE r.mode = 'auto' AND p.resolved_at IS NULL AND p.opened_at <= $1
		AND NOT EXISTS (SELECT 1 FROM mon_remedy_runs x WHERE x.problem_id = p.id)
		ORDER BY p.severity DESC, p.opened_at`, now.Add(-RemedyWait))
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		return nil
	}
	untrusted, err := s.untrustedKeys(ctx)
	if err != nil {
		return err
	}
	started := map[uuid.UUID]bool{}
	for _, t := range ts {
		// Waiting conditions: try again next round.
		if t.suppressed != "" || t.node == nil {
			continue
		}
		if t.cluster != nil && started[*t.cluster] {
			continue
		}
		// Conditions that hold for this problem: record and stop.
		var perDay int
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM mon_remedy_runs WHERE remedy_id = $1 AND host_id = $2 AND auto
			AND status <> 'skipped' AND created_at > $3`, t.remedy.ID, t.host, now.Add(-24*time.Hour)).Scan(&perDay); err != nil {
			return err
		}
		switch {
		case t.prod:
			s.skipRemedy(ctx, t, "prod: herstel vraagt hier altijd een klik")
			continue
		case t.remedy.PausedAt != nil:
			s.skipRemedy(ctx, t, "automatisch herstel gepauzeerd: "+t.remedy.PausedReason)
			continue
		case t.readsUntrusted(untrusted):
			s.skipRemedy(ctx, t, "het probleem komt van een waarde die zonder login binnenkwam (trapper, SNMP-trap of syslog): herstel vraagt een klik")
			continue
		case perDay >= RemedyPerDay:
			s.skipRemedy(ctx, t, fmt.Sprintf("al %d keer automatisch hersteld op deze host in 24 uur", perDay))
			continue
		}
		busy, err := s.clusterRemedyBusy(ctx, t, true, now)
		if err != nil {
			return err
		}
		if busy != "" {
			continue
		}
		_, err = s.enqueueRemedy(ctx, events.System(), nil, t, true, t.remedy.Snapshot, "")
		var rb *RemedyBusyError
		if errors.As(err, &rb) {
			// The cluster is busy with another task: next round.
			continue
		}
		if err != nil {
			return err
		}
		if t.cluster != nil {
			started[*t.cluster] = true
		}
	}
	return nil
}

// --- the task ----------------------------------------------------------------------------

func (s *Service) remedyJob(ctx context.Context, j *jobs.Job) error {
	var p remedyParams
	if err := j.Decode(&p); err != nil {
		return err
	}
	actor := events.System()
	if j.RequestedBy != nil {
		actor = events.User(*j.RequestedBy)
	}
	var snapName string
	err := func() error {
		if p.Snapshot {
			if err := j.Step(ctx, "Snapshot vooraf", func(ctx context.Context, st *jobs.Step) error {
				name, taken, err := s.snap(ctx, st, p.NodeID, j.ID)
				if err != nil {
					return err
				}
				if !taken {
					return errors.New("deze node is geen Proxmox-gast die ClusterForge kent: geen snapshot mogelijk, het commando is niet gedraaid")
				}
				snapName = name
				st.Logf("snapshot %s genomen", name)
				return nil
			}); err != nil {
				return err
			}
		}
		spec := protocol.RunSpec{
			ID: remedyRunID(j.ID), Kind: protocol.RunScript,
			Title:  fmt.Sprintf("%s (revisie %d) op %s, herstel voor %s", p.Command, p.Revision, p.Hostname, p.Problem),
			Script: p.Script, User: p.RunAs, TimeoutSeconds: p.Timeout,
		}
		return j.Step(ctx, fmt.Sprintf("%s op %s", p.Command, p.Hostname), func(ctx context.Context, st *jobs.Step) error {
			nctx, cancel := context.WithTimeout(ctx, spec.Timeout()+2*time.Minute)
			defer cancel()
			res, err := s.nodeRun.Do(nctx, st, p.NodeID, spec)
			if err != nil {
				return err
			}
			if res.State != protocol.RunOK {
				return errors.New(noderun.Describe(res))
			}
			return nil
		})
	}()
	if ctx.Err() != nil && !jobs.Canceled(ctx) {
		// The server stops: the task resumes later, the run stays running.
		return err
	}
	status, reason := "ok", ""
	if err != nil {
		status, reason = "failed", err.Error()
	}
	bg := context.WithoutCancel(ctx)
	if _, uerr := s.pool.Exec(bg, `UPDATE mon_remedy_runs SET status = $2, reason = $3, snapshot = $4, finished_at = now() WHERE id = $1`,
		p.RunID, status, reason, snapName); uerr != nil {
		s.log.Warn("monitoring: updating a remedy failed", "err", uerr)
	}
	if status == "ok" {
		_, _ = s.pool.Exec(bg, `UPDATE mon_remedies SET failures = 0 WHERE id = $1`, p.RemedyID)
	} else {
		_, _ = s.pool.Exec(bg, `UPDATE mon_remedies SET failures = failures + 1,
			paused_at = CASE WHEN failures + 1 >= $2 AND paused_at IS NULL THEN now() ELSE paused_at END,
			paused_reason = CASE WHEN failures + 1 >= $2 AND paused_at IS NULL THEN $3 ELSE paused_reason END
			WHERE id = $1`, p.RemedyID, RemedyMaxFailures, fmt.Sprintf("%d keer na elkaar mislukt", RemedyMaxFailures))
	}
	if s.ev != nil {
		payload := map[string]any{"problem": p.Problem, "command": p.Command, "revision": p.Revision,
			"hostname": p.Hostname, "result": status, "error": reason, "auto": p.Auto, "snapshot": snapName, "job_id": j.ID.String()}
		if p.Via != "" {
			payload["via"] = p.Via
		}
		_ = s.ev.Write(bg, nil, events.Event{Actor: actor, SubjectType: "node", SubjectID: p.NodeID.String(), ClusterID: p.ClusterID,
			Action: EventRemedyRan, Payload: payload})
	}
	return err
}

// remedyRunID names the run of a remedy on the node. It stays the same
// when the task resumes after a restart of the server, so the server picks
// up the run that is already going instead of running the command again.
func remedyRunID(job uuid.UUID) string {
	return job.String() + "-remedy"
}
