// Package meldcontext is the plugin meldcontext: an alert names what changed
// shortly before on its node or cluster, and where the runbook of that
// system is.
//
// ClusterForge carries out most changes itself and has them in its logbook;
// what happens on a node outside ClusterForge is in the journal of its
// agent. The analysis of an incident (package whatbroke) ranks those changes
// against the start of a problem. This plugin asks that analysis the same
// question for one alert and puts the answer below its text, so the first
// thing to check arrives together with the alert.
//
// It only reads, and an alert never fails because of it: when the lookup
// fails or takes more than a few seconds, the alert goes out as it is.
package meldcontext

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/journal"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/whatbroke"
)

// Plugin is the key in the catalog of the plugins.
const Plugin = "meldcontext"

const (
	// Window is how long before the first sign of a problem a change still
	// counts as shortly before.
	Window = 30 * time.Minute
	// MaxChanges is how many changes one alert names.
	MaxChanges = 3
	// maxText bounds the text of one change, in characters.
	maxText = 160
	// perMinute bounds how many alerts a minute get their changes looked
	// up. In a storm the rest goes out with the runbook only.
	perMinute = 30
	// lookup bounds the time one alert may take.
	lookup = 3 * time.Second
	// pause is how long alerts go out as they are after a lookup ran out
	// of time: a slow database holds up a round of alerts only once.
	pause = time.Minute
	// lead is how far before the alert the timeline starts: the window,
	// and the time before the start of an incident in which its analysis
	// looks for the first sign.
	lead = Window + 20*time.Minute
)

// Service reads what an alert is about and what changed there.
type Service struct {
	pool  *pgxpool.Pool
	q     *store.Queries
	audit *audit.Service
	log   *slog.Logger

	// On says whether the plugin is on; nil is off.
	On func() bool
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Loc is the time zone of the times in the lines; nil is time.Local.
	Loc *time.Location
	// Timeout bounds the time one alert may take; zero is three seconds.
	Timeout time.Duration

	mu          sync.Mutex
	used        []time.Time
	pausedUntil time.Time
}

// New makes the service; it does nothing until On says the plugin is on.
func New(pool *pgxpool.Pool, log *slog.Logger) *Service {
	q := store.New(pool)
	return &Service{pool: pool, q: q, audit: audit.NewService(q), log: log}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) loc() *time.Location {
	if s.Loc != nil {
		return s.Loc
	}
	return time.Local
}

// paused says whether a lookup ran out of time less than a minute ago.
func (s *Service) paused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now().Before(s.pausedUntil)
}

// failed logs a lookup that failed, and starts the pause when it ran out
// of time.
func (s *Service) failed(ctx context.Context, what string, m notify.Message, err error) {
	s.log.Warn("alert context: "+what+" failed", "event", m.Event, "err", err)
	if ctx.Err() != nil {
		s.mu.Lock()
		s.pausedUntil = s.now().Add(pause)
		s.mu.Unlock()
	}
}

// allow says whether one more lookup fits in this minute.
func (s *Service) allow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	keep := s.used[:0]
	for _, t := range s.used {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	s.used = keep
	if len(s.used) >= perMinute {
		return false
	}
	s.used = append(s.used, now)
	return true
}

// alert says whether m tells that a problem is going on: not its end, not
// an acknowledgement, and not a message without a problem of its own, such
// as a failed task or a daily overview.
func alert(m notify.Message) bool {
	return m.Key != "" && !m.Resolve && (m.Level == "warning" || m.Level == "critical")
}

