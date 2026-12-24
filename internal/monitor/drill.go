package monitor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// The weekly drill of the alert chain (plugin meldoefening). An alert that
// does not arrive is only noticed when it matters: a channel whose token
// expired, a phone that lost its subscription, an alert action that no
// longer matches. With the plugin on, ClusterForge opens a drill problem at
// a set moment every week:
//
//   - The drill is a problem like any other, about ClusterForge itself and
//     of the severity that was chosen. It goes the way a real problem of
//     that severity goes: through the alert actions, with their steps and
//     their reminders.
//   - Someone acknowledges it, in the list or with the button in the
//     notification, and the drill ends. Who did and how fast is kept.
//   - Without an acknowledgement the later steps of the alert actions
//     follow, the second channel for instance. When the wait is over the
//     drill ends as missed, and a problem that says so stays in the list
//     until a later drill is acknowledged.
//
// Nothing here sends a message: the drill only opens and ends a problem,
// and the alert actions and the notifications do what they do for any
// problem. That is the point of it.

// DrillPlugin is the plugin of the weekly drill.
const DrillPlugin = "meldoefening"

// SourceDrill is the source of the problems of the drill: the drill that
// waits for its acknowledgement, and the one that says the last drill was
// missed.
const SourceDrill = "drill"

const (
	drillKey       = "run"
	drillMissedKey = "missed"
)

// Events of the drill.
const (
	EventDrillSaved   = "monitor.drill_saved"
	EventDrillStarted = "monitor.drill_started"
	EventDrillEnded   = "monitor.drill_ended"
)

// How a drill ended.
const (
	DrillAcknowledged = "acknowledged"
	DrillMissed       = "missed"
	DrillStopped      = "stopped"
)

const (
	// drillEvery is how often the engine looks at the drill.
	drillEvery = 30 * time.Second
	// drillLate is how long after its weekly moment a drill still starts.
	// When ClusterForge was down at that moment the drill comes when it is
	// back, but not at a moment nobody expects it.
	drillLate = 3 * time.Hour
	// drillRuns is how many drills the page shows.
	drillRuns = 12
)

// What the drill says. The notifications translate these, and put a full
// stop after the detail themselves.
const (
	drillName       = "Oefening van de meldketen: bevestig deze melding"
	drillDetail     = "Dit is de vaste oefening, er is niets stuk. Bevestig het probleem met de knop in de melding of in de lijst van de monitoring. Zonder bevestiging volgen de latere stappen van je alarmacties"
	drillMissedName = "Meldketen niet bewezen: de laatste oefening is niet bevestigd"
	// drillMissedQuiet is why the problem of a missed drill is only listed:
	// the drill sent its alerts, and an alert that nobody saw is not
	// helped by one more.
	drillMissedQuiet = "de oefening zelf heeft al gemeld"
)

const (
	drillSettingsKey = "drill"
	// drillFromKey keeps the moment from which the weekly moments count:
	// when the plugin was turned on, or when the settings were last saved.
	// A weekly moment that had passed by then starts no drill.
	drillFromKey = "drill_from"
)

// DrillSettings say when the drill runs and how.
type DrillSettings struct {
	// Weekday (0 is Sunday) and Time ("09:00") are the weekly moment, in
	// Timezone; an empty Timezone is the time zone of the server.
	Weekday  int    `json:"weekday"`
	Time     string `json:"time"`
	Timezone string `json:"timezone"`
	// Severity is that of the drill problem: the alert actions treat it as
	// a real problem of that severity.
	Severity int `json:"severity"`
	// WaitMinutes is how long the drill waits for its acknowledgement.
	WaitMinutes int `json:"wait_minutes"`
}

// DefaultDrillSettings hold until someone saves others: Monday morning, as
// a high problem, with four hours to acknowledge it.
var DefaultDrillSettings = DrillSettings{Weekday: 1, Time: "09:00", Severity: 4, WaitMinutes: 240}

