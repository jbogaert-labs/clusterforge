package servicedown

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestList(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	conn := uuid.New()
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, conn)
	exec(`INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'down'), ('web', 'Web', 'generic', 'prod', 'healthy')`)
	old := time.Now().Add(-time.Hour)
	guest := func(vmid int, typ, status string, onboot bool, since time.Time) {
		t.Helper()
		exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at, status_since)
			VALUES ($1, $2, $3, 'i9', $4, $5, $6, '{}', now(), $7)`, conn, fmt.Sprintf("%s/%d", typ, vmid), typ, vmid, fmt.Sprintf("ct%d", vmid), status, since)
		exec(`INSERT INTO proxmox_guest_config (connection_id, vmid, onboot, read_at) VALUES ($1, $2, $3, now())`, conn, vmid, onboot)
	}
	guest(101, "lxc", "stopped", true, old)         // telt
	guest(102, "lxc", "stopped", false, old)        // geen onboot
	guest(103, "lxc", "running", true, old)         // draait
	guest(104, "qemu", "stopped", true, time.Now()) // pas gestopt
	guest(105, "lxc", "stopped", true, old)         // node in onderhoud
	exec(`INSERT INTO nodes (hostname, role, proxmox_id, pve_vmid, lifecycle) VALUES ('onderhoud', 'node', $1, 105, 'maintenance')`, conn)

	// 106: in de spelmodus (testronde 30/11, punt 13) → telt niet; na het
	// stoppen van de spelmodus wel.
	guest(106, "lxc", "stopped", true, old)
	var host uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('i9') RETURNING id`).Scan(&host); err != nil {
		t.Fatal(err)
	}
	gm, err := q.InsertGameMode(ctx, store.InsertGameModeParams{NodeID: host, ConnectionID: &conn, PveNode: "i9", Vmids: []int32{106}, RemindAt: time.Now().Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}

	items, err := List(ctx, q, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("items: %+v", items)
	}
	// De herinnering komt één keer.
	for i, want := range []int{1, 0} {
		due, err := q.DueGameModes(ctx, time.Now())
		if err != nil || len(due) != want {
			t.Fatalf("ronde %d: %+v, %v", i, due, err)
		}
	}
	if _, err := q.EndGameMode(ctx, store.EndGameModeParams{ID: gm.ID}); err != nil {
		t.Fatal(err)
	}
	if items, err := List(ctx, q, time.Now()); err != nil || len(items) != 3 {
		t.Fatalf("na de spelmodus: %+v, %v", items, err)
	}
	if items[0].Kind != KindCluster || items[0].Title != "Cluster Media ligt plat" {
		t.Fatalf("cluster: %+v", items[0])
	}
	g := items[1]
	if g.Kind != KindGuest || g.Guest == nil || g.Guest.VMID != 101 || g.Guest.ConnectionID != conn || g.Key == "" {
		t.Fatalf("container: %+v", g)
	}
}

// TestStatusSince: de sync houdt het moment van de laatste statuswissel bij.
func TestStatusSince(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	conn := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, conn); err != nil {
		t.Fatal(err)
	}
	vmid := int32(200)
	upsert := func(status string, at time.Time) {
		t.Helper()
		var err error
		q.UpsertProxmoxResource(ctx, []store.UpsertProxmoxResourceParams{{ConnectionID: conn, PveID: "lxc/200", Type: "lxc", PveNode: "i9",
			Vmid: &vmid, Name: "ct", Status: status, Data: []byte("{}"), SyncedAt: at}}).Exec(func(_ int, e error) {
			if e != nil {
				err = e
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	since := func() time.Time {
		var s time.Time
		_ = pool.QueryRow(ctx, `SELECT status_since FROM proxmox_resources WHERE connection_id = $1`, conn).Scan(&s)
		return s
	}
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	upsert("running", t0)
	upsert("stopped", t0.Add(10*time.Minute))
	upsert("stopped", t0.Add(20*time.Minute))
	if got := since(); !got.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("status_since = %s, wil %s", got, t0.Add(10*time.Minute))
	}
}

// TestListMount: een FUSE-mount die niet antwoordt, staat in de rode balk
// met de dienst en de processen die erop wachten (testronde 30/11, punt
// 10); oude facts tellen niet.
func TestListMount(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	var media, old uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('jbogaertmedia2') RETURNING id`).Scan(&media); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('oud') RETURNING id`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	stuck := `{"stuck": {"at": "2026-11-29T11:20:00Z",
		"processes": [{"pid": 10, "comm": "lidarr", "wchan": "request_wait_answer", "since": "2026-11-29T11:16:00Z"},
		              {"pid": 11, "comm": "iscsiadm", "wchan": "iscsi_sw_tcp", "since": "2026-11-29T11:16:00Z"}],
		"mounts": [{"path": "/mnt/seaweed", "fstype": "fuse.weed", "unit": "cf-platform-mount.service", "since": "2026-11-29T11:15:00Z"}]}}`
	for _, r := range []struct {
		id uuid.UUID
		at time.Time
	}{{media, time.Now()}, {old, time.Now().Add(-2 * time.Hour)}} {
		if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'h', $2, $3)`, r.id, stuck, r.at); err != nil {
			t.Fatal(err)
		}
	}
	items, err := List(ctx, q, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items: %+v", items)
	}
	it := items[0]
	if it.Kind != KindMount || it.Key != "mount:"+media.String()+":/mnt/seaweed" || it.Mount == nil || it.Mount.Unit != "cf-platform-mount.service" ||
		len(it.Mount.Waiting) != 1 || it.Mount.Waiting[0] != "lidarr (10)" || it.Title != "Mount /mnt/seaweed op jbogaertmedia2 antwoordt niet" {
		t.Fatalf("mount: %+v %+v", it, it.Mount)
	}
}
