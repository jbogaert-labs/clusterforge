package cronjobs

import (
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/cronexpr"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// at is a moment on 24 December 2026 (a Thursday) in Brussels, plus days.
func at(t *testing.T, days, hour, minute, second int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, 12, 24+days, hour, minute, second, 0, loc)
}

func ptr(t time.Time) *time.Time { return &t }

// readAt is a read at now of a node in service that keeps the time zone of
// now, with the journal and the plugin on.
func readAt(now time.Time) reading {
	return reading{Now: now, Zone: now.Location(), Journal: true, On: true, Active: true}
}

// same compares two times that may be missing.
func same(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func show(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Format("02/01 15:04:05")
}

// TestJudgeTimer: a timer is held to the next run systemd promised. It is
// missed when that moment passed without a run, and stays so until it runs.
func TestJudgeTimer(t *testing.T) {
	t0 := at(t, 0, 3, 0, 0) // the run before
	t1 := at(t, 1, 3, 0, 0) // the promise
	t2 := at(t, 2, 3, 0, 0) // the one after
	timer := func(last, next *time.Time) protocol.CronEntry {
		return protocol.CronEntry{Source: protocol.CronSourceTimer, File: "backup.timer", Schedule: "OnCalendar=*-*-* 03:00:00",
			Enabled: true, LastRun: last, NextRun: next}
	}
	for _, c := range []struct {
		name string
		old  carried
		e    protocol.CronEntry
		now  time.Time
		want carried
	}{
		{"the first read only keeps the promise",
			carried{}, timer(ptr(t0), ptr(t1)), at(t, 0, 12, 0, 0),
			carried{Seen: ptr(t0), Due: ptr(t1)}},
		{"a promise that already passed at the first read is no promise",
			carried{}, timer(ptr(t0), ptr(t0)), at(t, 0, 12, 0, 0),
			carried{Seen: ptr(t0)}},
		{"it ran at the promised moment",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t1.Add(2*time.Second)), ptr(t2)), t1.Add(12 * time.Minute),
			carried{Seen: ptr(t1.Add(2 * time.Second)), Due: ptr(t2)}},
		{"within the ten minutes nothing is decided, and the promise stays",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t0), ptr(t2)), t1.Add(10*time.Minute - time.Second),
			carried{Seen: ptr(t0), Due: ptr(t1)}},
		{"the promise passed without a run",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t0), ptr(t2)), t1.Add(10 * time.Minute),
			carried{Seen: ptr(t0), Due: ptr(t2), Missed: ptr(t1)}},
		{"the machine was off and the timer does not catch up: no last run after the boot",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(nil, ptr(t2)), t1.Add(3 * time.Hour),
			carried{Seen: ptr(t0), Due: ptr(t2), Missed: ptr(t1)}},
		{"a timer that catches up after the boot ran late, not never",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t1.Add(3*time.Hour)), ptr(t2)), t1.Add(3*time.Hour + time.Minute),
			carried{Seen: ptr(t1.Add(3 * time.Hour)), Due: ptr(t2)}},
		{"a run before the promise is not the promised run",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t1.Add(-time.Hour)), ptr(t2)), t1.Add(10 * time.Minute),
			carried{Seen: ptr(t1.Add(-time.Hour)), Due: ptr(t2), Missed: ptr(t1)}},
		{"a promise that moves while it is still ahead: the new one counts",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t0), ptr(t1.Add(20*time.Minute))), t1.Add(-time.Minute),
			carried{Seen: ptr(t0), Due: ptr(t1.Add(20 * time.Minute))}},
		{"a stopped timer promises nothing new and keeps its promise",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t0), nil), t1.Add(-time.Minute),
			carried{Seen: ptr(t0), Due: ptr(t1)}},
		{"and is missed when that moment passes",
			carried{Seen: ptr(t0), Due: ptr(t1)}, timer(ptr(t0), nil), t1.Add(10 * time.Minute),
			carried{Seen: ptr(t0), Missed: ptr(t1)}},
		{"it stays missed while it does not run",
			carried{Seen: ptr(t0), Due: ptr(t2), Missed: ptr(t1)}, timer(ptr(t0), ptr(t2)), t1.Add(12 * time.Hour),
			carried{Seen: ptr(t0), Due: ptr(t2), Missed: ptr(t1)}},
		{"the first run that did not happen stays when the next does not happen either",
			carried{Seen: ptr(t0), Due: ptr(t2), Missed: ptr(t1)}, timer(ptr(t0), nil), t2.Add(10 * time.Minute),
			carried{Seen: ptr(t0), Missed: ptr(t1)}},
		{"it runs again: over",
			carried{Seen: ptr(t0), Due: ptr(t2), Missed: ptr(t1)}, timer(ptr(t2), ptr(t2.Add(24*time.Hour))), t2.Add(time.Minute),
			carried{Seen: ptr(t2), Due: ptr(t2.Add(24 * time.Hour))}},
		{"a timer that runs every minute: the run of the minute before is not the promised run",
			carried{Seen: ptr(t0), Due: ptr(t0.Add(time.Minute))}, timer(ptr(t0), nil), t0.Add(11 * time.Minute),
			carried{Seen: ptr(t0), Missed: ptr(t0.Add(time.Minute))}},
	} {
		if c.old != (carried{}) {
			// Not the first read: the task is watched since the day before.
			c.old.Since = ptr(t0.Add(-24 * time.Hour))
		}
		got := judge(c.old, c.e, readAt(c.now))
		if !same(got.Seen, c.want.Seen) || !same(got.Due, c.want.Due) || !same(got.Missed, c.want.Missed) {
			t.Errorf("%s: seen %s due %s missed %s, want seen %s due %s missed %s", c.name,
				show(got.Seen), show(got.Due), show(got.Missed), show(c.want.Seen), show(c.want.Due), show(c.want.Missed))
		}
	}

	// Work on the node: it was out of service around the promised moment,
	// between two reads. The promise does not count, the next one does.
	back := t1.Add(4 * time.Minute)
	r := readAt(t1.Add(10 * time.Minute))
	r.InService = back
	got := judge(carried{Seen: ptr(t0), Since: ptr(t0), Due: ptr(t1)}, timer(nil, ptr(t2)), r)
	if got.Missed != nil || !same(got.Due, ptr(t2)) || !same(got.Since, ptr(back)) {
		t.Errorf("out of service at the promised moment: since %s due %s missed %s, want since %s, due %s and nothing missed",
			show(got.Since), show(got.Due), show(got.Missed), show(ptr(back)), show(ptr(t2)))
	}
	// A run that was already missed before the work stays missed.
	got = judge(carried{Seen: ptr(t0), Since: ptr(t0), Missed: ptr(t0.Add(time.Hour))}, timer(ptr(t0), ptr(t2)), r)
	if !same(got.Missed, ptr(t0.Add(time.Hour))) {
		t.Errorf("missed before the work: missed %s, want it to stay", show(got.Missed))
	}
	// A read while the work lasts decides nothing: the promise that passed
	// stays as it is, and so does what was missed before.
	r = readAt(t1.Add(time.Hour))
	r.Active = false
	got = judge(carried{Seen: ptr(t0), Since: ptr(t0), Due: ptr(t1), Missed: ptr(t0.Add(time.Hour))}, timer(ptr(t0), ptr(t2)), r)
	if !same(got.Due, ptr(t1)) || !same(got.Missed, ptr(t0.Add(time.Hour))) || !same(got.Since, ptr(t0)) {
		t.Errorf("a read during the work: since %s due %s missed %s, want all three kept", show(got.Since), show(got.Due), show(got.Missed))
	}
	got = judge(carried{Seen: ptr(t0), Since: ptr(t0), Due: ptr(t1)}, timer(ptr(t0), ptr(t2)), r)
	if got.Missed != nil {
		t.Errorf("a read during the work: missed %s, want nothing new", show(got.Missed))
	}
	// But a run during the work is a run: what was missed is over.
	got = judge(carried{Seen: ptr(t0), Since: ptr(t0), Missed: ptr(t0.Add(time.Hour))}, timer(ptr(t1.Add(30*time.Minute)), ptr(t2)), r)
	if got.Missed != nil {
		t.Errorf("a run during the work: missed %s, want it over", show(got.Missed))
	}
}

