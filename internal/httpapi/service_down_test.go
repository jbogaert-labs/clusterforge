package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestServiceDown: een cluster dat plat ligt en een container met onboot=1
// die al een uur uit staat, staan in de rode balk en in Wat moet ik doen.
func TestServiceDown(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	conn := uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, []any{conn}},
		{`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'down')`, nil},
		{`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at, status_since)
			VALUES ($1, 'lxc/120', 'lxc', 'i9', 120, 'jellyfin', 'stopped', '{}', now(), $2)`, []any{conn, time.Now().Add(-time.Hour)}},
		{`INSERT INTO proxmox_guest_config (connection_id, vmid, onboot, read_at) VALUES ($1, 120, true, now())`, []any{conn}},
	} {
		if _, err := e.pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	var sd struct {
		Items []struct {
			Kind, Title string
			Guest       *struct {
				ConnectionID string `json:"connection_id"`
				Vmid         int
				Type         string
			}
		} `json:"items"`
	}
	if s := c.do("GET", "/api/v1/service-down", nil, &sd); s != http.StatusOK || len(sd.Items) != 2 {
		t.Fatalf("dienst plat: %d %+v", s, sd)
	}
	if sd.Items[0].Kind != "cluster" || sd.Items[1].Guest == nil || sd.Items[1].Guest.Vmid != 120 || sd.Items[1].Guest.ConnectionID != conn.String() {
		t.Fatalf("items: %+v", sd.Items)
	}
	var a struct {
		Items []struct {
			ID, Detail string
			Impact     *string
		} `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &a)
	found := false
	for _, it := range a.Items {
		if it.ID == "guests-onboot-stopped" {
			found = it.Detail == "jellyfin (120)" && it.Impact != nil && *it.Impact == "service_down"
		}
	}
	if !found {
		t.Fatalf("aandacht: %+v", a.Items)
	}

	// Mute the container line for a day (review 20/12): it leaves the bar
	// and the attention list, and shows under the snoozes.
	key := "guest:" + conn.String() + ":120"
	body := map[string]any{"key": key, "until": time.Now().Add(24 * time.Hour), "reason": "oude container"}
	if s := c.do("POST", "/api/v1/service-down/mute", body, nil); s != http.StatusNoContent {
		t.Fatalf("dempen: %d", s)
	}
	if s := c.do("GET", "/api/v1/service-down", nil, &sd); s != http.StatusOK || len(sd.Items) != 1 || sd.Items[0].Kind != "cluster" {
		t.Fatalf("na dempen: %d %+v", s, sd)
	}
	a.Items = nil
	c.do("GET", "/api/v1/attention", nil, &a)
	for _, it := range a.Items {
		if it.ID == "guests-onboot-stopped" {
			t.Fatalf("gedempt staat nog in aandacht: %+v", it)
		}
	}
	// Too far ahead, no reason, or an unknown line are refused.
	for _, b := range []map[string]any{
		{"key": key, "until": time.Now().Add(40 * 24 * time.Hour), "reason": "x"},
		{"key": key, "until": time.Now().Add(time.Hour), "reason": " "},
	} {
		if s := c.do("POST", "/api/v1/service-down/mute", b, nil); s != http.StatusBadRequest {
			t.Fatalf("ongeldig dempen %v: %d", b, s)
		}
	}
	if s := c.do("POST", "/api/v1/service-down/mute", map[string]any{"key": "guest:x:1", "until": time.Now().Add(time.Hour), "reason": "x"}, nil); s != http.StatusNotFound {
		t.Fatalf("onbekende regel: %d", s)
	}
	// Bring it back.
	if s := c.do("DELETE", "/api/v1/attention/snoozes/servicedown:"+key, nil, nil); s != http.StatusNoContent {
		t.Fatalf("terugzetten: %d", s)
	}
	if c.do("GET", "/api/v1/service-down", nil, &sd); len(sd.Items) != 2 {
		t.Fatalf("na terugzetten: %+v", sd)
	}
}
