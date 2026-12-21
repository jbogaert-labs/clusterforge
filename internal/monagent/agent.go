package monagent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Version is set at build time.
var Version = "dev"

const (
	// workers is how many keys are read at the same time.
	workers = 4
	// sendEvery is how often values are sent.
	sendEvery = 10 * time.Second
	// sendBatch sends at once when this many values wait.
	sendBatch = 200
	// keepMax is how many values wait at most while ClusterForge cannot be
	// reached; the oldest go first.
	keepMax = 5000
	// retryConfig is how soon a failed configuration fetch is tried again.
	retryConfig = 30 * time.Second
	// minRefresh bounds how often the configuration is fetched.
	minRefresh = 30 * time.Second
)

// Reader reads one key.
type Reader interface {
	Read(ctx context.Context, it protocol.MonAgentItem) (string, error)
}

// Agent reads its keys and sends the values.
type Agent struct {
	cfg    Config
	api    *client
	reader Reader
	log    *slog.Logger
	now    func() time.Time

	mu      sync.Mutex
	items   map[string]protocol.MonAgentItem
	due     map[string]time.Time
	running map[string]bool
	queue   []protocol.MonAgentValue
	refresh time.Duration
}

// New makes an agent that reads with the readers of this system.
func New(cfg Config, log *slog.Logger) *Agent {
	return newAgent(cfg, newSystemReader(log), log)
}

func newAgent(cfg Config, r Reader, log *slog.Logger) *Agent {
	if log == nil {
		log = slog.Default()
	}
	return &Agent{cfg: cfg, api: newClient(cfg), reader: r, log: log, now: time.Now,
		items: map[string]protocol.MonAgentItem{}, due: map[string]time.Time{}, running: map[string]bool{},
		refresh: time.Minute}
}

// Run reads and sends until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	a.log.Info("cf-monagent started", "version", Version, "server", a.cfg.Server)
	nextConfig := time.Time{}
	nextSend := a.now().Add(sendEvery)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		now := a.now()
		if !now.Before(nextConfig) {
			if err := a.loadConfig(ctx); err != nil {
				a.log.Warn("fetching the items failed", "err", err)
				nextConfig = now.Add(retryConfig)
				var ae *apiError
				if errors.As(err, &ae) && ae.Status == 401 {
					// A revoked key: keep trying slowly, without reading.
					nextConfig = now.Add(5 * time.Minute)
				}
			} else {
				nextConfig = now.Add(a.refresh)
			}
		}
		for _, it := range a.takeDue(now) {
			wg.Add(1)
			go func(it protocol.MonAgentItem) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					a.done(it.ID)
					return
				}
				defer func() { <-sem }()
				a.readOne(ctx, it)
			}(it)
		}
		if !now.Before(nextSend) || a.queued() >= sendBatch {
			a.flush(ctx)
			nextSend = a.now().Add(sendEvery)
		}
		select {
		case <-ctx.Done():
			// One last send of what was read.
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			a.flush(c)
			cancel()
			return nil
		case <-tick.C:
		}
	}
}

// loadConfig fetches the keys to read; new keys are read at once.
func (a *Agent) loadConfig(ctx context.Context) error {
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cfg, err := a.api.config(c)
	if err != nil {
		return err
	}
	a.apply(cfg)
	return nil
}

func (a *Agent) apply(cfg protocol.MonAgentConfig) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refresh = max(time.Duration(cfg.Refresh)*time.Second, minRefresh)
	items := make(map[string]protocol.MonAgentItem, len(cfg.Items))
	for _, it := range cfg.Items {
		if it.Interval <= 0 {
			it.Interval = 60
		}
		items[it.ID] = it
		old, ok := a.items[it.ID]
		if !ok || old.Key != it.Key || scriptChanged(old.Script, it.Script) {
			delete(a.due, it.ID)
		} else if old.Interval != it.Interval {
			a.due[it.ID] = a.now().Add(time.Duration(it.Interval) * time.Second)
		}
	}
	for id := range a.due {
		if _, ok := items[id]; !ok {
			delete(a.due, id)
		}
	}
	a.items = items
}

func scriptChanged(a, b *protocol.ItemScript) bool {
	if a == nil || b == nil {
		return (a == nil) != (b == nil)
	}
	return a.SHA256 != b.SHA256
}

// takeDue gives the keys whose time has come and that are not being read.
func (a *Agent) takeDue(now time.Time) []protocol.MonAgentItem {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []protocol.MonAgentItem
	for id, it := range a.items {
		if a.running[id] {
			continue
		}
		if d, ok := a.due[id]; ok && now.Before(d) {
			continue
		}
		a.due[id] = now.Add(time.Duration(it.Interval) * time.Second)
		a.running[id] = true
		out = append(out, it)
	}
	return out
}

func (a *Agent) done(id string) {
	a.mu.Lock()
	delete(a.running, id)
	a.mu.Unlock()
}

// readOne reads a key and queues the value.
func (a *Agent) readOne(ctx context.Context, it protocol.MonAgentItem) {
	defer a.done(it.ID)
	timeout := 15 * time.Second
	if it.Script != nil {
		timeout = time.Duration(min(max(it.Script.Timeout, 1), protocol.MaxScriptTimeout)+5) * time.Second
	}
	c, cancel := context.WithTimeout(ctx, timeout)
	v, err := a.reader.Read(c, it)
	cancel()
	val := protocol.MonAgentValue{ID: it.ID, Value: v, Clock: a.now().Unix()}
	if err != nil {
		val.Value, val.Error = "", err.Error()
	}
	if len(val.Value) > outputMax {
		val.Value = val.Value[:outputMax]
	}
	a.mu.Lock()
	a.queue = append(a.queue, val)
	if n := len(a.queue) - keepMax; n > 0 {
		a.queue = append([]protocol.MonAgentValue(nil), a.queue[n:]...)
	}
	a.mu.Unlock()
}

func (a *Agent) queued() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.queue)
}

// flush sends the waiting values; on failure they wait for the next try.
func (a *Agent) flush(ctx context.Context) {
	a.mu.Lock()
	batch := a.queue
	if len(batch) > protocol.MaxMonAgentValues {
		batch = batch[:protocol.MaxMonAgentValues]
	}
	a.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	host, _ := os.Hostname()
	res, err := a.api.send(ctx, protocol.MonAgentValues{Version: Version, OS: osName(), Hostname: host, Values: batch})
	if err != nil {
		a.log.Warn("sending values failed; trying again later", "values", len(batch), "err", err)
		var ae *apiError
		if !errors.As(err, &ae) || ae.Status >= 500 || ae.Status == 401 || ae.Status == 429 {
			return
		}
		// The server refuses the batch itself (400): drop it, or it would
		// block everything after it.
	}
	if res.Rejected > 0 {
		a.log.Info("ClusterForge did not take every value", "rejected", res.Rejected, "first", first(res.Errors))
	}
	a.mu.Lock()
	a.queue = a.queue[min(len(batch), len(a.queue)):]
	a.mu.Unlock()
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// osName names the system for ClusterForge.
func osName() string {
	if n := systemName(); n != "" {
		return n
	}
	return runtime.GOOS + "/" + runtime.GOARCH
}