// TestJudgeLine: for a line of cron the server works out from the last run
// when the next one was due, and only when that run sits on the schedule.
func TestJudgeLine(t *testing.T) {
	line := func(schedule string, last *time.Time) protocol.CronEntry {
		return protocol.CronEntry{Source: protocol.CronSourceCronD, File: "/etc/cron.d/backup", User: "root", Schedule: schedule,
			Command: "/usr/local/bin/backup.sh", Enabled: true, LastRun: last}
	}
	run := at(t, 0, 3, 0, 1)    // 03:00:01, as cron logs it
	due := at(t, 1, 3, 0, 0)    // the next day
	monday := at(t, 4, 4, 0, 2) // Monday 28 December, 04:00:02
	long := ptr(at(t, -7, 0, 0, 0))
	// seen is a task the server has watched for a week, with its last run.
	seen := func(last time.Time) carried { return carried{Seen: ptr(last), Since: long} }
	for _, c := range []struct {
		name    string
		old     carried
		e       protocol.CronEntry
		now     time.Time
		journal bool
		missed  *time.Time
	}{
		{"it ran today", seen(run), line("0 3 * * *", ptr(run)), at(t, 0, 15, 0, 0), true, nil},
		{"nine minutes after the next moment nothing is decided", seen(run), line("0 3 * * *", ptr(run)), due.Add(10*time.Minute - time.Second), true, nil},
		{"ten minutes after it the run is missed", seen(run), line("0 3 * * *", ptr(run)), due.Add(10 * time.Minute), true, ptr(due)},
		{"days later it is still the first run that did not happen", seen(run), line("0 3 * * *", ptr(run)), at(t, 5, 12, 0, 0), true, ptr(due)},
		{"the first missed run stays", carried{Seen: ptr(run), Since: long, Missed: ptr(due)}, line("0 3 * * *", ptr(run)), at(t, 5, 12, 0, 0), true, ptr(due)},
		{"it runs again: over", carried{Seen: ptr(run), Since: long, Missed: ptr(due)}, line("0 3 * * *", ptr(at(t, 5, 3, 0, 1))), at(t, 5, 12, 0, 0), true, nil},
		{"no run was ever seen: left alone", carried{Since: long}, line("0 3 * * *", nil), at(t, 5, 12, 0, 0), true, nil},
		{"the journal cannot be read now: nothing new to go by", seen(run), line("0 3 * * *", ptr(run)), at(t, 5, 12, 0, 0), false, nil},
		{"and what was decided stays", carried{Seen: ptr(run), Since: long, Missed: ptr(due)}, line("0 3 * * *", ptr(run)), at(t, 5, 12, 0, 0), false, ptr(due)},
		{"the agent restarted and knows less than the server saw: not judged",
			seen(at(t, 3, 3, 0, 1)), line("0 3 * * *", ptr(run)), at(t, 5, 12, 0, 0), true, nil},
		{"the same with no run at all, and a missed run stays missed",
			carried{Seen: ptr(run), Since: long, Missed: ptr(due)}, line("0 3 * * *", nil), at(t, 5, 12, 0, 0), true, ptr(due)},
		{"a run that is not on the schedule: the server cannot tell when the next was due",
			carried{Since: long}, line("0 3 * * *", ptr(at(t, 0, 4, 0, 1))), at(t, 5, 12, 0, 0), true, nil},
		{"a run that started a minute late still belongs to its moment",
			carried{Since: long}, line("0 3 * * *", ptr(at(t, 0, 3, 1, 10))), due.Add(10 * time.Minute), true, ptr(due)},
		{"every five minutes: fine until a quarter of an hour without a run",
			carried{Since: long}, line("*/5 * * * *", ptr(at(t, 0, 12, 0, 2))), at(t, 0, 12, 14, 59), true, nil},
		{"every five minutes: missed after it",
			carried{Since: long}, line("*/5 * * * *", ptr(at(t, 0, 12, 0, 2))), at(t, 0, 12, 15, 0), true, ptr(at(t, 0, 12, 5, 0))},
		{"a weekly line waits a week", carried{Since: long}, line("0 4 * * 1", ptr(monday)), at(t, 10, 23, 0, 0), true, nil},
		{"and is missed after it", carried{Since: long}, line("0 4 * * 1", ptr(monday)), at(t, 11, 4, 10, 0), true, ptr(at(t, 11, 4, 0, 0))},
		{"@reboot has no next moment", carried{Since: long}, line("@reboot", ptr(run)), at(t, 5, 12, 0, 0), true, nil},
		{"a schedule the server cannot read", carried{Since: long}, line("onzin", ptr(run)), at(t, 5, 12, 0, 0), true, nil},

		// Only a run that was due while the task was watched counts.
		{"the first read of a task whose last run is days old: it can have been off, nothing is missed",
			carried{}, line("0 3 * * *", ptr(run)), at(t, 5, 12, 0, 0), true, nil},
		{"a task that was off and is on again: the same, although the server saw its last run",
			carried{Seen: ptr(run)}, line("0 3 * * *", ptr(run)), at(t, 5, 12, 0, 0), true, nil},
		{"its first moment after that counts",
			carried{Seen: ptr(run), Since: ptr(at(t, 5, 12, 0, 0))}, line("0 3 * * *", ptr(run)), at(t, 6, 3, 10, 0), true, ptr(at(t, 6, 3, 0, 0))},
		{"watched from two minutes before the moment: it counts",
			carried{Seen: ptr(run), Since: ptr(due.Add(-2 * time.Minute))}, line("0 3 * * *", ptr(run)), due.Add(10 * time.Minute), true, ptr(due)},
		{"watched from just after the moment: it does not",
			carried{Seen: ptr(run), Since: ptr(due.Add(30 * time.Second))}, line("0 3 * * *", ptr(run)), due.Add(time.Hour), true, nil},
		{"but the one after it does",
			carried{Seen: ptr(run), Since: ptr(due.Add(30 * time.Second))}, line("0 3 * * *", ptr(run)), at(t, 2, 3, 10, 0), true, ptr(at(t, 2, 3, 0, 0))},
	} {
		r := readAt(c.now)
		r.Journal = c.journal
		got := judge(c.old, c.e, r)
		if !same(got.Missed, c.missed) {
			t.Errorf("%s: missed %s, want %s", c.name, show(got.Missed), show(c.missed))
		}
		if got.Due != nil {
			t.Errorf("%s: a line of cron keeps no promise, got %s", c.name, show(got.Due))
		}
	}

	// Work on the node: it was out of service at the moment of the schedule,
	// between two reads. That moment does not count; the next one does.
	r := readAt(due.Add(10 * time.Minute))
	r.InService = due.Add(4 * time.Minute)
	if got := judge(seen(run), line("0 3 * * *", ptr(run)), r); got.Missed != nil {
		t.Errorf("out of service at the moment of the schedule: missed %s", show(got.Missed))
	}
	r = readAt(at(t, 2, 3, 10, 0))
	r.InService = due.Add(4 * time.Minute)
	if got := judge(seen(run), line("0 3 * * *", ptr(run)), r); !same(got.Missed, ptr(at(t, 2, 3, 0, 0))) {
		t.Errorf("the day after the work: missed %s, want %s", show(got.Missed), show(ptr(at(t, 2, 3, 0, 0))))
	}
}

