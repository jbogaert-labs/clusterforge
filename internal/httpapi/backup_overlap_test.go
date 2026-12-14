package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestBackupOverlaps: twee leden op verschillende hosts binnen twintig
// minuten tellen; dezelfde host of een uur later niet (testronde 30/11,
// punt 14).
func TestBackupOverlaps(t *testing.T) {
	media, web := uuid.New(), uuid.New()
	m1, m2, m3, w1, w2 := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	t0 := time.Date(2026, 11, 28, 2, 0, 0, 0, time.UTC)
	row := func(c uuid.UUID, name string, n uuid.UUID, host, pve string, at time.Time) store.ListClusterMemberBackupsRow {
		return store.ListClusterMemberBackupsRow{ClusterID: c, ClusterName: name, ClusterEnv: "prod", NodeID: n, Hostname: host, PveNode: pve, Ctime: at}
	}
	rows := []store.ListClusterMemberBackupsRow{
		// Media: media1 (i9) en media2 (r730) om 02:00 op twee dagen; media3
		// staat op i9 net als media1.
		row(media, "Media", m1, "media1", "i9", t0),
		row(media, "Media", m3, "media3", "i9", t0.Add(5*time.Minute)),
		row(media, "Media", m2, "media2", "r730", t0.Add(10*time.Minute)),
		row(media, "Media", m2, "media2", "r730", t0.Add(11*time.Minute)), // tweede storage
		row(media, "Media", m1, "media1", "i9", t0.Add(24*time.Hour)),
		row(media, "Media", m2, "media2", "r730", t0.Add(24*time.Hour+time.Minute)),
		// Web: een uur uit elkaar.
		row(web, "Web", w1, "web1", "i9", t0),
		row(web, "Web", w2, "web2", "r730", t0.Add(time.Hour)),
	}
	got := backupOverlaps(rows)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	// media1+media2 twee rondes; media3+media2 één.
	if got[0].Nodes != [2]string{"media1", "media2"} || got[0].Count != 2 || !got[0].Last.Equal(t0.Add(24*time.Hour)) {
		t.Fatalf("media1/2: %+v", got[0])
	}
	if got[1].Nodes != [2]string{"media2", "media3"} || got[1].Count != 1 {
		t.Fatalf("media2/3: %+v", got[1])
	}
}

// TestBackupOverlapAttention: de regel in Wat moet ik doen en /backup-plan.
func TestBackupOverlapAttention(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	conn := uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, conn)
	var cl uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-24 * time.Hour)
	for i, h := range []string{"i9", "r730"} {
		vmid := 101 + i
		exec(`INSERT INTO nodes (hostname, role, proxmox_id, pve_vmid, cluster_id) VALUES ($1, 'node', $2, $3, $4)`, "media"+h, conn, vmid, cl)
		exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, $2, 'lxc', $3, $4, 'ct', 'running', '{}', now())`,
			conn, "lxc/"+h, h, vmid)
		exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, ctime, synced_at) VALUES ($1, $2, 'pbs', 'i9', $3, $4, now())`,
			conn, "pbs:backup/ct/"+h, vmid, at.Add(time.Duration(i)*5*time.Minute))
	}
	var a struct {
		Items []struct{ ID, Title, Detail string } `json:"items"`
	}
	c.do("GET", "/api/v1/attention", nil, &a)
	found := false
	for _, it := range a.Items {
		if it.ID == "backup-overlap" {
			found = true
			if it.Title != "1 cluster kreeg deze week back-ups van meerdere nodes tegelijk" || it.Detail != "Media: mediai9 en mediar730 (1×)" {
				t.Fatalf("regel: %+v", it)
			}
		}
	}
	if !found {
		t.Fatalf("geen regel: %+v", a.Items)
	}
	var plan struct {
		Overlaps []BackupOverlap `json:"overlaps"`
		Clusters []struct {
			Name    string `json:"name"`
			Members []struct {
				Hostname string `json:"hostname"`
				VMID     int    `json:"vmid"`
				PVENode  string `json:"pve_node"`
			} `json:"members"`
		} `json:"clusters"`
	}
	c.do("GET", "/api/v1/backup-plan", nil, &plan)
	if len(plan.Overlaps) != 1 || len(plan.Clusters) != 1 || len(plan.Clusters[0].Members) != 2 || plan.Clusters[0].Members[1].PVENode != "r730" {
		t.Fatalf("plan: %+v", plan)
	}
}
