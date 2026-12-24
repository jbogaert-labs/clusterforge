package cronjobs

// Missed runs (plugin takenbewaking). A scheduled task that did not run on
// time gets missed_at, and the incidents open on that as they do on a task
// that failed. The server decides it at every read of a node, from what the
// node itself reports, and it prefers saying nothing over a false alarm:
//
//   - A timer: systemd tells when it will run next. The server keeps that
//     promise, and when the moment has passed without a run, the run is
//     missed. That is the timer of a machine that was off at that moment
//     and does not catch up, and a timer that is enabled but stopped.
//   - A line of cron: the server knows the schedule, the time zone the node
//     reads it in and the last run cron logged. When that run sits on a
//     moment of the schedule, the next moment is known, and a task that did
//     not start then is missed. A task of which no run was ever seen is
//     left alone: nothing shows that its runs can be seen at all. So is a
//     task on a node whose agent does not tell its time zone.
//   - A managed job: the scheduled moment at which no node started it, as
//     the screen already shows.
//
// Only a run that was due while the server watched the task counts: a task
// that was off, a node that was out of service and a plugin that was off
// leave nothing behind. A task stays missed until it runs again.

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/cronexpr"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// MissedPlugin is the key of the plugin that watches for missed runs.
const MissedPlugin = "takenbewaking"

// timerSlack is how much before the promised moment the run of a timer may
// be reported and still count for it. systemd never starts a timer early;
// this only covers times that were cut to the second.
const timerSlack = 5 * time.Second

// carried is what the server remembers of a found task between two reads.
type carried struct {
	// Seen is the latest run ever reported.
	Seen *time.Time
	// Since is when the server began to watch the task, without a break
	// since. A run that was due before it does not count: the task can have
	// been off then, or not there at all.
	Since *time.Time
	// Due is, for a timer, the next run systemd promised; nil once that
	// moment was judged.
	Due *time.Time
	// Missed is the run that did not happen; nil when the task is fine.
	Missed *time.Time
}

// watched says whether missed runs of this task count: a task that is on,
// that the administrator made himself, and that is not the timer of a
// managed job (the job itself is watched).
func watched(e protocol.CronEntry) bool {
	return e.Enabled && e.Package == "" && !e.ClusterForge
}

// reading is what a read of a node says about the node itself.
type reading struct {
	// Now is the moment of the read on the node's own clock: the times a
	// node reports are compared with that clock, not the server's.
	Now time.Time
	// Zone is the time zone the node keeps; nil when the server cannot
	// tell.
	Zone *time.Location
	// Journal says whether the agent could read the journal this time.
	Journal bool
	// On says whether the plugin is on.
	On bool
	// Active says whether the node is in service now, and InService since
	// when at the earliest, on the node's clock. Work on a node makes its
	// tasks miss runs: while it lasts nothing is judged, and a run that was
	// due then does not count afterwards.
	Active    bool
	InService time.Time
}

// judge decides what to remember of task e after the read r. old is what
// the previous read left.
func judge(old carried, e protocol.CronEntry, r reading) carried {
	st := carried{Seen: laterOf(old.Seen, e.LastRun)}
	if !r.On || !watched(e) {
		return st
	}
	st.Since, st.Due, st.Missed = old.Since, old.Due, old.Missed
	if st.Since == nil {
		st.Since = &r.Now
	}
	if r.InService.After(*st.Since) {
		st.Since = &r.InService
	}
	if st.Due != nil && st.Due.Before(*st.Since) {
		// A promise for a moment at which the task was not watched.
		st.Due = nil
	}
	if e.LastRun != nil && (old.Seen == nil || e.LastRun.After(*old.Seen)) {
		// It ran again: what was missed is over.
		st.Missed = nil
	}
	if !r.Active {
		return st
	}
	switch e.Source {
	case protocol.CronSourceTimer:
		judgeTimer(&st, e, r.Now)
	case protocol.CronSourceCrontab, protocol.CronSourceCronD, protocol.CronSourceUser:
		st.Due = nil
		judgeLine(&st, old, e, r)
	default:
		// run-parts does not log each script of cron.daily and the like:
		// there is nothing to go by.
		st.Due, st.Missed = nil, nil
	}
	return st
}