// clock gives the hour and the minute of the weekly moment.
func (st DrillSettings) clock() (hour, minute int, err error) {
	t, err := time.Parse("15:04", st.Time)
	if err != nil {
		return 0, 0, err
	}
	return t.Hour(), t.Minute(), nil
}

// moment gives the last weekly moment at or before now.
func (st DrillSettings) moment(now time.Time) (time.Time, error) {
	loc, err := maintenanceZone(st.Timezone)
	if err != nil {
		return time.Time{}, err
	}
	hour, minute, err := st.clock()
	if err != nil {
		return time.Time{}, err
	}
	n := now.In(loc)
	back := (int(n.Weekday()) - st.Weekday + 7) % 7
	// time.Date brings a day before the first of the month to the month
	// before, and keeps the hour on the wall clock across a change of the
	// clock.
	at := time.Date(n.Year(), n.Month(), n.Day()-back, hour, minute, 0, 0, loc)
	if at.After(now) {
		at = time.Date(n.Year(), n.Month(), n.Day()-back-7, hour, minute, 0, 0, loc)
	}
	return at, nil
}

// next gives the first weekly moment after now.
func (st DrillSettings) next(now time.Time) (time.Time, error) {
	at, err := st.moment(now)
	if err != nil {
		return at, err
	}
	return time.Date(at.Year(), at.Month(), at.Day()+7, at.Hour(), at.Minute(), 0, 0, at.Location()), nil
}

func (st DrillSettings) validate() error {
	if st.Weekday < 0 || st.Weekday > 6 {
		return invalid("dag van de week: 0 (zondag) tot 6 (zaterdag)")
	}
	if _, _, err := st.clock(); err != nil {
		return invalid("tijdstip: uu:mm, bijvoorbeeld 09:00")
	}
	if _, err := maintenanceZone(st.Timezone); err != nil {
		return invalid("onbekende tijdzone %s", st.Timezone)
	}
	// Below warning a problem is only listed: nothing to practise.
	if st.Severity < 2 || st.Severity > 5 {
		return invalid("ernst van de oefening: 2 (waarschuwing) tot 5 (ramp)")
	}
	if st.WaitMinutes < 15 || st.WaitMinutes > 1440 {
		return invalid("wachttijd op de bevestiging: 15 tot 1440 minuten")
	}
	return nil
}

// DrillRun is one drill.
type DrillRun struct {
	ID        uuid.UUID `json:"id"`
	StartedAt time.Time `json:"started_at"`
	// Planned: started by the weekly moment, not by hand.
	Planned     bool       `json:"planned"`
	Severity    int        `json:"severity"`
	WaitMinutes int        `json:"wait_minutes"`
	ProblemID   *uuid.UUID `json:"problem_id"`
	EndedAt     *time.Time `json:"ended_at"`
	// Outcome is empty while the drill waits for its acknowledgement.
	Outcome        string `json:"outcome"`
	AcknowledgedBy string `json:"acknowledged_by"`
	AckSeconds     *int   `json:"ack_seconds"`
	// Steps is the highest step of an alert action that was sent; 0 when
	// no action sent anything.
	Steps int `json:"steps"`
	// Deliveries is what the notifications delivered of the alerts of the
	// drill, for as long as their log keeps it. Held is why they kept an
	// alert of the drill back: quiet hours, a mute, a limit.
	Deliveries []DrillDelivery `json:"deliveries"`
	Held       []string        `json:"held"`
}

// DrillDelivery counts the alerts of a drill on one channel.
type DrillDelivery struct {
	Channel string `json:"channel"`
	Kind    string `json:"kind"`
	Sent    int    `json:"sent"`
	Failed  int    `json:"failed"`
}

