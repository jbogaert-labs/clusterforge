package drp

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// noon is the moment the recoveries of the tests are worked out.
var noon = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

// backup gives a node a backup of so many hours old on a storage, read on a
// host.
func (s *site) backup(f *Facts, node, storage, host string, hours float64) {
	nf := f.Nodes[s.id(node)]
	nf.Backups = append(nf.Backups, Backup{Conn: s.conn, Storage: storage, Host: host, Time: noon.Add(-time.Duration(hours * float64(time.Hour))), Size: 4 * gib})
	f.Nodes[s.id(node)] = nf
}

// timed says that a backup check put the node back in so many seconds, from
// its backup on the backup server.
func (s *site) timed(f *Facts, node string, seconds float64) {
	nf := f.Nodes[s.id(node)]
	nf.Check = &Timing{At: noon.Add(-72 * time.Hour), Seconds: seconds, Storage: "pbs"}
	f.Nodes[s.id(node)] = nf
}

// mark says what an administrator said about a storage: its backups stand
// off-site, no server here can delete them, or both.
func mark(f *Facts, storage string, offsite, immutable bool) {
	for _, nf := range f.Nodes {
		for i := range nf.Backups {
			if nf.Backups[i].Storage == storage {
				nf.Backups[i].Offsite, nf.Backups[i].Immutable = offsite, immutable
			}
		}
	}
}

// facts is what the site knows about its backups: every guest has a nightly
// backup on the backup server, ten hours old. shop-01, db-01 and cf-01 also
// have an older one on the local storage of their host. The restores of
// wiki-01, fw1 and the database nodes were timed; staging-01 and printer
// have no backup at all.
func (s *site) facts() Facts {
	f := Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	for _, n := range []string{"shop-01", "shop-02", "db-01", "db-02", "db-03", "login-01", "wiki-01", "cf-01", "cf-02", "cf-03", "fw1", "pbs1"} {
		s.backup(&f, n, "pbs", "pve1", 10)
	}
	s.backup(&f, "shop-01", "local-lvm", "pve1", 30)
	s.backup(&f, "db-01", "local-lvm", "pve1", 30)
	s.backup(&f, "cf-01", "local-lvm", "pve1", 30)
	s.timed(&f, "wiki-01", 400)
	s.timed(&f, "fw1", 95)
	s.timed(&f, "db-01", 1260)
	s.timed(&f, "db-02", 1200)
	s.timed(&f, "db-03", 1230)
	return f
}

// withBackupServer gives the site the storage of its backup server: shared,
// so no host takes the backups along.
func (s *site) withBackupServer() *site {
	for _, h := range s.m.Hosts {
		s.m.Storages = append(s.m.Storages, topoStorage(s.conn, "pbs", h.Name, true))
	}
	return s
}

func (s *site) recover(t *testing.T, scenario, target string, f Facts) Outcome {
	t.Helper()
	out := s.predict(t, scenario, target)
	Recover(s.apps(), s.world(), &out, f, s.as, noon)
	if out.Recovery == nil || out.Recovery.Steps == nil || out.Recovery.Notes == nil {
		t.Fatalf("%s %s: the recovery has a list that is null in JSON: %+v", scenario, target, out.Recovery)
	}
	total, open := 0, false
	for i, st := range out.Recovery.Steps {
		total += st.Minutes
		open = open || st.Unknown
		if st.Nr != i+1 || st.After != total || st.Open != open || st.Apps == nil || st.Nodes == nil || st.Title == "" {
			t.Fatalf("%s %s: step %d does not add up: %+v", scenario, target, i+1, st)
		}
	}
	if out.Recovery.Minutes != total || out.Recovery.Open != open {
		t.Fatalf("%s %s: the total is %d (open %v), the steps say %d (open %v)", scenario, target, out.Recovery.Minutes, out.Recovery.Open, total, open)
	}
	for _, o := range out.Apps {
		if (o.State == StateWorking) != (o.Recovery == nil) && len(o.NodesDown) == 0 {
			t.Fatalf("%s %s: %s is %s and its recovery is %+v", scenario, target, o.Name, o.State, o.Recovery)
		}
	}
	return out
}

// steps says every step of a recovery in one line.
func steps(out Outcome) string {
	var l []string
	for _, st := range out.Recovery.Steps {
		t := fmt.Sprintf("%d %s %q", st.Nr, st.Kind, st.Title)
		if len(st.Apps) > 0 {
			var names []string
			for _, a := range st.Apps {
				names = append(names, a.Name)
			}
			t += " [" + strings.Join(names, " ") + "]"
		}
		for _, n := range st.Nodes {
			t += " {" + n.Hostname + " " + n.How
			switch {
			case n.How == HowHA:
				t += "→" + n.Host
			case n.BackupAt != nil && n.Offsite:
				t += fmt.Sprintf(" %gh@%s(off-site)", noon.Sub(*n.BackupAt).Hours(), n.Storage)
			case n.BackupAt != nil:
				t += fmt.Sprintf(" %gh@%s", noon.Sub(*n.BackupAt).Hours(), n.Storage)
			case n.NoBackup != "":
				t += " no:" + n.NoBackup
			}
			switch {
			case n.Minutes > 0 && n.AtLeast:
				t += fmt.Sprintf(" %dm+ %s", n.Minutes, n.Basis)
			case n.Minutes > 0:
				t += fmt.Sprintf(" %dm %s", n.Minutes, n.Basis)
			case n.Unknown:
				t += " ?"
			}
			if n.AtLeast && n.Minutes == 0 {
				t += " (a minimum without minutes)"
			}
			t += "}"
		}
		switch {
		case st.Minutes > 0 && st.Unknown:
			t += fmt.Sprintf(" %dm+ %s", st.Minutes, st.Basis)
		case st.Minutes > 0:
			t += fmt.Sprintf(" %dm %s", st.Minutes, st.Basis)
		case st.Unknown:
			t += " ?"
		}
		if st.Changes {
			t += " !"
		}
		if st.Page != "" {
			t += " @" + st.Page
		}
		l = append(l, t)
	}
	return strings.Join(l, "\n")
}

func moment(m *Moment) string {
	if m == nil {
		return "-"
	}
	t := fmt.Sprintf("%d@%dm", m.Step, m.Minutes)
	if m.Open {
		t += "+"
	}
	return t
}