// TestJudgeLineZone: cron reads a schedule in the time zone of its node, so
// the server has to read it in that zone too, and says nothing when it does
// not know the zone.
func TestJudgeLineZone(t *testing.T) {
	brussels := at(t, 0, 0, 0, 0).Location()
	// A job for office hours, every hour from 8 to 18, on a node that keeps
	// UTC. Its last run of the day is the one of 18:00 UTC.
	e := protocol.CronEntry{Source: protocol.CronSourceCronD, File: "/etc/cron.d/office", User: "root", Schedule: "0 8-18 * * *",
		Command: "/usr/local/bin/report.sh", Enabled: true}
	last := time.Date(2026, 12, 24, 17, 0, 1, 0, time.UTC)
	e.LastRun = &last
	old := carried{Seen: &last, Since: ptr(last.Add(-7 * 24 * time.Hour))}
	now := time.Date(2026, 12, 24, 18, 30, 0, 0, time.UTC)
	judgeIn := func(zone *time.Location, now time.Time) *time.Time {
		return judge(old, e, reading{Now: now, Zone: zone, Journal: true, On: true, Active: true}).Missed
	}
	// In UTC the run of 17:00 is followed by the one of 18:00, half an hour
	// ago: missed.
	if got := judgeIn(time.UTC, now); !same(got, ptr(time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC))) {
		t.Errorf("a node in UTC, read in UTC: missed %s, want the run of 18:00 UTC", show(got))
	}
	// The same times on a node that keeps Brussels time: 17:00 UTC is 18:00
	// there, the last run of the day, and nothing is due before tomorrow.
	if got := judgeIn(brussels, now); got != nil {
		t.Errorf("a node in Brussels, read in Brussels: missed %s", show(got))
	}
	tomorrow := time.Date(2026, 12, 25, 8, 10, 0, 0, brussels)
	if got := judgeIn(brussels, tomorrow); !same(got, ptr(time.Date(2026, 12, 25, 8, 0, 0, 0, brussels))) {
		t.Errorf("a node in Brussels, the next morning: missed %s, want the run of 08:00", show(got))
	}
	// The zone is not known: nothing is said, whatever the time.
	for _, now := range []time.Time{now, tomorrow, tomorrow.Add(72 * time.Hour)} {
		if got := judgeIn(nil, now); got != nil {
			t.Errorf("zone unknown at %s: missed %s", now, show(got))
		}
	}
	// A timer needs no zone: systemd says the moment itself.
	t1 := now.Add(-time.Hour)
	timer := protocol.CronEntry{Source: protocol.CronSourceTimer, File: "backup.timer", Enabled: true, LastRun: &last}
	if got := judge(carried{Seen: &last, Since: old.Since, Due: &t1}, timer, reading{Now: now, Journal: true, On: true, Active: true}); !same(got.Missed, &t1) {
		t.Errorf("a timer without a zone: missed %s, want %s", show(got.Missed), show(&t1))
	}
}

