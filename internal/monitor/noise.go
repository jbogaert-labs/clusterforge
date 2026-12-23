package monitor

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Noise management (phase 1 PR 5). Zabbix sent the same complaint 58
// times, once per node; here
//   - a trigger that fires on many hosts at once alerts once, as a group;
//   - a trigger, host or cluster can be muted until a moment;
//   - a problem whose value has not changed for AutocloseDays closes by
//     itself (and only opens again after the trigger was OK once);
//   - every Monday a noise report lists the triggers that fire most often
//     without anyone acting on them.

// More events of the plugin.
const (
	EventProblemGrouped = "monitor.problem_grouped"
	EventGroupResolved  = "monitor.group_resolved"
	EventMuteSaved      = "monitor.mute_saved"
	EventMuteDeleted    = "monitor.mute_deleted"
	EventSettingsSaved  = "monitor.settings_saved"
	EventNoiseReport    = "monitor.noise_report"
)

// groupedPrefix marks a problem that alerted as part of a group.
const groupedPrefix = "samengevoegd"

// Settings are the noise settings of the plugin.
type Settings struct {
	// AutocloseDays closes a problem whose last value did not change for
	// this many days; 0 is off.
	AutocloseDays int `json:"autoclose_days"`
	// GroupThreshold: from this many hosts with the same trigger open, one
	// alert for all; 0 is off.
	GroupThreshold int `json:"group_threshold"`
	// NoiseReport sends the weekly noise report (Monday morning).
	NoiseReport bool `json:"noise_report"`
	// TestShift changes the severity of problems in a test or lab cluster
	// (-2 to 0); VIPShift that of problems on the VIP holder (0 to 2).
	TestShift int `json:"test_shift"`
	VIPShift  int `json:"vip_shift"`
	// DeadmanMinutes is the dead man's switch (selfmon.go): after this many
	// minutes without a monitoring round the ntfy channels get an alarm; 0
	// is off.
	DeadmanMinutes int `json:"deadman_minutes"`
}

// DefaultSettings are used until someone saves others.
var DefaultSettings = Settings{AutocloseDays: 14, GroupThreshold: 3, NoiseReport: true, TestShift: -1, VIPShift: 1, DeadmanMinutes: 15}

const settingsKey = "settings"

// Settings reads the settings.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, settingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultSettings, nil
	}
	if err != nil {
		return Settings{}, err
	}
	st := DefaultSettings
	unjs(raw, &st)
	return st, nil
}

// SaveSettings changes the settings.
func (s *Service) SaveSettings(ctx context.Context, actor events.Actor, st Settings) (Settings, error) {
	if st.AutocloseDays < 0 || st.AutocloseDays > 365 {
		return Settings{}, invalid("vanzelf sluiten: 0 (uit) tot 365 dagen")
	}
	if st.GroupThreshold < 0 || st.GroupThreshold == 1 || st.GroupThreshold > 1000 {
		return Settings{}, invalid("samenvoegen: 0 (uit) of vanaf 2 hosts")
	}
	if st.TestShift < -2 || st.TestShift > 0 {
		return Settings{}, invalid("ernst in testclusters: -2 tot 0")
	}
	if st.VIPShift < 0 || st.VIPShift > 2 {
		return Settings{}, invalid("ernst op de VIP-houder: 0 tot 2")
	}
	if st.DeadmanMinutes != 0 && (st.DeadmanMinutes < 5 || st.DeadmanMinutes > 1440) {
		return Settings{}, invalid("dead man's switch: 0 (uit) of 5 tot 1440 minuten")
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		settingsKey, js(st)); err != nil {
		return Settings{}, err
	}
	if st.DeadmanMinutes == 0 {
		s.stopHeartbeat(ctx)
	}
	s.auditName(ctx, actor, "mon_settings", settingsKey, EventSettingsSaved, map[string]any{
		"autoclose_days": st.AutocloseDays, "group_threshold": st.GroupThreshold, "noise_report": st.NoiseReport,
		"test_shift": st.TestShift, "vip_shift": st.VIPShift, "deadman_minutes": st.DeadmanMinutes,
	})
	return st, nil
}

// --- mutes -------------------------------------------------------------------------