// recovered says per app what the recovery means for it.
func recovered(out Outcome) string {
	var l []string
	for _, o := range out.Apps {
		if r := o.Recovery; r != nil {
			t := fmt.Sprintf("%s back=%s whole=%s rto=%s loss=%s", o.Name, moment(r.Back), moment(r.Whole), r.RTO, r.Loss)
			if r.Loss == LossBackup {
				t += fmt.Sprintf(":%gh", r.LossHours)
			}
			l = append(l, t+" rpo="+r.RPO)
		}
	}
	return strings.Join(l, "\n")
}

// notes says the notes of a recovery, one per line.
func notes(out Outcome) string { return strings.Join(out.Recovery.Notes, "\n") }

// A node that is broken comes back from its newest backup. The restore takes
// what the last backup check measured, and the app loses what changed since
// that backup.
func TestRecoverNode(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioNode, s.key("wiki-01"), s.facts())
	same(t, "steps", steps(out), `1 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore 10h@pbs 7m measured} 7m measured ! @backups`)
	same(t, "apps", recovered(out), "wiki back=1@7m whole=- rto=met loss=backup:10h rpo=met")
	same(t, "notes", notes(out), "")
	if n := out.Recovery.Steps[0].Nodes[0]; n.CheckedAt == nil || !n.CheckedAt.Equal(noon.Add(-72*time.Hour)) || n.SizeBytes != 4*gib || n.ID != s.id("wiki-01") {
		t.Errorf("the node of the step: %+v", n)
	}

	// A cluster that keeps working loses nothing: its other nodes have the
	// data. The step only makes it whole again, so no target is at stake.
	out = s.recover(t, ScenarioNode, s.key("db-02"), s.facts())
	same(t, "steps", steps(out), `1 restore "Maak shared-db weer volledig" [shared-db] {db-02 restore 10h@pbs 20m measured} 20m measured ! @backups`)
	same(t, "apps", recovered(out), "shared-db back=- whole=1@20m rto= loss=none rpo=met")

	// Nobody timed the restore of login-01: the plan gives no number and
	// says how to get one.
	out = s.recover(t, ScenarioNode, s.key("login-01"), s.facts())
	same(t, "steps", steps(out), `1 restore "Zet login terug uit de back-up" [login] {login-01 restore 10h@pbs ?} ? ! @backups
2 check "Controleer wat vanzelf terugkomt" [shop]`)
	same(t, "apps", recovered(out), "login back=1@0m+ whole=- rto=unknown loss=backup:10h rpo=met\nshop back=1@0m+ whole=- rto=unknown loss=none rpo=met")
	same(t, "notes", notes(out), noteUntimedOne)
}

// A host that is broken: Proxmox HA first, then the apps that are down, then
// what only lost a part.
func TestRecoverHost(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioHost, s.host("pve3"), s.facts())
	same(t, "pve3", steps(out), `1 check "Kijk of pve3 snel terug te krijgen is"
2 wait "Wacht tot Proxmox HA klaar is" [login clusterforge] {login-01 ha→pve1} {cf-03 ha→pve2} 5m assumed
3 restore "Maak shared-db weer volledig" [shared-db] {db-03 restore 10h@pbs 21m measured} 21m measured ! @backups`)
	// shop has no node on pve3: it is back as soon as login is.
	same(t, "pve3", recovered(out), `login back=2@5m whole=- rto=met loss=none rpo=met
shop back=2@5m whole=- rto=met loss=none rpo=met
clusterforge back=- whole=2@5m rto= loss=none rpo=met
shared-db back=- whole=3@26m rto= loss=none rpo=met`)
	same(t, "pve3", notes(out), noteRoom+"\n"+noteAfterHost+"\n"+noteOneByOne)
	if st := out.Recovery.Steps[2]; st.Detail != fmt.Sprintf(stepWholeHow) || out.Recovery.Steps[1].Detail != stepHAHow || out.Recovery.Steps[0].Detail != stepLookHost {
		t.Errorf("the details: %+v", out.Recovery.Steps)
	}

	// The firewall before the wiki: the restores lean on it. windows runs
	// outside the plan, and the steps say that they leave it out.
	out = s.recover(t, ScenarioHost, s.host("pve4"), s.facts())
	same(t, "pve4", steps(out), `1 check "Kijk of pve4 snel terug te krijgen is"
2 restore "Zet fw1 terug uit de back-up" [fw1] {fw1 restore 10h@pbs 2m measured} 2m measured ! @backups
3 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore 10h@pbs 7m measured} 7m measured ! @backups`)
	same(t, "pve4", recovered(out), "fw1 back=2@2m whole=- rto=met loss=backup:10h rpo=met\nwiki back=3@9m whole=- rto=met loss=backup:10h rpo=met")
	same(t, "pve4", notes(out), noteRoom+"\n"+noteAfterHost+"\n"+noteOutside+"\n"+noteOneByOne)
	if d := out.Recovery.Steps[1].Detail; d != "Op een andere host: pve4 is stuk." {
		t.Errorf("the detail of a restore: %q", d)
	}

	// The backup server itself, and two nodes nobody backs up: those are
	// built again, and everything on them is gone.
	out = s.recover(t, ScenarioHost, s.host("pve5"), s.facts())
	same(t, "pve5", steps(out), `1 check "Kijk of pve5 snel terug te krijgen is"
2 restore "Zet pbs1 terug uit de back-up" [pbs1] {pbs1 restore 10h@pbs ?} ? ! @backups
3 manual "Bouw printer opnieuw op" [printer] {printer rebuild no:none ?} ? !
4 manual "Bouw staging opnieuw op" [staging] {staging-01 rebuild no:none ?} ? !`)
	same(t, "pve5", recovered(out), `pbs1 back=2@0m+ whole=- rto=unknown loss=backup:10h rpo=met
printer back=3@0m+ whole=- rto=unknown loss=all rpo=missed
staging back=4@0m+ whole=- rto=unknown loss=all rpo=missed`)
	same(t, "pve5", notes(out), noteRoom+"\n"+noteAfterHost+"\n"+noteBackupServer+"\n"+noteUntimedOne)
}

