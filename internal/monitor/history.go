package monitor

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
)

// Reading the history back when the engine starts.
//
// The engine keeps the values its triggers look back on in memory. After a
// restart of the server, or when another node takes the engine over, that
// memory is empty: every function over a period was unknown until the
// engine had run for that long. A rule on the average of an hour said
// nothing for an hour, a forecast over a day nothing for a day.
//
// At its start the engine therefore reads back what the triggers and the
// calculated items of each host read, and no more than that:
//
//   - the last value of each of those items, from the database
//     (mon_item_values). change() and prev() then see a change that came
//     with the restart, such as a new version, and a rule on the last
//     value decides before the item is read again;
//   - for numeric items, the values of the period a function looks back
//     on, from VictoriaMetrics (trends.go).
//
// Text values over a period are only kept in memory: such a function
// still waits. Without a metrics store, or when it does not answer, every
// function over a period waits as before.

const (
	// historySlack is read on top of a period, so the value just before
	// it is there too.
	historySlack = 2 * time.Minute
	// readBackTries is how many rounds the engine asks a metrics store
	// that does not answer.
	readBackTries = 3
	// readBackTimeout bounds one try: the round waits for it.
	readBackTimeout = 20 * time.Second
	// readBackChunk is how many items go into one request.
	readBackChunk   = 40
	readBackWorkers = 4
)

// lookback is how far back a function looks on an item: d in time, or n
// values.
type lookback struct {
	key string
	d   time.Duration
	n   int
}

// lookbacks lists what the item functions of the expression look back on.
// A function that only reads the last value needs no history and is left
// out, and so is nodata(), which counts from the start of the engine.
func (e *Expr) lookbacks(macros func(name, context string) (string, bool)) []lookback {
	var out []lookback
	c := &evalCtx{macros: macros, hist: func(string) ([]Sample, bool) { return nil, false }}
	var walk func(n node)
	walk = func(n node) {
		switch x := n.(type) {
		case *binNode:
			walk(x.l)
			walk(x.r)
		case *notNode:
			walk(x.n)
		case *negNode:
			walk(x.n)
		case *funcNode:
			for _, a := range x.args {
				walk(a)
			}
			if x.ref == "" {
				return
			}
			name, _ := strings.CutSuffix(x.name, "_foreach")
			switch name {
			case "nodata", "hasdata", "info", "length", "fuzzytime":
				return
			case "change", "prev":
				out = append(out, lookback{key: x.ref, n: 2})
				return
			}
			d, k, ok := window(c, x.args, 0)
			if !ok || name == "last" && k < 2 {
				return
			}
			out = append(out, lookback{x.ref, d, k})
		}
	}
	walk(e.root)
	return out
}

// historyNeeds gives the items of each host that its triggers and
// calculated items read, with how far back they look on it: 0 when the last
// value is enough, and for an item that is not numeric, because only
// numbers can be read back over a period.
func historyNeeds(cfg *engConfig) map[itemRef]time.Duration {
	needs := map[itemRef]time.Duration{}
	add := func(h *engHost, e *Expr) {
		if e == nil {
			return
		}
		hi := cfg.hostItems(h)
		items := hi.byKey
		for _, key := range e.Refs {
			if _, ok := needs[itemRef{h.id, key}]; !ok && items[key] != nil {
				needs[itemRef{h.id, key}] = 0
			}
		}
		for _, lb := range e.lookbacks(func(n, c string) (string, bool) { return cfg.macro(h, n, c) }) {
			it := items[lb.key]
			if it == nil || it.valueType != "float" && it.valueType != "unsigned" {
				continue
			}
			d := lb.d
			if lb.n > 0 {
				// Twice the number of reads: one may have failed.
				d = time.Duration(2*lb.n) * itemInterval(cfg, h, hi, it)
			}
			d = min(d+historySlack, historyKeep)
			if ref := (itemRef{h.id, lb.key}); d > needs[ref] {
				needs[ref] = d
			}
		}
	}
	formulas := map[string]*Expr{}
	for _, h := range cfg.hosts {
		if h.isCluster {
			continue
		}
		// A cluster trigger reads the items of the hosts of the cluster
		// its template applies to, so it counts for each of them.
		for _, t := range cfg.triggers {
			if applies(h, t.templateID, t.hostID) {
				add(h, t.expr)
				add(h, t.recovery)
			}
		}
		for i := range cfg.items {
			it := &cfg.items[i]
			if it.typ != "calculated" || !applies(h, it.templateID, it.hostID) {
				continue
			}
			f, _ := it.params["params"].(string)
			e, ok := formulas[f]
			if !ok {
				e, _ = ParseExpression(f)
				formulas[f] = e
			}
			add(h, e)
		}
	}
	return needs
}

