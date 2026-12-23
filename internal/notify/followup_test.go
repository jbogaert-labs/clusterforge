package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// monBench is the notifications with two webhooks, a clock and a way to
// write the events of the monitoring.
type monBench struct {
	t        *testing.T
	s        *Service
	ev       *events.Writer
	a, b     *hook
	bDown    atomic.Bool
	clock    time.Time
	idA, idB string
}

func newMonBench(t *testing.T, rules Rules, b ChannelInput) *monBench {
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	m := &monBench{t: t, ev: events.NewWriter(store.New(pool), log), a: &hook{}, b: &hook{}, clock: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	sa := httptest.NewServer(m.a)
	sb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.bDown.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		m.b.ServeHTTP(w, r)
	}))
	t.Cleanup(sa.Close)
	t.Cleanup(sb.Close)
	m.s = NewService(pool, m.ev, log)
	m.s.Box, m.s.Loc, m.s.HTTP = box, time.UTC, sa.Client()
	m.s.Now = func() time.Time { return m.clock }
	if err := m.s.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.Kind, b.Name, b.URL = "webhook", "b", sb.URL
	st, err := m.s.Update(context.Background(), events.System(), nil, rules, []ChannelInput{{Kind: "webhook", Name: "a", URL: sa.URL}, b}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.idA, m.idB = st.Channels[0].ID, st.Channels[1].ID
	return m
}

// event writes a monitoring event; channels nil means every channel.
func (m *monBench) event(action, problem string, severity int, channels []string) {
	m.t.Helper()
	p := map[string]any{"problem_id": problem, "name": "down", "host": "db-1", "severity": severity, "notify": true, "step": 2, "minutes": 10, "by": "morgan"}
	if channels != nil {
		p["channels"] = channels
	}
	if err := m.ev.Write(context.Background(), nil, events.Event{Actor: events.System(), SubjectType: "mon_problem", SubjectID: problem, Action: action, Payload: p}); err != nil {
		m.t.Fatal(err)
	}
}

// round runs a round after d and checks the titles each channel got.
func (m *monBench) round(what string, d time.Duration, a, b string) {
	m.t.Helper()
	m.clock = m.clock.Add(d)
	if err := m.s.Tick(context.Background()); err != nil {
		m.t.Fatal(err)
	}
	for _, x := range []struct {
		name, want string
		h          *hook
	}{{"a", a, m.a}, {"b", b, m.b}} {
		var got []string
		for _, g := range x.h.take() {
			got = append(got, g["title"].(string))
		}
		if s := strings.Join(got, " | "); s != x.want {
			m.t.Errorf("%s: channel %s got %q, want %q", what, x.name, s, x.want)
		}
	}
}

const (
	opened    = "monitor.problem_opened"
	escalated = "monitor.problem_escalated"
	resolved  = "monitor.problem_resolved"
	alarm     = "db-1: down"
	still     = "Nog open: db-1: down"
	over      = "Opgelost: db-1: down"
)

// The end of a problem goes to everyone who heard about it, and to nobody
// else.
func TestMonitorRecovery(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{MinLevel: "critical"})
	p1, p2, p3, p4 := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	m.event(opened, p1, 5, nil)
	m.round("critical alarm", time.Minute, alarm, alarm)
	m.event(resolved, p1, 5, nil)
	m.round("its end, also on the channel for critical only", time.Minute, over, over)
	// Again within the hour: a new problem, so both messages go again.
	m.event(opened, p2, 5, nil)
	m.round("second alarm", 10*time.Minute, alarm, alarm)
	m.event(resolved, p2, 5, nil)
	m.round("second end", time.Minute, over, over)
	m.event(opened, p3, 2, nil)
	m.round("warning", time.Minute, alarm, "")
	m.event(resolved, p3, 2, nil)
	m.round("end of the warning", time.Minute, over, "")
	// Start and end in one round, in that order.
	m.event(opened, p4, 5, nil)
	m.event(resolved, p4, 5, nil)
	m.round("short", time.Minute, alarm+" | "+over, alarm+" | "+over)
}

