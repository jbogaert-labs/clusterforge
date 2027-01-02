package drp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// goes says what goes along in one line per app: a minus before an app that
// was left out, the size in GiB, the minutes, and behind each node that has
// nothing to send why. Then the guests outside the plan and the total.
func goes(v OffsiteView) string {
	g := func(bytes int64) string { return fmt.Sprintf("%gG", float64(bytes)/float64(gib)) }
	var l []string
	for _, a := range v.Apps {
		t := a.Name
		if !a.Included {
			t = "-" + t
		}
		t += fmt.Sprintf(" %s %dm", g(a.Bytes), a.Minutes)
		for _, n := range a.Nodes {
			if n.Source != SourceOK {
				t += " " + n.Hostname + ":" + n.Source
			}
		}
		l = append(l, t)
	}
	others := "go along"
	if !v.Others.Included {
		others = "stay"
	}
	l = append(l, fmt.Sprintf("others: %d guests %s %dm %s", v.Others.Guests, g(v.Others.Bytes), v.Others.Minutes, others))
	l = append(l, fmt.Sprintf("total: %d apps %s %dm at %d kbit/s", v.Included, g(v.Bytes), v.Minutes, v.UploadKbit))
	return strings.Join(l, "\n")
}

// served says that the backups on a storage stand on a backup server.
func served(f *Facts, storage string) {
	for _, nf := range f.Nodes {
		for i := range nf.Backups {
			if nf.Backups[i].Storage == storage {
				nf.Backups[i].Server = true
			}
		}
	}
}

// Everything goes along until someone leaves it out, and the time follows
// from the size and the speed that was given.
func TestOffsiteCopy(t *testing.T) {
	s := newSite()
	f := s.facts()
	served(&f, "pbs")
	everything := OffsiteSettings{Others: true}

	// Nobody gave a speed: the sizes are there, the times are not. The
	// backup of shop-01 on its own host is a file and does not count.
	v := OffsiteCopy(s.apps(), f, OffsiteOthers{}, everything)
	same(t, "no speed", goes(v), `clusterforge 12G 0m
fw1 4G 0m
login 4G 0m
pbs1 4G 0m
shared-db 12G 0m
nas1 0G 0m nas1:none
shop 8G 0m
wiki 4G 0m
printer 0G 0m printer:none
staging 0G 0m staging-01:none
others: 0 guests 0G 0m go along
total: 10 apps 48G 0m at 0 kbit/s`)
	if v.MinUploadKbit != MinUploadKbit || v.MaxUploadKbit != MaxUploadKbit {
		t.Fatalf("bounds: %+v", v)
	}
	for _, a := range v.Apps {
		if a.Nodes == nil || a.Key == "" || a.Tier == "" {
			t.Fatalf("%s: %+v", a.Name, a)
		}
		for _, n := range a.Nodes {
			if (n.Source == SourceOK) != (n.BackupAt != nil && n.Storage == "pbs" && n.Bytes == 4*gib) {
				t.Fatalf("%s: %+v", n.Hostname, n)
			}
		}
	}

	// 8 Mbit/s is a megabyte a second: 4 GiB takes 71 minutes and a half.
	// The total is worked out from the bytes, not from the rounded times.
	fast := OffsiteSettings{UploadKbit: 8000, Others: true}
	others := OffsiteOthers{Guests: 2, Bytes: 6 * gib}
	same(t, "a speed", goes(OffsiteCopy(s.apps(), f, others, fast)), `clusterforge 12G 215m
fw1 4G 72m
login 4G 72m
pbs1 4G 72m
shared-db 12G 215m
nas1 0G 0m nas1:none
shop 8G 144m
wiki 4G 72m
printer 0G 0m printer:none
staging 0G 0m staging-01:none
others: 2 guests 6G 108m go along
total: 10 apps 54G 967m at 8000 kbit/s`)

	// The shop stays behind, and so do the guests outside the plan: both
	// still say how much they are, and neither counts in the total.
	f.LeftOut = map[string]bool{Key(KindCluster, s.id("shop")): true}
	same(t, "left out", goes(OffsiteCopy(s.apps(), f, others, OffsiteSettings{UploadKbit: 8000})), `clusterforge 12G 215m
fw1 4G 72m
login 4G 72m
pbs1 4G 72m
shared-db 12G 215m
nas1 0G 0m nas1:none
-shop 8G 144m
wiki 4G 72m
printer 0G 0m printer:none
staging 0G 0m staging-01:none
others: 2 guests 6G 108m stay
total: 9 apps 40G 716m at 8000 kbit/s`)

	// An app without nodes has nothing to send and is not listed.
	if v := OffsiteCopy([]App{{Key: "cluster:x", Name: "empty", Nodes: []AppNode{}}}, Facts{}, OffsiteOthers{}, everything); len(v.Apps) != 0 || v.Apps == nil {
		t.Fatalf("an app without nodes: %+v", v)
	}
}

