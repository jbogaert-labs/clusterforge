package monitor

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Heavy reads (the BI feed and the data analysis) have a limit per request,
// and this gate also bounds how many run at the same time: a few per caller
// and a few on the whole server, so one user cannot keep the server and the
// database busy.
const (
	heavyServerSlots = 4
	heavyCallerSlots = 2
	heavyWait        = 15 * time.Second
)

// ErrBusy says too many heavy reads run at once; try again shortly.
var ErrBusy = errors.New("monitor: too many heavy requests at once")

type heavyGate struct {
	server chan struct{}
	max    int
	wait   time.Duration
	mu     sync.Mutex
	caller map[string]int
}

func newHeavyGate(server, perCaller int, wait time.Duration) *heavyGate {
	return &heavyGate{server: make(chan struct{}, server), max: perCaller, wait: wait, caller: map[string]int{}}
}

var heavy = newHeavyGate(heavyServerSlots, heavyCallerSlots, heavyWait)

// acquire takes a slot for caller. A caller that already has its share
// gets ErrBusy at once; otherwise it waits a short while for a server slot.
// The returned func gives the slot back.
func (g *heavyGate) acquire(ctx context.Context, caller string) (func(), error) {
	g.mu.Lock()
	if g.caller[caller] >= g.max {
		g.mu.Unlock()
		return nil, ErrBusy
	}
	g.caller[caller]++
	g.mu.Unlock()
	leave := func() {
		g.mu.Lock()
		if g.caller[caller]--; g.caller[caller] <= 0 {
			delete(g.caller, caller)
		}
		g.mu.Unlock()
	}
	t := time.NewTimer(g.wait)
	defer t.Stop()
	select {
	case g.server <- struct{}{}:
		return func() { <-g.server; leave() }, nil
	case <-t.C:
		leave()
		return nil, ErrBusy
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

type callerKey struct{}

// WithCaller names who makes a request (a user or API token id), so heavy
// reads are counted per caller.
func WithCaller(ctx context.Context, caller string) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

func callerOf(ctx context.Context) string {
	c, _ := ctx.Value(callerKey{}).(string)
	return c
}

// heavyRead takes a slot of the gate for the caller in ctx.
func heavyRead(ctx context.Context) (func(), error) {
	return heavy.acquire(ctx, callerOf(ctx))
}
