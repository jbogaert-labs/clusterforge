package pbs

import (
	"testing"
	"time"
)

func TestDailyPeaks(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	start := time.Date(2026, 11, 29, 22, 0, 0, 0, time.UTC).Unix()
	got := dailyPeaks(Datastore{HistoryStart: start, HistoryDelta: 3600, History: []*float64{f(0.2), f(0.3), f(0.25), nil, f(0.1)}})
	d1, d2 := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if len(got) != 2 || got[d1] != 0.3 || got[d2] != 0.25 {
		t.Fatalf("%v", got)
	}
	if dailyPeaks(Datastore{}) != nil {
		t.Fatal("zonder geschiedenis")
	}
}
