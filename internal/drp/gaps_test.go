package drp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/risk"
)

// gapLines says the gaps of every app in one line: the code with the nodes,
// the hosts behind an @ and the number of hours behind an =.
func gapLines(v GapsView) string {
	var l []string
	for _, a := range v.Apps {
		t := a.Name + ":"
		for _, g := range a.Gaps {
			t += " " + g.Code + "[" + strings.Join(g.Nodes, ",") + "]"
			if len(g.Hosts) > 0 {
				t += "@" + strings.Join(g.Hosts, ",")
			}
			if g.Hours > 0 {
				t += fmt.Sprintf("=%gh", g.Hours)
			}
		}
		l = append(l, t)
	}
	return strings.Join(l, "\n")
}

// gapsOf gives the line of one app.
func gapsOf(v GapsView, name string) string {
	for _, l := range strings.Split(gapLines(v), "\n") {
		if strings.HasPrefix(l, name+":") {
			return strings.TrimSpace(strings.TrimPrefix(l, name+":"))
		}
	}
	return "no app " + name
}

func gapCounts(v GapsView) string {
	return fmt.Sprintf("%d apps, %d with gaps: rpo %d, test %d, offsite %d, host %d", len(v.Apps), v.WithGaps, v.RPO, v.Test, v.Offsite, v.Host)
}

// every sets the moments of the newest backups of a node: the newest so many
// hours ago and the ones before it each so many hours earlier.
func (s *site) every(f *Facts, node string, newest, between float64, count int) {
	nf := f.Nodes[s.id(node)]
	nf.Times = nil
	for i := range count {
		nf.Times = append(nf.Times, noon.Add(-time.Duration((newest+float64(i)*between)*float64(time.Hour))))
	}
	f.Nodes[s.id(node)] = nf
}

// tested says that a restore of the node passed so many days ago; failed
// that one failed so many days ago.
func (s *site) tested(f *Facts, node string, days float64) {
	nf := f.Nodes[s.id(node)]
	at := noon.Add(-time.Duration(days * 24 * float64(time.Hour)))
	nf.Tested = &at
	f.Nodes[s.id(node)] = nf
}

func (s *site) failed(f *Facts, node string, days float64) {
	nf := f.Nodes[s.id(node)]
	at := noon.Add(-time.Duration(days * 24 * float64(time.Hour)))
	nf.Failed = &at
	f.Nodes[s.id(node)] = nf
}

// target chooses how much data an app may lose.
func (s *site) target(app string, rpoHours int) {
	for i := range s.in {
		if s.in[i].Name == app {
			s.in[i].RPOHours = &rpoHours
		}
	}
}

// The site as it stands: every guest has a nightly backup on the backup
// server, nothing was ever restored as a test, nothing stands elsewhere. A
// node without a backup misses its restore test and its copy too: a first
// backup closes neither.
func TestGapsOfTheSite(t *testing.T) {
	s := newSite().withBackupServer()
	v := FindGaps(s.apps(), s.world(), s.facts(), noon)
	same(t, "gaps", gapLines(v), `clusterforge: test_never[cf-01,cf-02,cf-03] copy_none[cf-01,cf-02,cf-03]
fw1: test_never[fw1] copy_none[fw1]
login: test_never[login-01] copy_none[login-01]
pbs1: test_never[pbs1] copy_none[pbs1] host_own_backup[pbs1]
shared-db: test_never[db-01,db-02,db-03] copy_none[db-01,db-02,db-03]
nas1: no_backup[nas1] test_never[nas1] copy_none[nas1]
shop: test_never[shop-01,shop-02] copy_none[shop-01,shop-02]
wiki: test_never[wiki-01] copy_none[wiki-01]
printer: no_backup[printer] test_never[printer] copy_none[printer]
staging: no_backup[staging-01] test_never[staging-01] copy_none[staging-01]`)
	same(t, "counts", gapCounts(v), "10 apps, 10 with gaps: rpo 3, test 10, offsite 10, host 1")
	if v.TestDays != 90 || v.StoragesMarked || len(v.Notes) != 0 {
		t.Errorf("the view: %+v", v)
	}
	for _, a := range v.Apps {
		for _, g := range a.Gaps {
			if g.Nodes == nil || g.Hosts == nil || g.Kind == "" {
				t.Errorf("%s: a gap with a list that is null in JSON, or without a kind: %+v", a.Name, g)
			}
		}
	}

	// Nothing is missing for an app whose backups are fresh, tested, and
	// also stand elsewhere out of reach.
	f := s.facts()
	s.backup(&f, "wiki-01", "elders", "pve1", 12)
	mark(&f, "elders", true, true)
	s.every(&f, "wiki-01", 10, 24, 9)
	s.tested(&f, "wiki-01", 20)
	v = FindGaps(s.apps(), s.world(), f, noon)
	same(t, "wiki", gapsOf(v, "wiki"), "")
	same(t, "counts", gapCounts(v), "10 apps, 9 with gaps: rpo 3, test 9, offsite 9, host 1")
	if !v.StoragesMarked {
		t.Error("a storage was marked, and the view does not say so")
	}
	for _, a := range v.Apps {
		if a.Gaps == nil {
			t.Errorf("%s: the gaps are null in JSON", a.Name)
		}
	}
}