// Lines gives the lines that come below the text of m, in the language of
// the server: the changes shortly before its problem began, or that there
// were none, and the address of the runbook. link is the address of ClusterForge; without it
// there is no runbook line. It gives nothing when the plugin is off, when
// m is no alert about a problem, when ClusterForge does not know which node
// or cluster m is about, or in the minute after a lookup ran out of time.
func (s *Service) Lines(ctx context.Context, m notify.Message, link string) []string {
	if s.On == nil || !s.On() || !alert(m) || s.paused() {
		return nil
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = lookup
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	sub, err := s.about(ctx, m)
	if err != nil {
		s.failed(ctx, "finding the subject", m, err)
		return nil
	}
	if len(sub.list) == 0 {
		return nil
	}
	lang := locale.Server()
	var out []string
	// A reminder stays short: its channels got the changes with the alert
	// it repeats. A next step of an alert action and an incident that got
	// worse can be the first that someone hears of the problem.
	if !m.Reminder && s.allow() {
		lines, err := s.changes(ctx, sub, lang)
		if err != nil {
			s.failed(ctx, "reading the changes before the alert", m, err)
		} else {
			out = lines
		}
	}
	if l := runbook(link, sub.slug, lang); l != "" {
		out = append(out, l)
	}
	return out
}

// subject is what an alert is about.
type subject struct {
	// list is what the analysis takes as broken.
	list []whatbroke.Subject
	// incident is the incident of the alert, or nil.
	incident uuid.UUID
	// started is when the problem began.
	started time.Time
	// slug is the cluster whose runbook the alert names; empty when the
	// alert is about no cluster or about more than one.
	slug string
}

// about finds the node or cluster of m, and when its problem began. An
// alert of the monitoring carries the cluster of its host and the id of its
// problem; the node and the start come from that problem.
func (s *Service) about(ctx context.Context, m notify.Message) (subject, error) {
	sub := subject{started: m.At}
	if sub.started.IsZero() {
		sub.started = s.now()
	}
	// An alert that comes later than its problem: a service that failed
	// for an hour, a later step of an alert action.
	if !m.Since.IsZero() && m.Since.Before(sub.started) {
		sub.started = m.Since
	}
	if raw, ok := strings.CutPrefix(m.Key, "incident:"); ok {
		return s.aboutIncident(ctx, raw, sub)
	}
	var node, cluster *uuid.UUID
	if id, err := uuid.Parse(m.Node); err == nil {
		node = &id
	}
	if id, err := uuid.Parse(m.Cluster); err == nil {
		cluster = &id
	}
	if strings.HasPrefix(m.Event, "monitor.") {
		if id, err := uuid.Parse(m.Ref); err == nil {
			var n *uuid.UUID
			var opened time.Time
			err := s.pool.QueryRow(ctx, `SELECT h.node_id, p.opened_at FROM mon_problems p LEFT JOIN mon_hosts h ON h.id = p.host_id
				WHERE p.id = $1`, id).Scan(&n, &opened)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return sub, err
			default:
				if node == nil {
					node = n
				}
				// A problem that was held back first alerts later than it opened.
				if opened.Before(sub.started) {
					sub.started = opened
				}
			}
		}
	}
	if node != nil {
		var name string
		var of *uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT hostname, cluster_id FROM nodes WHERE id = $1`, *node).Scan(&name, &of)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// The node is gone; what is left is its cluster.
			node = nil
		case err != nil:
			return sub, err
		default:
			// Where the node is now, also when the alert named another cluster.
			cluster = of
			sub.list = []whatbroke.Subject{{Type: "node", ID: *node, Name: name, ClusterID: of, Status: "down", Since: sub.started}}
		}
	}
	if cluster == nil {
		return sub, nil
	}
	var name, slug string
	err := s.pool.QueryRow(ctx, `SELECT name, slug FROM clusters WHERE id = $1`, *cluster).Scan(&name, &slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return sub, nil
	}
	if err != nil {
		return sub, err
	}
	sub.slug = slug
	if node == nil {
		sub.list = []whatbroke.Subject{{Type: "cluster", ID: *cluster, Name: name, Status: "down", Since: sub.started}}
	}
	return sub, nil
}

// aboutIncident takes the subjects of an incident, as its own analysis
// does, and its start.
func (s *Service) aboutIncident(ctx context.Context, raw string, sub subject) (subject, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return sub, nil
	}
	inc, err := s.q.GetIncident(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return sub, nil
	}
	if err != nil {
		return sub, err
	}
	rows, err := s.q.ListIncidentSubjectsOf(ctx, []uuid.UUID{id})
	if err != nil {
		return sub, err
	}
	sub.list, sub.incident, sub.started = whatbroke.SubjectsOf(rows), id, inc.StartedAt
	// The runbook of the cluster, when the incident is about one cluster.
	clusters := map[uuid.UUID]bool{}
	for _, r := range rows {
		switch {
		case r.SubjectType == "cluster":
			clusters[r.SubjectID] = true
		case r.ClusterID != nil:
			clusters[*r.ClusterID] = true
		}
	}
	if len(clusters) != 1 {
		return sub, nil
	}
	for c := range clusters {
		err := s.pool.QueryRow(ctx, `SELECT slug FROM clusters WHERE id = $1`, c).Scan(&sub.slug)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return sub, err
		}
	}
	return sub, nil
}

// changes asks the analysis of an incident what changed before the problem
// of sub, and gives the lines: a heading and the changes, the most likely
// cause first, or one line that says nothing changed.
func (s *Service) changes(ctx context.Context, sub subject, lang string) ([]string, error) {
	w, err := whatbroke.LoadWorld(ctx, s.q)
	if err != nil {
		return nil, err
	}
	// An alert is about one problem with a known start: what happened
	// after that is an answer to it, not a cause. An incident gathers its
	// symptoms, and its analysis looks a minute past its start.
	until := sub.started.Add(time.Second)
	if sub.incident != uuid.Nil {
		until = sub.started.Add(time.Minute)
	}
	scope := whatbroke.ScopeFor(sub.incident, sub.list, w)
	entries, _, err := whatbroke.Timeline(ctx, s.q, s.audit, scope, sub.started.Add(-lead), until, whatbroke.MaxEntries)
	if err != nil {
		return nil, err
	}
	a := whatbroke.Analyze(whatbroke.Input{IncidentID: sub.incident, Started: sub.started, Subjects: sub.list, World: w,
		Entries: entries, AtStart: sub.incident == uuid.Nil})
	return lines(a, s.loc(), lang), nil
}

// lines writes the causes of an analysis that lie in the window before its
// first symptom, in a language.
func lines(a whatbroke.Analysis, loc *time.Location, lang string) []string {
	from := a.FirstSymptom.From.Add(-Window)
	var out []string
	for _, c := range a.Causes {
		if c.Ts.Before(from) {
			continue
		}
		if len(out) == MaxChanges {
			break
		}
		out = append(out, line(c, loc, lang))
	}
	if len(out) == 0 {
		return []string{locale.Translate(lang, "Geen wijziging gezien in het half uur voor het probleem.")}
	}
	return append([]string{locale.Translate(lang, "Kort voor het probleem veranderd:")}, out...)
}

// line is one change: the time, the node when the text does not name it,
// and the text of the logbook or the journal. A run of packages or files
// on one node is one change with a count.
func line(c whatbroke.Cause, loc *time.Location, lang string) string {
	// One line: the error of a failed task can hold line ends.
	text := strings.Join(strings.Fields(locale.Translate(lang, c.Summary)), " ")
	if c.Also > 0 {
		// The other lines of a task are steps of the same change, not more
		// changes: no count for those.
		switch c.Run {
		case journal.KindPackage:
			text += " (" + locale.Translate(lang, also(c.Also, "en 1 ander pakket", "en %d andere pakketten")) + ")"
		case journal.KindFile:
			text += " (" + locale.Translate(lang, also(c.Also, "en 1 ander bestand", "en %d andere bestanden")) + ")"
		}
	}
	lead := c.Ts.In(loc).Format("15:04") + " "
	if c.Hostname != "" && !strings.Contains(c.Summary, c.Hostname) {
		lead += c.Hostname + ": "
	}
	return lead + clip(text, maxText)
}

// also says how many more lines a change stands for.
func also(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(many, n)
}

// runbook is the line with the address of the runbook of a cluster.
func runbook(link, slug, lang string) string {
	link = strings.TrimRight(strings.TrimSpace(link), "/")
	if link == "" || slug == "" {
		return ""
	}
	return locale.Translate(lang, "Draaiboek") + ": " + link + "/documentatie?cluster=" + url.QueryEscape(slug) + "&hoofdstuk=draaiboek"
}

// clip cuts a text to at most n characters, marking that it was cut.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
