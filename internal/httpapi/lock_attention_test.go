package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestLockAttention: testronde 30/11, punt 12. De sync houdt bij sinds
// wanneer een slot staat; een back-uplock telt na 6 uur, een ander slot na
// een uur.
func TestLockAttention(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	q := store.New(e.pool)
	conn := uuid.New()
	if _, err := e.pool.Exec(ctx, `INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, conn); err != nil {
		t.Fatal(err)
	}
	upsert := func(vmid int32, name, data string, at time.Time) {
		t.Helper()
		var err error
		q.UpsertProxmoxResource(ctx, []store.UpsertProxmoxResourceParams{{ConnectionID: conn, PveID: "lxc/" + name, Type: "lxc", PveNode: "i9",
			Vmid: &vmid, Name: name, Status: "stopped", Data: []byte(data), SyncedAt: at}}).Exec(func(_ int, x error) {
			if x != nil {
				err = x
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	// 101: back-uplock sinds 8 uur, blijft staan → telt.
	upsert(101, "media", `{"lock":"backup"}`, now.Add(-8*time.Hour))
	upsert(101, "media", `{"lock":"backup"}`, now)
	// 102: back-uplock sinds 2 uur → nog niet.
	upsert(102, "db", `{"lock":"backup"}`, now.Add(-2*time.Hour))
	// 103: migrate sinds 2 uur → telt.
	upsert(103, "web", `{"lock":"migrate"}`, now.Add(-2*time.Hour))
	// 104: slot weg → telt niet meer.
	upsert(104, "dns", `{"lock":"snapshot"}`, now.Add(-3*time.Hour))
	upsert(104, "dns", `{}`, now)
	// 105: ander slot begint opnieuw te tellen.
	upsert(105, "mail", `{"lock":"backup"}`, now.Add(-3*time.Hour))
	upsert(105, "mail", `{"lock":"snapshot"}`, now.Add(-10*time.Minute))

	var a struct {
		Items []struct{ ID, Title, Detail, Tone string } `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &a)
	for _, it := range a.Items {
		if it.ID != "locks-hanging" {
			continue
		}
		if it.Tone != "amber" || it.Title != "2 VM's of containers hebben een slot dat blijft hangen" ||
			it.Detail != "media (101): backup sinds 8 uur, web (103): migrate sinds 2 uur" {
			t.Fatalf("regel: %+v", it)
		}
		return
	}
	t.Fatalf("geen regel: %+v", a.Items)
}
