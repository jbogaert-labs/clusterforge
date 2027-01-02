package drp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// listed says every storage of the view in one line.
func listed(v StoragesView) string {
	var l []string
	for _, st := range v.Storages {
		t := fmt.Sprintf("%s/%s type=%q", st.Connection, st.Name, st.Type)
		if st.Shared {
			t += " shared"
		}
		if len(st.Hosts) > 0 {
			t += " on " + strings.Join(st.Hosts, ",")
		}
		t += fmt.Sprintf(" backups=%d nodes=%d", st.Backups, st.Nodes)
		if st.Newest != nil {
			t += fmt.Sprintf(" newest=%gh", noon.Sub(*st.Newest).Hours())
		}
		if st.Offsite {
			t += " off-site"
		}
		if st.Immutable {
			t += " immutable"
		}
		l = append(l, t)
	}
	return strings.Join(l, "\n")
}

// The storages that hold backups, and what an administrator says about
// them: the scenarios that take everything count with it.
func TestStorages(t *testing.T) {
	f := newFixture(t)
	f.site()
	ctx := context.Background()
	f.s.Now = func() time.Time { return noon }
	var conn uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT id FROM proxmox_connections`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 102 WHERE id = $2`, conn, f.node["shop-01"])
	storages := func() StoragesView {
		t.Helper()
		v, err := f.s.Storages(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v.Storages == nil || v.Unread == nil {
			t.Fatalf("a list that is null in JSON: %+v", v)
		}
		for _, st := range v.Storages {
			if st.Hosts == nil {
				t.Fatalf("%s: hosts is null in JSON", st.Name)
			}
		}
		return v
	}
	set := func(name string, m StorageMarks) StoragesView {
		t.Helper()
		v, err := f.s.SetStorage(ctx, events.User(f.user), conn, name, m)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	// Nothing was read yet: no storage to show, and the page can say why.
	// Seven of the nine apps have a node; wiki and staging have none.
	v := storages()
	if len(v.Storages) != 0 || !slices.Equal(v.Unread, []string{"pve"}) || v.Apps != 7 || v.AppsOffsite != 0 || v.AppsImmutable != 0 {
		t.Fatalf("never read: %+v", v)
	}

	backup := func(vmid int, volid, storage, host string, age time.Duration) {
		f.exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at)
			VALUES ($1, $2, $3, $4, $5, 'lxc', $6, $7, '', now())`, conn, volid, storage, host, vmid, noon.Add(-age), gib)
	}
	f.exec(`UPDATE proxmox_connections SET backup_checked_at = now()`)
	// shop-01 (102) has a backup on its host, two on the backup server and a
	// copy on a storage the infrastructure does not know. db-01 (101) only
	// has one on the backup server. Guest 140 is no node of the plan.
	backup(102, "local:backup/vzdump-lxc-102-a.tar.zst", "local", "pve1", 3*time.Hour)
	backup(102, "pbs:backup/ct/102/a", "pbs", "pve1", 20*time.Hour)
	backup(102, "pbs:backup/ct/102/b", "pbs", "pve1", 44*time.Hour)
	backup(101, "pbs:backup/ct/101/a", "pbs", "pve1", 20*time.Hour)
	backup(102, "elders:backup/ct/102/a", "elders", "pve1", 24*time.Hour)
	backup(140, "elders:backup/vm/140/a", "elders", "pve1", 30*time.Hour)
	v = storages()
	same(t, "read", listed(v), `pve/elders type="" backups=2 nodes=1 newest=24h
pve/local type="" on pve1 backups=1 nodes=1 newest=3h
pve/pbs type="pbs" shared backups=3 nodes=2 newest=20h`)
	if len(v.Unread) != 0 || v.Apps != 7 || v.AppsOffsite != 0 || v.AppsImmutable != 0 {
		t.Fatalf("read: %+v", v)
	}
	rows, logged := f.rows(), len(f.events())
	if rows != 0 {
		t.Fatalf("reading kept %d rows", rows)
	}

	// The copy stands elsewhere. The shop has one node and it has a backup
	// there: one app is covered. The database is not: db-01 has no copy,
	// and db-02 no backup at all.
	v = set("elders", StorageMarks{Offsite: true})
	same(t, "off-site", listed(v), `pve/elders type="" backups=2 nodes=1 newest=24h off-site
pve/local type="" on pve1 backups=1 nodes=1 newest=3h
pve/pbs type="pbs" shared backups=3 nodes=2 newest=20h`)
	if v.AppsOffsite != 1 || v.AppsImmutable != 0 {
		t.Fatalf("off-site: %+v", v)
	}
	ev := f.events()
	if last := ev[len(ev)-1]; len(ev) != logged+1 || last.Action != "drp.storage_updated" || last.SubjectType != "proxmox" || last.SubjectID != conn.String() ||
		last.ActorID != f.user.String() || last.Payload["storage"] != "elders" || last.Payload["name"] != "pve" || last.Payload["offsite"] != true ||
		last.Payload["immutable"] != false {
		t.Fatalf("the event: %+v", ev)
	}
	var by *uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT updated_by FROM drp_storages WHERE connection_id = $1 AND storage = 'elders'`, conn).Scan(&by); err != nil || by == nil || *by != f.user {
		t.Fatalf("who said so: %v, %v", by, err)
	}

	// After a fire the shop comes back from that copy. Its restore was
	// timed with a backup here, so that time is a minimum.
	f.exec(`INSERT INTO test_runs (kind, node_id, hostname, definition, result, measurements, finished_at)
		VALUES ('backup.verify', $1, 'shop-01', '{"backup_storage": "pbs"}', 'pass', '{"restore_seconds": 300, "boot_seconds": 45.5}', $2)`, f.node["shop-01"], noon.Add(-48*time.Hour))
	site := func(scenario string) string {
		t.Helper()
		out, err := f.s.Scenario(ctx, scenario, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range out.Recovery.Steps {
			if len(st.Apps) == 1 && st.Apps[0].Name == "shop" {
				return steps(Outcome{Recovery: &Recovery{Steps: []Step{st}}})
			}
		}
		t.Fatalf("%s: no step for the shop:\n%s", scenario, steps(out))
		return ""
	}
	same(t, "site", site(ScenarioSite), `9 restore "Zet shop terug uit de kopie buitenshuis" [shop] {shop-01 restore 24h@elders(off-site) 6m+ measured} 6m+ measured ! @backups`)
	// A server here can still delete that copy: after ransomware the plan
	// does not count on it.
	same(t, "ransomware", site(ScenarioRansomware), `9 restore "Zet shop terug uit een back-up van vóór de besmetting" [shop] {shop-01 restore no:exposed 6m+ measured} 6m+ measured ! @backups`)

	// The other side fetches the copy itself, and a check read it there.
	v = set("elders", StorageMarks{Offsite: true, Immutable: true})
	if v.AppsOffsite != 1 || v.AppsImmutable != 1 {
		t.Fatalf("immutable: %+v", v)
	}
	f.exec(`INSERT INTO test_runs (kind, node_id, hostname, definition, result, measurements, finished_at)
		VALUES ('backup.verify', $1, 'shop-01', '{"backup_storage": "elders"}', 'pass', '{"restore_seconds": 1500}', $2)`, f.node["shop-01"], noon.Add(-24*time.Hour))
	same(t, "ransomware, immutable", site(ScenarioRansomware), `9 restore "Zet shop terug uit een back-up van vóór de besmetting" [shop] {shop-01 restore 24h@elders(off-site) 25m measured} 25m measured ! @backups`)
	same(t, "site, timed there", site(ScenarioSite), `9 restore "Zet shop terug uit de kopie buitenshuis" [shop] {shop-01 restore 24h@elders(off-site) 25m measured} 25m measured ! @backups`)

	// Saying the same again changes and logs nothing.
	logged = len(f.events())
	set("elders", StorageMarks{Offsite: true, Immutable: true})
	if len(f.events()) != logged || f.rows() != 1 {
		t.Fatalf("the same again: %d events, %d rows", len(f.events())-logged, f.rows())
	}

	// Only a storage of the list can be marked.
	for name, c := range map[string]struct {
		conn uuid.UUID
		name string
	}{"unknown storage": {conn, "tape"}, "another case": {conn, "Elders"}, "unknown connection": {uuid.New(), "elders"}, "no name": {conn, ""},
		"a long name": {conn, strings.Repeat("a", 101)}} {
		if _, err := f.s.SetStorage(ctx, events.User(f.user), c.conn, c.name, StorageMarks{Offsite: true}); !errors.Is(err, ErrNoStorage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.events()) != logged || f.rows() != 1 {
		t.Fatalf("a refusal wrote: %d events, %d rows", len(f.events())-logged, f.rows())
	}

	// A storage that was marked stays in the list when its backups are
	// gone, so the mark can be taken off. After that it is gone too.
	f.exec(`DELETE FROM proxmox_backups WHERE storage = 'elders'`)
	v = storages()
	same(t, "emptied", listed(v), `pve/elders type="" backups=0 nodes=0 off-site immutable
pve/local type="" on pve1 backups=1 nodes=1 newest=3h
pve/pbs type="pbs" shared backups=3 nodes=2 newest=20h`)
	if v.AppsOffsite != 0 || v.AppsImmutable != 0 {
		t.Fatalf("emptied: %+v", v)
	}
	v = set("elders", StorageMarks{})
	same(t, "mark taken off", listed(v), `pve/local type="" on pve1 backups=1 nodes=1 newest=3h
pve/pbs type="pbs" shared backups=3 nodes=2 newest=20h`)
	if ev = f.events(); len(ev) != logged+1 || ev[len(ev)-1].Payload["offsite"] != false || ev[len(ev)-1].Payload["immutable"] != false {
		t.Fatalf("mark taken off: %+v", ev)
	}
	if _, err := f.s.SetStorage(ctx, events.User(f.user), conn, "elders", StorageMarks{Offsite: true}); !errors.Is(err, ErrNoStorage) {
		t.Errorf("a storage that is gone: %v", err)
	}

	// The last read failed: the list is what was read before, and says so.
	f.exec(`UPDATE proxmox_connections SET backup_error = 'timeout'`)
	if v = storages(); !slices.Equal(v.Unread, []string{"pve"}) || len(v.Storages) != 2 {
		t.Fatalf("read failed: %+v", v)
	}

	// Without the infrastructure the list is still there, without the kind
	// of storage and the hosts.
	f.s.World = nil
	same(t, "no world", listed(storages()), `pve/local type="" backups=1 nodes=1 newest=3h
pve/pbs type="" backups=3 nodes=2 newest=20h`)

	// The connection goes, and what was said about its storages with it.
	set("pbs", StorageMarks{Immutable: true})
	f.exec(`UPDATE nodes SET proxmox_id = NULL, pve_vmid = NULL WHERE proxmox_id = $1`, conn)
	f.exec(`DELETE FROM proxmox_connections WHERE id = $1`, conn)
	if v = storages(); len(v.Storages) != 0 || len(v.Unread) != 0 || f.rows() != 0 {
		t.Fatalf("the connection is gone: %+v, %d rows", v, f.rows())
	}
}
