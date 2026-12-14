package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Backlog 193: een cluster met back-ups zonder recente back-upcontrole.
func TestVerifyStaleAttention(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	conn := uuid.New()
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, conn)
	cluster := func(slug string, vmid int) uuid.UUID {
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ($1, $1, 'generic', 'prod', 'healthy') RETURNING id`, slug).Scan(&id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO nodes (hostname, role, proxmox_id, pve_vmid, cluster_id) VALUES ($1, 'node', $2, $3, $4)`, slug+"1", conn, vmid, id)
		return id
	}
	backup := func(vmid int) {
		exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, ctime, synced_at) VALUES ($1, $2, 'pbs', 'i9', $3, now(), now())`,
			conn, "pbs:backup/ct/"+uuid.NewString(), vmid)
	}
	verify := func(cid uuid.UUID, ago time.Duration) {
		exec(`INSERT INTO test_runs (kind, cluster_id, definition, result, finished_at) VALUES ('backup.verify', $1, '{}', 'pass', $2)`, cid, time.Now().Add(-ago))
	}
	if items := e.api.verifyStaleAttention(ctx); len(items) != 0 {
		t.Fatalf("zonder back-ups: %+v", items)
	}
	recent := cluster("recent", 101)
	backup(101)
	verify(recent, 3*24*time.Hour)
	old := cluster("oud", 102)
	backup(102)
	verify(old, 40*24*time.Hour)
	cluster("nooit", 103)
	backup(103)
	cluster("zonderbackup", 104)

	items := e.api.verifyStaleAttention(ctx)
	if len(items) != 1 || items[0].Count != 2 || items[0].Id != "verify-stale" {
		t.Fatalf("items: %+v", items)
	}
	d := items[0].Detail
	if !strings.Contains(d, "nooit (nog nooit)") || !strings.Contains(d, "oud (laatste ") || strings.Contains(d, "recent") || strings.Contains(d, "zonderbackup") {
		t.Errorf("detail: %q", d)
	}
	if !strings.HasPrefix(items[0].Title, "2 clusters hebben") {
		t.Errorf("titel: %q", items[0].Title)
	}
}
