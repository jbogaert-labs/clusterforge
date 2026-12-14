package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Backlog 122: /self/routes zegt wanneer /metrics het laatst gelezen werd.
func TestMetricsRead(t *testing.T) {
	_, c := adminClient(t)
	var out struct {
		MetricsRead *struct {
			At    string `json:"at"`
			Token string `json:"token"`
		} `json:"metrics_read"`
	}
	if s := c.do("GET", "/api/v1/self/routes", nil, &out); s != http.StatusOK || out.MetricsRead != nil {
		t.Fatalf("voor: %d %+v", s, out.MetricsRead)
	}
	var tok struct {
		Token string `json:"token"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "prometheus", "scopes": []string{"metrics"}}, &tok); s != http.StatusCreated {
		t.Fatalf("token: %d", s)
	}
	if s, _ := getBody(t, c.base+"/api/v1/metrics", tok.Token); s != http.StatusOK {
		t.Fatalf("metrics: %d", s)
	}
	if s := c.do("GET", "/api/v1/self/routes", nil, &out); s != http.StatusOK || out.MetricsRead == nil || out.MetricsRead.Token != "prometheus" || out.MetricsRead.At == "" {
		t.Fatalf("na: %d %+v", s, out.MetricsRead)
	}
}

// Backlog 123: eerst gelezen, dan een half uur niet meer.
func TestMetricsStaleAttention(t *testing.T) {
	s := &Server{}
	if items := s.metricsStaleAttention(context.Background()); items != nil {
		t.Fatalf("nooit gelezen: %+v", items)
	}
	s.metricsRead.note("prometheus", time.Now().Add(-10*time.Minute))
	if items := s.metricsStaleAttention(context.Background()); items != nil {
		t.Fatalf("recent: %+v", items)
	}
	s.metricsRead.note("prometheus", time.Now().Add(-31*time.Minute))
	items := s.metricsStaleAttention(context.Background())
	if len(items) != 1 || items[0].Id != "metrics-stale" || !strings.Contains(items[0].Detail, "prometheus") || items[0].Help == nil {
		t.Fatalf("oud: %+v", items)
	}
}