// The backups against how much data the app may lose.
func TestGapsOfTheBackups(t *testing.T) {
	s := newSite().withBackupServer()
	gaps := func(f Facts) GapsView { return FindGaps(s.apps(), s.world(), f, noon) }

	// The wiki may lose 26 hours. A backup of 40 hours old in a nightly
	// rhythm is a backup that is late.
	f := s.facts()
	nf := f.Nodes[s.id("wiki-01")]
	nf.Backups = nil
	f.Nodes[s.id("wiki-01")] = nf
	s.backup(&f, "wiki-01", "pbs", "pve1", 40)
	s.every(&f, "wiki-01", 40, 24, 9)
	same(t, "late", gapsOf(gaps(f), "wiki"), "backup_old[wiki-01]=40h test_never[wiki-01] copy_none[wiki-01]")

	// A backup every two days never meets it, also right after a backup.
	nf.Backups = nil
	f.Nodes[s.id("wiki-01")] = nf
	s.backup(&f, "wiki-01", "pbs", "pve1", 10)
	s.every(&f, "wiki-01", 10, 48, 5)
	same(t, "rhythm", gapsOf(gaps(f), "wiki"), "backup_rhythm[wiki-01]=48h test_never[wiki-01] copy_none[wiki-01]")

	// One extra backup by hand and one night that was missed do not make
	// another rhythm.
	nf = f.Nodes[s.id("wiki-01")]
	nf.Times = []time.Time{noon.Add(-10 * time.Hour), noon.Add(-11 * time.Hour), noon.Add(-34 * time.Hour), noon.Add(-82 * time.Hour), noon.Add(-106 * time.Hour)}
	f.Nodes[s.id("wiki-01")] = nf
	same(t, "a rhythm with exceptions", gapsOf(gaps(f), "wiki"), "test_never[wiki-01] copy_none[wiki-01]")
	// Two backups are no rhythm yet.
	s.every(&f, "wiki-01", 10, 200, 2)
	same(t, "two backups", gapsOf(gaps(f), "wiki"), "test_never[wiki-01] copy_none[wiki-01]")

	// A tighter target: an hour of data, with a backup every night.
	s.target("wiki", 1)
	s.every(&f, "wiki-01", 10, 24, 9)
	same(t, "a tight target", gapsOf(gaps(f), "wiki"), "backup_rhythm[wiki-01]=24h test_never[wiki-01] copy_none[wiki-01]")

	// Without a target for the data nothing is missed: not by a backup
	// that is old, not by one that is missing, and not by a fire. Whether
	// the backup can be put back still counts.
	s.target("wiki", 0)
	same(t, "no target", gapsOf(gaps(f), "wiki"), "test_never[wiki-01]")
	s.target("staging", 0)
	same(t, "no target, no backup", gapsOf(gaps(f), "staging"), "")
	same(t, "counts", gapCounts(gaps(f)), "10 apps, 9 with gaps: rpo 2, test 9, offsite 8, host 1")

	// A node whose backups are gone since its restore was tested: the test
	// still stands, the backup and the copy are missing.
	s.tested(&f, "printer", 20)
	same(t, "no backup, tested before", gapsOf(gaps(f), "printer"), "no_backup[printer] copy_none[printer]")

	// The worst number of the nodes of an app is the one that is said.
	s = newSite().withBackupServer()
	f = s.facts()
	for i, n := range []string{"db-01", "db-02", "db-03"} {
		nf := f.Nodes[s.id(n)]
		nf.Backups = nil
		f.Nodes[s.id(n)] = nf
		s.backup(&f, n, "pbs", "pve1", float64(20+10*i))
	}
	same(t, "the worst", gapsOf(FindGaps(s.apps(), s.world(), f, noon), "shared-db"),
		"backup_old[db-02,db-03]=40h test_never[db-01,db-02,db-03] copy_none[db-01,db-02,db-03]")
}

