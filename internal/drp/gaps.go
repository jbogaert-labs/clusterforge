package drp

import (
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// The gaps of the plan: what stands between an app and its recovery before
// anything goes wrong. A scenario says what a disaster does; a gap says what
// to fix today so that the disaster costs less.
//
// There are four kinds. The backups do not meet the RPO, nobody proved that
// a backup can be put back, there is no copy off-site, or too much stands on
// one host. Everything is worked out from what the plan already reads:
// nothing is tested, restored or changed to find a gap.

// Kinds of gaps.
const (
	// GapRPO: the backups do not meet how much data the app may lose.
	GapRPO = "rpo"
	// GapTest: no restore of a backup passed, or not recently.
	GapTest = "test"
	// GapOffsite: no copy that survives what takes the site.
	GapOffsite = "offsite"
	// GapHost: one Proxmox host takes too much along.
	GapHost = "host"
)

// What exactly is missing.
const (
	// GapNoBackup: a node has no backup at all. Its restore test and its
	// copy off-site are then missing too, and are listed with it: a first
	// backup closes neither.
	GapNoBackup = "no_backup"
	// GapBackupOld: the newest backup of a node is older than the app may
	// lose.
	GapBackupOld = "backup_old"
	// GapBackupRhythm: the backups of a node usually follow each other
	// slower than the app may lose, so the target is missed before every
	// next backup.
	GapBackupRhythm = "backup_rhythm"

	// GapTestNever: no restore of the node ever passed.
	GapTestNever = "test_never"
	// GapTestFailed: the last restore of the node failed.
	GapTestFailed = "test_failed"
	// GapTestOld: the last restore that passed is too long ago.
	GapTestOld = "test_old"

	// GapCopyNone: a node has no backup off-site.
	GapCopyNone = "copy_none"
	// GapCopyOld: the newest backup off-site is older than the app may
	// lose.
	GapCopyOld = "copy_old"
	// GapCopyDeletable: a server here can delete every backup of the node.
	GapCopyDeletable = "copy_deletable"

	// GapHostNodes: the app is down when one host fails, although it has
	// more than one node.
	GapHostNodes = "host_nodes"
	// GapHostBackups: every backup of a node stands on the host the node
	// runs on.
	GapHostBackups = "host_backups"
	// GapHostBackupServer: the app fails together with the backup server,
	// and every backup that is left stands on a storage of a backup server.
	GapHostBackupServer = "host_backup_server"
	// GapHostOwnBackup: every backup of the backup server stands on a
	// storage of a backup server, which may be itself.
	GapHostOwnBackup = "host_own_backup"
)

// TestMaxAgeDays is after how many days a restore that passed no longer
// proves that the backups of a node can be put back.
const TestMaxAgeDays = 90

// rhythmBackups is how many of the newest backups of a node say what its
// usual rhythm is.
const rhythmBackups = 9

// storagePBS is how Proxmox names a storage on a Proxmox Backup Server.
const storagePBS = "pbs"

const (
	noteGapsUnread  = "Van een deel van de nodes waren de back-ups niet te lezen: over hun back-ups zegt deze lijst niets."
	noteGapsNoWorld = "De infrastructuur was niet te lezen: of er te veel op één host staat, valt nu niet te zeggen."
)

// Gap is one thing that is missing for an app.
type Gap struct {
	// Kind is rpo, test, offsite or host, and Code what exactly is missing.
	Kind string `json:"kind"`
	Code string `json:"code"`
	// Nodes are the nodes of the app it holds for.
	Nodes []string `json:"nodes"`
	// Hosts are the Proxmox hosts it is about; empty for a gap that is not
	// about a host.
	Hosts []string `json:"hosts"`
	// Hours is the number the gap is about: the age of the oldest backup
	// or restore that is meant, or the longest usual time between two
	// backups. Zero for a gap without a number.
	Hours float64 `json:"hours"`
}

// AppGaps is an app with what is missing for it.
type AppGaps struct {
	Key         string    `json:"key"`
	Kind        string    `json:"kind"`
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Environment string    `json:"environment"`
	System      string    `json:"system"`
	Tier        string    `json:"tier"`
	RTOMinutes  int       `json:"rto_minutes"`
	RPOHours    int       `json:"rpo_hours"`
	// LeftOut says that an administrator left the app out of the copy
	// off-site: a copy that is missing is then no gap.
	LeftOut bool `json:"left_out"`
	// Gaps is empty for an app nothing is missing for.
	Gaps []Gap `json:"gaps"`
}

// GapsView is what the page of the gaps shows.
type GapsView struct {
	// Apps are the apps of the plan that have nodes, the most important
	// first.
	Apps []AppGaps `json:"apps"`
	// WithGaps counts the apps something is missing for; RPO, Test, Offsite
	// and Host count them per kind.
	WithGaps int `json:"with_gaps"`
	RPO      int `json:"rpo"`
	Test     int `json:"test"`
	Offsite  int `json:"offsite"`
	Host     int `json:"host"`
	// TestDays is after how many days a restore that passed counts as too
	// long ago.
	TestDays int `json:"test_days"`
	// StoragesMarked says whether a storage was said to be off-site or out
	// of reach. Without one every app with a target for its data misses
	// its copy off-site, and the page points to where to say it.
	StoragesMarked bool `json:"storages_marked"`
	// Notes say what the list could not look at.
	Notes []string `json:"notes"`
}

// usual is the usual time between two backups of a node: the middle one of
// the times between its newest backups, so that one extra backup by hand or
// one night that was missed does not count. Zero when there are too few
// backups to speak of a rhythm.
func usual(times []time.Time) time.Duration {
	if len(times) < 3 {
		return 0
	}
	between := make([]time.Duration, 0, len(times)-1)
	for i := 1; i < len(times); i++ {
		between = append(between, times[i-1].Sub(times[i]).Abs())
	}
	slices.Sort(between)
	return between[len(between)/2]
}

// gapList collects the gaps of one app: every code once, with the nodes and
// hosts it holds for and the worst number.
type gapList struct {
	gaps []Gap
}

func (l *gapList) add(kind, code, node, host string, hours float64) {
	i := slices.IndexFunc(l.gaps, func(g Gap) bool { return g.Code == code })
	if i < 0 {
		l.gaps = append(l.gaps, Gap{Kind: kind, Code: code, Nodes: []string{}, Hosts: []string{}})
		i = len(l.gaps) - 1
	}
	g := &l.gaps[i]
	if node != "" && !slices.Contains(g.Nodes, node) {
		g.Nodes = append(g.Nodes, node)
	}
	if host != "" && !slices.Contains(g.Hosts, host) {
		g.Hosts = append(g.Hosts, host)
	}
	g.Hours = max(g.Hours, hours)
}

// gapOrder is the order the page lists the gaps of an app in.
var gapOrder = []string{GapNoBackup, GapBackupRhythm, GapBackupOld, GapTestFailed, GapTestNever, GapTestOld,
	GapCopyNone, GapCopyOld, GapCopyDeletable, GapHostNodes, GapHostBackups, GapHostBackupServer, GapHostOwnBackup}

// FindGaps works out what is missing for every app of the plan. It is a
// calculation on what the plan read: the apps with their targets, the
// backups and the restores that were tested in f, and the infrastructure in
// w, which may be nil.
func FindGaps(apps []App, w *risk.WhatIfWorld, f Facts, now time.Time) GapsView {
	v := GapsView{Apps: []AppGaps{}, TestDays: TestMaxAgeDays, Notes: []string{}}
	lists := map[string]*gapList{}
	unread, stale := false, false
	for _, a := range apps {
		if len(a.Nodes) == 0 {
			continue
		}
		l := &gapList{}
		lists[a.Key] = l
		for _, n := range a.Nodes {
			nf := f.Nodes[n.ID]
			if f.Unread || nf.Unread {
				// Whether the node has a backup, the plan cannot say.
				unread = true
				continue
			}
			stale = stale || nf.Stale
			backupGaps(l, a, n, nf, w, !f.LeftOut[a.Key], now)
		}
	}
	v.StoragesMarked = f.Marked
	for _, nf := range f.Nodes {
		v.StoragesMarked = v.StoragesMarked || slices.ContainsFunc(nf.Backups, func(b Backup) bool { return b.Offsite || b.Immutable })
	}
	if w == nil {
		v.Notes = append(v.Notes, noteGapsNoWorld)
	} else {
		hostGaps(lists, apps, w, f, now)
	}
	switch {
	case f.Unread:
		v.Notes = append(v.Notes, noteUnread)
	case unread:
		v.Notes = append(v.Notes, noteGapsUnread)
	}
	if stale {
		v.Notes = append(v.Notes, noteStale)
	}

	for _, a := range apps {
		l := lists[a.Key]
		if l == nil {
			continue
		}
		slices.SortStableFunc(l.gaps, func(x, y Gap) int { return slices.Index(gapOrder, x.Code) - slices.Index(gapOrder, y.Code) })
		ag := AppGaps{Key: a.Key, Kind: a.Kind, ID: a.ID, Name: a.Name, Slug: a.Slug, Environment: a.Environment, System: a.System,
			Tier: a.Tier, RTOMinutes: a.RTOMinutes, RPOHours: a.RPOHours, LeftOut: f.LeftOut[a.Key], Gaps: l.gaps}
		if ag.Gaps == nil {
			ag.Gaps = []Gap{}
		}
		v.Apps = append(v.Apps, ag)
		if len(ag.Gaps) > 0 {
			v.WithGaps++
		}
		for kind, count := range map[string]*int{GapRPO: &v.RPO, GapTest: &v.Test, GapOffsite: &v.Offsite, GapHost: &v.Host} {
			if slices.ContainsFunc(ag.Gaps, func(g Gap) bool { return g.Kind == kind }) {
				*count++
			}
		}
	}
	return v
}

// backupGaps adds what the backups and the restore tests of one node leave
// open. goes says whether the app goes along to the copy off-site: for one
// that was left out, a copy that is missing is what was chosen.
func backupGaps(l *gapList, a App, n AppNode, nf NodeFacts, w *risk.WhatIfWorld, goes bool, now time.Time) {
	rpo := float64(a.RPOHours)
	if len(nf.Backups) == 0 && rpo <= 0 {
		// Without a target for the data nothing asks for a backup, and
		// without a backup there is nothing to test or to copy.
		return
	}
	age := func(t time.Time) float64 { return max(now.Sub(t).Hours(), 0) }
	var newest, offsite *Backup
	immutable := false
	for i := range nf.Backups {
		b := &nf.Backups[i]
		if newest == nil || b.Time.After(newest.Time) {
			newest = b
		}
		if b.Offsite && (offsite == nil || b.Time.After(offsite.Time)) {
			offsite = b
		}
		immutable = immutable || b.Immutable
	}
	if rpo > 0 {
		// A rhythm that is too slow is the cause; a backup that is too old
		// with a rhythm that fits is a backup that is late.
		if newest == nil {
			l.add(GapRPO, GapNoBackup, n.Hostname, "", 0)
		} else if u := usual(nf.Times).Hours(); u > rpo {
			l.add(GapRPO, GapBackupRhythm, n.Hostname, "", u)
		} else if h := age(newest.Time); h > rpo {
			l.add(GapRPO, GapBackupOld, n.Hostname, "", h)
		}
	}

	// A backup that was made today still has to prove that it can be put
	// back, and so does a node that has none yet.
	switch {
	case nf.Failed != nil && (nf.Tested == nil || nf.Failed.After(*nf.Tested)):
		l.add(GapTest, GapTestFailed, n.Hostname, "", 0)
	case nf.Tested == nil:
		l.add(GapTest, GapTestNever, n.Hostname, "", 0)
	case now.Sub(*nf.Tested) > TestMaxAgeDays*24*time.Hour:
		l.add(GapTest, GapTestOld, n.Hostname, "", age(*nf.Tested))
	}

	if rpo > 0 && goes {
		switch {
		case offsite == nil:
			l.add(GapOffsite, GapCopyNone, n.Hostname, "", 0)
		default:
			if h := age(offsite.Time); h > rpo {
				l.add(GapOffsite, GapCopyOld, n.Hostname, "", h)
			}
			if !immutable {
				l.add(GapOffsite, GapCopyDeletable, n.Hostname, "", 0)
			}
		}
	}

	// The backup of the backup server on a storage of a backup server: when
	// that is itself, there is nothing to put it back from.
	if a.System == SystemBackup && w != nil && len(nf.Backups) > 0 && !slices.ContainsFunc(nf.Backups, func(b Backup) bool { return !onBackupServer(w, b) }) {
		l.add(GapHost, GapHostOwnBackup, n.Hostname, "", 0)
	}
}

// onBackupServer says whether a backup stands on a storage of a Proxmox
// Backup Server on this site.
func onBackupServer(w *risk.WhatIfWorld, b Backup) bool {
	return !b.Offsite && slices.ContainsFunc(w.Topo.Storages, func(st topo.Storage) bool {
		return st.Conn == b.Conn && st.Name == b.Storage && st.Type == storagePBS
	})
}

// hostGaps adds what one Proxmox host takes along. It works the scenario of
// every host out, so the list says what the scenarios say.
func hostGaps(lists map[string]*gapList, apps []App, w *risk.WhatIfWorld, f Facts, now time.Time) {
	byKey := map[string]App{}
	appOf := map[uuid.UUID]string{}
	for _, a := range apps {
		byKey[a.Key] = a
		for _, n := range a.Nodes {
			appOf[n.ID] = a.Key
		}
	}
	for _, t := range targetsOf(apps, w, ScenarioHost) {
		out, err := Predict(apps, w, ScenarioHost, t.Key)
		if err != nil {
			continue
		}
		Recover(apps, w, &out, f, nil, now)
		// The backup server fails too, and nothing restarts it by itself.
		server := false
		for _, o := range out.Apps {
			if o.State == StateDown && o.Returns == "" {
				server = server || o.System == SystemBackup
				// Down although it has more than one node: its nodes stand
				// together on this host, or too many of them do.
				if l := lists[o.Key]; l != nil && len(byKey[o.Key].Nodes) > 1 {
					for _, n := range o.NodesDown {
						l.add(GapHost, GapHostNodes, n.Hostname, t.Name, 0)
					}
					if len(o.NodesDown) == 0 {
						l.add(GapHost, GapHostNodes, "", t.Name, 0)
					}
				}
			}
		}
		r := &recoverer{out: &out, w: w}
		for _, st := range out.Recovery.Steps {
			for _, ns := range st.Nodes {
				l := lists[appOf[ns.ID]]
				if l == nil {
					continue
				}
				switch {
				case ns.How == HowRebuild && ns.NoBackup == NoBackupGone:
					l.add(GapHost, GapHostBackups, ns.Hostname, t.Name, 0)
				case ns.How == HowRestore && ns.BackupAt != nil && server && byKey[appOf[ns.ID]].System != SystemBackup:
					// Every backup this host leaves stands on a storage of a
					// backup server, and the backup server is gone with the
					// host.
					left := 0
					other := false
					for _, b := range f.Nodes[ns.ID].Backups {
						if r.gone(b) {
							continue
						}
						left++
						other = other || !onBackupServer(w, b)
					}
					if left > 0 && !other {
						l.add(GapHost, GapHostBackupServer, ns.Hostname, t.Name, 0)
					}
				}
			}
		}
	}
}