// judgeTimer holds a timer to the next run systemd promised.
func judgeTimer(st *carried, e protocol.CronEntry, now time.Time) {
	ahead := e.NextRun != nil && e.NextRun.After(now)
	if st.Due != nil {
		switch {
		case e.LastRun != nil && !e.LastRun.Before(st.Due.Add(-timerSlack)):
			// It ran at the promised moment.
			st.Due = nil
		case !now.Before(st.Due.Add(missedGrace)):
			// The first run that did not happen stays: that is when the
			// trouble began.
			if st.Missed == nil {
				st.Missed = st.Due
			}
			st.Due = nil
		case now.Before(*st.Due) && ahead:
			// Still ahead, and systemd can have moved it: a random delay
			// is rolled again on a reload. What it says now counts.
			st.Due = e.NextRun
		}
	}
	// A timer that is stopped promises nothing new, and keeps the promise
	// it made: an enabled timer that does not run is a missed run.
	if st.Due == nil && ahead {
		st.Due = e.NextRun
	}
}

// judgeLine works out from the last run of a line of cron when the next one
// was due.
func judgeLine(st *carried, old carried, e protocol.CronEntry, r reading) {
	now, zone := r.Now, r.Zone
	// cron reads a schedule in the time zone of its node. Read in another
	// one, a job for office hours looks missed every evening.
	//
	// Without the journal there is nothing new to go by, and neither when
	// the agent knows less than the server already saw: it restarted, and
	// the journal no longer goes back to the last run. What was decided
	// stays.
	if zone == nil || !r.Journal || e.LastRun == nil || (old.Seen != nil && e.LastRun.Before(*old.Seen)) {
		return
	}
	sc, err := cronexpr.Parse(e.Schedule)
	if err != nil {
		st.Missed = nil
		return
	}
	// The last run has to sit on a moment of the schedule. It does not
	// around a change of the clock, when another line starts the same
	// command, or when the crontab sets a time zone of its own: then the
	// server cannot tell when the next run was due.
	slot, ok := slotOf(sc, e.LastRun.In(zone))
	if !ok {
		return
	}
	// The next moment after that run, and not before the server watched.
	from := slot
	if st.Since.After(slot) {
		from = st.Since.In(zone)
	}
	due := sc.Next(from)
	if sameWall(due, slot) {
		due = sc.Next(due)
	}
	if !due.IsZero() && !now.Before(due.Add(missedGrace)) && st.Missed == nil {
		st.Missed = &due
	}
}

// slotOf is the scheduled minute a run that started at t belongs to. cron
// starts a job in the first seconds of its minute; a busy node can be a
// minute late.
func slotOf(sc cronexpr.Schedule, t time.Time) (time.Time, bool) {
	m := t.Truncate(time.Minute)
	for _, slot := range []time.Time{m, m.Add(-time.Minute)} {
		if sc.Next(slot.Add(-time.Minute)).Equal(slot) {
			return slot, true
		}
	}
	return time.Time{}, false
}

// laterOf is the later of two times that may be missing.
func laterOf(a, b *time.Time) *time.Time {
	switch {
	case a == nil:
		return b
	case b == nil || !b.After(*a):
		return a
	}
	return b
}

// sameWall says whether two moments read the same on the clock. The night
// the clock goes back an hour comes twice, and cron and systemd start a job
// with a fixed time at only one of the two.
func sameWall(a, b time.Time) bool {
	const wall = "2006-01-02 15:04"
	return !a.Equal(b) && a.Format(wall) == b.Format(wall)
}

// firstComing is the first moment that reads like t on the clock: t itself,
// unless t lies in the time that comes twice the night the clock goes back.
func firstComing(t time.Time) time.Time {
	for _, back := range []time.Duration{time.Hour, 30 * time.Minute} {
		if first := t.Add(-back); sameWall(first, t) {
			return first
		}
	}
	return t
}

// maxZoneName bounds the name of a time zone an agent sends.
const maxZoneName = 64