// Only an encrypted backup leaves the site, so the view says which ones are
// not: per node, per app and over what goes along. A backup Proxmox was not
// asked about yet is neither.
func TestOffsiteCopyEncrypted(t *testing.T) {
	s := newSite()
	f := s.facts()
	served(&f, "pbs")
	yes, no := true, false
	// Every backup on the backup server is encrypted, but the ones of
	// shop-02 and the three of the database are not, and of wiki-01
	// nobody knows yet. The file of shop-01 on its own host never says.
	for id, nf := range f.Nodes {
		for i := range nf.Backups {
			if nf.Backups[i].Server {
				nf.Backups[i].Encrypted = &yes
			}
		}
		f.Nodes[id] = nf
	}
	mark := func(node string, to *bool) {
		nf := f.Nodes[s.id(node)]
		for i := range nf.Backups {
			if nf.Backups[i].Server {
				nf.Backups[i].Encrypted = to
			}
		}
	}
	for _, n := range []string{"shop-02", "db-01", "db-02", "db-03"} {
		mark(n, &no)
	}
	mark("wiki-01", nil)

	plain := func(v OffsiteView) string {
		var l []string
		for _, a := range v.Apps {
			t := fmt.Sprintf("%s %d", a.Name, a.Plain)
			for _, n := range a.Nodes {
				switch {
				case n.Encrypted == nil && n.Source == SourceOK:
					t += " " + n.Hostname + ":?"
				case n.Encrypted != nil && !*n.Encrypted:
					t += " " + n.Hostname + ":plain"
				case n.Encrypted != nil && n.Source != SourceOK:
					t += " " + n.Hostname + ":encrypted without a backup"
				}
			}
			l = append(l, t)
		}
		l = append(l, fmt.Sprintf("total: %d backups, %d plain, %d unknown", v.Backups, v.Plain, v.Unknown))
		return strings.Join(l, "\n")
	}
	others := OffsiteOthers{Guests: 3, Bytes: 6 * gib, Plain: 2, Unknown: 1}
	same(t, "everything goes along", plain(OffsiteCopy(s.apps(), f, others, OffsiteSettings{Others: true})), `clusterforge 0
fw1 0
login 0
pbs1 0
shared-db 3 db-01:plain db-02:plain db-03:plain
nas1 0
shop 1 shop-02:plain
wiki 0 wiki-01:?
printer 0
staging 0
total: 15 backups, 6 plain, 2 unknown`)

	// What stays behind does not count in the total, and still says what
	// it is: the database and the guests outside the plan are left out.
	f.LeftOut = map[string]bool{Key(KindCluster, s.id("shared-db")): true}
	v := OffsiteCopy(s.apps(), f, others, OffsiteSettings{})
	same(t, "left out", plain(v), `clusterforge 0
fw1 0
login 0
pbs1 0
shared-db 3 db-01:plain db-02:plain db-03:plain
nas1 0
shop 1 shop-02:plain
wiki 0 wiki-01:?
printer 0
staging 0
total: 9 backups, 1 plain, 1 unknown`)
	if v.Others.Plain != 2 || v.Others.Unknown != 1 {
		t.Fatalf("others: %+v", v.Others)
	}
}

