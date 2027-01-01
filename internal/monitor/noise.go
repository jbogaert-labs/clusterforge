package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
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
	// DeadmanChannels are the ntfy channels that carry the switch; empty is
	// every ntfy channel.
	DeadmanChannels []string `json:"deadman_channels"`
	// NewHostMode is the mode a new host starts in (HostModes). Empty
	// follows Zabbix: zabbix while it is in use, otherwise cf.
	NewHostMode string `json:"new_host_mode"`
}

// DefaultSettings are used until someone saves others.
var DefaultSettings = Settings{AutocloseDays: 14, GroupThreshold: 3, NoiseReport: true, TestShift: -1, VIPShift: 1, DeadmanMinutes: 15, DeadmanChannels: []string{}}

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
	if st.NewHostMode != "" && !slices.Contains(HostModes, st.NewHostMode) {
		return Settings{}, invalid("stand van een nieuwe host: zabbix, both, cf of leeg")
	}
	if len(st.DeadmanChannels) > 50 {
		return Settings{}, invalid("dead man's switch: hoogstens 50 kanalen")
	}
	if st.DeadmanChannels == nil {
		st.DeadmanChannels = []string{}
	}
	old, err := s.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		settingsKey, js(st)); err != nil {
		return Settings{}, err
	}
	// Other channels: what is scheduled on a channel that no longer takes
	// part would arrive as a false alarm. The next round, within a minute,
	// schedules it again on the channels that do.
	if st.DeadmanMinutes == 0 || !slices.Equal(old.DeadmanChannels, st.DeadmanChannels) {
		s.stopHeartbeat(ctx)
	}
	s.auditName(ctx, actor, "mon_settings", settingsKey, EventSettingsSaved, map[string]any{
		"autoclose_days": st.AutocloseDays, "group_threshold": st.GroupThreshold, "noise_report": st.NoiseReport,
		"test_shift": st.TestShift, "vip_shift": st.VIPShift, "deadman_minutes": st.DeadmanMinutes,
		"deadman_channels": len(st.DeadmanChannels), "new_host_mode": st.NewHostMode,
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

// groupState is a group alert that is still open (mon_groups). It lives in
// the database only, so a restart or another node goes on with it.
type groupState struct {
	trigger uuid.UUID
	// key names the group in its events, from the alert to the end.
	key      string
	name     string
	severity int
	cluster  *uuid.UUID
	opened   time.Time
}

const groupCols = `g.trigger_id, g.key, g.name, g.severity, g.cluster_id, g.opened_at`

func scanGroup(row pgx.Row, more ...any) (groupState, error) {
	var g groupState
	err := row.Scan(append([]any{&g.trigger, &g.key, &g.name, &g.severity, &g.cluster, &g.opened}, more...)...)
	return g, err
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
	if len(order) == 0 {
		return nil
	}
	groups, err := s.groups(ctx, `true`)
	if err != nil {
		return err
	}
	for _, tid := range order {
		list := byTrigger[tid]
		total := len(alerting[tid]) + len(list)
		i := slices.IndexFunc(groups, func(g groupState) bool { return g.trigger == tid })
		if i < 0 && (set.GroupThreshold == 0 || total < set.GroupThreshold) {
			for _, p := range list {
				if _, err := s.openProblem(ctx, cfg, p.h, p.t, p.severity, p.last, "", now); err != nil {
					return err
				}
			}
			continue
		}
		var g groupState
		if i >= 0 {
			g = groups[i]
		} else {
			t := list[0].t
			g = groupState{trigger: tid, key: tid.String() + ":" + uuid.NewString(), name: groupName(t), severity: t.severity,
				cluster: list[0].h.clusterID, opened: now}
			for _, p := range list[1:] {
				if g.cluster != nil && (p.h.clusterID == nil || *p.h.clusterID != *g.cluster) {
					g.cluster = nil
				}
			}
		}
		var hosts []string
		subjects := make([]alertSubject, 0, len(list))
		for _, p := range list {
			hosts = append(hosts, p.h.name)
			sub := alertSubject{clusterID: p.h.clusterID, tags: p.h.allTags(), name: g.name, severity: p.severity}
			if !p.h.isCluster {
				sub.host = &p.h.id
			}
			subjects = append(subjects, sub)
		}
		sort.Strings(hosts)
		// The alert first: when opening the problems fails halfway, the next
		// round alerts about the rest again instead of never.
		if err := s.alertGroup(ctx, g, total, hosts, subjects, now); err != nil {
			return err
		}
		supp := fmt.Sprintf("%s: %s op %d hosts", groupedPrefix, g.name, total)
		for _, p := range list {
			if _, err := s.openProblem(ctx, cfg, p.h, p.t, p.severity, p.last, supp, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// groups gives the open groups that match where.
func (s *Service) groups(ctx context.Context, where string) ([]groupState, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+groupCols+` FROM mon_groups g WHERE `+where)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []groupState
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// alertGroup keeps the group and where it is in the alert actions, and
// writes its alert, all in one transaction.
func (s *Service) alertGroup(ctx context.Context, g groupState, count int, hosts []string, subjects []alertSubject, now time.Time) error {
	payload := map[string]any{"notify": false, "count": count, "hosts": hosts}
	var runs []groupRun
	if notifies(g.severity, "") {
		var r route
		r, runs = s.routeGroup(ctx, subjects)
		r.apply(payload)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO mon_groups (trigger_id, key, name, severity, cluster_id, opened_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
			g.trigger, g.key, g.name, g.severity, g.cluster, g.opened); err != nil {
			return err
		}
		for _, r := range runs {
			var sent *time.Time
			if r.step >= 0 {
				sent = &now
			}
			if _, err := tx.Exec(ctx, `INSERT INTO mon_group_runs (trigger_id, action_id, step, last_sent, sent_channels, sent_all, started_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`, g.trigger, r.action, r.step, sent, r.channels, r.all, now); err != nil {
				return err
			}
		}
		return s.groupEvent(ctx, tx, EventProblemGrouped, g, payload)
	})
}

// endGroups closes the group alerts whose trigger has no open problem left.
// The end goes to the channels that heard about the group.
func (s *Service) endGroups(ctx context.Context) error {
	groups, err := s.groups(ctx, `NOT EXISTS (SELECT 1 FROM mon_problems p WHERE p.trigger_id = g.trigger_id AND p.resolved_at IS NULL)`)
	if err != nil {
		return err
	}
	for _, g := range groups {
		payload := map[string]any{"notify": false}
		if notifies(g.severity, "") {
			s.routeGroupEnd(ctx, g).apply(payload)
		}
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `DELETE FROM mon_groups WHERE trigger_id = $1 AND key = $2`, g.trigger, g.key)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			return s.groupEvent(ctx, tx, EventGroupResolved, g, payload)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) groupEvent(ctx context.Context, tx pgx.Tx, action string, g groupState, payload map[string]any) error {
	if s.ev == nil {
		return nil
	}
	payload["group"], payload["name"], payload["severity"] = g.key, g.name, g.severity
	return s.ev.Write(ctx, store.New(tx), events.Event{Actor: events.System(), SubjectType: "mon_group", SubjectID: g.key,
		ClusterID: g.cluster, Action: action, Payload: payload})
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
		WHERE p.opened_at > now() - make_interval(days => $1) AND p.source = ''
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
