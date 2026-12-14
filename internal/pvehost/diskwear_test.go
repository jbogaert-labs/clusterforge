package pvehost

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestWearBits(t *testing.T) {
	for used, want := range map[int]int{10: 0, 69: 0, 70: 70, 79: 70, 85: 80, 95: 90} {
		if got := WearLevel(used); got != want {
			t.Errorf("WearLevel(%d) = %d, wil %d", used, got, want)
		}
	}
	for raw, want := range map[string]int{`25`: 75, `"25"`: 75, `100`: 0, `"N/A"`: -1, ``: -1} {
		got := pveDisk{Wearout: json.RawMessage(raw)}.usedPct()
		if (got == nil) != (want < 0) || (got != nil && int(*got) != want) {
			t.Errorf("usedPct(%s) = %v, wil %d", raw, got, want)
		}
	}
	if !DiskHealthy("PASSED") || !DiskHealthy("") || !DiskHealthy("OK") || DiskHealthy("FAILED") {
		t.Error("DiskHealthy")
	}
	d0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	pm, left, ok := WearTrend([]time.Time{d0, d0.AddDate(0, 0, 30)}, []int{60, 63})
	if !ok || pm != 3 || left != 370 {
		t.Fatalf("trend: %v %v %v", pm, left, ok)
	}
	if _, _, ok := WearTrend([]time.Time{d0, d0.AddDate(0, 0, 5)}, []int{60, 63}); ok {
		t.Fatal("te kort")
	}
}

func wears(d []pveDisk) []wearDisk {
	out := make([]wearDisk, 0, len(d))
	for _, x := range d {
		out = append(out, x.wear())
	}
	return out
}

// TestStoreDiskWear: één melding per drempel per schijf, en één bij een
// SMART-fout; een verdwenen schijf gaat weg (testronde 30/11, punt 15).
func TestStoreDiskWear(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	log := slog.New(slog.DiscardHandler)
	s := &Service{pool: pool, q: q, ev: events.NewWriter(q, log), log: log}
	var h Host
	h.Hostname, h.PVENode = "i9", "i9"
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('i9') RETURNING id`).Scan(&h.NodeID); err != nil {
		t.Fatal(err)
	}
	disk := func(wear, health string) []pveDisk {
		return []pveDisk{
			{DevPath: "/dev/nvme0n1", Model: "Samsung 980", Serial: "S1", Type: "nvme", Health: health, Wearout: json.RawMessage(wear)},
			{DevPath: "/dev/sda", Model: "WD Red", Serial: "W1", Type: "hdd", Health: "PASSED", Wearout: json.RawMessage(`"N/A"`)},
		}
	}
	now := time.Now()
	count := func(action string) int {
		var n int
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = $1`, action).Scan(&n)
		return n
	}
	for i, step := range []struct {
		wear, health string
		high, smart  int
	}{
		{`40`, "PASSED", 0, 0}, // 60%
		{`28`, "PASSED", 1, 0}, // 72% → 70
		{`27`, "PASSED", 1, 0}, // 73%, al gemeld
		{`15`, "FAILED", 2, 1}, // 85% → 80, SMART-fout
		{`15`, "FAILED", 2, 1}, // niets nieuws
	} {
		if err := s.storeDiskWear(ctx, h.NodeID, h.Hostname, wears(disk(step.wear, step.health)), now.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if count("disk.wear_high") != step.high || count("disk.smart_failed") != step.smart {
			t.Fatalf("stap %d: %d hoog, %d smart", i, count("disk.wear_high"), count("disk.smart_failed"))
		}
	}
	rows, err := q.ListDiskWear(ctx)
	if err != nil || len(rows) != 2 || rows[0].UsedPct == nil || *rows[0].UsedPct != 85 || rows[1].UsedPct != nil {
		t.Fatalf("rijen: %+v %v", rows, err)
	}
	// De HDD is weg.
	if err := s.storeDiskWear(ctx, h.NodeID, h.Hostname, wears(disk(`15`, "FAILED")[:1]), now.Add(10*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rows, _ := q.ListDiskWear(ctx); len(rows) != 1 {
		t.Fatalf("na verwijderen: %+v", rows)
	}
}
