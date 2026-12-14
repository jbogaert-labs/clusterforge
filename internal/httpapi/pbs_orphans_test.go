package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestPBSOrphans: testronde 30/11, punt 8. Een groep zonder gast en ouder
// dan de bewaartermijn is verweesd; een gast die bestaat, een recente groep
// en een groep met de tag archief niet. Verwijderen kan alleen voor wat in
// het voorstel staat.
func TestPBSOrphans(t *testing.T) {
	e, c := adminClient(t)
	old := time.Now().Add(-60 * 24 * time.Hour).Unix()
	recent := time.Now().Add(-2 * 24 * time.Hour).Unix()
	sim := &pbsSim{extra: func(cmd string) (string, bool) {
		switch {
		case strings.HasPrefix(cmd, "proxmox-backup-debug api get /config/prune "):
			return `[{"id":"p1","store":"store1","keep-daily":7,"keep-weekly":4}]`, true
		case strings.HasPrefix(cmd, "proxmox-backup-debug api get /admin/datastore/store1/groups "):
			return fmt.Sprintf(`[{"backup-type":"vm","backup-id":"101","last-backup":%d,"backup-count":3},
				{"backup-type":"vm","backup-id":"999","last-backup":%d,"backup-count":2},
				{"backup-type":"ct","backup-id":"998","last-backup":%d,"backup-count":1,"comment":"Archief van de oude wiki"},
				{"backup-type":"vm","backup-id":"997","last-backup":%d,"backup-count":1},
				{"backup-type":"host","backup-id":"pve1","last-backup":%d,"backup-count":1}]`, old, old, old, recent, old), true
		case strings.HasPrefix(cmd, "proxmox-backup-debug api get /admin/datastore/store1/snapshots "):
			return `[{"backup-time":1,"size":100,"protected":true},{"backup-time":2,"size":50}]`, true
		}
		return "", false
	}}
	startPBS(t, e, c, sim)
	ctx := context.Background()
	conn := uuid.New()
	for _, q := range []string{
		`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`,
		`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, 'qemu/101', 'qemu', 'i9', 101, 'web', 'running', '{}', now())`,
	} {
		if _, err := e.pool.Exec(ctx, q, conn); err != nil {
			t.Fatal(err)
		}
	}
	type item struct {
		ServerID  string `json:"server_id"`
		Store     string `json:"store"`
		NS        string `json:"ns"`
		Type      string `json:"backup_type"`
		ID        string `json:"backup_id"`
		Protected int    `json:"protected"`
		KeepDays  int    `json:"keep_days"`
		SizeBytes int64  `json:"size_bytes"`
	}
	var o struct {
		Items   []item `json:"items"`
		Skipped []struct {
			ID  string `json:"backup_id"`
			Why string `json:"why"`
		} `json:"skipped"`
		Errors []string `json:"errors"`
	}
	eventually(t, "voorstel", func() bool {
		c.do("GET", "/api/v1/pbs-orphans", nil, &o)
		return len(o.Items) > 0
	})
	if len(o.Items) != 1 || o.Items[0].ID != "999" || o.Items[0].Protected != 1 || o.Items[0].KeepDays != 28 || o.Items[0].SizeBytes != 150 {
		t.Fatalf("voorstel: %+v", o)
	}
	why := map[string]string{}
	for _, sk := range o.Skipped {
		why[sk.ID] = sk.Why
	}
	if !strings.Contains(why["998"], "archief") || !strings.Contains(why["997"], "28 dagen") || len(why) != 2 {
		t.Fatalf("overgeslagen: %+v", o.Skipped)
	}
	ref := func(it item) map[string]string {
		return map[string]string{"server_id": it.ServerID, "store": it.Store, "ns": it.NS, "backup_type": it.Type, "backup_id": it.ID}
	}
	// Een gast die bestaat, gaat niet weg.
	bad := o.Items[0]
	bad.ID = "101"
	if s := c.do("POST", "/api/v1/pbs-orphans/delete", map[string]any{"items": []any{ref(bad)}}, nil); s != http.StatusBadRequest {
		t.Fatalf("101 verwijderen: %d", s)
	}
	var res struct {
		JobIDs []string `json:"job_ids"`
	}
	if s := c.do("POST", "/api/v1/pbs-orphans/delete", map[string]any{"items": []any{ref(o.Items[0])}}, &res); s != http.StatusAccepted || len(res.JobIDs) != 1 {
		t.Fatalf("verwijderen: %d %+v", s, res)
	}
	var title string
	if err := e.pool.QueryRow(ctx, `SELECT title FROM jobs WHERE id = $1`, res.JobIDs[0]).Scan(&title); err != nil || !strings.Contains(title, "vm/999") {
		t.Fatalf("taak: %q %v", title, err)
	}
}