// Drill is what the page shows of the drill.
type Drill struct {
	// Enabled: the plugin is on.
	Enabled  bool          `json:"enabled"`
	Settings DrillSettings `json:"settings"`
	// Zone names the time zone the weekly moment is in.
	Zone string `json:"zone"`
	// NextAt is the next weekly moment, while the plugin is on.
	NextAt *time.Time `json:"next_at"`
	// Actions are the alert actions a drill of this severity goes through.
	// AllChannels: there are no alert actions at all, so it goes to every
	// channel.
	Actions     []string `json:"actions"`
	AllChannels bool     `json:"all_channels"`
	// Runs are the last drills, the newest first; the first may still
	// wait for its acknowledgement.
	Runs []DrillRun `json:"runs"`
}

// drillNow is the clock of what an administrator does with the drill; tests
// replace it. What the engine does goes by the time of its round.
var drillNow = time.Now

// drillHook is what the drill needs from outside the monitoring.
type drillHook struct {
	mu sync.Mutex
	// on says whether the plugin is on; nil is off.
	on func() bool
	// at is when the engine last looked.
	at time.Time
	// live: the plugin was on when the engine last looked; checked: the
	// engine looked once since it started.
	live, checked bool
}

// SetDrill sets whether the plugin of the drill is on.
func (s *Service) SetDrill(on func() bool) {
	s.drill.mu.Lock()
	defer s.drill.mu.Unlock()
	s.drill.on = on
}

func (s *Service) drillOn() bool {
	s.drill.mu.Lock()
	on := s.drill.on
	s.drill.mu.Unlock()
	return on != nil && on()
}

// DrillSettings reads the settings of the drill.
func (s *Service) DrillSettings(ctx context.Context) (DrillSettings, error) {
	st, _, err := s.drillState(ctx)
	return st, err
}

// drillState reads the settings and from when the weekly moments count
// (zero: not kept yet).
func (s *Service) drillState(ctx context.Context) (DrillSettings, time.Time, error) {
	st := DefaultDrillSettings
	var from time.Time
	rows, err := s.pool.Query(ctx, `SELECT key, value FROM mon_settings WHERE key = ANY($1)`, []string{drillSettingsKey, drillFromKey})
	if err != nil {
		return st, from, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return st, from, err
		}
		switch key {
		case drillSettingsKey:
			unjs(raw, &st)
		case drillFromKey:
			unjs(raw, &from)
		}
	}
	return st, from, rows.Err()
}

func (s *Service) setDrillFrom(ctx context.Context, at time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		drillFromKey, js(at.UTC()))
	return err
}

// SaveDrillSettings changes when the drill runs and how. The weekly moments
// count from now: a moment that passed earlier today starts no drill.
func (s *Service) SaveDrillSettings(ctx context.Context, actor events.Actor, st DrillSettings) (Drill, error) {
	if err := st.validate(); err != nil {
		return Drill{}, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		drillSettingsKey, js(st)); err != nil {
		return Drill{}, err
	}
	// With the plugin off nothing counts yet: that starts when it is turned
	// on.
	if s.drillOn() {
		if err := s.setDrillFrom(ctx, drillNow()); err != nil {
			return Drill{}, err
		}
	}
	s.auditName(ctx, actor, "mon_settings", drillSettingsKey, EventDrillSaved, map[string]any{
		"weekday": st.Weekday, "time": st.Time, "timezone": st.Timezone, "severity": st.Severity, "wait_minutes": st.WaitMinutes,
	})
	return s.Drill(ctx)
}