// A backup on the local storage of the host that fails is gone with it: the
// plan takes the newest backup that is left, and says so when none is.
func TestRecoverBackupThatFailsToo(t *testing.T) {
	s := newSite().withBackupServer()
	f := s.facts()
	// shop-01 has a newer backup on its own host, db-01 only the one there.
	s.backup(&f, "shop-01", "local-lvm", "pve1", 2)
	nf := f.Nodes[s.id("shop-01")]
	slicesSortBackups(nf.Backups)
	f.Nodes[s.id("shop-01")] = nf
	f.Nodes[s.id("db-01")] = NodeFacts{Backups: []Backup{{Conn: s.conn, Storage: "local-lvm", Host: "pve1", Time: noon.Add(-30 * time.Hour)}}, Check: f.Nodes[s.id("db-01")].Check}
	out := s.recover(t, ScenarioHost, s.host("pve1"), f)
	same(t, "host", steps(out), `1 check "Kijk of pve1 snel terug te krijgen is"
2 restore "Maak clusterforge weer volledig" [clusterforge] {cf-01 restore 10h@pbs ?} ? ! @backups
3 manual "Maak shared-db weer volledig" [shared-db] {db-01 rebuild no:gone ?} ? !
4 restore "Maak shop weer volledig" [shop] {shop-01 restore 10h@pbs ?} ? ! @backups`)
	// The same storage on another host is another storage.
	out = s.recover(t, ScenarioHost, s.host("pve2"), f)
	if !strings.Contains(steps(out), "{db-02 restore 10h@pbs 20m measured}") {
		t.Errorf("pve2: %s", steps(out))
	}
	// A node that is broken by itself keeps the backups on its host.
	out = s.recover(t, ScenarioNode, s.key("shop-01"), f)
	same(t, "node", steps(out), `1 restore "Maak shop weer volledig" [shop] {shop-01 restore 2h@local-lvm ?} ? ! @backups`)
	// The storage itself: what stood on it is gone, on that host only.
	out = s.recover(t, ScenarioStorage, topo.StorageKey(s.conn, "local-lvm", "pve1", false), f)
	same(t, "storage", steps(out), `1 check "Kijk of local-lvm snel terug te krijgen is"
2 restore "Maak clusterforge weer volledig" [clusterforge] {cf-01 restore 10h@pbs ?} ? ! @backups
3 manual "Maak shared-db weer volledig" [shared-db] {db-01 rebuild no:gone ?} ? !
4 restore "Maak shop weer volledig" [shop] {shop-01 restore 10h@pbs ?} ? ! @backups`)
	same(t, "storage", notes(out), noteRoom+"\n"+noteAfterStorage+"\n"+noteUntimedMany2)
	if d := out.Recovery.Steps[1].Detail; d != stepWholeHow {
		t.Errorf("the detail: %q", d)
	}
	// The shared storage of the backups: every backup stood on it.
	out = s.recover(t, ScenarioStorage, topo.StorageKey(s.conn, "pbs", "", true), f)
	same(t, "pbs", steps(out), `1 check "Kijk of pbs snel terug te krijgen is"`)
}

// A guest on shared storage that Proxmox HA does not manage, starts on
// another host as it was: no restore and no data lost.
func TestRecoverGuestOnSharedStorage(t *testing.T) {
	s := newSite().withBackupServer()
	s.guestOf("login-01").HAState = ""
	out := s.recover(t, ScenarioHost, s.host("pve3"), s.facts())
	same(t, "steps", steps(out), `1 check "Kijk of pve3 snel terug te krijgen is"
2 wait "Wacht tot Proxmox HA klaar is" [clusterforge] {cf-03 ha→pve1} 5m assumed
3 manual "Start login op een host die werkt" [login] {login-01 move 10m assumed} 10m assumed !
4 restore "Maak shared-db weer volledig" [shared-db] {db-03 restore 10h@pbs 21m measured} 21m measured ! @backups
5 check "Controleer wat vanzelf terugkomt" [shop]`)
	same(t, "apps", recovered(out), `login back=3@15m whole=- rto=met loss=none rpo=met
shop back=3@15m whole=- rto=met loss=none rpo=met
clusterforge back=- whole=2@5m rto= loss=none rpo=met
shared-db back=- whole=4@36m rto= loss=none rpo=met`)
	if d := out.Recovery.Steps[2].Detail; d != stepMoveHow {
		t.Errorf("the detail: %q", d)
	}
	// On the storage that fails itself its data is gone.
	out = s.recover(t, ScenarioStorage, topo.StorageKey(s.conn, "ceph", "", true), s.facts())
	same(t, "ceph", steps(out), `1 check "Kijk of ceph snel terug te krijgen is"
2 restore "Zet login terug uit de back-up" [login] {login-01 restore 10h@pbs ?} ? ! @backups
3 restore "Maak clusterforge weer volledig" [clusterforge] {cf-03 restore 10h@pbs ?} ? ! @backups
4 check "Controleer wat vanzelf terugkomt" [shop]`)
	if d := out.Recovery.Steps[1].Detail; d != "Op andere opslag: ceph is stuk." {
		t.Errorf("the detail: %q", d)
	}
}

// The only host of a Proxmox connection: nothing can take its guests, so the
// host comes back first.
func TestRecoverOnlyHost(t *testing.T) {
	s := newSite().withBackupServer()
	other := uuid.New()
	s.m.Connections = append(s.m.Connections, topo.Connection{ID: other, Name: "shed", Read: true})
	s.m.Hosts = append(s.m.Hosts, topo.Host{Conn: other, Name: "solo", Online: true, MaxMem: 16 * gib})
	s.m.Storages = append(s.m.Storages, topo.Storage{Conn: other, Name: "local-lvm", Host: "solo"}, topo.Storage{Conn: other, Name: "nas", Host: "solo", Shared: true})
	s.guest(301, "cam-01", "", "solo", "local-lvm", "")
	s.guestOf("cam-01").Conn = other
	s.loose("cam-01", "")
	f := s.facts()
	f.Nodes[s.id("cam-01")] = NodeFacts{Backups: []Backup{{Conn: other, Storage: "nas", Host: "solo", Time: noon.Add(-50 * time.Hour)}}, Check: &Timing{At: noon, Seconds: 30}}
	out := s.recover(t, ScenarioHost, topo.HostKey(other, "solo"), f)
	same(t, "steps", steps(out), `1 check "Kijk of solo snel terug te krijgen is"
2 manual "Herstel of vervang solo" 240m assumed !
3 restore "Zet cam-01 terug uit de back-up" [cam-01] {cam-01 restore 50h@nas 1m measured} 1m measured ! @backups`)
	// Three days may pass, and eight days of data may be lost.
	same(t, "apps", recovered(out), "cam-01 back=3@241m whole=- rto=met loss=backup:50h rpo=met")
	same(t, "notes", notes(out), noteOneByOne)
	if st := out.Recovery.Steps; st[1].Detail != stepRepairAlone || st[2].Detail != "" {
		t.Errorf("the details: %+v", st)
	}
}