// Mute silences alerts until a moment. Every target that is set must
// match.
type Mute struct {
	ID          uuid.UUID  `json:"id"`
	TriggerID   *uuid.UUID `json:"trigger_id"`
	TriggerName string     `json:"trigger_name"`
	HostID      *uuid.UUID `json:"host_id"`
	HostName    string     `json:"host_name"`
	ClusterID   *uuid.UUID `json:"cluster_id"`
	ClusterName string     `json:"cluster_name"`
	Until       time.Time  `json:"until"`
	Reason      string     `json:"reason"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
}

// MuteInput is what a user sends to mute.
type MuteInput struct {
	TriggerID *uuid.UUID `json:"trigger_id"`
	HostID    *uuid.UUID `json:"host_id"`
	ClusterID *uuid.UUID `json:"cluster_id"`
	Until     time.Time  `json:"until"`
	Reason    string     `json:"reason"`
}

// ListMutes gives the mutes that are still running.
func (s *Service) ListMutes(ctx context.Context) ([]Mute, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id, m.trigger_id, coalesce(t.name, ''), m.host_id, coalesce(h.name, ''), m.cluster_id, coalesce(c.name, ''),
		m.until, m.reason, m.created_by, m.created_at
		FROM mon_mutes m
		LEFT JOIN mon_triggers t ON t.id = m.trigger_id
		LEFT JOIN mon_hosts h ON h.id = m.host_id
		LEFT JOIN clusters c ON c.id = m.cluster_id
		WHERE m.until > now() ORDER BY m.until`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mute{}
	for rows.Next() {
		var m Mute
		if err := rows.Scan(&m.ID, &m.TriggerID, &m.TriggerName, &m.HostID, &m.HostName, &m.ClusterID, &m.ClusterName,
			&m.Until, &m.Reason, &m.CreatedBy, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateMute mutes until in.Until (at most a year ahead).
func (s *Service) CreateMute(ctx context.Context, actor events.Actor, user string, in MuteInput) (Mute, error) {
	if in.TriggerID == nil && in.HostID == nil && in.ClusterID == nil {
		return Mute{}, invalid("kies wat je dempt: een trigger, een host of een cluster")
	}
	if !in.Until.After(time.Now()) {
		return Mute{}, invalid("dempen tot een moment in de toekomst")
	}
	if in.Until.After(time.Now().AddDate(1, 0, 0)) {
		return Mute{}, invalid("dempen kan hoogstens een jaar")
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) > 500 {
		return Mute{}, invalid("reden te lang (hoogstens 500 tekens)")
	}
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO mon_mutes (trigger_id, host_id, cluster_id, until, reason, created_by) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		in.TriggerID, in.HostID, in.ClusterID, in.Until, in.Reason, user).Scan(&id)
	if err != nil {
		return Mute{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_mute", id, EventMuteSaved, map[string]any{"until": in.Until, "reason": in.Reason})
	list, err := s.ListMutes(ctx)
	if err != nil {
		return Mute{}, err
	}
	for _, m := range list {
		if m.ID == id {
			return m, nil
		}
	}
	return Mute{}, ErrNotFound
}

// DeleteMute ends a mute now.
func (s *Service) DeleteMute(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM mon_mutes WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.audit(ctx, actor, "mon_mute", id, EventMuteDeleted, nil)
	return nil
}

type activeMute struct {
	trigger, host, cluster *uuid.UUID
	until                  time.Time
	reason                 string
}

type muteSet []activeMute

func (s *Service) activeMutes(ctx context.Context, now time.Time) (muteSet, error) {
	rows, err := s.pool.Query(ctx, `SELECT trigger_id, host_id, cluster_id, until, reason FROM mon_mutes WHERE until > $1`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out muteSet
	for rows.Next() {
		var m activeMute
		if err := rows.Scan(&m.trigger, &m.host, &m.cluster, &m.until, &m.reason); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// reason gives why a trigger on a host is muted, or "".
func (ms muteSet) reason(trigger uuid.UUID, h *engHost) string {
	for _, m := range ms {
		if m.trigger != nil && *m.trigger != trigger {
			continue
		}
		if m.host != nil && *m.host != h.id {
			continue
		}
		if m.cluster != nil && (h.clusterID == nil || *m.cluster != *h.clusterID) {
			continue
		}
		r := suppressMuted + m.until.Format("2006-01-02 15:04")
		if m.reason != "" {
			r += ": " + m.reason
		}
		return r
	}
	return ""
}

// --- grouping ----------------------------------------------------------------------

type pendingOpen struct {
	h          *engHost
	t          *engTrigger
	severity   int
	last       string
	suppressed string
}

// groupState is a group alert that is still open.
type groupState struct {
	key      string
	name     string
	severity int
	cluster  *uuid.UUID
	// lead is the problem that carries the alert actions of the group.
	lead uuid.UUID
}

// groupName is the trigger name without the host in it.
func groupName(t *engTrigger) string {
	n := triggerHostMacro.ReplaceAllString(t.name, "")
	n = strings.Join(strings.Fields(strings.Trim(n, " :-")), " ")
	if n == "" {
		n = t.name
	}
	return n
}

// openPending opens the problems of this round. When a trigger fires on
// GroupThreshold hosts or more (counting those already open), one group
// alert goes out and the problems of this round are recorded as part of
// the group.
func (s *Service) openPending(ctx context.Context, cfg *engConfig, open map[problemKey]openProblem, pending []pendingOpen, set Settings, now time.Time) error {
	alerting := map[uuid.UUID][]string{}
	for k, p := range open {
		if p.suppressed == "" || strings.HasPrefix(p.suppressed, groupedPrefix) {
			alerting[k.trigger] = append(alerting[k.trigger], p.name)
		}
	}
	byTrigger := map[uuid.UUID][]pendingOpen{}
	var order []uuid.UUID
	for _, p := range pending {
		if p.suppressed != "" || !notifies(p.severity, "") {
			if _, err := s.openProblem(ctx, cfg, p.h, p.t, p.severity, p.last, p.suppressed, now); err != nil {
				return err
			}
			continue
		}
		if _, ok := byTrigger[p.t.id]; !ok {
			order = append(order, p.t.id)
		}
		byTrigger[p.t.id] = append(byTrigger[p.t.id], p)
	}
	for _, tid := range order {
		list := byTrigger[tid]
		total := len(alerting[tid]) + len(list)
		s.eng.mu.Lock()
		g, active := s.eng.groups[tid]
		s.eng.mu.Unlock()
		if !active && (set.GroupThreshold == 0 || total < set.GroupThreshold) {
			for _, p := range list {
				if _, err := s.openProblem(ctx, cfg, p.h, p.t, p.severity, p.last, "", now); err != nil {
					return err
				}
			}
			continue
		}
		t := list[0].t
		var hosts []string
		for _, p := range list {
			hosts = append(hosts, p.h.name)
		}
		sort.Strings(hosts)
		if !active {
			g = groupState{key: fmt.Sprintf("%s:%d", tid, now.Unix()), name: groupName(t), severity: t.severity, cluster: list[0].h.clusterID}
			for _, p := range list[1:] {
				if g.cluster != nil && (p.h.clusterID == nil || *p.h.clusterID != *g.cluster) {
					g.cluster = nil
				}
			}
			s.eng.mu.Lock()
			s.eng.groups[tid] = g
			s.eng.mu.Unlock()
		}
		supp := fmt.Sprintf("%s: %s op %d hosts", groupedPrefix, g.name, total)
		subjects := make([]alertSubject, 0, len(list))
		for _, p := range list {
			id, err := s.openProblem(ctx, cfg, p.h, p.t, p.severity, p.last, supp, now)
			if err != nil {
				return err
			}
			// The first problem of the group carries its alert actions, so
			// the group escalates and reminds like a single problem.
			if g.lead == uuid.Nil && id != uuid.Nil {
				g.lead = id
				// The key follows from the lead, so it is the same after a
				// restart (loadGroups) and the end of the group matches.
				g.key = groupKey(tid, id)
				s.eng.mu.Lock()
				s.eng.groups[tid] = g
				s.eng.mu.Unlock()
			}
			subjects = append(subjects, alertSubject{host: &p.h.id, clusterID: p.h.clusterID, tags: p.h.allTags(), name: g.name, severity: p.severity})
		}
		s.groupEvent(ctx, EventProblemGrouped, g, total, hosts, subjects)
	}
	return nil
}

// endGroups closes the group alerts whose trigger has no open problem left.
func (s *Service) endGroups(ctx context.Context) error {
	s.eng.mu.Lock()
	ids := make([]uuid.UUID, 0, len(s.eng.groups))
	for id := range s.eng.groups {
		ids = append(ids, id)
	}
	s.eng.mu.Unlock()
	for _, id := range ids {
		var n int
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM mon_problems WHERE trigger_id = $1 AND resolved_at IS NULL`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		s.eng.mu.Lock()
		g := s.eng.groups[id]
		delete(s.eng.groups, id)
		s.eng.mu.Unlock()
		s.groupEvent(ctx, EventGroupResolved, g, 0, nil, nil)
	}
	return nil
}

// loadGroups finds the groups that were open before a restart.
func (s *Service) loadGroups(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (p.trigger_id) p.trigger_id, t.name, p.severity, p.opened_at, p.id
		FROM mon_problems p JOIN mon_triggers t ON t.id = p.trigger_id
		WHERE p.resolved_at IS NULL AND p.suppressed LIKE $1
		ORDER BY p.trigger_id, EXISTS (SELECT 1 FROM mon_action_runs r WHERE r.problem_id = p.id) DESC, p.opened_at`, groupedPrefix+"%")
	if err != nil {
		return err
	}
	defer rows.Close()
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	for rows.Next() {
		var id uuid.UUID
		var name string
		var sev int16
		var at time.Time
		var lead uuid.UUID
		if err := rows.Scan(&id, &name, &sev, &at, &lead); err != nil {
			return err
		}
		if _, ok := s.eng.groups[id]; !ok {
			s.eng.groups[id] = groupState{key: groupKey(id, lead), name: groupName(&engTrigger{name: name}), severity: int(sev), lead: lead}
		}
	}
	return rows.Err()
}

// groupKey identifies a group alert: its trigger and its lead problem.
func groupKey(trigger, lead uuid.UUID) string { return trigger.String() + ":" + lead.String() }

func (s *Service) groupEvent(ctx context.Context, action string, g groupState, count int, hosts []string, subjects []alertSubject) {
	if s.ev == nil {
		return
	}
	payload := map[string]any{"group": g.key, "name": g.name, "severity": g.severity}
	if notifies(g.severity, "") {
		if action != EventProblemGrouped {
			g.lead = uuid.Nil // the end of a group starts no runs
		}
		s.routeGroup(ctx, g, subjects).apply(payload)
	} else {
		payload["notify"] = false
	}
	if action == EventProblemGrouped {
		payload["count"] = count
		payload["hosts"] = hosts
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "mon_group", SubjectID: g.key,
		ClusterID: g.cluster, Action: action, Payload: payload}); err != nil {
		s.log.Warn("monitoring: writing an event failed", "action", action, "err", err)
	}
}

// --- noise report --------------------------------------------------------------------

// NoiseRow is one trigger in the noise report.
type NoiseRow struct {
	TriggerID *uuid.UUID `json:"trigger_id"`
	Name      string     `json:"name"`
	Opened    int        `json:"opened"`
	Hosts     int        `json:"hosts"`
	// Short: resolved by itself within 15 minutes, without anyone acting.
	Short      int     `json:"short"`
	Acked      int     `json:"acked"`
	Autoclosed int     `json:"autoclosed"`
	AvgMinutes float64 `json:"avg_minutes"`
}

// Noise gives the triggers that fired most in the last days, the noisiest
// first: opened often, rarely acknowledged.
func (s *Service) Noise(ctx context.Context, days int) ([]NoiseRow, error) {
	if days <= 0 || days > 90 {
		days = 7
	}
	rows, err := s.pool.Query(ctx, `SELECT p.trigger_id, coalesce(t.name, min(p.name)), count(*), count(DISTINCT p.host_id),
		count(*) FILTER (WHERE p.resolved_at IS NOT NULL AND p.acknowledged_at IS NULL AND p.closed_reason = '' AND p.resolved_at - p.opened_at < interval '15 minutes'),
		count(p.acknowledged_at), count(*) FILTER (WHERE p.closed_reason LIKE 'vanzelf%'),
		coalesce(avg(extract(epoch FROM coalesce(p.resolved_at, now()) - p.opened_at)) / 60, 0)
		FROM mon_problems p LEFT JOIN mon_triggers t ON t.id = p.trigger_id
		WHERE p.opened_at > now() - make_interval(days => $1)
		GROUP BY p.trigger_id, t.name
		ORDER BY count(*) - 2 * count(p.acknowledged_at) DESC, count(*) DESC LIMIT 25`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NoiseRow{}
	for rows.Next() {
		var r NoiseRow
		if err := rows.Scan(&r.TriggerID, &r.Name, &r.Opened, &r.Hosts, &r.Short, &r.Acked, &r.Autoclosed, &r.AvgMinutes); err != nil {
			return nil, err
		}
		r.Name = groupName(&engTrigger{name: r.Name})
		out = append(out, r)
	}
	return out, rows.Err()
}

const noiseReportKey = "noise_report_at"

// maybeNoiseReport writes the weekly noise report on Monday from 08:00
// (server time zone), once a week.
func (s *Service) maybeNoiseReport(ctx context.Context, now time.Time) error {
	if now.Weekday() != time.Monday || now.Hour() < 8 {
		return nil
	}
	st, err := s.Settings(ctx)
	if err != nil || !st.NoiseReport {
		return err
	}
	var last time.Time
	err = s.pool.QueryRow(ctx, `SELECT (value #>> '{}')::timestamptz FROM mon_settings WHERE key = $1`, noiseReportKey).Scan(&last)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if now.Sub(last) < 6*24*time.Hour {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, to_jsonb($2::timestamptz)) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		noiseReportKey, now); err != nil {
		return err
	}
	rows, err := s.Noise(ctx, 7)
	if err != nil {
		return err
	}
	var top []map[string]any
	for _, r := range rows {
		if len(top) == 5 {
			break
		}
		if r.Opened < 3 {
			continue
		}
		top = append(top, map[string]any{"name": r.Name, "opened": r.Opened, "hosts": r.Hosts, "acked": r.Acked, "short": r.Short})
	}
	if s.ev == nil {
		return nil
	}
	return s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "mon_settings", SubjectID: noiseReportKey,
		Action: EventNoiseReport, Payload: map[string]any{"top": top, "notify": len(top) > 0}})
}