// Whether a backup was ever put back as a test.
func TestGapsOfTheRestoreTests(t *testing.T) {
	s := newSite().withBackupServer()
	f := s.facts()
	gaps := func() string { return gapsOf(FindGaps(s.apps(), s.world(), f, noon), "shared-db") }

	// One node of the three was tested: the other two are still open.
	s.tested(&f, "db-01", 20)
	same(t, "one of three", gaps(), "test_never[db-02,db-03] copy_none[db-01,db-02,db-03]")
	// A test that passed long ago proves little about the backups of now.
	s.tested(&f, "db-02", 100)
	s.tested(&f, "db-03", 90)
	same(t, "too long ago", gaps(), "test_old[db-02]=2400h copy_none[db-01,db-02,db-03]")
	// The last test failed: that counts, whatever passed before it.
	s.failed(&f, "db-03", 3)
	same(t, "failed after", gaps(), "test_failed[db-03] test_old[db-02]=2400h copy_none[db-01,db-02,db-03]")
	// A failure that a later test made good does not count.
	s.failed(&f, "db-01", 40)
	same(t, "failed before", gaps(), "test_failed[db-03] test_old[db-02]=2400h copy_none[db-01,db-02,db-03]")
	// A node that only ever failed.
	nf := f.Nodes[s.id("db-02")]
	nf.Tested = nil
	f.Nodes[s.id("db-02")] = nf
	s.failed(&f, "db-02", 200)
	same(t, "only failed", gaps(), "test_failed[db-02,db-03] copy_none[db-01,db-02,db-03]")
}

// Whether a copy stands elsewhere, and whether a server here can delete it.
func TestGapsOfTheCopyOffsite(t *testing.T) {
	s := newSite().withBackupServer()
	f := s.facts()
	gaps := func(app string) string { return gapsOf(FindGaps(s.apps(), s.world(), f, noon), app) }

	// A copy of a day old elsewhere, which the hosts here write themselves.
	for _, n := range []string{"fw1", "db-01", "db-02", "shop-01"} {
		s.backup(&f, n, "elders", "pve1", 24)
	}
	mark(&f, "elders", true, false)
	same(t, "a copy", gaps("fw1"), "test_never[fw1] copy_deletable[fw1]")
	same(t, "a copy of some nodes", gaps("shared-db"), "test_never[db-01,db-02,db-03] copy_none[db-03] copy_deletable[db-01,db-02]")
	same(t, "a copy of one node", gaps("shop"), "test_never[shop-01,shop-02] copy_none[shop-02] copy_deletable[shop-01]")

	// The other side fetches it: nothing here can delete it.
	mark(&f, "elders", true, true)
	same(t, "out of reach", gaps("fw1"), "test_never[fw1]")
	same(t, "out of reach", gaps("shared-db"), "test_never[db-01,db-02,db-03] copy_none[db-03]")

	// A backup here that cannot be deleted is enough against ransomware,
	// and does not help against a fire.
	f = s.facts()
	s.backup(&f, "fw1", "elders", "pve1", 24)
	mark(&f, "elders", true, false)
	mark(&f, "pbs", false, true)
	same(t, "out of reach here", gaps("fw1"), "test_never[fw1]")
	same(t, "out of reach here", gaps("wiki"), "test_never[wiki-01] copy_none[wiki-01]")

	// A copy that is older than the app may lose: a fire costs that much.
	f = s.facts()
	s.backup(&f, "fw1", "elders", "pve1", 200)
	mark(&f, "elders", true, true)
	same(t, "an old copy", gaps("fw1"), "test_never[fw1] copy_old[fw1]=200h")
}