// Drill gives the settings of the drill and how the last drills went.
func (s *Service) Drill(ctx context.Context) (Drill, error) {
	st, _, err := s.drillState(ctx)
	if err != nil {
		return Drill{}, err
	}
	out := Drill{Enabled: s.drillOn(), Settings: st, Actions: []string{}, Runs: []DrillRun{}}
	now := drillNow()
	if loc, err := maintenanceZone(st.Timezone); err == nil {
		out.Zone = st.Timezone
		if out.Zone == "" {
			// The server has a zone without a name of its own ("Local"):
			// its abbreviation says more.
			out.Zone, _ = now.In(loc).Zone()
		}
	}
	if out.Enabled {
		if next, err := st.next(now); err == nil {
			out.NextAt = &next
		}
	}
	acts, defined, err := s.activeActions(ctx)
	if err != nil {
		return Drill{}, err
	}
	out.AllChannels = !defined
	sub := alertSubject{name: drillName, severity: st.Severity}
	for _, a := range acts {
		if a.matches(sub) {
			out.Actions = append(out.Actions, a.Name)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id, started_at, planned, severity, wait_minutes, problem_id, ended_at, outcome, acknowledged_by, ack_seconds, steps
		FROM mon_drills ORDER BY started_at DESC, id LIMIT $1`, drillRuns)
	if err != nil {
		return Drill{}, err
	}
	var refs []string
	at := map[string]int{}
	for rows.Next() {
		r := DrillRun{Deliveries: []DrillDelivery{}, Held: []string{}}
		var sev int16
		if err := rows.Scan(&r.ID, &r.StartedAt, &r.Planned, &sev, &r.WaitMinutes, &r.ProblemID, &r.EndedAt, &r.Outcome, &r.AcknowledgedBy, &r.AckSeconds, &r.Steps); err != nil {
			rows.Close()
			return Drill{}, err
		}
		r.Severity = int(sev)
		if r.ProblemID != nil {
			refs = append(refs, r.ProblemID.String())
			at[r.ProblemID.String()] = len(out.Runs)
		}
		out.Runs = append(out.Runs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(refs) == 0 {
		return out, err
	}
	// The drill that runs: how far the alert actions are by now.
	for i := range out.Runs {
		if r := &out.Runs[i]; r.EndedAt == nil && r.ProblemID != nil {
			if r.Steps, err = s.drillSteps(ctx, *r.ProblemID); err != nil {
				return Drill{}, err
			}
		}
	}
	// Only the alerts: the messages that someone acknowledged the drill or
	// that it is over prove nothing new.
	alerts := []string{EventProblemOpened, EventProblemEscalated}
	rows, err = s.pool.Query(ctx, `SELECT ref, channel, kind, count(*) FILTER (WHERE ok), count(*) FILTER (WHERE NOT ok)
		FROM notify_deliveries WHERE ref = ANY($1) AND event = ANY($2) GROUP BY ref, channel, kind ORDER BY min(ts), channel`, refs, alerts)
	if err != nil {
		return Drill{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref string
		var d DrillDelivery
		if err := rows.Scan(&ref, &d.Channel, &d.Kind, &d.Sent, &d.Failed); err != nil {
			return Drill{}, err
		}
		if i, ok := at[ref]; ok {
			out.Runs[i].Deliveries = append(out.Runs[i].Deliveries, d)
		}
	}
	if err := rows.Err(); err != nil {
		return Drill{}, err
	}
	rows.Close()
	// An alert that the notifications did not send says why: that is what
	// a drill is for.
	held, err := s.pool.Query(ctx, `SELECT ref, outcome FROM notify_log WHERE ref = ANY($1) AND event = ANY($2) AND outcome <> 'sent'
		GROUP BY ref, outcome ORDER BY min(ts), outcome`, refs, alerts)
	if err != nil {
		return Drill{}, err
	}
	defer held.Close()
	for held.Next() {
		var ref, outcome string
		if err := held.Scan(&ref, &outcome); err != nil {
			return Drill{}, err
		}
		if i, ok := at[ref]; ok {
			out.Runs[i].Held = append(out.Runs[i].Held, outcome)
		}
	}
	return out, held.Err()
}

// StartDrill starts a drill now, next to the weekly ones: to try the
// chain after a change.
func (s *Service) StartDrill(ctx context.Context, actor events.Actor) (Drill, error) {
	if !s.drillOn() {
		return Drill{}, invalid("de plugin Vaste oefening van de meldketen staat uit")
	}
	st, err := s.DrillSettings(ctx)
	if err != nil {
		return Drill{}, err
	}
	started, err := s.startDrill(ctx, actor, st, false, drillNow())
	if err != nil {
		return Drill{}, err
	}
	if !started {
		return Drill{}, invalid("er loopt al een oefening: bevestig die eerst")
	}
	return s.Drill(ctx)
}

// startDrill opens the drill problem and keeps the drill. It says false
// when a drill is running already.
func (s *Service) startDrill(ctx context.Context, actor events.Actor, st DrillSettings, planned bool, now time.Time) (bool, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO mon_drills (started_at, planned, severity, wait_minutes) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING RETURNING id`, now, planned, st.Severity, st.WaitMinutes).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// NoEnd keeps the drill out of the availability of the services: it is
	// no downtime.
	problem, _, err := s.OpenExternal(ctx, External{Source: SourceDrill, Key: drillKey, Name: drillName, Detail: drillDetail,
		Severity: st.Severity, NoEnd: true, Alert: true})
	if err != nil {
		// Without its problem there is no drill.
		_, _ = s.pool.Exec(ctx, `DELETE FROM mon_drills WHERE id = $1`, id)
		return false, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE mon_drills SET problem_id = $2 WHERE id = $1`, id, problem); err != nil {
		return false, err
	}
	// The steps of the alert actions count from the start of the drill. A
	// drill by hand starts outside a round of the engine, where the clock
	// of the last round can be an old one: another node runs the engine.
	if _, err := s.pool.Exec(ctx, `UPDATE mon_action_runs SET started_at = $2 WHERE problem_id = $1`, problem, now); err != nil {
		return false, err
	}
	s.audit(ctx, actor, "mon_drill", id, EventDrillStarted, map[string]any{"planned": planned, "severity": st.Severity,
		"wait_minutes": st.WaitMinutes, "problem_id": problem.String()})
	return true, nil
}

// openDrill is the drill that waits for its acknowledgement.
type openDrill struct {
	id      uuid.UUID
	started time.Time
	wait    int
	problem *uuid.UUID
}

// drillStep follows the drill: it ends the one that runs when someone
// acknowledged it or its wait is over, and starts the one of the week when
// its moment came.
func (s *Service) drillStep(ctx context.Context, now time.Time) error {
	s.drill.mu.Lock()
	onFn := s.drill.on
	// A clock that was set back does not make the engine wait for it.
	since := now.Sub(s.drill.at)
	due := since >= drillEvery || since < 0
	if due {
		s.drill.at = now
	}
	live, checked := s.drill.live, s.drill.checked
	s.drill.mu.Unlock()
	if !due {
		return nil
	}
	on := onFn != nil && onFn()
	if !on && !live && checked {
		return nil
	}
	if err := s.followDrill(ctx, on, now); err != nil {
		return err
	}
	if !on {
		// What the drill left in the list would stay there for ever:
		// nothing follows it any more.
		if err := s.drillOff(ctx); err != nil {
			return err
		}
	} else if err := s.planDrill(ctx, now); err != nil {
		return err
	}
	s.drill.mu.Lock()
	s.drill.live, s.drill.checked = on, true
	s.drill.mu.Unlock()
	return nil
}

// followDrill ends the drill that runs when it is time.
func (s *Service) followDrill(ctx context.Context, on bool, now time.Time) error {
	var d openDrill
	err := s.pool.QueryRow(ctx, `SELECT id, started_at, wait_minutes, problem_id FROM mon_drills WHERE ended_at IS NULL`).Scan(&d.id, &d.started, &d.wait, &d.problem)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var acked, resolved *time.Time
	var who string
	gone := d.problem == nil
	if !gone {
		// An acknowledgement ends the drill itself (drillAcknowledged); this
		// is for one that could not. The name is then that of the user, or
		// the one on the first comment: the button in the notification with
		// its channel.
		err := s.pool.QueryRow(ctx, `SELECT p.acknowledged_at, p.resolved_at, coalesce(u.username, p.comments->0->>'user', '')
			FROM mon_problems p LEFT JOIN users u ON u.id = p.acknowledged_by WHERE p.id = $1`, *d.problem).Scan(&acked, &resolved, &who)
		if errors.Is(err, pgx.ErrNoRows) {
			gone = true
		} else if err != nil {
			return err
		}
	}
	switch {
	case gone:
		return s.endDrill(ctx, d, DrillStopped, "", now)
	case acked != nil:
		return s.endDrill(ctx, d, DrillAcknowledged, who, now)
	case resolved != nil, !on:
		// Closed without an acknowledgement, or the plugin was turned off.
		return s.endDrill(ctx, d, DrillStopped, "", now)
	case !now.Before(d.started.Add(time.Duration(d.wait) * time.Minute)):
		return s.endDrill(ctx, d, DrillMissed, "", now)
	}
	return nil
}

// drillSteps gives the highest step of an alert action that was sent for the
// problem of a drill; 0 when no action sent anything.
func (s *Service) drillSteps(ctx context.Context, problem uuid.UUID) (int, error) {
	var steps int
	err := s.pool.QueryRow(ctx, `SELECT coalesce(max(step) + 1, 0) FROM mon_action_runs WHERE problem_id = $1`, problem).Scan(&steps)
	return steps, err
}

// drillAcknowledged ends the drill whose problem was just acknowledged: at
// once, and with the name of who did it. The engine would only see it in
// its next look, and has the comments of the problem to go by for a name.
func (s *Service) drillAcknowledged(ctx context.Context, problem uuid.UUID, who string) {
	var d openDrill
	err := s.pool.QueryRow(ctx, `SELECT id, started_at, wait_minutes, problem_id FROM mon_drills WHERE ended_at IS NULL AND problem_id = $1`, problem).
		Scan(&d.id, &d.started, &d.wait, &d.problem)
	if errors.Is(err, pgx.ErrNoRows) {
		// Not the drill that runs: the problem of a missed drill, or a
		// drill that ended.
		return
	}
	if err == nil {
		err = s.endDrill(ctx, d, DrillAcknowledged, who, drillNow())
	}
	if err != nil {
		// The engine ends it in its next look.
		s.log.Warn("monitoring: ending the acknowledged drill failed", "err", err)
	}
}

// drillFollowUp gives who hears that the drill is over: the channels that
// heard of it, as for a problem of a trigger.
func (s *Service) drillFollowUp(ctx context.Context, tx pgx.Tx, id uuid.UUID, _ int) route {
	return s.routeFollowUp(ctx, tx, id, false)
}

// endDrill ends the drill and its problem, and keeps how it went. An
// acknowledgement and the engine can come here for the same drill at the
// same moment: the first one ends it, the other finds nothing to do.
func (s *Service) endDrill(ctx context.Context, d openDrill, outcome, who string, now time.Time) error {
	steps := 0
	if d.problem != nil {
		// How far the alert actions got, before the problem ends.
		var err error
		if steps, err = s.drillSteps(ctx, *d.problem); err != nil {
			return err
		}
	}
	took := now.Sub(d.started)
	if took < 0 {
		took = 0
	}
	minutes := int(took.Minutes())
	// why is for the event log; note is what the message that the drill is
	// over adds for who heard of it.
	var why, closed, note string
	var seconds *int
	follow := s.drillFollowUp
	switch outcome {
	case DrillAcknowledged:
		sec := int(took.Seconds())
		seconds = &sec
		if who == "" {
			who = "iemand"
		}
		why = fmt.Sprintf("bevestigd door %s na %d min", who, minutes)
		note = fmt.Sprintf("De oefening is bevestigd door %s na %d min.", who, minutes)
		if minutes < 1 {
			note = fmt.Sprintf("De oefening is bevestigd door %s binnen de minuut.", who)
		}
	case DrillMissed:
		why = fmt.Sprintf("niet bevestigd binnen %d minuten", d.wait)
		note = fmt.Sprintf("Niemand bevestigde de oefening binnen %d minuten: de meldketen is niet bewezen.", d.wait)
	default:
		// Nobody hears of it: the drill was not held.
		why = "de oefening is gestopt"
		closed, follow = why, nil
	}
	// The row of the drill stays locked until its problem has ended, so a
	// drill ends once and in one way.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var open bool
	if err := tx.QueryRow(ctx, `SELECT true FROM mon_drills WHERE id = $1 AND ended_at IS NULL FOR UPDATE`, d.id).Scan(&open); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if _, err := s.resolveExternal(ctx, SourceDrill, drillKey, why, closed, note, follow); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE mon_drills SET ended_at = $2, outcome = $3, acknowledged_by = $4, ack_seconds = $5, steps = $6 WHERE id = $1`,
		d.id, now, outcome, who, seconds, steps); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	payload := map[string]any{"outcome": outcome, "minutes": minutes, "steps": steps}
	if outcome == DrillAcknowledged {
		payload["by"] = who
	}
	s.audit(ctx, events.System(), "mon_drill", d.id, EventDrillEnded, payload)
	switch outcome {
	case DrillMissed:
		// The moment of the drill, on the clock the settings are in.
		loc := time.UTC
		if st, err := s.DrillSettings(ctx); err == nil {
			if l, err := maintenanceZone(st.Timezone); err == nil {
				loc = l
			}
		}
		detail := fmt.Sprintf("De oefening van %s is niet bevestigd binnen %d minuten. Kijk na of je meldingen aankomen: Monitoring → Alarmacties toont wat er verstuurd is",
			d.started.In(loc).Format("2006-01-02 15:04"), d.wait)
		_, _, err := s.OpenExternal(ctx, External{Source: SourceDrill, Key: drillMissedKey, Name: drillMissedName, Detail: detail,
			Severity: 2, NoEnd: true, Quiet: drillMissedQuiet})
		return err
	case DrillAcknowledged:
		// The chain is proven again.
		const proven = "een latere oefening is bevestigd"
		_, err := s.ResolveExternal(ctx, SourceDrill, drillMissedKey, proven, "", false)
		return err
	}
	return nil
}

// drillOff ends what the drill left in the list when the plugin is off, and
// forgets from when its weekly moments counted.
func (s *Service) drillOff(ctx context.Context) error {
	const why = "de plugin Vaste oefening van de meldketen staat uit"
	for _, key := range []string{drillKey, drillMissedKey} {
		if _, err := s.ResolveExternal(ctx, SourceDrill, key, why, why, false); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM mon_settings WHERE key = $1`, drillFromKey)
	return err
}

// planDrill starts the drill of the week when its moment came: not for a
// moment from before the plugin was turned on or the settings were saved,
// not more than drillLate after it, and once.
func (s *Service) planDrill(ctx context.Context, now time.Time) error {
	st, from, err := s.drillState(ctx)
	if err != nil {
		return err
	}
	if from.IsZero() {
		// The plugin was turned on: the weekly moments count from here.
		return s.setDrillFrom(ctx, now)
	}
	at, err := st.moment(now)
	if err != nil {
		// Settings that no longer hold, a time zone the server lost for
		// instance: no drill, and the page shows no next moment.
		return nil
	}
	if !at.After(from) || now.Sub(at) >= drillLate {
		return nil
	}
	var done bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mon_drills WHERE planned AND started_at >= $1)`, at).Scan(&done); err != nil || done {
		return err
	}
	_, err = s.startDrill(ctx, events.System(), st, true, now)
	return err
}