// Data that is damaged: the app stops, every node goes back to the same
// moment, and what waits for it follows.
func TestRecoverDatabase(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioDatabase, s.app("shared-db"), s.facts())
	same(t, "steps", steps(out), `1 manual "Leg shared-db stil" [shared-db] 5m assumed !
2 restore "Zet de data van shared-db terug" [shared-db] {db-01 restore 10h@pbs 21m measured} {db-02 restore 10h@pbs 20m measured} {db-03 restore 10h@pbs 21m measured} 62m measured ! @backups
3 check "Controleer wat vanzelf terugkomt" [shop wiki]`)
	// An hour may pass for shared-db: 67 minutes is too long. shop has four
	// hours, and wiki was never down.
	same(t, "apps", recovered(out), `shared-db back=2@67m whole=- rto=missed loss=backup:10h rpo=met
shop back=2@67m whole=- rto=met loss=none rpo=met
wiki back=- whole=2@67m rto= loss=none rpo=met`)
	same(t, "notes", notes(out), noteOneByOne)

	// The oldest backup counts: the nodes go back to the same moment. A
	// backup older than the target misses it.
	f := s.facts()
	f.Nodes[s.id("db-03")] = NodeFacts{Backups: []Backup{{Conn: s.conn, Storage: "pbs", Host: "pve1", Time: noon.Add(-40 * time.Hour)}}}
	out = s.recover(t, ScenarioDatabase, s.app("shared-db"), f)
	same(t, "old", strings.Split(recovered(out), "\n")[0], "shared-db back=2@46m+ whole=- rto=unknown loss=backup:40h rpo=missed")
	// Without any backup everything is gone.
	out = s.recover(t, ScenarioDatabase, s.app("staging"), s.facts())
	same(t, "none", steps(out), `1 manual "Leg staging stil" [staging] 5m assumed !
2 restore "Zet de data van staging terug" [staging] {staging-01 rebuild no:none ?} ? ! @backups`)
	same(t, "none", recovered(out), "staging back=2@5m+ whole=- rto=unknown loss=all rpo=missed")
}

// The network, the firewall and a bridge: nothing is broken but the part
// itself, so nothing is put back but that.
func TestRecoverNetwork(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioNetwork, NetworkAll, s.facts())
	same(t, "all", steps(out), `1 manual "Herstel het netwerk" 60m assumed !
2 check "Controleer de apps in deze volgorde" [nas1 pbs1 fw1 clusterforge login shared-db shop wiki printer staging]`)
	for _, o := range out.Apps {
		if r := o.Recovery; r == nil || r.Back == nil || *r.Back != (Moment{Step: 1, Minutes: 60}) || r.Whole != nil || r.Loss != LossNone || r.RPO != VerdictMet {
			t.Errorf("%s: %+v", o.Name, r)
		}
	}
	same(t, "all", notes(out), "")

	out = s.recover(t, ScenarioNetwork, s.app("fw1"), s.facts())
	same(t, "firewall", steps(out), `1 restore "Zet fw1 terug uit de back-up" [fw1] {fw1 restore 10h@pbs 2m measured} 2m measured ! @config-backup
2 check "Controleer wat vanzelf terugkomt" [nas1 pbs1 clusterforge login shared-db shop wiki printer staging]`)
	same(t, "firewall", strings.Join(strings.Split(recovered(out), "\n")[:2], "\n"), "fw1 back=1@2m whole=- rto=met loss=backup:10h rpo=met\nclusterforge back=- whole=1@2m rto= loss=none rpo=met")
	if d := out.Recovery.Steps[0].Detail; d != stepFirewallHow {
		t.Errorf("the detail: %q", d)
	}

	out = s.recover(t, ScenarioNetwork, topo.BridgeKey(s.conn, "pve4", "vmbr0"), s.facts())
	same(t, "bridge", steps(out), `1 manual "Herstel bridge vmbr0 op pve4" 30m assumed ! @config-backup
2 check "Controleer de apps in deze volgorde" [fw1 wiki]`)
	same(t, "bridge", recovered(out), "fw1 back=1@30m whole=- rto=met loss=none rpo=met\nwiki back=1@30m whole=- rto=met loss=none rpo=met")
}

// A power outage: nothing is broken. The order is the one of the
// dependencies, and what does not start at boot is started by hand.
func TestRecoverPower(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioPower, "", s.facts())
	same(t, "steps", steps(out), `1 wait "Wacht tot de stroom terug is" ?
2 manual "Start de hosts en de opslag" 15m assumed !
3 check "Controleer de apps in deze volgorde" [nas1 pbs1 fw1 clusterforge login shared-db shop wiki printer staging]`)
	// The outage itself has no duration in the plan, so the times are a
	// minimum and no target is met for sure.
	same(t, "apps", strings.Split(recovered(out), "\n")[0], "clusterforge back=2@15m+ whole=- rto=unknown loss=none rpo=met")
	same(t, "notes", notes(out), noteOutside)

	// Proxmox HA starts its guests whatever the setting says.
	s.guestOf("wiki-01").Config.OnBoot = false
	s.guestOf("login-01").Config.OnBoot = false
	out = s.recover(t, ScenarioPower, "", s.facts())
	same(t, "by hand", steps(out), `1 wait "Wacht tot de stroom terug is" ?
2 manual "Start de hosts en de opslag" 15m assumed !
3 manual "Start met de hand wat niet mee start" [wiki] {wiki-01 start} !
4 check "Controleer de apps in deze volgorde" [nas1 pbs1 fw1 clusterforge login shared-db shop wiki printer staging]`)
	same(t, "by hand", strings.Split(recovered(out), "\n")[0], "clusterforge back=3@15m+ whole=- rto=unknown loss=none rpo=met")
}