// nodeZone is the time zone a node keeps, in which its cron reads the
// schedules; nil when the server cannot tell. The agent says how far the
// node is ahead of UTC, and the name of the zone when the node has one. A
// name that does not fit how far ahead the node is (a stale /etc/timezone)
// is not believed. A node without a usable name that is as far ahead as the
// server is taken to keep the server's zone. An agent that says neither is
// an older one.
func nodeZone(res protocol.CronResponse, now time.Time, server *time.Location) *time.Location {
	if res.UTCOffset == nil {
		return nil
	}
	fits := func(l *time.Location) bool {
		_, ahead := now.In(l).Zone()
		return ahead == *res.UTCOffset
	}
	if res.Zone != "" && res.Zone != "Local" && len(res.Zone) <= maxZoneName {
		if l, err := time.LoadLocation(res.Zone); err == nil && fits(l) {
			return l
		}
	}
	if fits(server) {
		return server
	}
	return nil
}

// clockOffset is how far the clock of a node is ahead of the server's.
func clockOffset(n store.ListCronCandidateNodesRow) time.Duration {
	return time.Duration(n.ClockOffsetMs) * time.Millisecond
}

// maxClockOffset is how far the clock of a node may be off for the server
// to judge the runs of a managed job on it: those are compared with the
// schedule on the server's clock.
const maxClockOffset = 2 * time.Minute

// missedOn says whether the plugin is on.
func (s *Service) missedOn() bool { return s.Missed != nil && s.Missed() }

// missedState keeps, per managed job, the missed run that one round saw and
// the next has to confirm.
type missedState struct {
	mu      sync.Mutex
	pending map[uuid.UUID]time.Time
}

// MarkMissed keeps the missed run of every managed job, and clears what the
// plugin left behind when it is off. It runs after every round of reading.
//
// The server only knows the runs the nodes reported. A node that does not
// answer keeps its runs until it is back, so a job is only judged while
// every node that can run it answers, and a missed run has to be seen in
// two rounds: a node that just came back needs a moment to hand in what it
// kept.
func (s *Service) MarkMissed(ctx context.Context) error {
	s.missed.mu.Lock()
	defer s.missed.mu.Unlock()
	if !s.missedOn() {
		s.missed.pending = nil
		if err := s.q.ClearNodeCronsMissed(ctx); err != nil {
			return err
		}
		return s.q.ClearCronJobsMissed(ctx)
	}
	w, err := s.world(ctx)
	if err != nil {
		return err
	}
	jobs, err := s.jobsOf(ctx, w)
	if err != nil {
		return err
	}
	now := s.Now()
	pending := map[uuid.UUID]time.Time{}
	for _, j := range jobs {
		switch {
		case j.MissedAt == nil:
			if j.MissedRunAt == nil {
				continue
			}
			if err := s.q.ClearCronJobMissed(ctx, j.ID); err != nil {
				return err
			}
		case !w.answers(j.ListCronJobsRow, now):
			// What one round saw stays to be confirmed once the nodes
			// answer again, and what was said stays said.
			if at, ok := s.missed.pending[j.ID]; ok {
				pending[j.ID] = at
			}
		default:
			at, seen := s.missed.pending[j.ID]
			if !seen {
				pending[j.ID] = *j.MissedAt
				continue
			}
			pending[j.ID] = at
			if j.MissedRunAt != nil {
				continue
			}
			if err := s.q.SetCronJobMissed(ctx, store.SetCronJobMissedParams{ID: j.ID, MissedAt: &at}); err != nil {
				return err
			}
		}
	}
	s.missed.pending = pending
	return nil
}

// answers says whether every node that can run job j answers now and keeps
// the time.
func (w world) answers(j store.ListCronJobsRow, now time.Time) bool {
	n := 0
	for _, nd := range w.nodes {
		if !onNode(j, nd) {
			continue
		}
		if nd.HeartbeatAt == nil || now.Sub(*nd.HeartbeatAt) > status.HeartbeatLate || clockOffset(nd).Abs() > maxClockOffset {
			return false
		}
		n++
	}
	return n > 0
}