// valueSelector selects the stored values of one item of one host.
func valueSelector(ref itemRef) string {
	return valueMetric + `{host_id="` + ref.host.String() + `",key=` + strconv.Quote(ref.key) + `}`
}

// seedHistory gives the items of needs their last value from before this
// start, as the database kept it, unless it is in memory already. It gives
// the number of values it added.
func (s *Service) seedHistory(ctx context.Context, needs map[itemRef]time.Duration) (int, error) {
	hosts, keys := make([]uuid.UUID, 0, len(needs)), make([]string, 0, len(needs))
	for ref := range needs {
		hosts, keys = append(hosts, ref.host), append(keys, ref.key)
	}
	// An item whose last read failed still has its last value, unless it
	// never had one.
	rows, err := s.pool.Query(ctx, `SELECT v.host_id, v.key, v.value, v.clock FROM mon_item_values v
		JOIN unnest($1::uuid[], $2::text[]) AS n(host_id, key) ON n.host_id = v.host_id AND n.key = v.key
		WHERE v.not_applicable = '' AND (v.error = '' OR v.value <> '')`, hosts, keys)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type last struct {
		ref itemRef
		s   Sample
	}
	var list []last
	for rows.Next() {
		var l last
		if err := rows.Scan(&l.ref.host, &l.ref.key, &l.s.Value, &l.s.At); err != nil {
			return 0, err
		}
		list = append(list, l)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	added := 0
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	for _, l := range list {
		m := s.eng.history[l.ref.host]
		if m == nil {
			m = map[string][]Sample{}
			s.eng.history[l.ref.host] = m
		}
		// In its place by time: on a server that ran beside the engine
		// before it took over, memory can hold older and newer values.
		h, ms := m[l.ref.key], l.s.At.UnixMilli()
		i := sort.Search(len(h), func(i int) bool { return h[i].At.UnixMilli() <= ms })
		if i < len(h) && h[i].At.UnixMilli() == ms {
			continue
		}
		m[l.ref.key] = slices.Insert(h, i, l.s)
		delete(s.eng.silent, l.ref)
		added++
	}
	return added, nil
}

// readBackHistory fills the history the triggers read from the database
// and the metrics store, once after the engine starts. Values the metrics
// store did not give are asked again in the next rounds, a few times.
func (s *Service) readBackHistory(ctx context.Context, cfg *engConfig, now time.Time) {
	s.eng.mu.Lock()
	done, tries := s.eng.readBack, s.eng.readTries
	s.eng.readTries++
	s.eng.mu.Unlock()
	if done {
		return
	}
	finish := func() {
		s.eng.mu.Lock()
		s.eng.readBack = true
		s.eng.mu.Unlock()
	}
	needs := historyNeeds(cfg)
	if tries == 0 && len(needs) > 0 {
		if n, err := s.seedHistory(ctx, needs); err != nil {
			if ctx.Err() != nil {
				return
			}
			s.log.Warn("monitoring: reading the last values back failed", "err", err)
		} else if n > 0 {
			s.log.Info("monitoring: last values read back", "values", n)
		}
	}
	if s.metrics == nil || !s.metrics.Enabled() {
		finish()
		return
	}
	// Per host: the items to read, the longest period first, so the
	// requests of a host each cover items with about the same period.
	perHost := map[uuid.UUID][]itemRef{}
	s.eng.mu.Lock()
	for ref, d := range needs {
		if _, ok := s.eng.reach[ref]; !ok && d > 0 {
			perHost[ref.host] = append(perHost[ref.host], ref)
		}
	}
	s.eng.mu.Unlock()
	if len(perHost) == 0 {
		finish()
		return
	}
	type job struct {
		refs []itemRef
		from time.Time
	}
	var jobs []job
	for _, refs := range perHost {
		sort.Slice(refs, func(i, j int) bool {
			if needs[refs[i]] != needs[refs[j]] {
				return needs[refs[i]] > needs[refs[j]]
			}
			return refs[i].key < refs[j].key
		})
		for chunk := range slices.Chunk(refs, readBackChunk) {
			jobs = append(jobs, job{chunk, now.Add(-needs[chunk[0]])})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, readBackTimeout)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	failed, read, values := 0, 0, 0
	var firstErr error
	queue := make(chan job)
	for range readBackWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range queue {
				selectors := make([]string, len(j.refs))
				for i, ref := range j.refs {
					selectors[i] = valueSelector(ref)
				}
				series, err := s.metrics.Export(ctx, selectors, j.from, now)
				mu.Lock()
				if err != nil {
					failed++
					if firstErr == nil {
						firstErr = err
					}
				} else {
					read += len(j.refs)
					values += s.mergeHistory(j.refs, series, j.from, now)
				}
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		queue <- j
	}
	close(queue)
	wg.Wait()
	switch {
	case failed == 0:
		finish()
		s.log.Info("monitoring: history read back", "items", read, "values", values)
	case tries+1 >= readBackTries:
		finish()
		s.log.Warn("monitoring: reading the history back failed; functions over a period wait until the engine has run that long",
			"requests_failed", failed, "items", read, "err", firstErr)
	}
}

// mergeHistory puts the stored values of the items refs, read back from
// from on, below what the engine has in memory, and remembers how far back
// the history of each now reaches. It gives the number of values added.
func (s *Service) mergeHistory(refs []itemRef, series []metrics.Stored, from, now time.Time) int {
	stored := map[itemRef]metrics.Stored{}
	for _, st := range series {
		id, err := uuid.Parse(st.Labels["host_id"])
		if err != nil {
			continue
		}
		stored[itemRef{id, st.Labels["key"]}] = st
	}
	added := 0
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	if s.eng.reach == nil {
		s.eng.reach = map[itemRef]time.Time{}
	}
	for _, ref := range refs {
		st := stored[ref]
		m := s.eng.history[ref.host]
		if m == nil {
			m = map[string][]Sample{}
			s.eng.history[ref.host] = m
		}
		// What is in memory came in since the start and is in the store
		// too, or will be in a moment: it stays, and the store gives what
		// is not there yet.
		have := map[int64]bool{}
		for _, x := range m[ref.key] {
			have[x.At.UnixMilli()] = true
		}
		h := slices.Clone(m[ref.key])
		for i, ms := range st.Timestamps {
			at := time.UnixMilli(ms)
			if have[ms] || at.After(now) || now.Sub(at) > historyKeep {
				continue
			}
			have[ms] = true
			h = append(h, Sample{At: at, Value: strconv.FormatFloat(st.Values[i], 'f', -1, 64)})
			added++
		}
		sort.SliceStable(h, func(i, j int) bool { return h[i].At.After(h[j].At) })
		reach := from
		if len(h) > historyMaxRows {
			// Too many to keep: the history reaches as far as its oldest
			// value.
			added -= len(h) - historyMaxRows
			h = h[:historyMaxRows]
			reach = h[len(h)-1].At
		}
		if len(h) > 0 {
			m[ref.key] = h
			delete(s.eng.silent, ref)
		}
		s.eng.reach[ref] = reach
	}
	return added
}

// reachOf gives how far back the history of the items of a host reaches,
// for the functions over a period. nil when the host started over after
// started, as after a maintenance window without data collection: its
// periods count from then.
func (s *Service) reachOf(host uuid.UUID, started time.Time) Reach {
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	if len(s.eng.reach) == 0 || s.eng.collectFrom[host].After(started) {
		return nil
	}
	return func(key string) time.Time {
		s.eng.mu.Lock()
		defer s.eng.mu.Unlock()
		return s.eng.reach[itemRef{host, key}]
	}
}

// reachEach is reachOf for a cluster trigger over hosts: as far back as
// the history of every host that has the item reaches.
func (r *evalRound) reachEach(hosts []*engHost) Reach {
	return func(key string) time.Time {
		var out time.Time
		for _, h := range hosts {
			if r.cfg.hostItems(h).byKey[key] == nil {
				continue
			}
			reach := r.s.reachOf(h.id, r.started)
			if reach == nil {
				return time.Time{}
			}
			t := reach(key)
			if t.IsZero() {
				return time.Time{}
			}
			if t.After(out) {
				out = t
			}
		}
		return out
	}
}