// Ransomware and a site that is gone take every backup the plan does not
// know to be safe, and here nothing was marked. After a fire every node is
// built again and its data is gone. After ransomware a backup may be left:
// the plan does not count on it, and does not call the data lost either.
func TestRecoverEverything(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioRansomware, "", s.facts())
	got := strings.Split(steps(out), "\n")
	same(t, "first", strings.Join(got[:4], "\n"), `1 manual "Koppel alles los van het netwerk en van internet" 15m assumed !
2 manual "Zoek uit wanneer de besmetting begon" ?
3 manual "Installeer de hosts opnieuw" 120m assumed !
4 manual "Bouw nas1 opnieuw op" [nas1] {nas1 rebuild no:none ?} ? !`)
	same(t, "last", strings.Join(got[8:], "\n"), `9 restore "Zet shared-db terug uit een back-up van vóór de besmetting" [shared-db] {db-01 restore no:exposed 21m+ measured} {db-02 restore no:exposed 20m+ measured} {db-03 restore no:exposed 21m+ measured} 62m+ measured ! @backups
10 restore "Zet shop terug uit een back-up van vóór de besmetting" [shop] {shop-01 restore no:exposed ?} {shop-02 restore no:exposed ?} ? ! @backups
11 restore "Zet wiki terug uit een back-up van vóór de besmetting" [wiki] {wiki-01 restore no:exposed 7m+ measured} 7m+ measured ! @backups
12 manual "Bouw printer opnieuw op" [printer] {printer rebuild no:none ?} ? !
13 manual "Bouw staging opnieuw op" [staging] {staging-01 rebuild no:none ?} ? !
14 manual "Vervang elk wachtwoord, elke sleutel en elk token" ? !`)
	// More than the hour of shared-db has passed for sure; for staging the
	// plan cannot say, because steps before it have no duration.
	rec := recovered(out)
	for _, want := range []string{"shared-db back=9@199m+ whole=- rto=missed loss=unknown rpo=unknown", "staging back=13@206m+ whole=- rto=unknown loss=all rpo=missed"} {
		if !strings.Contains(rec, want) {
			t.Errorf("ransomware: no %q in\n%s", want, rec)
		}
	}
	same(t, "notes", notes(out), noteNoImmutable+"\n"+noteOutside+"\n"+fmt.Sprintf(noteUntimedMany, 7)+"\n"+noteOneByOne)

	// Nothing stands elsewhere, so there is no copy to connect and nothing
	// to put back.
	out = s.recover(t, ScenarioSite, "", s.facts())
	got = strings.Split(steps(out), "\n")
	same(t, "site", strings.Join(got[:4], "\n"), `1 manual "Zorg voor nieuwe hardware" 4320m assumed
2 manual "Installeer Proxmox en sluit de opslag aan" 120m assumed !
3 manual "Bouw nas1 opnieuw op" [nas1] {nas1 rebuild no:none ?} ? !
4 manual "Bouw pbs1 opnieuw op" [pbs1] {pbs1 rebuild no:here ?} ? !`)
	if len(got) != 12 || out.Recovery.Minutes != 4440 || !out.Recovery.Open {
		t.Errorf("site: %d steps, %d minutes, open %v", len(got), out.Recovery.Minutes, out.Recovery.Open)
	}
	for _, o := range out.Apps {
		if r := o.Recovery; r == nil || r.RTO != VerdictMissed || r.Loss != LossAll || r.RPO != VerdictMissed {
			t.Errorf("site: %s: %+v", o.Name, r)
		}
	}
	same(t, "site", notes(out), noteNoOffsite+"\n"+noteOutside+"\n"+noteOneByOne)

	// A site without any backup: the plan does not point at a tab that
	// would not help.
	empty := Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	same(t, "site, no backups", notes(s.recover(t, ScenarioSite, "", empty)), noteOutside+"\n"+noteOneByOne)
	same(t, "ransomware, no backups", notes(s.recover(t, ScenarioRansomware, "", empty)), noteOutside+"\n"+noteOneByOne)
}

