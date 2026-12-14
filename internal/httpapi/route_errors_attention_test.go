package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Backlog 100: een route met veel 5xx in het laatste uur.
func TestRouteErrorsAttention(t *testing.T) {
	s := &Server{routes: newRouteStats()}
	now := time.Now()
	for i := range 40 {
		s.routes.note("GET /clusters", i%2 == 0, now) // 20 van 40
		s.routes.note("GET /nodes", i == 0, now)      // 1 van 40
	}
	for range 12 {
		s.routes.note("POST /jobs", true, now.Add(-2*time.Hour)) // te oud
	}
	items := s.routeErrorsAttention(context.Background())
	if len(items) != 1 || items[0].Id != "api-route-errors" || items[0].Count != 1 ||
		!strings.Contains(items[0].Detail, "GET /clusters: 20 van 40") || items[0].Help == nil {
		t.Fatalf("%+v", items)
	}
	// Weinig fouten in verhouding: geen regel.
	s = &Server{routes: newRouteStats()}
	for i := range 200 {
		s.routes.note("GET /audit", i < 15, now)
	}
	if items := s.routeErrorsAttention(context.Background()); len(items) != 0 {
		t.Fatalf("15 van 200: %+v", items)
	}
	if items := (&Server{}).routeErrorsAttention(context.Background()); items != nil {
		t.Fatal("zonder routestats")
	}
}

// Backlog 109: /self/routes noemt de routes met fouten van het laatste uur.
func TestSelfRoutesFailing(t *testing.T) {
	e, c := adminClient(t)
	e.api.routes.note("GET /api/v1/kapot", true, time.Now())
	e.api.routes.note("GET /api/v1/kapot", false, time.Now())
	var out struct {
		Failing []struct {
			Route  string `json:"route"`
			Total  int    `json:"total"`
			Errors int    `json:"errors"`
		} `json:"failing"`
	}
	if s := c.do("GET", "/api/v1/self/routes", nil, &out); s != 200 || len(out.Failing) != 1 || out.Failing[0].Route != "GET /api/v1/kapot" ||
		out.Failing[0].Errors != 1 || out.Failing[0].Total != 2 {
		t.Fatalf("%d %+v", s, out)
	}
}
