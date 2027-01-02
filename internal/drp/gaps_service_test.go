package drp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// The gaps as the service reads them: the rhythm of the backups, the backup
// checks and the DR rehearsals come from the database as they are stored.
func TestGapsFromTheDatabase(t *testing.T) {
	f := newFixture(t)
	f.site()
	ctx := context.Background()
	f.s.Now = func() time.Time { return noon }
	var conn uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT id FROM proxmox_connections`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 102 WHERE id = $2`, conn, f.node["shop-01"])
	gaps := func() GapsView {
		t.Helper()
		v, err := f.s.Gaps(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v.Apps == nil || v.Notes == nil {
			t.Fatalf("a list that is null in JSON: %+v", v)
		}
		return v
	}

	// The backups were never read: of the two nodes in Proxmox the list
	// says nothing. A node that is not in Proxmox has no backup there, and
	// so no restore that was tested and no copy elsewhere.
	v := gaps()
	same(t, "never read", gapLines(v), `clusterforge: no_backup[cf-01] test_never[cf-01] copy_none[cf-01]
fw1: no_backup[fw1] test_never[fw1] copy_none[fw1]
pbs1: no_backup[pbs1] test_never[pbs1] copy_none[pbs1]
shared-db: no_backup[db-02] test_never[db-02] copy_none[db-02]
nas1: no_backup[nas1] test_never[nas1] copy_none[nas1]
shop:
printer: no_backup[printer] test_never[printer] copy_none[printer]`)
	same(t, "never read", strings.Join(v.Notes, "\n"), noteGapsUnread)
	same(t, "never read", gapCounts(v), "7 apps, 6 with gaps: rpo 6, test 6, offsite 6, host 0")

	backup := func(vmid int, storage string, age time.Duration) {
		f.exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at)
			VALUES ($1, $2, $3, 'pve1', $4, 'lxc', $5, $6, '', now())`, conn, storage+":backup/"+uuid.NewString(), storage, vmid, noon.Add(-age), gib)
	}
	f.exec(`UPDATE proxmox_connections SET backup_checked_at = now()`)
	// shop-01 (102) has a backup every night. db-01 (101) has one every two
	// days, and a copy of the newest on a storage elsewhere: a copy keeps
	// the moment of its backup, so it is no extra backup in the rhythm.
	for _, h := range []int{10, 34, 58, 82} {
		backup(102, "pbs", time.Duration(h)*time.Hour)
	}
	for _, h := range []int{10, 58, 106} {
		backup(101, "pbs", time.Duration(h)*time.Hour)
	}
	backup(101, "elders", 10*time.Hour)
	// Guest 140 is no node of the plan.
	backup(140, "pbs", 500*time.Hour)

	run := func(kind string, node *uuid.UUID, cluster *uuid.UUID, definition, result string, age time.Duration) {
		var finished *time.Time
		if result != "" {
			at := noon.Add(-age)
			finished = &at
		}
		var res *string
		if result != "" {
			res = &result
		}
		f.exec(`INSERT INTO test_runs (kind, node_id, cluster_id, hostname, definition, result, finished_at) VALUES ($1, $2, $3, '', $4::jsonb, $5, $6)`,
			kind, node, cluster, definition, res, finished)
	}
	shop, db1, db2, old := f.node["shop-01"], f.node["db-01"], f.node["db-02"], f.node["old"]
	sharedDB := f.cluster["shared-db"]
	day := 24 * time.Hour
	// A backup check of shop-01 passed five days ago. One of db-01 passed
	// ten days ago and failed two days ago.
	run("backup.verify", &shop, nil, `{}`, "warning", 5*day)
	run("backup.verify", &db1, nil, `{}`, "pass", 10*day)
	run("backup.verify", &db1, nil, `{}`, "fail", 2*day)
	v = gaps()
	same(t, "read", gapLines(v), `clusterforge: no_backup[cf-01] test_never[cf-01] copy_none[cf-01]
fw1: no_backup[fw1] test_never[fw1] copy_none[fw1]
pbs1: no_backup[pbs1] test_never[pbs1] copy_none[pbs1]
shared-db: no_backup[db-02] backup_rhythm[db-01]=48h test_failed[db-01] test_never[db-02] copy_none[db-01,db-02]
nas1: no_backup[nas1] test_never[nas1] copy_none[nas1]
shop: copy_none[shop-01]
printer: no_backup[printer] test_never[printer] copy_none[printer]`)
	same(t, "read", gapCounts(v), "7 apps, 7 with gaps: rpo 6, test 6, offsite 7, host 0")
	if len(v.Notes) != 0 || v.StoragesMarked || v.TestDays != 90 {
		t.Fatalf("read: %+v", v)
	}

	// A DR rehearsal of the database put both its nodes back yesterday:
	// that is a restore that passed, after the check that failed. It also
	// counts for db-02, which has no backup that ClusterForge knows.
	rehearsal := `{"cluster_id": "` + sharedDB.String() + `", "nodes": [{"node_id": "` + db1.String() + `", "hostname": "db-01"}, {"node_id": "` + db2.String() + `", "hostname": "db-02"}]}`
	run("dr.rehearsal", nil, &sharedDB, rehearsal, "pass", day)
	same(t, "rehearsed", gapsOf(gaps(), "shared-db"), "no_backup[db-02] backup_rhythm[db-01]=48h copy_none[db-01,db-02]")

	// What proves nothing is left out: a run that broke, one that was
	// skipped, one that still runs, one of a node that is gone, and a
	// rehearsal whose definition is not what it should be.
	run("backup.verify", &shop, nil, `{}`, "error", time.Hour)
	run("backup.verify", &shop, nil, `{}`, "skipped", time.Hour)
	run("backup.verify", &shop, nil, `{}`, "canceled", time.Hour)
	run("backup.verify", &shop, nil, `{}`, "", 0)
	run("backup.verify", &old, nil, `{}`, "fail", time.Hour)
	run("dr.rehearsal", nil, &sharedDB, rehearsal, "error", time.Hour)
	run("dr.rehearsal", nil, &sharedDB, `{"nodes": "none"}`, "fail", time.Hour)
	run("dr.rehearsal", nil, &sharedDB, `{"nodes": [{"node_id": "not-an-id"}, {"hostname": "db-01"}, 7]}`, "fail", time.Hour)
	run("failover.test", &shop, nil, `{}`, "fail", time.Hour)
	v = gaps()
	same(t, "what proves nothing", gapsOf(v, "shop"), "copy_none[shop-01]")
	same(t, "what proves nothing", gapsOf(v, "shared-db"), "no_backup[db-02] backup_rhythm[db-01]=48h copy_none[db-01,db-02]")

	// A rehearsal that failed after the one that passed counts again.
	run("dr.rehearsal", nil, &sharedDB, rehearsal, "fail", 2*time.Hour)
	same(t, "rehearsal failed", gapsOf(gaps(), "shared-db"), "no_backup[db-02] backup_rhythm[db-01]=48h test_failed[db-01,db-02] copy_none[db-01,db-02]")

	// Reading the gaps keeps nothing and logs nothing.
	if rows, logged := f.rows(), len(f.events()); rows != 0 || logged != 0 {
		t.Fatalf("reading kept %d rows and logged %d events", rows, logged)
	}

	// A storage that only holds the backup of a guest outside the plan is
	// said to stand elsewhere: something was said, so the page no longer
	// points to where to say it.
	backup(140, "kelder", 20*time.Hour)
	if _, err := f.s.SetStorage(ctx, events.User(f.user), conn, "kelder", StorageMarks{Offsite: true}); err != nil {
		t.Fatal(err)
	}
	v = gaps()
	if !v.StoragesMarked || v.Offsite != 7 {
		t.Fatalf("a marked storage without a node of the plan: %v, %s", v.StoragesMarked, gapCounts(v))
	}

	// The copy of db-01 stands elsewhere, where nothing here can delete it.
	if _, err := f.s.SetStorage(ctx, events.User(f.user), conn, "elders", StorageMarks{Offsite: true, Immutable: true}); err != nil {
		t.Fatal(err)
	}
	v = gaps()
	same(t, "marked", gapsOf(v, "shared-db"), "no_backup[db-02] backup_rhythm[db-01]=48h test_failed[db-01,db-02] copy_none[db-02]")
	if !v.StoragesMarked {
		t.Fatal("marked: the view does not say that a storage was marked")
	}
	// The newest backup of shop-01 stands there too: nothing of the shop is
	// missing any more.
	backup(102, "elders", 10*time.Hour)
	v = gaps()
	same(t, "marked", gapsOf(v, "shop"), "")
	same(t, "marked", gapCounts(v), "7 apps, 6 with gaps: rpo 6, test 6, offsite 6, host 0")

	// A restore test from the Proxmox page counts too. It is a task that
	// names the backup it put back, and the guest is in that name.
	task := func(status, params string, age time.Duration, connection *uuid.UUID) {
		f.exec(`INSERT INTO jobs (kind, title, status, params, proxmox_id, finished_at) VALUES ('pvehost.action', 'Terugzettest', $1::job_status, $2::jsonb, $3, $4)`,
			status, params, connection, noon.Add(-age))
	}
	restore := func(archive string) string { return `{"restore_test": {"archive": "` + archive + `"}}` }
	task("failed", restore("pbs:backup/ct/102/2026-12-30T01:00:00Z"), time.Hour, &conn)
	same(t, "a restore test failed", gapsOf(gaps(), "shop"), "test_failed[shop-01]")
	task("succeeded", restore("pbs:backup/ct/102/2026-12-31T01:00:00Z"), 30*time.Minute, &conn)
	same(t, "a restore test passed", gapsOf(gaps(), "shop"), "")
	// One of a backup that is a file on a disk, for db-01.
	task("succeeded", restore("local:backup/vzdump-lxc-101-2026_12_30-01_00_00.tar.zst"), time.Hour, &conn)
	same(t, "a restore test of a file", gapsOf(gaps(), "shared-db"), "no_backup[db-02] backup_rhythm[db-01]=48h test_failed[db-02] copy_none[db-02]")
	// What says nothing: a test that was cancelled, one of a guest that is
	// no node of the plan, one that lost its connection, another task on a
	// host, and parameters that do not name a guest.
	task("canceled", restore("pbs:backup/ct/102/2026-12-31T02:00:00Z"), time.Minute, &conn)
	task("failed", restore("pbs:backup/ct/140/2026-12-31T02:00:00Z"), time.Minute, &conn)
	task("failed", restore("pbs:backup/ct/102/2026-12-31T02:00:00Z"), time.Minute, nil)
	task("failed", `{"op": {"path": "/nodes/pve1/lxc/102/status/stop"}}`, time.Minute, &conn)
	task("failed", restore("pbs:backup/host/102"), time.Minute, &conn)
	task("failed", restore("pbs:backup/ct/1021/2026-12-31T02:00:00Z"), time.Minute, &conn)
	task("failed", `{"restore_test": "pbs:backup/ct/102/2026-12-31T02:00:00Z"}`, time.Minute, &conn)
	f.exec(`INSERT INTO jobs (kind, title, status, params, proxmox_id) VALUES ('pvehost.action', 'Terugzettest', 'running', $1::jsonb, $2)`,
		restore("pbs:backup/ct/102/2026-12-31T03:00:00Z"), conn)
	v = gaps()
	same(t, "tasks that say nothing", gapsOf(v, "shop"), "")
	same(t, "tasks that say nothing", gapsOf(v, "shared-db"), "no_backup[db-02] backup_rhythm[db-01]=48h test_failed[db-02] copy_none[db-02]")

	// Every backup of shop-01 on the disk of its own host: the host takes
	// them along.
	f.exec(`UPDATE proxmox_backups SET storage = 'local' WHERE vmid = 102`)
	same(t, "on its host", gapsOf(gaps(), "shop"), "copy_none[shop-01] host_backups[shop-01]@pve1")

	// The last read failed: the list goes on with what was read before.
	f.exec(`UPDATE proxmox_connections SET backup_error = 'timeout'`)
	v = gaps()
	same(t, "stale", gapsOf(v, "shop"), "copy_none[shop-01] host_backups[shop-01]@pve1")
	same(t, "stale", strings.Join(v.Notes, "\n"), noteStale)

	// Without the infrastructure the hosts are left out, and the list says
	// so.
	f.s.World = nil
	v = gaps()
	same(t, "no world", gapsOf(v, "shop"), "copy_none[shop-01]")
	same(t, "no world", strings.Join(v.Notes, "\n"), noteGapsNoWorld+"\n"+noteStale)
}