// TestNodeZone: which time zone the server takes for a node, from what its
// agent says.
func TestNodeZone(t *testing.T) {
	brussels := at(t, 0, 0, 0, 0).Location()
	winter := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	summer := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	ahead := func(sec int) *int { return &sec }
	for _, c := range []struct {
		name   string
		zone   string
		ahead  *int
		now    time.Time
		server *time.Location
		want   string
	}{
		{"an older agent says nothing", "", nil, winter, brussels, ""},
		{"a name alone is not enough", "Europe/Brussels", nil, winter, brussels, ""},
		{"a name that fits", "Europe/Brussels", ahead(3600), winter, time.UTC, "Europe/Brussels"},
		{"in summer too", "Europe/Brussels", ahead(7200), summer, time.UTC, "Europe/Brussels"},
		{"a node in another zone than the server", "Asia/Tokyo", ahead(9 * 3600), winter, brussels, "Asia/Tokyo"},
		{"UTC", "UTC", ahead(0), winter, brussels, "UTC"},
		{"a name that does not fit how far ahead the node is, is not believed", "Europe/Brussels", ahead(7200), winter, time.UTC, ""},
		{"and the server's zone is taken when that fits", "Asia/Tokyo", ahead(3600), winter, brussels, "Europe/Brussels"},
		{"no name, as far ahead as the server: the server's zone", "", ahead(3600), winter, brussels, "Europe/Brussels"},
		{"no name, somewhere else: unknown", "", ahead(9 * 3600), winter, brussels, ""},
		{"a name that is no zone", "Nergens/Stad", ahead(3600), winter, brussels, "Europe/Brussels"},
		{"a path is no zone", "../../etc/passwd", ahead(0), winter, brussels, ""},
		{"Local is the server's own zone, not the node's", "Local", ahead(9 * 3600), winter, brussels, ""},
	} {
		got := nodeZone(protocol.CronResponse{Zone: c.zone, UTCOffset: c.ahead}, c.now, c.server)
		name := ""
		if got != nil {
			name = got.String()
		}
		if name != c.want {
			t.Errorf("%s: zone %q, want %q", c.name, name, c.want)
		}
	}
}

