package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Backlog 17: een regel tijdelijk wegzetten; ze komt terug als er meer bij
// komt, na de tijd, of met de hand. Een kijker mag niet wegzetten.
func TestAttentionSnooze(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	ids := func() map[string]int {
		var a struct {
			Items []struct {
				ID    string `json:"id"`
				Count int    `json:"count"`
			} `json:"items"`
		}
		c.do("GET", "/api/v1/attention", nil, &a)
		out := map[string]int{}
		for _, it := range a.Items {
			out[it.ID] = it.Count
		}
		return out
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'degraded')`); err != nil {
		t.Fatal(err)
	}
	if ids()["clusters-degraded"] != 1 {
		t.Fatalf("start: %+v", ids())
	}
	for _, bad := range []map[string]any{
		{"id": "clusters-degraded", "days": 3, "reason": "x"},
		{"id": "clusters-degraded", "days": 1, "reason": " "},
		{"id": "bestaat-niet", "days": 1, "reason": "x"},
	} {
		if s := c.do("POST", "/api/v1/attention/snoozes", bad, nil); s != http.StatusBadRequest && s != http.StatusNotFound {
			t.Fatalf("fout verzoek %+v: %d", bad, s)
		}
	}
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	v.login("kijker", "een-lang-wachtwoord", "")
	if s := v.do("POST", "/api/v1/attention/snoozes", map[string]any{"id": "clusters-degraded", "days": 1, "reason": "x"}, nil); s != http.StatusForbidden {
		t.Fatalf("kijker: %d", s)
	}
	if s := c.do("POST", "/api/v1/attention/snoozes", map[string]any{"id": "clusters-degraded", "days": 7, "reason": "schijf besteld"}, nil); s != http.StatusNoContent {
		t.Fatalf("wegzetten: %d", s)
	}
	if _, ok := ids()["clusters-degraded"]; ok {
		t.Fatal("weggezette regel staat er nog")
	}
	var list struct {
		Items []struct {
			ItemID    string `json:"item_id"`
			Reason    string `json:"reason"`
			CreatedBy string `json:"created_by"`
		} `json:"items"`
	}
	v.do("GET", "/api/v1/attention/snoozes", nil, &list)
	if len(list.Items) != 1 || list.Items[0].Reason != "schijf besteld" || list.Items[0].CreatedBy != "admin" || list.Items[0].ItemID != "clusters-degraded" {
		t.Fatalf("lijst: %+v", list)
	}
	// Er komt een cluster bij: de regel komt terug.
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('db', 'DB', 'generic', 'lab', 'degraded')`); err != nil {
		t.Fatal(err)
	}
	if ids()["clusters-degraded"] != 2 {
		t.Fatalf("meer erbij: %+v", ids())
	}
	// Opnieuw wegzetten, dan verlopen laten: terug.
	c.do("POST", "/api/v1/attention/snoozes", map[string]any{"id": "clusters-degraded", "days": 1, "reason": "bezig"}, nil)
	if _, ok := ids()["clusters-degraded"]; ok {
		t.Fatal("tweede keer wegzetten")
	}
	_, _ = e.pool.Exec(ctx, `UPDATE attention_snoozes SET until = now() - interval '1 minute'`)
	if ids()["clusters-degraded"] != 2 {
		t.Fatalf("na de tijd: %+v", ids())
	}
	// Met de hand terugzetten.
	c.do("POST", "/api/v1/attention/snoozes", map[string]any{"id": "clusters-degraded", "days": 1, "reason": "bezig"}, nil)
	if s := c.do("DELETE", "/api/v1/attention/snoozes/clusters-degraded", nil, nil); s != http.StatusNoContent {
		t.Fatalf("terugzetten: %d", s)
	}
	if ids()["clusters-degraded"] != 2 {
		t.Fatalf("na terugzetten: %+v", ids())
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action IN ('attention.snoozed', 'attention.unsnoozed')`).Scan(&n)
	if n != 4 {
		t.Fatalf("events: %d", n)
	}
}