// What an administrator said about a storage decides what is left: a
// storage off-site survives the site, and a storage no server here can
// delete from survives ransomware.
func TestRecoverWithMarkedStorage(t *testing.T) {
	s := newSite().withBackupServer()
	f := s.facts()
	// A copy of a day old stands elsewhere: of the firewall, the wiki, the
	// database and one node of the shop.
	for _, n := range []string{"fw1", "wiki-01", "db-01", "db-02", "db-03", "shop-01"} {
		s.backup(&f, n, "elders", "pve1", 24)
	}
	mark(&f, "elders", true, false)

	out := s.recover(t, ScenarioSite, "", f)
	got := strings.Split(steps(out), "\n")
	if len(got) != 13 {
		t.Fatalf("site: %d steps:\n%s", len(got), steps(out))
	}
	// What a backup check measured with a backup here is a minimum for a
	// restore from elsewhere: the copy has to come over the line first.
	same(t, "site", strings.Join([]string{got[2], got[4], got[5], got[8], got[9], got[10]}, "\n"), `3 manual "Koppel de kopie buitenshuis van de back-ups" 30m assumed !
5 manual "Bouw pbs1 opnieuw op" [pbs1] {pbs1 rebuild no:here ?} ? !
6 restore "Zet fw1 terug uit de kopie buitenshuis" [fw1] {fw1 restore 24h@elders(off-site) 2m+ measured} 2m+ measured ! @backups
9 restore "Zet shared-db terug uit de kopie buitenshuis" [shared-db] {db-01 restore 24h@elders(off-site) 21m+ measured} {db-02 restore 24h@elders(off-site) 20m+ measured} {db-03 restore 24h@elders(off-site) 21m+ measured} 62m+ measured ! @backups
10 restore "Zet shop terug uit de kopie buitenshuis" [shop] {shop-01 restore 24h@elders(off-site) ?} {shop-02 rebuild no:here ?} ? ! @backups
11 restore "Zet wiki terug uit de kopie buitenshuis" [wiki] {wiki-01 restore 24h@elders(off-site) 7m+ measured} 7m+ measured ! @backups`)
	if d := out.Recovery.Steps[2].Detail; d != fmt.Sprintf(stepOffsiteHow, "elders") {
		t.Errorf("site: the step that connects the copy says %q", d)
	}
	// The data since the copy is gone: a day, within the 26 hours of the
	// firewall. An app without a copy elsewhere loses everything.
	rec := recovered(out)
	for _, want := range []string{"fw1 back=6@4472m+ whole=- rto=missed loss=backup:24h rpo=met", "shared-db back=9@4534m+ whole=- rto=missed loss=backup:24h rpo=met",
		"shop back=10@4534m+ whole=- rto=missed loss=backup:24h rpo=met", "login back=8@4472m+ whole=- rto=missed loss=all rpo=missed"} {
		if !strings.Contains(rec, want) {
			t.Errorf("site: no %q in\n%s", want, rec)
		}
	}
	same(t, "site", notes(out), noteOffsiteSlow+"\n"+noteOutside+"\n"+noteUntimedOne+"\n"+noteOneByOne)

	// A check that read the copy elsewhere measured the real thing.
	nf := f.Nodes[s.id("wiki-01")]
	nf.Check = &Timing{At: noon.Add(-72 * time.Hour), Seconds: 2400, Storage: "elders"}
	f.Nodes[s.id("wiki-01")] = nf
	out = s.recover(t, ScenarioSite, "", f)
	same(t, "site, timed there", strings.Split(steps(out), "\n")[10],
		`11 restore "Zet wiki terug uit de kopie buitenshuis" [wiki] {wiki-01 restore 24h@elders(off-site) 40m measured} 40m measured ! @backups`)

	// A storage elsewhere that a server here can delete from is no help
	// against ransomware for sure.
	out = s.recover(t, ScenarioRansomware, "", f)
	if st := steps(out); strings.Contains(st, "elders") || !strings.Contains(st, "{fw1 restore no:exposed 2m+ measured}") {
		t.Errorf("ransomware, off-site only:\n%s", st)
	}
	same(t, "ransomware, off-site only", notes(out), noteNoImmutable+"\n"+noteOutside+"\n"+fmt.Sprintf(noteUntimedMany, 7)+"\n"+noteOneByOne)

	// The other side fetches the copy itself: it is what is left after
	// ransomware. The loss counts from the newest such backup.
	mark(&f, "elders", true, true)
	out = s.recover(t, ScenarioRansomware, "", f)
	got = strings.Split(steps(out), "\n")
	same(t, "ransomware", strings.Join([]string{got[4], got[5], got[9], got[10]}, "\n"), `5 restore "Zet pbs1 terug uit een back-up van vóór de besmetting" [pbs1] {pbs1 restore no:exposed ?} ? ! @backups
6 restore "Zet fw1 terug uit een back-up van vóór de besmetting" [fw1] {fw1 restore 24h@elders(off-site) 2m+ measured} 2m+ measured ! @backups
10 restore "Zet shop terug uit een back-up van vóór de besmetting" [shop] {shop-01 restore 24h@elders(off-site) ?} {shop-02 restore no:exposed ?} ? ! @backups
11 restore "Zet wiki terug uit een back-up van vóór de besmetting" [wiki] {wiki-01 restore 24h@elders(off-site) 40m measured} 40m measured ! @backups`)
	rec = recovered(out)
	// One node of the shop has a backup that is left and the other may have
	// one: what the shop loses, the plan cannot say.
	for _, want := range []string{"fw1 back=6@137m+ whole=- rto=missed loss=backup:24h rpo=met", "shop back=10@199m+ whole=- rto=unknown loss=unknown rpo=unknown",
		"pbs1 back=5@135m+ whole=- rto=missed loss=unknown rpo=unknown"} {
		if !strings.Contains(rec, want) {
			t.Errorf("ransomware: no %q in\n%s", want, rec)
		}
	}
	same(t, "ransomware", notes(out), noteInfection+"\n"+noteOffsiteSlow+"\n"+noteOutside+"\n"+fmt.Sprintf(noteUntimedMany, 7)+"\n"+noteOneByOne)

	// A storage on this site that no server here can delete from: nothing
	// comes over a line, so what was measured holds.
	f = s.facts()
	mark(&f, "pbs", false, true)
	out = s.recover(t, ScenarioRansomware, "", f)
	same(t, "ransomware, here", strings.Split(steps(out), "\n")[10],
		`11 restore "Zet wiki terug uit een back-up van vóór de besmetting" [wiki] {wiki-01 restore 10h@pbs 7m measured} 7m measured ! @backups`)
	same(t, "ransomware, here", notes(out), noteInfection+"\n"+noteOutside+"\n"+fmt.Sprintf(noteUntimedMany, 7)+"\n"+noteOneByOne)
	// It burns down with the rest.
	same(t, "site, here", notes(s.recover(t, ScenarioSite, "", f)), noteNoOffsite+"\n"+noteOutside+"\n"+noteOneByOne)
}

// Where both are left, the plan takes the newest backup, and of two that
// are equally old the one here. A storage off-site does not go down with a
// host here.
func TestRecoverPrefersTheBackupHere(t *testing.T) {
	s := newSite().withBackupServer()
	f := s.facts()
	// The copy elsewhere is as old as the backup it was made from.
	s.backup(&f, "wiki-01", "elders", "pve1", 10)
	mark(&f, "elders", true, true)
	nf := f.Nodes[s.id("wiki-01")]
	slices.Reverse(nf.Backups)
	f.Nodes[s.id("wiki-01")] = nf
	out := s.recover(t, ScenarioNode, s.key("wiki-01"), f)
	same(t, "as old", steps(out), `1 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore 10h@pbs 7m measured} 7m measured ! @backups`)
	same(t, "as old", recovered(out), "wiki back=1@7m whole=- rto=met loss=backup:10h rpo=met")
	same(t, "as old", notes(out), "")

	// A newer backup elsewhere loses less data, and takes longer than was
	// measured here: the target is not met for sure.
	s.backup(&f, "wiki-01", "elders", "pve1", 3)
	mark(&f, "elders", true, true)
	out = s.recover(t, ScenarioNode, s.key("wiki-01"), f)
	same(t, "newer", steps(out), `1 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore 3h@elders(off-site) 7m+ measured} 7m+ measured ! @backups`)
	same(t, "newer", recovered(out), "wiki back=1@7m+ whole=- rto=unknown loss=backup:3h rpo=met")

	// The plan does not know the storage elders, so a backup on it counts
	// as standing on the host it was read on, and is gone with that host.
	// Unless it was said to stand elsewhere.
	s = newSite().withBackupServer()
	s.move("wiki-01", "pve1", "local-lvm")
	f = Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	s.backup(&f, "wiki-01", "elders", "pve1", 24)
	out = s.recover(t, ScenarioHost, s.host("pve1"), f)
	if st := steps(out); !strings.Contains(st, "{wiki-01 rebuild no:gone ?}") {
		t.Errorf("host, not marked:\n%s", st)
	}
	mark(&f, "elders", true, false)
	out = s.recover(t, ScenarioHost, s.host("pve1"), f)
	if st := steps(out); !strings.Contains(st, "{wiki-01 restore 24h@elders(off-site) ?}") {
		t.Errorf("host, marked off-site:\n%s", st)
	}
	// A storage that fails takes its backups along, whatever was said about
	// where it stands. And so does the host of a storage the plan knows as
	// a disk of that host: a host elsewhere that fails takes its own disks
	// along too.
	f = Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	s.backup(&f, "wiki-01", "local-lvm", "pve1", 24)
	mark(&f, "local-lvm", true, false)
	out = s.recover(t, ScenarioStorage, topo.StorageKey(s.conn, "local-lvm", "pve1", false), f)
	if st := steps(out); !strings.Contains(st, "{wiki-01 rebuild no:gone ?}") {
		t.Errorf("the storage itself:\n%s", st)
	}
	out = s.recover(t, ScenarioHost, s.host("pve1"), f)
	if st := steps(out); !strings.Contains(st, "{wiki-01 rebuild no:gone ?}") {
		t.Errorf("the host of a local storage that was marked off-site:\n%s", st)
	}
	// On another host the same backup is left when pve1 fails.
	f = Facts{Nodes: map[uuid.UUID]NodeFacts{}}
	s.backup(&f, "wiki-01", "local-lvm", "pve2", 24)
	out = s.recover(t, ScenarioHost, s.host("pve1"), f)
	if st := steps(out); !strings.Contains(st, "{wiki-01 restore 24h@local-lvm ?}") {
		t.Errorf("a backup on the disk of another host:\n%s", st)
	}
}