// TestJudgeWatched: only a task that is on, that the administrator made
// himself and that is not the timer of a managed job is watched; and
// nothing is while the plugin is off. The last run is remembered anyway.
func TestJudgeWatched(t *testing.T) {
	t0, t1 := at(t, 0, 3, 0, 0), at(t, 1, 3, 0, 0)
	old := carried{Seen: ptr(t0), Due: ptr(t1), Missed: ptr(t0)}
	now := t1.Add(time.Hour)
	base := protocol.CronEntry{Source: protocol.CronSourceTimer, File: "backup.timer", Enabled: true, LastRun: ptr(t0)}
	for _, c := range []struct {
		name string
		on   bool
		edit func(*protocol.CronEntry)
	}{
		{"the plugin is off", false, func(*protocol.CronEntry) {}},
		{"turned off", true, func(e *protocol.CronEntry) { e.Enabled = false }},
		{"from a package", true, func(e *protocol.CronEntry) { e.Package = "apt" }},
		{"the timer of a managed job", true, func(e *protocol.CronEntry) { e.ClusterForge = true }},
	} {
		e := base
		c.edit(&e)
		r := readAt(now)
		r.On = c.on
		got := judge(old, e, r)
		if got.Since != nil || got.Due != nil || got.Missed != nil || !same(got.Seen, ptr(t0)) {
			t.Errorf("%s: seen %s since %s due %s missed %s, want only the last run", c.name, show(got.Seen), show(got.Since), show(got.Due), show(got.Missed))
		}
	}
	// A script of cron.daily is watched like any task, but there is nothing
	// to judge it by: no promise and nothing missed.
	daily := base
	daily.Source = protocol.CronSourcePeriodic
	if got := judge(old, daily, readAt(now)); got.Due != nil || got.Missed != nil || !same(got.Seen, ptr(t0)) {
		t.Errorf("a script of cron.daily: seen %s due %s missed %s, want only the last run", show(got.Seen), show(got.Due), show(got.Missed))
	}
	// The same task, watched: the promise passed an hour ago.
	if got := judge(carried{Seen: ptr(t0), Since: ptr(t0), Due: ptr(t1)}, base, readAt(now)); !same(got.Missed, ptr(t1)) {
		t.Errorf("watched: missed %s, want %s", show(got.Missed), show(ptr(t1)))
	}
	// The watch begins at the first read that watches the task, and that
	// moment is kept.
	first := judge(carried{Seen: ptr(t0)}, base, readAt(now))
	if !same(first.Since, ptr(now)) {
		t.Errorf("first watched read: since %s, want %s", show(first.Since), show(ptr(now)))
	}
	if again := judge(first, base, readAt(now.Add(5*time.Minute))); !same(again.Since, ptr(now)) {
		t.Errorf("second watched read: since %s, want it kept at %s", show(again.Since), show(ptr(now)))
	}
}

