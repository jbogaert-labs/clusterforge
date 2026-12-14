package httpapi

import (
	"context"
	"testing"
)

// TestDiskWearAttention: oranje vanaf 70%, rood vanaf 90% of bij een
// SMART-fout; /disk-wear geeft de trend (testronde 30/11, punt 15).
func TestDiskWearAttention(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('i9') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		key, model, health string
		used               any
	}{{"a", "Samsung 980", "PASSED", 72}, {"b", "Crucial", "PASSED", 93}, {"c", "WD Red", "FAILED", nil}, {"d", "Intel", "PASSED", 20}} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO disk_wear (node_id, disk_key, devpath, model, health, used_pct, read_at) VALUES ($1, $2, '/dev/'||$2, $3, $4, $5, now())`,
			id, d.key, d.model, d.health, d.used); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO disk_wear_history (node_id, disk_key, day, used_pct) VALUES ($1, 'a', current_date - 30, 69), ($1, 'a', current_date, 72)`, id); err != nil {
		t.Fatal(err)
	}
	var a struct {
		Items []struct{ ID, Title, Detail, Tone string } `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &a)
	got := map[string]string{}
	for _, it := range a.Items {
		got[it.ID] = it.Tone + " " + it.Title + " | " + it.Detail
	}
	if got["disk-wear"] != "amber 1 SSD is voor meer dan 70% versleten | i9: /dev/a Samsung 980 72%" {
		t.Fatalf("oranje: %q", got["disk-wear"])
	}
	if got["disk-wear-red"] != "red 2 schijven moeten dringend vervangen worden | i9: /dev/b Crucial 93%, i9: /dev/c WD Red SMART FAILED" {
		t.Fatalf("rood: %q", got["disk-wear-red"])
	}
	var w struct {
		Items []struct {
			Devpath  string   `json:"devpath"`
			PerMonth *float64 `json:"per_month"`
			DaysLeft *int     `json:"days_left"`
		} `json:"items"`
	}
	c.do("GET", "/api/v1/disk-wear", nil, &w)
	for _, d := range w.Items {
		if d.Devpath == "/dev/a" {
			if d.PerMonth == nil || *d.PerMonth != 3 || d.DaysLeft == nil || *d.DaysLeft != 280 {
				t.Fatalf("trend: %+v", d)
			}
			return
		}
	}
	t.Fatalf("geen /dev/a: %+v", w.Items)
}