// What a backup server elsewhere can fetch: the newest backup on a backup
// server on this site, and nothing else.
func TestOffsiteCopySource(t *testing.T) {
	s := newSite()
	f := Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	add := func(node, storage string, hours float64, size int64, server bool) {
		nf := f.Nodes[s.id(node)]
		nf.Backups = append(nf.Backups, Backup{Conn: s.conn, Storage: storage, Host: "pve1", Size: size, Server: server,
			Time: noon.Add(-time.Duration(hours * float64(time.Hour)))})
		f.Nodes[s.id(node)] = nf
	}
	// wiki-01: two backup servers here, the newest backup counts, whatever
	// the order they were read in. A newer file does not.
	add("wiki-01", "pbs", 10, 4*gib, true)
	add("wiki-01", "pbs2", 5, 6*gib, true)
	add("wiki-01", "local-lvm", 1, 9*gib, false)
	// fw1: only a file on its host.
	add("fw1", "local-lvm", 3, 2*gib, false)
	// pbs1: its only backup on a backup server is off-site already; the
	// file here does not change that.
	add("pbs1", "elders", 8, 3*gib, true)
	add("pbs1", "local-lvm", 2, 3*gib, false)
	// login-01: a copy elsewhere and a backup here: the one here goes.
	add("login-01", "elders", 2, 7*gib, true)
	add("login-01", "pbs", 10, 5*gib, true)
	mark(&f, "elders", true, true)
	// db-01: its only backup is a file on a share elsewhere. It is
	// off-site already, also when it is the first one read.
	add("db-01", "share-elders", 4, 2*gib, false)
	add("db-02", "local-lvm", 4, 2*gib, false)
	add("db-02", "share-elders", 6, 2*gib, false)
	mark(&f, "share-elders", true, false)
	// staging-01: the backups of its connection were never read. printer
	// has none.
	f.Nodes[s.id("staging-01")] = NodeFacts{Unread: true}

	v := OffsiteCopy(s.apps(), f, OffsiteOthers{}, OffsiteSettings{Others: true})
	byNode := map[string]OffsiteNode{}
	for _, a := range v.Apps {
		for _, n := range a.Nodes {
			byNode[n.Hostname] = n
		}
	}
	for node, want := range map[string]string{
		"wiki-01": "ok pbs2 6G 5h", "fw1": "files", "pbs1": "offsite", "login-01": "ok pbs 5G 10h", "staging-01": "unread", "printer": "none",
		"db-01": "offsite", "db-02": "offsite", "db-03": "none",
	} {
		n := byNode[node]
		got := n.Source
		if n.BackupAt != nil {
			got += fmt.Sprintf(" %s %gG %gh", n.Storage, float64(n.Bytes)/float64(gib), noon.Sub(*n.BackupAt).Hours())
		} else if n.Storage != "" || n.Bytes != 0 {
			t.Errorf("%s: a size without a backup: %+v", node, n)
		}
		if got != want {
			t.Errorf("%s: %s, want %s", node, got, want)
		}
	}
	if v.Bytes != 11*gib || v.Included != 10 {
		t.Fatalf("total: %+v", v)
	}
}

