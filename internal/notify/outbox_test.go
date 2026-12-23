package notify

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (m *monBench) exec(sql string) {
	m.t.Helper()
	if _, err := m.s.pool.Exec(context.Background(), sql); err != nil {
		m.t.Fatal(err)
	}
}

func (m *monBench) waiting() (n int) {
	m.t.Helper()
	if err := m.s.pool.QueryRow(context.Background(), `SELECT count(*) FROM notify_outbox`).Scan(&n); err != nil {
		m.t.Fatal(err)
	}
	return n
}

// failRound runs a round that must fail, or not, and reach nobody.
func (m *monBench) failRound(what string, wantErr bool) {
	m.t.Helper()
	m.clock = m.clock.Add(time.Minute)
	if err := m.s.Tick(context.Background()); (err != nil) != wantErr {
		m.t.Fatalf("%s: error %v", what, err)
	}
	if a, b := m.a.take(), m.b.take(); len(a)+len(b) != 0 {
		m.t.Fatalf("%s: sent %v %v", what, a, b)
	}
}

// Wherever the database fails during a round, the alarm goes out once it
// works again, exactly once.
func TestAlarmSurvivesDatabaseError(t *testing.T) {
	for _, c := range []struct{ name, breaks, repairs string }{
		{"reading the events", `ALTER TABLE jobs RENAME TO jobs_gone`, `ALTER TABLE jobs_gone RENAME TO jobs`},
		{"saving the messages", `ALTER TABLE notify_outbox RENAME TO outbox_gone`, `ALTER TABLE outbox_gone RENAME TO notify_outbox`},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMonBench(t, DefaultRules, ChannelInput{})
			m.event(opened, uuid.NewString(), 4, nil)
			m.exec(c.breaks)
			m.failRound(c.name, true)
			m.exec(c.repairs)
			m.round("works again", time.Minute, "db-1: down", "db-1: down")
			m.round("only once", time.Minute, "", "")
			if n := m.waiting(); n != 0 {
				t.Fatalf("%d messages left", n)
			}
		})
	}
}

// A server that stops between saving and sending: another one sends the
// messages once the claim is old.
func TestAlarmSurvivesStop(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	ctx := context.Background()
	m.event(opened, uuid.NewString(), 4, nil)
	st, err := m.s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.s.fromEvents(ctx, st); err != nil {
		t.Fatal(err)
	}
	if got, err := m.s.claim(ctx); err != nil || len(got) != 1 || got[0].Redelivered {
		t.Fatalf("claimed %+v, %v", got, err)
	}
	m.failRound("the other server is sending", false)
	m.exec(`UPDATE notify_outbox SET claimed_at = now() - interval '4 minutes'`)
	m.round("taken over", time.Minute, "db-1: down", "db-1: down")
	m.round("only once", time.Minute, "", "")
}

// A channel refuses the message and the database cannot keep it for
// another try: it stays in the outbox.
func TestAlarmSurvivesFailedRetryRow(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	m.bDown.Store(true)
	m.event(opened, uuid.NewString(), 4, []string{m.idB})
	m.exec(`ALTER TABLE notify_retries ADD CONSTRAINT broken CHECK (false)`)
	m.failRound("nothing works", false)
	m.exec(`ALTER TABLE notify_retries DROP CONSTRAINT broken`)
	m.bDown.Store(false)
	m.exec(`UPDATE notify_outbox SET claimed_at = now() - interval '4 minutes'`)
	m.round("works again", time.Minute, "", "db-1: down")
	if n := m.waiting(); n != 0 {
		t.Fatalf("%d messages left", n)
	}
}

// An alarm that still waits when its problem is over does not follow the
// message about the end.
func TestNoAlarmAfterItsEnd(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	ctx := context.Background()
	id := uuid.NewString()
	m.event(opened, id, 4, nil)
	st, _ := m.s.Settings(ctx)
	if err := m.s.fromEvents(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := m.s.claim(ctx); err != nil {
		t.Fatal(err)
	}
	m.event(resolved, id, 4, nil)
	m.round("the end", time.Minute, "Opgelost: db-1: down", "Opgelost: db-1: down")
	m.exec(`UPDATE notify_outbox SET claimed_at = now() - interval '4 minutes'`)
	m.round("no alarm any more", time.Minute, "", "")
}

// An error in one source, such as the certificates, does not hold up the
// alarms.
func TestOtherSourceFails(t *testing.T) {
	m := newMonBench(t, DefaultRules, ChannelInput{})
	m.s.Down = func(context.Context) ([]DownAlert, error) { return nil, errors.New("no answer") }
	m.event(opened, uuid.NewString(), 4, nil)
	if err := m.s.Tick(context.Background()); err == nil {
		t.Fatal("the error is not reported")
	}
	if a := m.a.take(); len(a) != 1 {
		t.Fatalf("got %v", a)
	}
}
