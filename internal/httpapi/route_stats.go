package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Backlog 67: per route hoe vaak en hoe snel de API antwoordt, voor
// /metrics. Per route-patroon (niet per pad), zodat ids de reeksen niet
// opblazen. Streams en websockets tellen niet: die staan bewust lang open.

// routeBuckets zijn de grenzen van de histogram in seconden.
var routeBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type routeKey struct{ method, route, code string }

type routeHist struct {
	count   uint64
	sum     float64
	buckets []uint64 // per grens in routeBuckets, cumulatief bij het schrijven
}

type routeStats struct {
	mu sync.Mutex
	m  map[routeKey]*routeHist
	// recent (backlog 100): per route en methode het laatste uur in
	// emmers van een minuut, voor de regel over veel 5xx.
	recent map[string]*[60]minuteBucket
}

type minuteBucket struct {
	minute       int64
	total, error uint64
}

func newRouteStats() *routeStats {
	return &routeStats{m: map[routeKey]*routeHist{}, recent: map[string]*[60]minuteBucket{}}
}

// note telt een antwoord in het laatste uur.
func (rs *routeStats) note(route string, failed bool, now time.Time) {
	mnt := now.Unix() / 60
	rs.mu.Lock()
	defer rs.mu.Unlock()
	b := rs.recent[route]
	if b == nil {
		b = &[60]minuteBucket{}
		rs.recent[route] = b
	}
	slot := &b[mnt%60]
	if slot.minute != mnt {
		*slot = minuteBucket{minute: mnt}
	}
	slot.total++
	if failed {
		slot.error++
	}
}

// routeErrors is een route met veel 5xx in het laatste uur.
type routeErrors struct {
	Route         string
	Total, Errors uint64
}

// failing geeft de routes met minstens minErr antwoorden 5xx in het laatste
// uur die samen minstens share van hun antwoorden zijn, meeste fouten eerst.
func (rs *routeStats) failing(now time.Time, minErr uint64, share float64) []routeErrors {
	mnt := now.Unix() / 60
	rs.mu.Lock()
	var out []routeErrors
	for route, b := range rs.recent {
		var e routeErrors
		e.Route = route
		for _, slot := range b {
			if mnt-slot.minute < 60 {
				e.Total += slot.total
				e.Errors += slot.error
			}
		}
		if e.Errors >= minErr && float64(e.Errors) >= share*float64(e.Total) {
			out = append(out, e)
		}
	}
	rs.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Errors != out[j].Errors {
			return out[i].Errors > out[j].Errors
		}
		return out[i].Route < out[j].Route
	})
	return out
}

func (rs *routeStats) observe(k routeKey, d time.Duration) {
	sec := d.Seconds()
	rs.mu.Lock()
	defer rs.mu.Unlock()
	h := rs.m[k]
	if h == nil {
		h = &routeHist{buckets: make([]uint64, len(routeBuckets))}
		rs.m[k] = h
	}
	h.count++
	h.sum += sec
	for i, b := range routeBuckets {
		if sec <= b {
			h.buckets[i]++
			break
		}
	}
}

// middleware meet elke API-aanvraag.
func (rs *routeStats) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") ||
			strings.Contains(r.Header.Get("Accept"), "text/event-stream") ||
			strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			next.ServeHTTP(w, r)
			return
		}
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)
		route := ""
		if rc := chi.RouteContext(r.Context()); rc != nil {
			route = rc.RoutePattern()
		}
		if route == "" || route == "/*" || strings.HasSuffix(route, "/*") {
			route = "onbekend"
		}
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		// A request the client dropped is not a fault of the server, whatever
		// the handler still answered: a query that was cancelled halfway
		// would otherwise count as a 5xx and raise the alert on failing
		// routes after a few reloads of a busy page.
		if status >= 500 && clientGone(r) {
			status = statusClientClosedRequest
		}
		rs.observe(routeKey{method: r.Method, route: route, code: fmt.Sprintf("%dxx", status/100)}, time.Since(start))
		rs.note(r.Method+" "+route, status >= 500, time.Now())
	})
}