// TestClockGoesBack: the night the clock goes back, 02:30 comes twice. cron
// and systemd start a job with a fixed time at only one of the two, so the
// other is no run that was missed.
func TestClockGoesBack(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		t.Fatal(err)
	}
	// 31 October 2027: at 03:00 summer time it is 02:00 again.
	first := time.Date(2027, 10, 31, 0, 30, 0, 0, time.UTC).In(loc)  // 02:30 summer time
	second := time.Date(2027, 10, 31, 1, 30, 0, 0, time.UTC).In(loc) // 02:30 winter time
	if first.Format("15:04") != "02:30" || second.Format("15:04") != "02:30" {
		t.Fatalf("the test's own times: %s and %s", first, second)
	}
	if !sameWall(first, second) || sameWall(first, first) || sameWall(first, first.Add(24*time.Hour)) {
		t.Fatal("sameWall: only two different moments that read the same count")
	}
	e := protocol.CronEntry{Source: protocol.CronSourceUser, File: "/var/spool/cron/crontabs/root", User: "root",
		Schedule: "30 2 * * *", Command: "/usr/local/bin/backup.sh", Enabled: true, LastRun: ptr(first.Add(time.Second))}
	now := second.Add(30 * time.Minute)
	old := carried{Since: ptr(first.Add(-7 * 24 * time.Hour))}
	if got := judge(old, e, readAt(now)); got.Missed != nil {
		t.Errorf("a line of cron at 02:30: missed %s the night the clock goes back", show(got.Missed))
	}
	// The next day it is due again.
	next := time.Date(2027, 11, 1, 2, 30, 0, 0, loc)
	if got := judge(old, e, readAt(next.Add(10*time.Minute))); !same(got.Missed, ptr(next)) {
		t.Errorf("the day after: missed %s, want %s", show(got.Missed), show(ptr(next)))
	}
	// A managed job is compared with the first coming of its last
	// scheduled moment: whichever of the two 02:30's it started at, it ran.
	sc, err := cronexpr.Parse("30 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	last := lastScheduled(sc, first.Add(-24*time.Hour), now)
	if !sameWall(last, first) && !last.Equal(first) {
		t.Fatalf("last scheduled moment %s, want one of the two 02:30's", last)
	}
	if got := firstComing(last); !got.Equal(first) {
		t.Errorf("first coming of %s: %s, want %s", last, got, first)
	}
	for _, m := range []time.Time{first, first.Add(-time.Hour), second.Add(time.Hour), next} {
		if got := firstComing(m); !got.Equal(m) {
			t.Errorf("first coming of %s: %s, want itself", m, got)
		}
	}
}
