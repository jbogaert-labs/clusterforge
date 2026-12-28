package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

func TestAttentionCacheUnit(t *testing.T) {
	var c attnCache
	calls := 0
	load := func() ([]gen.AttentionItem, error) {
		calls++
		return []gen.AttentionItem{{Id: "x", Count: calls}}, nil
	}
	a, _ := c.get(time.Minute, 1, load)
	b, _ := c.get(time.Minute, 1, load)
	if calls != 1 || a[0].Count != 1 || b[0].Count != 1 {
		t.Fatalf("tweede vraag moet uit de cache komen: calls=%d", calls)
	}
	c.clear()
	if b, _ = c.get(time.Minute, 1, load); calls != 2 || b[0].Count != 2 {
		t.Fatalf("na clear opnieuw laden: calls=%d", calls)
	}
	// ttl 0: geen cache.
	_, _ = c.get(0, 1, load)
	_, _ = c.get(0, 1, load)
	if calls != 4 {
		t.Fatalf("ttl 0 moet altijd laden: calls=%d", calls)
	}
	// Een fout gaat niet in de cache.
	var d attnCache
	if _, err := d.get(time.Minute, 1, func() ([]gen.AttentionItem, error) { return nil, errors.New("weg") }); err == nil {
		t.Fatal("fout verwacht")
	}
	if items, _ := d.get(time.Minute, 1, load); len(items) != 1 {
		t.Fatalf("na een fout opnieuw laden: %+v", items)
	}
	// clear tijdens het laden: resultaat niet bewaren.
	var e attnCache
	_, _ = e.get(time.Minute, 1, func() ([]gen.AttentionItem, error) {
		e.clear()
		return []gen.AttentionItem{{Id: "oud"}}, nil
	})
	if items, _ := e.get(time.Minute, 1, load); items[0].Id != "x" {
		t.Fatalf("oud resultaat bewaard: %+v", items)
	}
	// Nieuwe gebeurtenis (taak klaar, agent offline): opnieuw laden.
	var f attnCache
	n := 0
	cnt := func() ([]gen.AttentionItem, error) { n++; return []gen.AttentionItem{{Id: "f"}}, nil }
	_, _ = f.get(time.Minute, 5, cnt)
	_, _ = f.get(time.Minute, 5, cnt)
	if n != 1 {
		t.Fatalf("zelfde gebeurtenis moet uit de cache: n=%d", n)
	}
	_, _ = f.get(time.Minute, 6, cnt)
	if n != 2 {
		t.Fatalf("nieuwe gebeurtenis moet opnieuw laden: n=%d", n)
	}
	_, _ = f.get(time.Minute, -1, cnt)
	_, _ = f.get(time.Minute, -1, cnt)
	if n != 4 {
		t.Fatalf("onbekende gebeurtenis (-1) moet altijd laden: n=%d", n)
	}
}

func TestAttentionTimer(t *testing.T) {
	tm := newAttnTimer()
	tm.parts = []attnPart{{"a", time.Millisecond}, {"b", 3 * time.Millisecond}, {"c", 2 * time.Millisecond}}
	got := tm.slowest(2)
	if len(got) != 2 || got[0].name != "b" || got[1].name != "c" {
		t.Fatalf("traagste: %+v", got)
	}
}

func TestAttentionCached(t *testing.T) {
	e := newTestEnv(t)
	e.api.attnTTL = time.Minute
	e.createUser("morgan", "een-lang-wachtwoord", store.UserRoleViewer)
	c := e.client()
	c.login("morgan", "een-lang-wachtwoord", "")

	ids := func() map[string]bool {
		var a struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		if s := c.do("GET", "/api/v1/attention", nil, &a); s != 200 {
			t.Fatalf("attention: %d", s)
		}
		out := map[string]bool{}
		for _, it := range a.Items {
			out[it.ID] = true
		}
		return out
	}
	if got := ids(); !got["totp-off"] || got["clusters-down"] {
		t.Fatalf("start: %+v", got)
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'down')`); err != nil {
		t.Fatal(err)
	}
	// Uit de cache: de nieuwe storing is nog niet te zien, TOTP (per
	// gebruiker) wel.
	if got := ids(); got["clusters-down"] || !got["totp-off"] {
		t.Fatalf("cache verwacht: %+v", got)
	}
	// Elke wijzigende vraag maakt de cache leeg, ook een geweigerde.
	c.do("POST", "/api/v1/update-snapshots/delete", map[string]any{"id": "00000000-0000-0000-0000-000000000000"}, nil)
	if got := ids(); !got["clusters-down"] {
		t.Fatalf("na POST vers verwacht: %+v", got)
	}
}

// The shared list does not follow the request that starts it: when the
// browser drops that request, the list is still made in full, and that full
// list is what goes into the cache for the next request.
func TestAttentionSharedSurvivesDroppedRequest(t *testing.T) {
	e := newTestEnv(t)
	e.api.attnTTL = time.Minute
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('web', 'Web', 'generic', 'lab', 'down')`); err != nil {
		t.Fatal(err)
	}
	has := func(items []gen.AttentionItem, id string) bool {
		for _, it := range items {
			if it.Id == id {
				return true
			}
		}
		return false
	}
	dropped, cancel := context.WithCancel(context.Background())
	cancel()
	items, err := e.api.attentionShared(dropped)
	if err != nil {
		t.Fatalf("list for a dropped request: %v", err)
	}
	if !has(items, "clusters-down") {
		t.Fatalf("list for a dropped request misses the cluster that is down: %+v", items)
	}
	// What the cache holds now is what the next request gets. Reading it
	// here, and not through a second request, keeps the test apart from
	// the events the test server writes in the background: a new event
	// makes the next request load again.
	e.api.attnCache.mu.Lock()
	kept := e.api.attnCache.items
	e.api.attnCache.mu.Unlock()
	if !has(kept, "clusters-down") {
		t.Fatalf("the cache does not hold the full list of the dropped request: %+v", kept)
	}
}