// An escalation goes to its own channel, reminders repeat, and the end goes
// to all channels that heard about it.
func TestMonitorEscalationDelivery(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	p := uuid.NewString()
	a, b := []string{m.idA}, []string{m.idB}
	m.event(opened, p, 3, a)
	m.round("alarm", time.Minute, alarm, "")
	m.event(escalated, p, 3, b)
	m.round("escalation", 10*time.Minute, "", still)
	m.event(escalated, p, 3, b)
	m.round("reminder", 5*time.Minute, "", still)
	m.event("monitor.problem_acked", p, 3, []string{m.idA, m.idB})
	m.round("acknowledged", time.Minute, "Bevestigd: db-1: down", "Bevestigd: db-1: down")
	m.event(resolved, p, 3, []string{m.idA, m.idB})
	m.round("end", time.Minute, over, over)
}

// At night a critical alarm comes through, and so does its end. A warning
// waits, and then its end is no news either.
func TestMonitorQuietHours(t *testing.T) {
	r := DefaultRules
	r.QuietFrom, r.QuietTo = 11, 14
	m := newMonBench(t, r, ChannelInput{Quiet: "off"})
	p1, p2 := uuid.NewString(), uuid.NewString()
	m.event(opened, p1, 5, nil)
	m.round("critical", time.Minute, alarm, alarm)
	m.event(resolved, p1, 5, nil)
	m.round("its end", time.Minute, over, over)
	m.event(opened, p2, 2, nil)
	m.round("warning", time.Minute, "", alarm)
	m.event(resolved, p2, 2, nil)
	m.round("end after the quiet hours", 3*time.Hour, "", over)
}

// A channel that is down gets the alarm when it is back. When the problem
// is over by then, it gets only the end.
func TestMonitorRetry(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	left := func(want int) {
		t.Helper()
		var n int
		if err := m.s.pool.QueryRow(context.Background(), `SELECT count(*) FROM notify_retries`).Scan(&n); err != nil || n != want {
			t.Errorf("%d messages wait (%v), want %d", n, err, want)
		}
	}
	p1, p2, p3 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	m.bDown.Store(true)
	m.event(opened, p1, 5, nil)
	m.round("b is down", time.Minute, alarm, "")
	left(1)
	m.round("too early", 30*time.Second, "", "")
	m.round("still down", 30*time.Second, "", "")
	m.bDown.Store(false)
	m.round("second attempt waits two minutes", time.Minute, "", "")
	m.round("back", time.Minute, "", alarm)
	left(0)
	m.round("once", time.Hour, "", "")

	m.bDown.Store(true)
	m.event(opened, p2, 5, nil)
	m.round("down again", time.Minute, alarm, "")
	m.bDown.Store(false)
	m.event(resolved, p2, 5, nil)
	m.round("over before the retry", 30*time.Second, over, over)
	m.round("no alarm after the end", time.Hour, "", "")

	m.bDown.Store(true)
	m.event(opened, p3, 5, nil)
	m.round("down for hours", time.Minute, alarm, "")
	for range 10 {
		m.round("down", 30*time.Minute, "", "")
	}
	left(0)
}

// A test alarm and the scheduled reports arrive with their own text.
func TestMonitorOtherMessages(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	for action, want := range map[string]string{
		"monitor.alert_test": "Testalarm: ClusterForge Monitoring", "monitor.noise_report": "Ruisrapport monitoring (7 dagen)",
	} {
		m.event(action, "", 3, nil)
		m.round(action, time.Minute, want, want)
	}
	m.event("monitor.report", "", 0, nil)
	m.round("report", time.Minute, "Rapport down: diensten en SLA (vorige week)", "Rapport down: diensten en SLA (vorige week)")
}