// ClusterForge itself: the backups of its nodes, or a new installation when
// it is no app of the plan.
func TestRecoverSelf(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioSelf, "", s.facts())
	same(t, "steps", steps(out), `1 restore "Zet clusterforge terug uit de back-up" [clusterforge] {cf-01 restore 10h@pbs ?} {cf-02 restore 10h@pbs ?} {cf-03 restore 10h@pbs ?} ? ! @backups`)
	same(t, "apps", recovered(out), "clusterforge back=1@0m+ whole=- rto=unknown loss=backup:10h rpo=met")
	same(t, "notes", notes(out), fmt.Sprintf(noteUntimedMany, 3))
	if d := out.Recovery.Steps[0].Detail; d != stepSelfHow {
		t.Errorf("the detail: %q", d)
	}

	for i := range s.in {
		s.in[i].System = strings.Replace(s.in[i].System, SystemSelf, "", 1)
	}
	s.self = 0
	out = s.recover(t, ScenarioSelf, "", s.facts())
	same(t, "no app", steps(out), `1 manual "Installeer ClusterForge opnieuw en zet de laatste dump van zijn database terug" 60m assumed !`)
	same(t, "no app", recovered(out), "")
	if d := out.Recovery.Steps[0].Detail; d != stepSelfKey {
		t.Errorf("the detail: %q", d)
	}
}

// What an app does not work without comes right before it, however little
// it matters by itself. A loop in the dependencies is cut so that the most
// important app of the loop gets what it needs first.
func TestRecoverOrder(t *testing.T) {
	s := newSite().withBackupServer()
	tier := func(app, tier string) {
		for i := range s.in {
			if s.in[i].Name == app {
				s.in[i].Tier = &tier
			}
		}
	}
	order := func() string {
		out := s.recover(t, ScenarioSite, "", s.facts())
		var names []string
		// The steps about one app: its restore, or building it again.
		for _, st := range out.Recovery.Steps {
			if len(st.Apps) == 1 {
				names = append(names, st.Apps[0].Name)
			}
		}
		return strings.Join(names, " ")
	}
	tier("shop", Critical)
	tier("shared-db", Deferrable)
	tier("login", Deferrable)
	// printer matters as little as shared-db and login, and comes after
	// wiki: nothing waits for it.
	same(t, "needs first", order(), "nas1 pbs1 fw1 clusterforge login shared-db shop wiki printer staging")
	// login now needs shop as well: a loop. The critical shop still gets
	// login first.
	s.svc("shop", "api", "app", "nginx")
	s.dep("login/sso", "shop/api", deps.Hard)
	same(t, "loop", order(), "nas1 pbs1 fw1 clusterforge login shared-db shop wiki printer staging")
	// And the other way round when login is the one that matters.
	tier("login", Critical)
	tier("shop", Deferrable)
	same(t, "loop the other way", order(), "nas1 pbs1 fw1 clusterforge shared-db shop login wiki printer staging")
	// A shorter target goes first between apps that matter as much.
	rto := 30
	for i := range s.in {
		if s.in[i].Name == "wiki" {
			s.in[i].RTOMinutes = &rto
		}
	}
	tier("wiki", Critical)
	same(t, "shortest target", order(), "nas1 pbs1 fw1 wiki clusterforge shared-db shop login printer staging")
}