// write schrijft de histogrammen in het Prometheus-formaat.
func (rs *routeStats) write(m *promWriter) {
	const name = "clusterforge_http_request_duration_seconds"
	m.help(name, "histogram", "Duur van de API-aanvragen per route, methode en statusklasse.")
	rs.mu.Lock()
	keys := make([]routeKey, 0, len(rs.m))
	for k := range rs.m {
		keys = append(keys, k)
	}
	snap := make(map[routeKey]routeHist, len(keys))
	for _, k := range keys {
		h := rs.m[k]
		snap[k] = routeHist{count: h.count, sum: h.sum, buckets: append([]uint64(nil), h.buckets...)}
	}
	rs.mu.Unlock()
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.route != b.route {
			return a.route < b.route
		}
		if a.method != b.method {
			return a.method < b.method
		}
		return a.code < b.code
	})
	for _, k := range keys {
		h := snap[k]
		labels := func(extra ...string) map[string]string {
			l := map[string]string{"method": k.method, "route": k.route, "code": k.code}
			if len(extra) == 2 {
				l[extra[0]] = extra[1]
			}
			return l
		}
		var cum uint64
		for i, b := range routeBuckets {
			cum += h.buckets[i]
			m.line(name+"_bucket", labels("le", fmt.Sprintf("%g", b)), float64(cum))
		}
		m.line(name+"_bucket", labels("le", "+Inf"), float64(h.count))
		m.line(name+"_sum", labels(), h.sum)
		m.line(name+"_count", labels(), float64(h.count))
	}
}

// routeSummary is één route voor "ClusterForge zelf" (backlog 83).
type routeSummary struct {
	Method string  `json:"method"`
	Route  string  `json:"route"`
	Count  uint64  `json:"count"`
	AvgMs  float64 `json:"avg_ms"`
	// P95Ms is de bovengrens van de emmer waarin de 95e percentiel valt;
	// -1 als hij boven de hoogste grens ligt.
	P95Ms  float64 `json:"p95_ms"`
	Errors uint64  `json:"errors"` // 5xx
}

// slowest vat de histogrammen samen per route en methode (statusklassen
// samen) en geeft de traagste n, op gemiddelde duur. Routes met minder dan
// min aanvragen tellen niet: één trage aanvraag zegt weinig.
func (rs *routeStats) slowest(n int, min uint64) []routeSummary {
	type agg struct {
		count, errors uint64
		sum           float64
		buckets       []uint64
	}
	m := map[[2]string]*agg{}
	rs.mu.Lock()
	for k, h := range rs.m {
		key := [2]string{k.method, k.route}
		a := m[key]
		if a == nil {
			a = &agg{buckets: make([]uint64, len(routeBuckets))}
			m[key] = a
		}
		a.count += h.count
		a.sum += h.sum
		if k.code == "5xx" {
			a.errors += h.count
		}
		for i, b := range h.buckets {
			a.buckets[i] += b
		}
	}
	rs.mu.Unlock()
	out := []routeSummary{}
	for k, a := range m {
		if a.count < min {
			continue
		}
		p95 := -1.0
		var cum uint64
		for i, b := range a.buckets {
			cum += b
			if float64(cum) >= 0.95*float64(a.count) {
				p95 = routeBuckets[i] * 1000
				break
			}
		}
		out = append(out, routeSummary{Method: k[0], Route: k[1], Count: a.count, AvgMs: a.sum / float64(a.count) * 1000, P95Ms: p95, Errors: a.errors})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AvgMs != out[j].AvgMs {
			return out[i].AvgMs > out[j].AvgMs
		}
		return out[i].Route < out[j].Route
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// selfRoutes geeft de traagste API-routes sinds de start van deze server.
func (s *Server) GetSelfRoutes(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	// Backlog 109: elke route met een serverfout in het laatste uur.
	failing := []map[string]any{}
	for _, f := range s.routes.failing(time.Now(), 1, 0) {
		failing = append(failing, map[string]any{"route": f.Route, "total": f.Total, "errors": f.Errors})
	}
	out := map[string]any{"since": processStart, "routes": s.routes.slowest(10, 5), "failing": failing}
	// Backlog 122: wanneer een scraper /metrics het laatst las.
	if m := s.metricsRead.get(); m != nil {
		out["metrics_read"] = map[string]any{"at": m.At, "token": m.Token}
	}
	writeJSON(w, http.StatusOK, out)
}
