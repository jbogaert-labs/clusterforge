package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Backlog 217: lezingen van /api/v1/data per tabel in /metrics.
func TestDataReads(t *testing.T) {
	var d dataReads
	m := &promWriter{}
	d.write(m)
	if m.b.String() != "" {
		t.Fatalf("zonder lezingen: %q", m.b.String())
	}
	at := time.Unix(1764576000, 0)
	d.note("uptime_daily", at.Add(-time.Hour))
	d.note("uptime_daily", at)
	d.note("flows_hourly", at)
	d.truncated("flows_hourly")
	d.took("flows_hourly", 1500*time.Millisecond)
	d.took("flows_hourly", 500*time.Millisecond)
	d.truncated("onbekend")
	m = &promWriter{}
	d.write(m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_data_reads_total{table="flows_hourly"} 1`,
		`clusterforge_data_reads_total{table="uptime_daily"} 2`,
		`clusterforge_data_last_read_timestamp_seconds{table="uptime_daily"} 1.764576e+09`,
		`clusterforge_data_truncated_total{table="flows_hourly"} 1`,
		`clusterforge_data_read_seconds_total{table="flows_hourly"} 2`,
		`clusterforge_data_last_read_seconds{table="flows_hourly"} 0.5`,
		`clusterforge_data_last_read_seconds{table="uptime_daily"} 0`,
		`clusterforge_data_truncated_total{table="uptime_daily"} 0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "onbekend") {
		t.Errorf("afkappen zonder lezing telt mee:\n%s", out)
	}
}

// Backlog 228: een tabel die eerder gelezen werd, twee dagen niet meer.
func TestDataStaleAttention(t *testing.T) {
	s := &Server{}
	if items := s.dataStaleAttention(context.Background()); items != nil {
		t.Fatalf("nooit gelezen: %+v", items)
	}
	s.dataReads.note("uptime_daily", time.Now().Add(-time.Hour))
	if items := s.dataStaleAttention(context.Background()); items != nil {
		t.Fatalf("recent: %+v", items)
	}
	s.dataReads.note("jobs", time.Now().Add(-49*time.Hour))
	s.dataReads.note("incidents", time.Now().Add(-72*time.Hour))
	items := s.dataStaleAttention(context.Background())
	if len(items) != 1 || items[0].Id != "data-stale" || items[0].Count != 2 || !strings.HasPrefix(items[0].Detail, "incidents, jobs:") || items[0].Help == nil {
		t.Fatalf("oud: %+v", items)
	}
}