// When the backups cannot be read the plan says so, and does not call a
// node one without a backup.
func TestRecoverUnread(t *testing.T) {
	s := newSite().withBackupServer()
	out := s.recover(t, ScenarioNode, s.key("wiki-01"), Facts{Unread: true})
	same(t, "steps", steps(out), `1 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore no:unread ?} ? ! @backups`)
	same(t, "apps", recovered(out), "wiki back=1@0m+ whole=- rto=unknown loss=unknown rpo=unknown")
	same(t, "notes", notes(out), noteUnread)
	// One connection that was not read: the same for its nodes.
	f := s.facts()
	f.Nodes[s.id("wiki-01")] = NodeFacts{Unread: true}
	out = s.recover(t, ScenarioNode, s.key("wiki-01"), f)
	same(t, "one", steps(out), `1 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore no:unread ?} ? ! @backups`)
	same(t, "one", notes(out), noteUntimedOne)
	// A restore that was timed does not make the target met: the plan does
	// not know whether there is anything to put back.
	f.Nodes[s.id("wiki-01")] = NodeFacts{Unread: true, Check: &Timing{At: noon.Add(-72 * time.Hour), Seconds: 400}}
	out = s.recover(t, ScenarioNode, s.key("wiki-01"), f)
	same(t, "timed", steps(out), `1 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore no:unread 7m+ measured} 7m+ measured ! @backups`)
	same(t, "timed", recovered(out), "wiki back=1@7m+ whole=- rto=unknown loss=unknown rpo=unknown")
	same(t, "timed", notes(out), "")
	// The last read failed, and there is a list from before it: the plan
	// still names the backup to put back, and says the list may be behind.
	f = s.facts()
	nf := f.Nodes[s.id("wiki-01")]
	nf.Stale = true
	f.Nodes[s.id("wiki-01")] = nf
	out = s.recover(t, ScenarioNode, s.key("wiki-01"), f)
	same(t, "stale", steps(out), `1 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore 10h@pbs 7m measured} 7m measured ! @backups`)
	same(t, "stale", recovered(out), "wiki back=1@7m whole=- rto=met loss=backup:10h rpo=met")
	same(t, "stale", notes(out), noteStale)
	// A step that leans on no backup of such a node says nothing about it.
	out = s.recover(t, ScenarioNode, s.key("fw1"), f)
	same(t, "stale, another node", notes(out), "")

	// After a fire the plan cannot say either what stands elsewhere: it
	// keeps the step that connects the copy, without naming a storage, and
	// does not say that every backup is gone.
	out = s.recover(t, ScenarioSite, "", Facts{Unread: true})
	got := strings.Split(steps(out), "\n")
	same(t, "site", strings.Join(got[2:4], "\n"), `3 manual "Koppel de kopie buitenshuis van de back-ups" 30m assumed !
4 restore "Zet nas1 terug uit de kopie buitenshuis" [nas1] {nas1 restore no:unread ?} ? ! @backups`)
	if d := out.Recovery.Steps[2].Detail; d != "" {
		t.Errorf("site: the step that connects the copy says %q", d)
	}
	if n := notes(out); !strings.Contains(n, noteUnread) || strings.Contains(n, noteNoOffsite) {
		t.Errorf("site: the notes are\n%s", n)
	}
	// One connection that was not read, and the rest stands here: the copy
	// of that one may be elsewhere, and of the rest the plan knows none.
	f = s.facts()
	f.Nodes[s.id("wiki-01")] = NodeFacts{Unread: true}
	out = s.recover(t, ScenarioSite, "", f)
	if st := steps(out); !strings.Contains(st, `3 manual "Koppel de kopie buitenshuis van de back-ups" 30m assumed !`) ||
		!strings.Contains(st, "{wiki-01 restore no:unread ?}") || !strings.Contains(st, "{fw1 rebuild no:here ?}") {
		t.Errorf("site, one:\n%s", st)
	}
	if n := notes(out); !strings.Contains(n, noteNoOffsite) {
		t.Errorf("site, one: the notes are\n%s", n)
	}
}

// Without the infrastructure the scenarios that take everything still give
// their steps.
func TestRecoverWithoutTheWorld(t *testing.T) {
	s := newSite()
	apps := Plan(s.in, nil)
	for _, sc := range []string{ScenarioPower, ScenarioRansomware, ScenarioSite} {
		out, err := Predict(apps, nil, sc, "")
		if err != nil {
			t.Fatal(err)
		}
		Recover(apps, nil, &out, s.facts(), nil, noon)
		if out.Recovery == nil || len(out.Recovery.Steps) < 3 {
			t.Errorf("%s: %+v", sc, out.Recovery)
		}
	}
}

func topoStorage(conn uuid.UUID, name, host string, shared bool) topo.Storage {
	return topo.Storage{Conn: conn, Name: name, Host: host, Shared: shared, Type: "pbs"}
}

// noteUntimedMany2 is the note for two nodes nobody timed.
var noteUntimedMany2 = fmt.Sprintf(noteUntimedMany, 2)

func slicesSortBackups(b []Backup) {
	slices.SortStableFunc(b, func(x, y Backup) int { return y.Time.Compare(x.Time) })
}

// What can wait comes last. First the apps that are down and matter, then
// the apps that work and miss a node, and only then a test app: down or not,
// it does not go before the last node of a database that matters.
func TestRecoverWhatCanWait(t *testing.T) {
	s := newSite().withBackupServer()
	s.move("staging-01", "pve1", "local-lvm")
	s.move("wiki-01", "pve1", "local-lvm")
	f := s.facts()
	s.backup(&f, "staging-01", "pbs", "pve2", 10)
	out := s.recover(t, ScenarioHost, s.host("pve1"), f)
	same(t, "steps", steps(out), `1 check "Kijk of pve1 snel terug te krijgen is"
2 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore 10h@pbs 7m measured} 7m measured ! @backups
3 restore "Maak clusterforge weer volledig" [clusterforge] {cf-01 restore 10h@pbs ?} ? ! @backups
4 restore "Maak shared-db weer volledig" [shared-db] {db-01 restore 10h@pbs 21m measured} 21m measured ! @backups
5 restore "Maak shop weer volledig" [shop] {shop-01 restore 10h@pbs ?} ? ! @backups
6 restore "Zet staging terug uit de back-up" [staging] {staging-01 restore 10h@pbs ?} ? ! @backups`)
	same(t, "apps", recovered(out), `wiki back=2@7m whole=- rto=met loss=backup:10h rpo=met
staging back=6@28m+ whole=- rto=unknown loss=backup:10h rpo=met
clusterforge back=- whole=3@7m+ rto= loss=none rpo=met
shared-db back=- whole=4@28m+ rto= loss=none rpo=met
shop back=- whole=5@28m+ rto= loss=none rpo=met`)

	// An app that can wait and that another app does not work without, does
	// not wait: it comes right before that app.
	s.dep("wiki/wiki", "staging/app", deps.Hard)
	out = s.recover(t, ScenarioHost, s.host("pve1"), f)
	got := strings.Split(steps(out), "\n")
	same(t, "needed", strings.Join(got[1:3], "\n"), `2 restore "Zet staging terug uit de back-up" [staging] {staging-01 restore 10h@pbs ?} ? ! @backups
3 restore "Zet wiki terug uit de back-up" [wiki] {wiki-01 restore 10h@pbs 7m measured} 7m measured ! @backups`)

	// A node that can wait and only misses a part comes after everything
	// else, also after the apps that are down and can wait.
	s = newSite().withBackupServer()
	s.guest(142, "staging-02", "staging", "pve1", "local-lvm", "")
	s.move("printer", "pve1", "local-lvm")
	f = s.facts()
	s.backup(&f, "staging-02", "pbs", "pve2", 10)
	s.backup(&f, "printer", "pbs", "pve2", 10)
	out = s.recover(t, ScenarioHost, s.host("pve1"), f)
	got = strings.Split(steps(out), "\n")
	same(t, "last", strings.Join(got[len(got)-2:], "\n"), `5 restore "Zet printer terug uit de back-up" [printer] {printer restore 10h@pbs ?} ? ! @backups
6 restore "Maak staging weer volledig" [staging] {staging-02 restore 10h@pbs ?} ? ! @backups`)
}
