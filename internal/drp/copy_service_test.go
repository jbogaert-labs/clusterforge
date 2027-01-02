package drp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// sources says in one line per storage what the card of the backup server
// elsewhere shows: the connection, the storage, how many backups go along
// from it and, once it is set up, where the copy goes and when.
func sources(v CopiesView) string {
	var l []string
	for _, src := range v.Sources {
		t := fmt.Sprintf("%s/%s %d", src.Connection, src.Storage, src.Backups)
		if c := src.Copy; c != nil {
			t += fmt.Sprintf(" -> %s/%s at %s keep %d/%d/%d", c.TargetDatastore, c.TargetNamespace, c.SyncAt, c.KeepDaily, c.KeepWeekly, c.KeepMonthly)
		}
		l = append(l, t)
	}
	return strings.Join(l, "\n")
}

// groupsOf gives the line of the script that names the guests.
func groupsOf(t *testing.T, script string) string {
	t.Helper()
	_, rest, ok := strings.Cut(script, "\ngroups=(")
	if !ok {
		t.Fatalf("no groups in the script:\n%s", script)
	}
	list, _, _ := strings.Cut(rest, ")\n")
	return strings.Join(strings.Fields(list), " ")
}

// The copies from the database: which storages a backup server elsewhere
// can fetch from, what was set up, and the script that follows from the
// settings and the choice.
func TestCopies(t *testing.T) {
	f := newFixture(t)
	f.site()
	ctx := context.Background()
	f.s.Now = func() time.Time { return noon }
	var conn uuid.UUID
	if err := f.pool.QueryRow(ctx, `SELECT id FROM proxmox_connections`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 102 WHERE id = $2`, conn, f.node["shop-01"])
	admin := events.User(f.user)
	copies := func() CopiesView {
		t.Helper()
		v, err := f.s.Copies(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v.Sources == nil {
			t.Fatalf("a list that is null in JSON: %+v", v)
		}
		return v
	}
	script := func(storage string) string {
		t.Helper()
		s, err := f.s.CopyScript(ctx, conn, storage)
		if err != nil {
			t.Fatalf("script of %s: %v", storage, err)
		}
		if s.File != "cf-offsite-"+storage+".sh" {
			t.Fatalf("file: %s", s.File)
		}
		return s.Text
	}
	refused := func(what string, err error) {
		t.Helper()
		var fe *FieldError
		if !errors.As(err, &fe) {
			t.Fatalf("%s: %v", what, err)
		}
	}

	// Nothing on a backup server yet: nothing to fetch from. The proposal
	// leaves open what only an administrator knows.
	v := copies()
	if len(v.Sources) != 0 || v.Proposal != copyProposal || v.Proposal.Host != "" || v.Proposal.Datastore != "" || v.Proposal.TargetDatastore != "" ||
		v.MaxKeep != MaxCopyKeep || v.MinRateKbit != MinUploadKbit || v.MaxRateKbit != MaxUploadKbit {
		t.Fatalf("empty: %+v", v)
	}
	proposal := copyProposal
	proposal.Host, proposal.Datastore, proposal.TargetDatastore = "10.42.0.10", "backups", "offsite"
	if err := proposal.check(); err != nil {
		t.Fatalf("the proposal, filled in, is refused: %v", err)
	}
	if _, err := f.s.SetCopy(ctx, admin, conn, "pbs", goodCopy()); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("a storage without backups: %v", err)
	}

	backup := func(vmid int, volid, storage string, age time.Duration) {
		f.exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at)
			VALUES ($1, $2, $3, 'pve1', $4, 'lxc', $5, $6, '', now())`, conn, volid, storage, vmid, noon.Add(-age), gib)
	}
	f.exec(`UPDATE proxmox_connections SET backup_checked_at = now()`)
	backup(102, "local:backup/vzdump-lxc-102-a.tar.zst", "local", 3*time.Hour)
	backup(102, "pbs:backup/ct/102/a", "pbs", 20*time.Hour)
	backup(101, "pbs:backup/ct/101/a", "pbs", 20*time.Hour)
	backup(101, "elders:backup/ct/101/a", "elders", 2*time.Hour)
	// Outside the plan: a VM nobody added and a guest that is gone.
	backup(140, "pbs:backup/vm/140/a", "pbs", 30*time.Hour)
	backup(999, "pbs:backup/ct/999/a", "pbs", 900*time.Hour)

	// Two storages on a backup server, as far as anyone said: the newest
	// backup of db-01 stands on the second one. The files on local are
	// nothing a backup server can fetch.
	same(t, "read", sources(copies()), "pve/elders 1\npve/pbs 3")
	if _, err := f.s.SetStorage(ctx, admin, conn, "elders", StorageMarks{Offsite: true}); err != nil {
		t.Fatal(err)
	}
	v = copies()
	same(t, "one of them stands off-site itself", sources(v), "pve/pbs 4")
	if src := v.Sources[0]; src.ConnectionID != conn || src.Name != copyName(conn, "pbs") || src.Copy != nil {
		t.Fatalf("source: %+v", src)
	}

	// Only a storage of the list can be set up, and only with settings that
	// can go into a script.
	for _, storage := range []string{"local", "elders", "nowhere", ""} {
		if _, err := f.s.SetCopy(ctx, admin, conn, storage, goodCopy()); !errors.Is(err, ErrNoStorage) {
			t.Fatalf("storage %q: %v", storage, err)
		}
	}
	if _, err := f.s.SetCopy(ctx, admin, uuid.New(), "pbs", goodCopy()); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("another connection: %v", err)
	}
	bad := goodCopy()
	bad.Host = "pbs.example.com; reboot"
	_, err := f.s.SetCopy(ctx, admin, conn, "pbs", bad)
	refused("a command as address", err)
	if _, err := f.s.CopyScript(ctx, conn, "pbs"); !errors.Is(err, ErrNoCopy) {
		t.Fatalf("a script before the copy is set up: %v", err)
	}
	if _, err := f.s.RemoveCopy(ctx, admin, conn, "pbs"); !errors.Is(err, ErrNoCopy) {
		t.Fatalf("removing what is not there: %v", err)
	}
	if n := len(f.events()); n != 1 {
		t.Fatalf("events after refusals: %d", n)
	}

	// Set up, as typed: tidied before it is kept.
	typed := goodCopy()
	typed.Host, typed.Fingerprint = " pbs.example.com ", strings.ToUpper(typed.Fingerprint)
	v, err = f.s.SetCopy(ctx, admin, conn, "pbs", typed)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "set up", sources(v), "pve/pbs 4 -> offsite/clusterforge at 05:00 keep 7/4/6")
	kept := goodCopy()
	kept.Host = "pbs.example.com"
	if got := *v.Sources[0].Copy; got != kept {
		t.Fatalf("kept: %+v", got)
	}
	ev := f.events()
	if e := ev[len(ev)-1]; len(ev) != 2 || e.Action != "drp.offsite_copy_updated" || e.SubjectType != "proxmox" || e.SubjectID != conn.String() ||
		e.ActorID != f.user.String() || e.Payload["storage"] != "pbs" || e.Payload["name"] != "pve" || e.Payload["host"] != "pbs.example.com" ||
		e.Payload["datastore"] != "backups" || e.Payload["target_datastore"] != "offsite" || e.Payload["target_namespace"] != "clusterforge" ||
		e.Payload["sync_at"] != "05:00" || e.Payload["keep_daily"] != float64(7) || e.Payload["first"] != true {
		t.Fatalf("event: %+v", ev)
	}
	// The same again changes nothing and is not logged.
	if _, err := f.s.SetCopy(ctx, admin, conn, "pbs", typed); err != nil || len(f.events()) != 2 {
		t.Fatalf("the same again: %v, %d events", err, len(f.events()))
	}
	changed := kept
	changed.SyncAt, changed.KeepWeekly = "02:30", 0
	if v, err = f.s.SetCopy(ctx, admin, conn, "pbs", changed); err != nil {
		t.Fatal(err)
	}
	same(t, "changed", sources(v), "pve/pbs 4 -> offsite/clusterforge at 02:30 keep 7/0/6")
	ev = f.events()
	if e := ev[len(ev)-1]; len(ev) != 3 || e.Payload["sync_at"] != "02:30" || e.Payload["first"] != false {
		t.Fatalf("event of a change: %+v", e)
	}

	// The script follows the choice. Everything goes along: no guest is
	// named.
	text := script("pbs")
	if groupsOf(t, text) != "" || !strings.Contains(text, "\nhost='pbs.example.com'\n") || !strings.Contains(text, "\nremote='"+copyName(conn, "pbs")+"'\n") ||
		!strings.Contains(text, "\nschedule='02:30'\n") || !strings.Contains(text, "\nkeep_weekly='0'\n") {
		t.Fatalf("everything goes:\n%s", text)
	}
	// The shop stays behind: its node is named as the one that does not go.
	if _, err := f.s.SetOffsiteApp(ctx, admin, KindCluster, f.cluster["shop"], false); err != nil {
		t.Fatal(err)
	}
	same(t, "the shop stays", groupsOf(t, script("pbs")), "'exclude:group:ct/102'")
	same(t, "the shop stays, counted", sources(copies()), "pve/pbs 3 -> offsite/clusterforge at 02:30 keep 7/0/6")
	// The guests outside the plan stay too: now the ones that go are named.
	// Only db-01 is a guest of this connection and goes along.
	if _, err := f.s.SetOffsiteSettings(ctx, admin, OffsiteSettings{Others: false}); err != nil {
		t.Fatal(err)
	}
	same(t, "only the apps", groupsOf(t, script("pbs")), "'group:ct/101'")
	same(t, "only the apps, counted", sources(copies()), "pve/pbs 1 -> offsite/clusterforge at 02:30 keep 7/0/6")
	if _, err := f.s.SetOffsiteApp(ctx, admin, KindCluster, f.cluster["shop"], true); err != nil {
		t.Fatal(err)
	}
	same(t, "the shop goes again", groupsOf(t, script("pbs")), "'group:ct/101' 'group:ct/102'")
	// A guest without a backup on a backup server yet gets both kinds, so
	// that its first backup goes along whatever it is. One that was taken
	// out of service is not named.
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 103 WHERE id = $2`, conn, f.node["db-02"])
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 150 WHERE id = $2`, conn, f.node["old"])
	same(t, "a guest without a backup", groupsOf(t, script("pbs")), "'group:ct/101' 'group:ct/102' 'group:ct/103' 'group:vm/103'")
	// No app with a guest here goes along: the job would fetch nothing, and
	// a job without a filter would fetch everything.
	for _, name := range []string{"shop", "shared-db"} {
		if _, err := f.s.SetOffsiteApp(ctx, admin, KindCluster, f.cluster[name], false); err != nil {
			t.Fatal(err)
		}
	}
	_, err = f.s.CopyScript(ctx, conn, "pbs")
	refused("nothing goes along", err)
	if _, err := f.s.SetOffsiteSettings(ctx, admin, OffsiteSettings{Others: true}); err != nil {
		t.Fatal(err)
	}
	same(t, "two apps stay", groupsOf(t, script("pbs")), "'exclude:group:ct/101' 'exclude:group:ct/102' 'exclude:group:ct/103' 'exclude:group:vm/103'")

	// A second storage gets a namespace of its own on the other side.
	if _, err := f.s.SetStorage(ctx, admin, conn, "elders", StorageMarks{}); err != nil {
		t.Fatal(err)
	}
	second := goodCopy()
	_, err = f.s.SetCopy(ctx, admin, conn, "elders", second)
	refused("two copies in one namespace", err)
	second.TargetNamespace = "second"
	if v, err = f.s.SetCopy(ctx, admin, conn, "elders", second); err != nil {
		t.Fatal(err)
	}
	same(t, "two copies", sources(v), "pve/elders 0 -> offsite/second at 05:00 keep 7/4/6\npve/pbs 2 -> offsite/clusterforge at 02:30 keep 7/0/6")
	if a, b := v.Sources[0].Name, v.Sources[1].Name; a == b || !strings.Contains(script("elders"), "\nremote='"+a+"'\n") {
		t.Fatalf("names: %s %s", a, b)
	}
	// Changing the first one to the namespace of the second is refused too.
	changed.TargetNamespace = "second"
	_, err = f.s.SetCopy(ctx, admin, conn, "pbs", changed)
	refused("taking the namespace of another copy", err)

	// A copy that was set up stays listed when its storage is said to stand
	// off-site itself, so that it can still be read and removed.
	if _, err := f.s.SetStorage(ctx, admin, conn, "elders", StorageMarks{Offsite: true}); err != nil {
		t.Fatal(err)
	}
	same(t, "kept while nothing is fetched from it", sources(copies()), "pve/elders 0 -> offsite/second at 05:00 keep 7/4/6\npve/pbs 2 -> offsite/clusterforge at 02:30 keep 7/0/6")
	before := len(f.events())
	if v, err = f.s.RemoveCopy(ctx, admin, conn, "elders"); err != nil {
		t.Fatal(err)
	}
	same(t, "removed", sources(v), "pve/pbs 2 -> offsite/clusterforge at 02:30 keep 7/0/6")
	ev = f.events()
	if e := ev[len(ev)-1]; len(ev) != before+1 || e.Action != "drp.offsite_copy_removed" || e.SubjectID != conn.String() || e.Payload["storage"] != "elders" || e.Payload["name"] != "pve" {
		t.Fatalf("event of a removal: %+v", e)
	}
	if _, err := f.s.RemoveCopy(ctx, admin, conn, "elders"); !errors.Is(err, ErrNoCopy) {
		t.Fatalf("removing it again: %v", err)
	}

	// The settings go with their Proxmox connection.
	f.exec(`DELETE FROM proxmox_backups`)
	f.exec(`UPDATE nodes SET proxmox_id = NULL, pve_vmid = NULL`)
	f.exec(`DELETE FROM proxmox_connections`)
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM drp_offsite_copies`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows after the connection went: %d, %v", n, err)
	}
}