// What one host takes along.
func TestGapsOfOneHost(t *testing.T) {
	// Both nodes of the shop on one host: the shop is down with it.
	s := newSite().withBackupServer()
	s.move("shop-02", "pve1", "local-lvm")
	v := FindGaps(s.apps(), s.world(), s.facts(), noon)
	same(t, "one host", gapsOf(v, "shop"), "test_never[shop-01,shop-02] copy_none[shop-01,shop-02] host_nodes[shop-01,shop-02]@pve1")
	// Spread over two hosts the shop goes on with one node.
	if g := gapsOf(FindGaps(newSite().withBackupServer().apps(), newSite().withBackupServer().world(), Facts{}, noon), "shop"); strings.Contains(g, "host_") {
		t.Errorf("the shop on two hosts: %s", g)
	}
	// Two of the three database nodes on one host: that host takes the
	// majority of the database along. The shop stops with it, and that is
	// not the gap of the shop.
	s = newSite().withBackupServer()
	s.databases = []risk.Database{{ClusterID: s.id("shared-db"), Title: "MariaDB shared-db", Unit: "mariadb",
		Nodes: []uuid.UUID{s.id("db-01"), s.id("db-02"), s.id("db-03")}}}
	if g := gapsOf(FindGaps(s.apps(), s.world(), s.facts(), noon), "shared-db"); strings.Contains(g, "host_") {
		t.Errorf("a database spread over three hosts: %s", g)
	}
	s.move("db-02", "pve1", "local-lvm")
	v = FindGaps(s.apps(), s.world(), s.facts(), noon)
	if g := gapsOf(v, "shared-db"); !strings.HasSuffix(g, "host_nodes[db-01,db-02]@pve1") {
		t.Errorf("two of three on one host: %s", g)
	}
	if g := gapsOf(v, "shop"); strings.Contains(g, "host_") {
		t.Errorf("the shop waits for the database: %s", g)
	}
	// An app with one node is down with its host anyway: that is not
	// something the placement can help.
	if g := gapsOf(v, "wiki"); strings.Contains(g, "host_") {
		t.Errorf("one node: %s", g)
	}
	// What Proxmox HA restarts elsewhere is not down for long.
	if g := gapsOf(v, "login"); strings.Contains(g, "host_") {
		t.Errorf("under HA: %s", g)
	}

	// Every backup of a node on the disk of its own host.
	s = newSite().withBackupServer()
	f := Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	s.backup(&f, "wiki-01", "local-lvm", "pve4", 10)
	s.backup(&f, "fw1", "local-lvm", "pve4", 10)
	s.backup(&f, "fw1", "local-lvm", "pve2", 10)
	v = FindGaps(s.apps(), s.world(), f, noon)
	same(t, "backups on the host", gapsOf(v, "wiki"), "test_never[wiki-01] copy_none[wiki-01] host_backups[wiki-01]@pve4")
	// A second backup on another host is left.
	same(t, "a backup on another host", gapsOf(v, "fw1"), "test_never[fw1] copy_none[fw1]")
	// A node on shared storage starts elsewhere as it was: it needs no
	// backup when its host fails.
	f = Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	s.backup(&f, "login-01", "local-lvm", "pve3", 10)
	if g := gapsOf(FindGaps(s.apps(), s.world(), f, noon), "login"); strings.Contains(g, "host_") {
		t.Errorf("a node on shared storage: %s", g)
	}

	// The backup server stands on pve5, with staging-01. Its backups stand
	// on the storage of a backup server: when pve5 fails, both are gone.
	s = newSite().withBackupServer()
	f = s.facts()
	s.backup(&f, "staging-01", "pbs", "pve1", 10)
	v = FindGaps(s.apps(), s.world(), f, noon)
	same(t, "with the backup server", gapsOf(v, "staging"), "test_never[staging-01] copy_none[staging-01] host_backup_server[staging-01]@pve5")
	same(t, "the backup server itself", gapsOf(v, "pbs1"), "test_never[pbs1] copy_none[pbs1] host_own_backup[pbs1]")
	// An app on another host keeps running: nothing to say.
	if g := gapsOf(v, "wiki"); strings.Contains(g, "host_") {
		t.Errorf("an app on another host: %s", g)
	}
	// A backup on another kind of storage is left without the backup
	// server, and so is one that stands elsewhere.
	s.m.Storages = append(s.m.Storages, topoStorage(s.conn, "nfs", "pve1", true))
	s.m.Storages[len(s.m.Storages)-1].Type = "nfs"
	s.backup(&f, "staging-01", "nfs", "pve1", 30)
	s.backup(&f, "pbs1", "nfs", "pve1", 30)
	v = FindGaps(s.apps(), s.world(), f, noon)
	same(t, "another storage", gapsOf(v, "staging"), "test_never[staging-01] copy_none[staging-01]")
	same(t, "another storage", gapsOf(v, "pbs1"), "test_never[pbs1] copy_none[pbs1]")
	f = s.facts()
	s.backup(&f, "staging-01", "pbs", "pve1", 10)
	s.backup(&f, "staging-01", "pbs-elders", "pve1", 10)
	s.backup(&f, "pbs1", "pbs-elders", "pve1", 10)
	for _, h := range s.m.Hosts {
		s.m.Storages = append(s.m.Storages, topoStorage(s.conn, "pbs-elders", h.Name, true))
	}
	mark(&f, "pbs-elders", true, true)
	v = FindGaps(s.apps(), s.world(), f, noon)
	same(t, "a copy elsewhere", gapsOf(v, "staging"), "test_never[staging-01]")
	same(t, "a copy elsewhere", gapsOf(v, "pbs1"), "test_never[pbs1]")
}

