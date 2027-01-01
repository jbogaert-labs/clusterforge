package monitor

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestSelfMonitoring checks the dead man's switch after a round, the
// health view and the proxy items.
func TestSelfMonitoring(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	var mu sync.Mutex
	var beats []time.Duration
	var cancels int
	s.SetHeartbeat(func(_ context.Context, _ []string, seq string, in time.Duration, title, body string) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		if seq != HeartbeatSeq || !strings.Contains(body, "monitoringronde") {
			t.Errorf("heartbeat %q %q", seq, body)
		}
		beats = append(beats, in)
		return 2, nil
	}, func(context.Context, string) error { cancels++; return nil })

	start := time.Now()
	s.roundDone(ctx, start, start.Add(1500*time.Millisecond))
	// A second round within the minute sends nothing.
	s.roundDone(ctx, start.Add(10*time.Second), start.Add(11*time.Second))
	if len(beats) != 1 || beats[0] != 15*time.Minute {
		t.Fatalf("heartbeats: %v", beats)
	}
	h, err := s.Health(ctx)
	if err != nil || h.Engine == nil || h.Engine.HeartbeatChannels != 2 || h.Engine.RoundSeconds != 1.5 || h.DeadmanMinutes != 15 {
		t.Fatalf("health: %+v %+v %v", h, h.Engine, err)
	}
	if got, _ := engineRound(s.newBuiltinRun(ctx, time.Now()), nil, nil); got != "1.00" {
		t.Errorf("engine round %s", got)
	}

	// Switched off: the scheduled alarm is cancelled, no new heartbeats.
	st := DefaultSettings
	st.DeadmanMinutes = 0
	if _, err := s.SaveSettings(ctx, events.System(), st); err != nil {
		t.Fatal(err)
	}
	s.roundDone(ctx, start.Add(2*time.Minute), start.Add(2*time.Minute+time.Second))
	if cancels != 1 || len(beats) != 1 {
		t.Fatalf("off: cancels %d beats %v", cancels, beats)
	}
	st.DeadmanMinutes = 3
	if _, err := s.SaveSettings(ctx, events.System(), st); err == nil {
		t.Fatal("3 minutes accepted")
	}

	// Proxy items, matched on the host name.
	if _, err := pool.Exec(ctx, `INSERT INTO mon_proxies (name, hostname, address, version, started_at, last_seen, logs_ok, stats)
		VALUES ('cf-01', 'cf-01', '10.0.0.1', 'x', now(), now(), true,
		'{"checks": 5, "failures": 1, "log_lines": 0, "nats_pending": 7, "metrics_disk": {"data": 100, "free": 4000}}')`); err != nil {
		t.Fatal(err)
	}
	r := s.newBuiltinRun(ctx, time.Now())
	host := &engHost{id: uuid.New(), name: "cf-01"}
	for key, want := range map[string]string{"nats_pending": "7", "vm_free": "4000", "vm_data": "100", "failures": "1"} {
		if got, err := proxyStat(r, host, []string{key}); err != nil || got != want {
			t.Errorf("%s = %q %v", key, got, err)
		}
	}
	if _, err := proxyStat(r, host, []string{"vl_free"}); err == nil {
		t.Error("vl_free without logs disk")
	}
	if got, err := proxyAlive(r, host, nil); err != nil || got != "1" {
		t.Errorf("alive %q %v", got, err)
	}
	if _, err := proxyAlive(r, &engHost{name: "other"}, nil); err == nil {
		t.Error("proxy on a host without one")
	}
}
