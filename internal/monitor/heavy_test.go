package monitor

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/odata"
)

// TestHeavyGate checks the limit per caller and on the whole server.
func TestHeavyGate(t *testing.T) {
	g := newHeavyGate(3, 2, 50*time.Millisecond)
	ctx := context.Background()

	a1, err := g.acquire(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	a2, err := g.acquire(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	// A third at once for the same caller: busy right away.
	start := time.Now()
	if _, err := g.acquire(ctx, "a"); !errors.Is(err, ErrBusy) {
		t.Fatalf("third for one caller: %v", err)
	}
	if time.Since(start) > 40*time.Millisecond {
		t.Fatal("a caller over its share waited instead of failing at once")
	}
	// Another caller still gets the last server slot.
	b1, err := g.acquire(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	// The server is full: a new caller waits, then gets busy.
	if _, err := g.acquire(ctx, "c"); !errors.Is(err, ErrBusy) {
		t.Fatalf("full server: %v", err)
	}
	if n := g.caller["c"]; n != 0 {
		t.Fatalf("a caller that gave up still counts: %d", n)
	}
	// A slot that comes free during the wait is taken. The server slot is
	// free before the caller is counted out, so wait for both at the end.
	freed := make(chan struct{})
	go func() { defer close(freed); time.Sleep(10 * time.Millisecond); a1() }()
	c1, err := g.acquire(ctx, "c")
	if err != nil {
		t.Fatalf("slot freed during the wait: %v", err)
	}
	// A cancelled request stops waiting.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := g.acquire(cctx, "d"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	<-freed
	a2()
	b1()
	c1()
	if len(g.server) != 0 || len(g.caller) != 0 {
		t.Fatalf("slots left: server %d, callers %v", len(g.server), g.caller)
	}
}

// TestHeavyReadPerCaller checks that the analysis entry points use the gate.
func TestHeavyReadPerCaller(t *testing.T) {
	old := heavy
	heavy = newHeavyGate(4, 1, 10*time.Millisecond)
	defer func() { heavy = old }()
	ctx := WithCaller(context.Background(), "user:x")
	release, err := heavyRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	s := &Service{}
	if _, err := s.Analyze(ctx, nil, AnalysisInput{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("analyze: %v", err)
	}
	if _, err := s.Correlate(ctx, nil, CorrelationInput{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("correlate: %v", err)
	}
	if _, err := s.RelatedProblems(ctx, nil, "", 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("related: %v", err)
	}
	// The BI feed counts per API token.
	hold, err := heavy.acquire(ctx, "bi:tok")
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	es, _ := BIFeed.Set("Hosts")
	q, err := odata.Parse(es, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.BIQuery(ctx, "Hosts", q, nil, "tok"); !errors.Is(err, ErrBusy) {
		t.Fatalf("bi: %v", err)
	}
}