// What the list cannot look at, it says.
func TestGapsUnread(t *testing.T) {
	s := newSite().withBackupServer()
	// Nothing could be read: no word about backups, and the hosts still
	// count.
	s.move("shop-02", "pve1", "local-lvm")
	v := FindGaps(s.apps(), s.world(), Facts{Unread: true}, noon)
	same(t, "unread", gapLines(v), `clusterforge:
fw1:
login:
pbs1:
shared-db:
nas1:
shop: host_nodes[shop-01,shop-02]@pve1
wiki:
printer:
staging:`)
	same(t, "unread", strings.Join(v.Notes, "\n"), noteUnread)
	same(t, "unread", gapCounts(v), "10 apps, 1 with gaps: rpo 0, test 0, offsite 0, host 1")

	// One connection that was never read, and one whose last read failed.
	f := s.facts()
	f.Nodes[s.id("wiki-01")] = NodeFacts{Unread: true}
	nf := f.Nodes[s.id("fw1")]
	nf.Stale = true
	f.Nodes[s.id("fw1")] = nf
	v = FindGaps(s.apps(), s.world(), f, noon)
	same(t, "one unread", gapsOf(v, "wiki"), "")
	same(t, "one stale", gapsOf(v, "fw1"), "test_never[fw1] copy_none[fw1]")
	same(t, "notes", strings.Join(v.Notes, "\n"), noteGapsUnread+"\n"+noteStale)

	// Without the infrastructure the backups still say what they say.
	s = newSite().withBackupServer()
	v = FindGaps(s.apps(), nil, s.facts(), noon)
	same(t, "no world", gapsOf(v, "pbs1"), "test_never[pbs1] copy_none[pbs1]")
	same(t, "no world", strings.Join(v.Notes, "\n"), noteGapsNoWorld)
	if v.Host != 0 || v.Test != 10 {
		t.Errorf("no world: %s", gapCounts(v))
	}

	// An app without nodes has nothing that can be missing.
	s.in = append(s.in, AppInput{Kind: KindCluster, ID: uuid.New(), Name: "empty", Environment: "prod"})
	v = FindGaps(s.apps(), s.world(), s.facts(), noon)
	if len(v.Apps) != 10 || strings.Contains(gapLines(v), "empty") {
		t.Errorf("an app without nodes is listed:\n%s", gapLines(v))
	}
}
