package secupdates

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/updates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestChangeFreeze: during a change freeze the rounds in the update window
// wait while the button still works. A round for an exploited vulnerability
// goes on, unless the freeze holds that too.
func TestChangeFreeze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	f := fix{t: t, pool: pool}
	debian := protocol.Facts{OS: protocol.OSInfo{ID: "debian", Codename: "trixie"}}
	group := func(name string, kev int) uuid.UUID {
		id := f.cluster(name, "")
		f.finding(f.node(name+"1", &id, protocol.AptOnlySince, debian), "openssl", []string{"openssl"}, 1, kev)
		return id
	}
	exploited, plain := group("exploited", 1), group("plain", 0)

	upd := updates.NewService(pool, ev, jobs.NewRunner(pool, ev, log), nil)
	s := NewService(pool, upd, ev)
	// Half an hour into the update window.
	start, _ := upd.WindowFor(ctx, &plain, "lab").Next(time.Now())
	now := start.Add(30 * time.Minute)
	s.Now = func() time.Time { return now }
	on := false
	frz := freeze.NewService(pool, ev, log)
	frz.On, frz.Now = func() bool { return on }, s.Now
	s.Freeze, s.FreezeKEV = frz.Gate(freeze.SecUpdates), frz.Gate(freeze.KEVUpdates)

	states := func() map[string]Group {
		t.Helper()
		ov, err := s.Plan(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Group{}
		for _, g := range ov.Groups {
			out[g.Name] = g
		}
		return out
	}
	jobCount := func(cluster uuid.UUID) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE cluster_id = $1`, cluster).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	held := func() string {
		t.Helper()
		a := frz.Active(ctx)
		if a == nil {
			return "no freeze"
		}
		got, err := frz.Get(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range got.Held {
			out = append(out, h.What+"="+h.Target)
		}
		return strings.Join(out, " ")
	}

	// A freeze that is planned while the plugin is off holds nothing.
	first, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: now.Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if g := states(); g["exploited"].State != "nu" || g["plain"].State != "nu" || g["plain"].NextStart == nil {
		t.Fatalf("plugin off: %+v", g)
	}

	// On: the round in the window waits, the exploited one goes.
	on = true
	g := states()
	if e := g["exploited"]; e.State != "nu" || !strings.Contains(e.Reason, "KEV") {
		t.Fatalf("exploited during a freeze: %+v", e)
	}
	if p := g["plain"]; p.State != "klaar" || p.Reason != first.Text() || p.NextStart != nil {
		t.Fatalf("plain during a freeze: %+v", p)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if jobCount(exploited) != 1 || jobCount(plain) != 0 {
		t.Fatalf("tasks: exploited %d, plain %d", jobCount(exploited), jobCount(plain))
	}
	if got := held(); got != freeze.SecUpdates+"=plain" {
		t.Fatalf("held: %q", got)
	}
	// The button still starts the round.
	if job, err := s.RunNow(ctx, events.System(), "cluster:"+plain.String()); err != nil || job == nil {
		t.Fatalf("by hand during a freeze: %v %v", job, err)
	}
	if _, err := frz.End(ctx, events.System(), first.ID); err != nil {
		t.Fatal(err)
	}

	// A freeze that lets nothing through holds the exploited one as well:
	// it waits for the window like any other, and the window waits too.
	second, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: now.Add(48 * time.Hour), Allow: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	strict := group("strict", 1)
	if g := states()["strict"]; g.State != "klaar" || g.Reason != second.Text() {
		t.Fatalf("exploited with nothing let through: %+v", g)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if jobCount(strict) != 0 {
		t.Fatal("a held round started")
	}
	if got := held(); got != freeze.KEVUpdates+"=strict "+freeze.SecUpdates+"=strict" {
		t.Fatalf("held with nothing let through: %q", got)
	}
	if _, err := frz.End(ctx, events.System(), second.ID); err != nil {
		t.Fatal(err)
	}
	if g := states()["strict"]; g.State != "nu" {
		t.Fatalf("after the freeze: %+v", g)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if jobCount(strict) != 1 {
		t.Fatal("no round after the freeze")
	}
}
