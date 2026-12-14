package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// Backlog 67: per route-patroon een histogram, ids blazen niets op.
func TestRouteStats(t *testing.T) {
	rs := newRouteStats()
	r := chi.NewRouter()
	r.Use(rs.middleware)
	r.Route("/api/v1", func(api chi.Router) {
		api.Get("/clusters/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
		api.Get("/ok", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	})
	r.Get("/", func(w http.ResponseWriter, _ *http.Request) {})
	for _, p := range []string{"/api/v1/clusters/a", "/api/v1/clusters/b", "/api/v1/ok", "/", "/api/v1/nergens"} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	m := &promWriter{}
	rs.write(m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_http_request_duration_seconds_count{code="4xx",method="GET",route="/api/v1/clusters/{id}"} 2`,
		`clusterforge_http_request_duration_seconds_count{code="2xx",method="GET",route="/api/v1/ok"} 1`,
		`clusterforge_http_request_duration_seconds_bucket{code="2xx",le="+Inf",method="GET",route="/api/v1/ok"} 1`,
		`clusterforge_http_request_duration_seconds_count{code="4xx",method="GET",route="onbekend"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("mist %s in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `route="/"`) || strings.Contains(out, "clusters/a") {
		t.Fatalf("niet-API of pad als label:\n%s", out)
	}
}

// Backlog 83: de traagste routes, statusklassen samen, met een minimum.
func TestRouteStatsSlowest(t *testing.T) {
	rs := newRouteStats()
	for range 30 {
		rs.observe(routeKey{"GET", "/api/v1/traag", "2xx"}, 2*time.Second)
	}
	rs.observe(routeKey{"GET", "/api/v1/traag", "5xx"}, 20*time.Second)
	for range 10 {
		rs.observe(routeKey{"GET", "/api/v1/snel", "2xx"}, 10*time.Millisecond)
	}
	rs.observe(routeKey{"POST", "/api/v1/eenmalig", "2xx"}, time.Minute)
	got := rs.slowest(10, 5)
	if len(got) != 2 || got[0].Route != "/api/v1/traag" || got[0].Count != 31 || got[0].Errors != 1 || got[0].P95Ms != 2500 ||
		got[1].Route != "/api/v1/snel" || got[1].P95Ms != 50 {
		t.Fatalf("%+v", got)
	}
	if got := rs.slowest(1, 5); len(got) != 1 {
		t.Fatalf("n: %+v", got)
	}
}
