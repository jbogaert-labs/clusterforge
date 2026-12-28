package security

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestBaselineChangeFreeze: with the baseline on automatic, a rule that is
// not met stays pending during a change freeze and is applied after it.
func TestBaselineChangeFreeze(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	ct := seed(t, pool, "ct01", protocol.SecurityFixSince)
	audit := goodAudit()
	audit.Sysctl["net.ipv4.conf.all.accept_redirects"] = "1"
	bus := &baselineBus{audit: map[uuid.UUID]*protocol.SecurityAudit{ct: audit}, fixes: map[uuid.UUID][][]string{}, pending: map[uuid.UUID]bool{}}
	s := NewService(pool, ev, bus, log)
	s.BaselineSettle = 0
	setFacts(t, s, ct, protocol.Facts{Hostname: "ct01", OS: protocol.OSInfo{ID: "debian", Codename: "trixie"}, Virtualization: "lxc"})
	if _, err := s.SetBaseline(ctx, events.System(), nil, BaselineProfile{Scope: KindLXC, Mode: BaselineAuto, Sysctl: true}, false); err != nil {
		t.Fatal(err)
	}

	frz := freeze.NewService(pool, ev, log)
	s.Freeze = frz.Gate(freeze.Baseline)
	f, err := frz.Plan(ctx, events.System(), freeze.Input{EndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.BaselineTick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(bus.fixes[ct]) != 0 {
		t.Fatalf("applied during a freeze: %v", bus.fixes[ct])
	}
	// The page still shows what is pending.
	o, err := s.Baseline(ctx)
	if err != nil || len(o.Nodes) != 1 || len(o.Nodes[0].Pending) == 0 {
		t.Fatalf("pending during a freeze: %+v %v", o.Nodes, err)
	}
	if got, err := frz.Get(ctx, f.ID); err != nil || len(got.Held) != 1 || got.Held[0].What != freeze.Baseline || got.Held[0].Target != "ct01" {
		t.Fatalf("held: %+v %v", got.Held, err)
	}

	if _, err := frz.End(ctx, events.System(), f.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.BaselineTick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(bus.fixes[ct]) != 1 {
		t.Fatalf("after the freeze: %v", bus.fixes[ct])
	}
}
