package httpapi

import (
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

func TestDailyOldestOf(t *testing.T) {
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	ago := func(h int) *time.Time { v := now.Add(-time.Duration(h) * time.Hour); return &v }
	items := []gen.AttentionItem{
		{Id: "a", Title: "A", Since: ago(30)},
		{Id: "b", Title: "B", Since: ago(5)},
		{Id: "c", Title: "C", Since: ago(100)},
		{Id: "d", Title: "D"},
		{Id: "e", Title: "E", Since: ago(48)},
		{Id: "f", Title: "F", Since: ago(26)},
		{Id: "totp-off", Title: "T", Since: ago(500)},
	}
	got := dailyOldestOf(items, now)
	if len(got) != 3 || got[0].Title != "C" || got[1].Title != "E" || got[2].Title != "A" {
		t.Fatalf("%+v", got)
	}
}