// The time is rounded up, and a speed or a size that is not there gives
// none.
func TestUploadMinutes(t *testing.T) {
	for _, tc := range []struct {
		bytes int64
		kbit  int
		want  int
	}{
		{0, 8000, 0}, {-1, 8000, 0}, {gib, 0, 0}, {gib, -5, 0},
		// 1000 kbit/s is 7.5 MB a minute.
		{1, 1000, 1}, {7_500_000, 1000, 1}, {7_500_001, 1000, 2},
		{4 * gib, 8000, 72}, {4 * gib, 1_000_000, 1},
		// A year of uploading is still a number, and so is what never ends.
		{1 << 40, MinUploadKbit, 1466016}, {math.MaxInt64, 1, math.MaxInt32},
	} {
		if got := uploadMinutes(tc.bytes, tc.kbit); got != tc.want {
			t.Errorf("%d bytes at %d kbit/s: %d minutes, want %d", tc.bytes, tc.kbit, got, tc.want)
		}
	}
}

// What goes along, from the database: the sizes of the backups Proxmox
// lists, the choice per app, the speed, and the guests outside the plan.
func TestOffsite(t *testing.T) {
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
	offsite := func() OffsiteView {
		t.Helper()
		v, err := f.s.Offsite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v.Apps == nil {
			t.Fatalf("a list that is null in JSON: %+v", v)
		}
		return v
	}
	app := func(kind, name string, included bool) OffsiteView {
		t.Helper()
		id := f.cluster[name]
		if kind == KindNode {
			id = f.node[name]
		}
		v, err := f.s.SetOffsiteApp(ctx, admin, kind, id, included)
		if err != nil {
			t.Fatalf("%s %s: %v", kind, name, err)
		}
		return v
	}
	settings := func(kbit int, others bool) OffsiteView {
		t.Helper()
		v, err := f.s.SetOffsiteSettings(ctx, admin, OffsiteSettings{UploadKbit: kbit, Others: others})
		if err != nil {
			t.Fatalf("%d kbit/s, others %v: %v", kbit, others, err)
		}
		return v
	}

	// Nothing was read yet. The nodes that are guests of the connection say
	// so; the others have no backup that the plan knows. Wiki and staging
	// have no node and are not listed, and the Proxmox host is no app.
	same(t, "never read", goes(offsite()), `clusterforge 0G 0m cf-01:none
fw1 0G 0m fw1:none
pbs1 0G 0m pbs1:none
shared-db 0G 0m db-01:unread db-02:none
nas1 0G 0m nas1:none
shop 0G 0m shop-01:unread
printer 0G 0m printer:none
others: 0 guests 0G 0m go along
total: 7 apps 0G 0m at 0 kbit/s`)

	backup := func(vmid int, volid, storage string, age time.Duration, size int64) {
		f.exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at)
			VALUES ($1, $2, $3, 'pve1', $4, 'lxc', $5, $6, '', now())`, conn, volid, storage, vmid, noon.Add(-age), size)
	}
	f.exec(`UPDATE proxmox_connections SET backup_checked_at = now()`)
	// shop-01 (102): a file on its host that is newer and larger, and two
	// backups on the backup server: the newest of those counts.
	backup(102, "local:backup/vzdump-lxc-102-a.tar.zst", "local", 3*time.Hour, 9*gib)
	backup(102, "pbs:backup/ct/102/a", "pbs", 20*time.Hour, 3*gib)
	backup(102, "pbs:backup/ct/102/b", "pbs", 44*time.Hour, 5*gib)
	// db-01 (101): on the backup server, and a newer copy on a backup server
	// elsewhere that is smaller.
	backup(101, "pbs:backup/ct/101/a", "pbs", 20*time.Hour, 7*gib)
	backup(101, "elders:backup/ct/101/a", "elders", 2*time.Hour, 6*gib)
	// Outside the plan: a VM nobody added (140), a guest that is gone while
	// its backups are not (999), and a node that was taken out of service
	// (150). The file of 171 is nothing a backup server can fetch.
	backup(140, "pbs:backup/vm/140/a", "pbs", 30*time.Hour, 40*gib)
	backup(140, "pbs:backup/vm/140/b", "pbs", 54*time.Hour, 32*gib)
	backup(999, "pbs:backup/ct/999/a", "pbs", 900*time.Hour, gib)
	backup(150, "pbs:backup/ct/150/a", "pbs", 20*time.Hour, 2*gib)
	backup(171, "local:backup/vzdump-lxc-171-a.tar.zst", "local", 20*time.Hour, 8*gib)
	f.exec(`UPDATE nodes SET proxmox_id = $1, pve_vmid = 150 WHERE id = $2`, conn, f.node["old"])
	v := offsite()
	same(t, "read", goes(v), `clusterforge 0G 0m cf-01:none
fw1 0G 0m fw1:none
pbs1 0G 0m pbs1:none
shared-db 6G 0m db-02:none
nas1 0G 0m nas1:none
shop 3G 0m
printer 0G 0m printer:none
others: 3 guests 43G 0m go along
total: 7 apps 52G 0m at 0 kbit/s`)
	// The copy of db-01 elsewhere is the newer one, and nobody said yet
	// that it stands elsewhere. Once that storage is said to be off-site,
	// what goes along is the backup here.
	if _, err := f.s.SetStorage(ctx, admin, conn, "elders", StorageMarks{Offsite: true}); err != nil {
		t.Fatal(err)
	}
	v = offsite()
	same(t, "a storage off-site", goes(v), `clusterforge 0G 0m cf-01:none
fw1 0G 0m fw1:none
pbs1 0G 0m pbs1:none
shared-db 7G 0m db-02:none
nas1 0G 0m nas1:none
shop 3G 0m
printer 0G 0m printer:none
others: 3 guests 43G 0m go along
total: 7 apps 53G 0m at 0 kbit/s`)
	for _, a := range v.Apps {
		if a.Name != "shop" {
			continue
		}
		if n := a.Nodes[0]; a.Kind != KindCluster || a.ID != f.cluster["shop"] || a.Environment != "prod" || a.Tier != Important || a.RPOHours != 26 ||
			n.ID != f.node["shop-01"] || n.Storage != "pbs" || n.BackupAt == nil || !n.BackupAt.Equal(noon.Add(-20*time.Hour)) {
			t.Fatalf("shop: %+v", a)
		}
	}
	// Whether a backup is encrypted. These were read before ClusterForge
	// kept that, so nobody knows: five backups go along, none is called
	// plain.
	if v.Backups != 5 || v.Plain != 0 || v.Unknown != 5 || v.Others.Unknown != 3 {
		t.Fatalf("not asked yet: %d backups, %d plain, %d unknown, others %+v", v.Backups, v.Plain, v.Unknown, v.Others)
	}
	// The next read says that none is encrypted.
	f.exec(`UPDATE proxmox_backups SET encrypted = ''`)
	if v = offsite(); v.Backups != 5 || v.Plain != 5 || v.Unknown != 0 || v.Others.Plain != 3 {
		t.Fatalf("none encrypted: %d backups, %d plain, %d unknown, others %+v", v.Backups, v.Plain, v.Unknown, v.Others)
	}
	// Then the storage gets a key. The newest backup of shop-01 and of the
	// VM nobody added are encrypted; their older ones are not, and only the
	// newest counts. A fingerprint and a bare "1" both say encrypted.
	f.exec(`UPDATE proxmox_backups SET encrypted = 'aa:bb:cc' WHERE volid = 'pbs:backup/ct/102/a'`)
	f.exec(`UPDATE proxmox_backups SET encrypted = '1' WHERE volid = 'pbs:backup/vm/140/a'`)
	if v = offsite(); v.Backups != 5 || v.Plain != 3 || v.Unknown != 0 || v.Others.Plain != 2 {
		t.Fatalf("a key: %d backups, %d plain, %d unknown, others %+v", v.Backups, v.Plain, v.Unknown, v.Others)
	}
	for _, a := range v.Apps {
		for _, n := range a.Nodes {
			switch {
			case n.Hostname == "shop-01" && (n.Encrypted == nil || !*n.Encrypted || a.Plain != 0),
				n.Hostname == "db-01" && (n.Encrypted == nil || *n.Encrypted || a.Plain != 1),
				n.Source != SourceOK && n.Encrypted != nil:
				t.Fatalf("%s: encrypted %v, %d plain in %s", n.Hostname, n.Encrypted, a.Plain, a.Name)
			}
		}
	}

	rows, logged := f.rows(), len(f.events())
	if rows != 1 {
		t.Fatalf("reading kept %d rows", rows)
	}

	// What cannot be chosen. None of it writes a row or a line in the log.
	for what, c := range map[string]struct {
		kind string
		id   uuid.UUID
	}{
		"an app that is not there":  {KindCluster, uuid.New()},
		"a node that is not there":  {KindNode, uuid.New()},
		"a kind that is none":       {"host", f.cluster["shop"]},
		"a node of a cluster":       {KindNode, f.node["db-01"]},
		"a Proxmox host":            {KindNode, f.node["pve1"]},
		"a node out of service":     {KindNode, f.node["old"]},
		"a cluster asked as a node": {KindNode, f.cluster["shop"]},
	} {
		if _, err := f.s.SetOffsiteApp(ctx, admin, c.kind, c.id, false); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, kbit := range []int{-1, 1, MinUploadKbit - 1, MaxUploadKbit + 1} {
		var fe *FieldError
		if _, err := f.s.SetOffsiteSettings(ctx, admin, OffsiteSettings{UploadKbit: kbit, Others: true}); !errors.As(err, &fe) {
			t.Errorf("%d kbit/s: %v", kbit, err)
		}
	}
	// Saying what holds already is no change either.
	app(KindCluster, "shop", true)
	settings(0, true)
	if f.rows() != rows || len(f.events()) != logged {
		t.Fatalf("refusals and no change: %d rows, %d events", f.rows(), len(f.events()))
	}

	// The shop stays behind, and so does the printer.
	app(KindCluster, "shop", false)
	v = app(KindNode, "printer", false)
	app(KindNode, "printer", false)
	same(t, "left out", goes(v), `clusterforge 0G 0m cf-01:none
fw1 0G 0m fw1:none
pbs1 0G 0m pbs1:none
shared-db 7G 0m db-02:none
nas1 0G 0m nas1:none
-shop 3G 0m
-printer 0G 0m printer:none
others: 3 guests 43G 0m go along
total: 5 apps 50G 0m at 0 kbit/s`)
	ev := f.events()[logged:]
	if len(ev) != 2 || ev[0].Action != "drp.offsite_app_updated" || ev[0].SubjectType != KindCluster || ev[0].SubjectID != f.cluster["shop"].String() ||
		ev[0].ClusterID == nil || *ev[0].ClusterID != f.cluster["shop"] || ev[0].ActorID != f.user.String() ||
		ev[0].Payload["name"] != "shop" || ev[0].Payload["included"] != false ||
		ev[1].SubjectType != KindNode || ev[1].SubjectID != f.node["printer"].String() || ev[1].ClusterID != nil || ev[1].Payload["name"] != "printer" {
		t.Fatalf("events: %+v", ev)
	}
	if f.rows() != rows+2 {
		t.Fatalf("rows: %d", f.rows())
	}

	// The gaps no longer ask a copy of the shop, and say that it was left
	// out; the database still misses its copy.
	gaps, err := f.s.Gaps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "gaps of the shop", gapsOf(gaps, "shop"), "test_never[shop-01]")
	same(t, "gaps of the database", gapsOf(gaps, "shared-db"), "no_backup[db-02] test_never[db-01,db-02] copy_none[db-02] copy_deletable[db-01]")
	for _, a := range gaps.Apps {
		if a.LeftOut != (a.Name == "shop" || a.Name == "printer") {
			t.Errorf("gaps: %s left out %v", a.Name, a.LeftOut)
		}
	}
	// And the tab counts the apps that go along: five of the seven.
	st, err := f.s.Storages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Apps != 5 || st.AppsLeftOut != 2 || st.AppsOffsite != 0 {
		t.Fatalf("storages: %+v", st)
	}
	// A fire still takes the shop: leaving it out is a choice, not a copy.
	out, err := f.s.Scenario(ctx, ScenarioSite, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := steps(out); !strings.Contains(got, "{shop-01 rebuild no:here ?}") {
		t.Fatalf("site:\n%s", got)
	}

	// The shop goes along again.
	v = app(KindCluster, "shop", true)
	if v.Included != 6 || f.rows() != rows+1 {
		t.Fatalf("back in: %d apps, %d rows", v.Included, f.rows())
	}
	if ev := f.events(); ev[len(ev)-1].Action != "drp.offsite_app_updated" || ev[len(ev)-1].Payload["included"] != true {
		t.Fatalf("event: %+v", ev[len(ev)-1])
	}

	// 20 Mbit/s: the times are there. Then the guests outside the plan stay
	// behind, and both at once is two lines in the log.
	logged = len(f.events())
	v = settings(20000, true)
	same(t, "a speed", goes(v), `clusterforge 0G 0m cf-01:none
fw1 0G 0m fw1:none
pbs1 0G 0m pbs1:none
shared-db 7G 51m db-02:none
nas1 0G 0m nas1:none
shop 3G 22m
-printer 0G 0m printer:none
others: 3 guests 43G 308m go along
total: 6 apps 53G 380m at 20000 kbit/s`)
	settings(20000, true)
	v = settings(20000, false)
	if v.Others.Included || v.Bytes != 10*gib || v.Minutes != 72 {
		t.Fatalf("others stay: %+v", v)
	}
	v = settings(0, true)
	if v.UploadKbit != 0 || v.Minutes != 0 || !v.Others.Included || v.Bytes != 53*gib {
		t.Fatalf("no speed: %+v", v)
	}
	ev = f.events()[logged:]
	if len(ev) != 4 || ev[0].Action != "drp.offsite_speed_updated" || ev[0].SubjectType != "drp" || ev[0].SubjectID != "offsite" ||
		ev[0].Payload["kbit"] != float64(20000) || ev[0].Payload["previous"] != float64(0) ||
		ev[1].Action != "drp.offsite_others_updated" || ev[1].Payload["included"] != false ||
		ev[2].Action != "drp.offsite_speed_updated" || ev[2].Payload["kbit"] != float64(0) || ev[2].Payload["previous"] != float64(20000) ||
		ev[3].Action != "drp.offsite_others_updated" || ev[3].Payload["included"] != true {
		t.Fatalf("events: %+v", ev)
	}

	// A row that is gone is a speed nobody gave, with everything along.
	f.exec(`DELETE FROM drp_offsite_settings`)
	if v := offsite(); v.UploadKbit != 0 || !v.Others.Included {
		t.Fatalf("without a row: %+v", v)
	}
	if v := settings(8000, false); v.UploadKbit != 8000 || v.Others.Included {
		t.Fatalf("a first row: %+v", v)
	}

	// An app that goes away takes its choice along; the user who chose may
	// go and the choice stays.
	app(KindCluster, "shop", false)
	f.exec(`DELETE FROM clusters WHERE id = $1`, f.cluster["shop"])
	f.exec(`DELETE FROM users WHERE id = $1`, f.user)
	var left, by int
	if err := f.pool.QueryRow(ctx, `SELECT count(*), count(updated_by) FROM drp_offsite_excluded`).Scan(&left, &by); err != nil || left != 1 || by != 0 {
		t.Fatalf("after the shop and the user left: %d rows, %d with a user, %v", left, by, err)
	}
	// The node of the shop is an app of its own now, and it goes along:
	// nobody left that one out.
	if v := offsite(); v.Included != 6 || v.UploadKbit != 8000 || !strings.Contains(goes(v), "\nshop-01 3G 54m\n") {
		t.Fatalf("after the shop left:\n%s", goes(v))
	}
}
