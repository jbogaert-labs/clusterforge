package drp

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// The recovery of a scenario: what to do in which order, how long that
// takes and how much data is gone afterwards.
//
// The steps follow from the outcome of the scenario. A node that is broken
// comes back from its backup; what Proxmox HA restarts and what only waits
// for another app needs no restore. The order follows the dependencies: what
// another app does not work without comes before it. The durations are
// measured where a backup check timed the restore of a node, an assumption
// for what happens outside ClusterForge, and unknown otherwise: the plan
// does not invent a number.

// Kinds of steps.
const (
	// StepManual: someone does it by hand.
	StepManual = "manual"
	// StepWait: it happens by itself; there is only something to wait for.
	StepWait = "wait"
	// StepRestore: backups are put back.
	StepRestore = "restore"
	// StepCheck: someone looks whether it works. It takes no time in the
	// plan.
	StepCheck = "check"
)

// Where the duration of a step comes from.
const (
	// BasisMeasured: a backup check timed the restore of the node.
	BasisMeasured = "measured"
	// BasisAssumed: an assumption of the plan.
	BasisAssumed = "assumed"
)

// How a node comes back.
const (
	// HowRestore: its backup is put back.
	HowRestore = "restore"
	// HowMove: its disks stand on shared storage, so the guest starts on
	// another host as it was.
	HowMove = "move"
	// HowRebuild: there is no backup to put back.
	HowRebuild = "rebuild"
	// HowHA: Proxmox HA starts it on another host.
	HowHA = "ha"
	// HowStart: it does not start at boot, so someone starts it.
	HowStart = "start"
)

// Why there is no backup to put back.
const (
	// NoBackupNone: ClusterForge knows no backup of the node.
	NoBackupNone = "none"
	// NoBackupGone: every backup stood on what fails in the scenario.
	NoBackupGone = "gone"
	// NoBackupHere: every backup stood on this site, and the scenario takes
	// the site.
	NoBackupHere = "here"
	// NoBackupExposed: a server on this site can delete every backup, so
	// after ransomware the plan cannot say whether one is left.
	NoBackupExposed = "exposed"
	// NoBackupUnread: the backups could not be read.
	NoBackupUnread = "unread"
)

// Pages of ClusterForge a step points to.
const (
	PageBackups      = "backups"
	PageConfigBackup = "config-backup"
)

// Whether a target is met.
const (
	VerdictMet     = "met"
	VerdictMissed  = "missed"
	VerdictUnknown = "unknown"
)

// What data is lost.
const (
	// LossNone: nothing is put back from a backup.
	LossNone = "none"
	// LossBackup: what changed since the backup that is put back.
	LossBackup = "backup"
	// LossUnknown: the plan cannot say which backup is put back.
	LossUnknown = "unknown"
	// LossAll: there is no backup at all.
	LossAll = "all"
)

// The sentences of the steps.
const (
	stepLook        = "Kijk of %s snel terug te krijgen is"
	stepLookHost    = "Start de host weer en zijn de schijven heel, dan komt alles terug zoals het was, zonder dataverlies. Ga anders door met de stappen hieronder."
	stepLookStorage = "Komt de opslag heel terug, dan is er geen dataverlies. Ga anders door met de stappen hieronder."
	stepHA          = "Wacht tot Proxmox HA klaar is"
	stepHAHow       = "HA start deze gasten zelf op een andere host."
	stepRepair      = "Herstel of vervang %s"
	stepRepairAlone = "Er is geen andere host in dit Proxmox-cluster om de gasten op te starten: eerst moet de host terug."
	stepRestore     = "Zet %s terug uit de back-up"
	stepOtherHost   = "Op een andere host: %s is stuk."
	stepOtherStore  = "Op andere opslag: %s is stuk."
	stepWhole       = "Maak %s weer volledig"
	stepWholeHow    = "De app werkt intussen door op haar andere nodes: vervang wat stuk is, of zet de back-up terug."
	stepMove        = "Start %s op een host die werkt"
	stepMoveHow     = "De schijven staan op gedeelde opslag: verplaats de gast naar een host die werkt en start hem. Er gaat geen data verloren."
	stepRebuild     = "Bouw %s opnieuw op"
	stepRebuildHow  = "Er is geen back-up om terug te zetten."
	stepFollow      = "Controleer wat vanzelf terugkomt"
	stepFollowHow   = "Van deze apps is zelf niets stuk: ze werken weer zodra terug is wat ze nodig hebben."

	stepStop    = "Leg %s stil"
	stepStopHow = "Zo loopt de schade niet verder en blijft bewaard wat er nog staat."
	stepData    = "Zet de data van %s terug"
	stepDataHow = "Uit een dump van de database als de app die maakt, en anders uit de back-ups van haar nodes: zet ze allemaal terug naar hetzelfde moment. Is de schade ouder dan de nieuwste back-up, neem dan een oudere."

	stepNetwork     = "Herstel het netwerk"
	stepNetworkHow  = "De switch, de bekabeling of de stroom van de netwerkkast. De apps draaien door en zijn terug zodra het netwerk er weer is."
	stepApps        = "Controleer de apps in deze volgorde"
	stepAppsNetwork = "Wat andere apps nodig hebben, staat eerst. Kijk bij een cluster of zijn nodes elkaar weer zien."
	stepAppsPower   = "Wat andere apps nodig hebben, staat eerst. Een database kan na een harde stop eerst moeten herstellen."
	stepFirewallHow = "Of installeer de firewall opnieuw en zet zijn config.xml terug uit de config-back-up."
	stepBridge      = "Herstel bridge %s op %s"
	stepBridgeHow   = "De netwerkinstellingen van de host staan in de config-back-up. De gasten draaien door en zijn terug zodra de bridge er weer is."

	stepPower    = "Wacht tot de stroom terug is"
	stepPowerHow = "Hoe lang de panne duurt, weet het plan niet: die tijd komt bovenop de tijden hieronder."
	stepBoot     = "Start de hosts en de opslag"
	stepBootHow  = "Proxmox start daarna elke gast die bij het opstarten mee start."
	stepByHand   = "Start met de hand wat niet mee start"
	stepByHandOK = "Bij deze gasten staat starten bij het opstarten uit."

	stepIsolate      = "Koppel alles los van het netwerk en van internet"
	stepIsolateHow   = "Zet niets uit wat je nog wilt onderzoeken, en laat geen back-up meer over een oudere heen lopen."
	stepWhen         = "Zoek uit wanneer de besmetting begon"
	stepWhenHow      = "Alleen een back-up van vóór dat moment is bruikbaar."
	stepReinstall    = "Installeer de hosts opnieuw"
	stepReinstallHow = "Vertrouw geen server die aanstond, ook ClusterForge en de back-upserver niet."
	stepClean        = "Zet %s terug uit een back-up van vóór de besmetting"
	stepSecrets      = "Vervang elk wachtwoord, elke sleutel en elk token"
	stepSecretsHow   = "Ook die van de back-ups en van ClusterForge zelf."

	stepHardware    = "Zorg voor nieuwe hardware"
	stepHardwareHow = "Hosts, opslag en netwerk. De duur is een aanname: zet er je eigen levertijd voor in de plaats."
	stepInstall     = "Installeer Proxmox en sluit de opslag aan"
	stepOffsite     = "Koppel de kopie buitenshuis van de back-ups"
	stepOffsiteHow  = "De back-ups buitenshuis staan op %s: maak die opslag bereikbaar voor de nieuwe hosts."
	stepFromOffsite = "Zet %s terug uit de kopie buitenshuis"

	stepSelfHow     = "Of installeer ClusterForge opnieuw en zet de laatste dump van zijn database terug, met de hoofdsleutel erbij."
	stepSelfInstall = "Installeer ClusterForge opnieuw en zet de laatste dump van zijn database terug"
	stepSelfKey     = "De dump en de hoofdsleutel moeten buiten ClusterForge bewaard zijn: zonder de hoofdsleutel zijn de bewaarde geheimen niet te lezen."

	noteOneByOne     = "De tijden tellen de stappen na elkaar op: één persoon, één stap tegelijk."
	noteRoom         = "Het plan rekent erop dat er elders plaats is om terug te zetten."
	noteAfterHost    = "Daarna: herstel of vervang de host en verdeel de gasten opnieuw."
	noteAfterStorage = "Daarna: herstel of vervang de opslag en zet de schijven terug waar ze hoorden."
	noteNoOffsite    = "Het plan kent geen enkele back-up buitenshuis en rekent erop dat elke back-up mee weg is. Staat er een kopie elders, geef dan op het tabblad Buitenshuis aan welke opslag dat is."
	noteNoImmutable  = "Van geen enkele back-up weet het plan dat een server hier ze niet kan wissen: wat er na ransomware overblijft, valt niet te zeggen. Geef op het tabblad Buitenshuis aan welke opslag van hieruit niet te wissen is."
	noteInfection    = "Het dataverlies rekent met de nieuwste back-up die overblijft. Begon de besmetting eerder, dan gaat een oudere terug en is er meer weg."
	noteOffsiteSlow  = "Terugzetten van buitenshuis duurt langer dan hier gemeten is: de kopie moet eerst over de lijn."
	noteUnread       = "De back-ups waren niet te lezen: het plan weet niet wat er terug te zetten valt."
	noteStale        = "De laatste lezing van de back-ups mislukte: het plan rekent met wat het daarvoor las."
	noteOutside      = "Wat buiten het plan draait, staat niet in deze stappen."
	noteBackupServer = "De back-upserver valt zelf uit: staan de back-ups op hem, dan valt er niets terug te zetten tot hij terug is. Zijn eigen back-up hoort dus ergens anders te staan."
	noteUntimedOne   = "Van 1 node is de hersteltijd nooit gemeten: een back-upcontrole meet hem, en bij een container een terugzettest in Proxmox."
	noteUntimedMany  = "Van %d nodes is de hersteltijd nooit gemeten: een back-upcontrole meet hem, en bij een container een terugzettest in Proxmox."
)

// Backup is the newest backup of a node in one place.
type Backup struct {
	Conn    uuid.UUID
	Storage string
	// Host is the Proxmox host the backup was read on. For a storage that
	// is not shared that is where it stands.
	Host string
	Time time.Time
	Size int64
	// Verify is the verification of Proxmox Backup Server: "", ok or
	// failed.
	Verify string
	// Offsite says that an administrator marked the storage as standing
	// somewhere else, Immutable that no server on this site can delete or
	// overwrite what is on it.
	Offsite   bool
	Immutable bool
	// Server says that the backup stands on a Proxmox Backup Server. Only
	// such a backup can a backup server elsewhere fetch.
	Server bool
	// Encrypted says whether the backup was encrypted before it left the
	// Proxmox host. Nil while Proxmox was not asked yet: a backup that was
	// read before ClusterForge kept this.
	Encrypted *bool
}

// Timing is a restore of a backup of the node that passed and was timed: a
// backup check that put the node back in the sandbox, or a restore test
// from the Proxmox page.
type Timing struct {
	At time.Time
	// Seconds is the restore and the boot together.
	Seconds float64
	// Storage is the storage the backup was read from; empty when the run
	// did not say.
	Storage string
}

// NodeFacts is what the plan knows about getting a node back.
type NodeFacts struct {
	// Backups holds the newest backup per place, the newest first.
	Backups []Backup
	// Check is the last restore of the node that passed and was timed.
	Check *Timing
	// Times are when the newest backups of the node were made, the newest
	// first and each moment once, wherever the backup stands. They say what
	// the usual rhythm of its backups is.
	Times []time.Time
	// Tested is when a restore of the node last passed: a backup check of
	// the node, a DR rehearsal that put it back, or a restore test of one
	// of its backups from the Proxmox page. Failed is when one last failed.
	Tested *time.Time
	Failed *time.Time
	// Unread says that the backups of its Proxmox connection could not be
	// read, so no backup here does not mean there is none.
	Unread bool
	// Stale says that the last read of those backups failed: Backups is
	// what was read before that.
	Stale bool
}

// Facts is what the plan knows about backups and restores.
type Facts struct {
	Nodes map[uuid.UUID]NodeFacts
	// Marked says that a storage was said to be off-site or out of reach,
	// whether or not it holds a backup of a node of the plan.
	Marked bool
	// LeftOut holds the keys of the apps an administrator left out of the
	// copy off-site: nothing asks a copy of those.
	LeftOut map[string]bool
	// Unread says that nothing could be read.
	Unread bool
}

// NodeStep is a node in a step.
type NodeStep struct {
	ID       uuid.UUID `json:"id"`
	Hostname string    `json:"hostname"`
	// How is restore, move, rebuild, ha or start.
	How string `json:"how"`
	// Host is where Proxmox HA starts the node (how ha).
	Host string `json:"host"`
	// BackupAt, Storage, SizeBytes and Verify describe the backup that is
	// put back, and Offsite says that it stands off-site; BackupAt is nil
	// without one, and NoBackup says why.
	BackupAt  *time.Time `json:"backup_at"`
	Storage   string     `json:"storage"`
	SizeBytes int64      `json:"size_bytes"`
	Verify    string     `json:"verify"`
	Offsite   bool       `json:"offsite"`
	NoBackup  string     `json:"no_backup"`
	// Minutes is how long it takes; Unknown says that nobody measured it.
	// Basis is measured or assumed, and CheckedAt when it was measured.
	// AtLeast says that what was measured is a minimum: the restore that
	// was timed read the backup here and this one comes from off-site, or
	// the plan cannot say which backup goes back.
	Minutes   int        `json:"minutes"`
	Unknown   bool       `json:"unknown"`
	AtLeast   bool       `json:"at_least"`
	Basis     string     `json:"basis"`
	CheckedAt *time.Time `json:"checked_at"`
}

// Step is one step of the recovery.
type Step struct {
	Nr   int    `json:"nr"`
	Kind string `json:"kind"`
	// Title says what to do, Detail how or why.
	Title  string `json:"title"`
	Detail string `json:"detail"`
	// Apps are the apps the step brings back or looks at, in order.
	Apps []Ref `json:"apps"`
	// Nodes are the nodes the step is about.
	Nodes []NodeStep `json:"nodes"`
	// Minutes is how long the step takes as far as that is known; Unknown
	// says that it is a minimum: a part of it has no duration, or the restore
	// that was timed is not the one the step does. Basis is measured or
	// assumed.
	Minutes int    `json:"minutes"`
	Unknown bool   `json:"unknown"`
	Basis   string `json:"basis"`
	// Assumption is the key of the assumption the duration of the step is;
	// empty for a step that was measured or has no duration of its own.
	Assumption string `json:"assumption"`
	// Changes says that the step changes something.
	Changes bool `json:"changes"`
	// Page is the page of ClusterForge that helps with the step.
	Page string `json:"page"`
	// After is the time from the start until the step is done; Open says
	// that this or an earlier step has no duration, so After is a minimum.
	After int  `json:"after"`
	Open  bool `json:"open"`
}

// Recovery is the recovery of a scenario.
type Recovery struct {
	Steps []Step `json:"steps"`
	// Minutes is what all steps take after each other; Open says that a
	// step has no duration, so it is a minimum.
	Minutes int  `json:"minutes"`
	Open    bool `json:"open"`
	// Assumptions are the keys of the assumptions the steps lean on, in the
	// order of the table of assumptions.
	Assumptions []string `json:"assumptions"`
	Notes       []string `json:"notes"`
}

// Moment is a point in the recovery.
type Moment struct {
	// Step is the number of the step it is reached with.
	Step    int  `json:"step"`
	Minutes int  `json:"minutes"`
	Open    bool `json:"open"`
}

// AppRecovery is what the recovery means for an app that does not keep
// working.
type AppRecovery struct {
	// Back is when an app that is down works again, with limitations or
	// not. Nil for an app that was not down, and when no step brings it
	// back.
	Back *Moment `json:"back"`
	// Whole is when nothing of the app is broken or waiting any more; nil
	// when that is the moment of Back.
	Whole *Moment `json:"whole"`
	// RTO says whether Back is within the target: met, missed or unknown.
	// Empty for an app that was not down or has no target.
	RTO string `json:"rto"`
	// Loss says what data is gone: none, backup (LossHours is the age of
	// the backup that is put back), unknown or all.
	Loss      string  `json:"loss"`
	LossHours float64 `json:"loss_hours"`
	// RPO says whether that is within the target; empty without a target.
	RPO string `json:"rpo"`
}

// appWork is what has to be done to the nodes of an app.
type appWork struct {
	nodes []NodeStep
	// intact counts the nodes that keep their data: still running,
	// restarted by Proxmox HA or started on another host.
	intact int
}

type recoverer struct {
	apps   map[string]App
	state  map[string]AppOutcome
	out    *Outcome
	w      *risk.WhatIfWorld
	f      Facts
	as     Assumptions
	now    time.Time
	guests map[uuid.UUID]topo.Guest

	steps []Step
	work  map[string]*appWork
	// back is the step with which an app that is down works again, whole
	// the step with which it has every node back.
	back, whole map[string]int
	// last is the last step that brings something back that was down.
	last int
	// checked: a step already lists every app to look at.
	checked bool
	// stale: a step leans on backups that were read before the last read,
	// which failed.
	stale bool
	notes []string

	restoreTitle, restoreDetail, restorePage string
}

// Recover adds the recovery to a scenario that was worked out: the steps in
// out.Recovery and what they mean for each app in its Recovery. as holds the
// durations an administrator chose for work nobody can time; nil counts with
// what the plan proposes.
func Recover(apps []App, w *risk.WhatIfWorld, out *Outcome, f Facts, as Assumptions, now time.Time) {
	r := &recoverer{apps: map[string]App{}, state: map[string]AppOutcome{}, out: out, w: w, f: f, as: as, now: now,
		guests: map[uuid.UUID]topo.Guest{}, work: map[string]*appWork{}, back: map[string]int{}, whole: map[string]int{},
		notes: []string{}, restoreTitle: stepRestore, restorePage: PageBackups}
	for _, a := range apps {
		r.apps[a.Key] = a
	}
	for _, o := range out.Apps {
		r.state[o.Key] = o
	}
	if w != nil {
		for _, g := range w.Topo.Guests {
			if g.NodeID != nil {
				r.guests[*g.NodeID] = g
			}
		}
	}
	t := out.Target
	switch {
	case out.Scenario == ScenarioPower:
		r.power()
	case out.Scenario == ScenarioRansomware:
		r.ransomware()
	case out.Scenario == ScenarioSite:
		r.site()
	case out.Scenario == ScenarioSelf:
		r.self()
	case t == nil:
	case out.Scenario == ScenarioDatabase:
		r.database()
	case t.Kind == TargetNetwork:
		r.outage(r.add(Step{Kind: StepManual, Title: stepNetwork, Detail: stepNetworkHow, Assumption: AssumeNetwork, Changes: true}), stepAppsNetwork)
	case t.Kind == TargetBridge:
		r.outage(r.add(Step{Kind: StepManual, Title: fmt.Sprintf(stepBridge, t.Name, t.Host), Detail: stepBridgeHow, Assumption: AssumeBridge, Changes: true, Page: PageConfigBackup}), stepAppsNetwork)
	case t.Kind == TargetFirewall:
		r.restoreDetail, r.restorePage = stepFirewallHow, PageConfigBackup
		r.broken()
	default:
		r.parts()
	}
	r.followers()
	r.finish()
}

// add appends a step and gives its number. A step that names an assumption
// takes its duration from it.
func (r *recoverer) add(s Step) int {
	if s.Assumption != "" {
		s.Minutes, s.Basis = r.as.minutes(s.Assumption), BasisAssumed
	}
	s.Nr = len(r.steps) + 1
	if s.Apps == nil {
		s.Apps = []Ref{}
	}
	if s.Nodes == nil {
		s.Nodes = []NodeStep{}
	}
	r.steps = append(r.steps, s)
	return s.Nr
}

func (r *recoverer) refs(keys []string) []Ref {
	out := make([]Ref, 0, len(keys))
	for _, k := range keys {
		out = append(out, Ref{Key: k, Name: r.apps[k].Name})
	}
	return out
}

// infraRank puts what the restores lean on first: the storage, the backup
// server and the firewall.
func infraRank(system string) int {
	switch system {
	case SystemStorage:
		return 0
	case SystemBackup:
		return 1
	case SystemFirewall:
		return 2
	}
	return 3
}

// order puts apps in the order of recovery. The infrastructure the restores
// lean on goes first, then the most important app and the shortest target;
// what an app does not work without comes right before it, however little it
// matters by itself. A loop in the dependencies is cut where it comes back
// to the app the order started from, so the most important app of the loop
// gets what it needs first.
func (r *recoverer) order(keys []string) []string {
	in := map[string]bool{}
	for _, k := range keys {
		in[k] = true
	}
	target := func(minutes int) int {
		if minutes == 0 {
			return math.MaxInt
		}
		return minutes
	}
	first := func(a, b string) int {
		x, y := r.apps[a], r.apps[b]
		return cmp.Or(cmp.Compare(infraRank(x.System), infraRank(y.System)), cmp.Compare(rank(x.Tier), rank(y.Tier)),
			cmp.Compare(target(x.RTOMinutes), target(y.RTOMinutes)), cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(a, b))
	}
	out := make([]string, 0, len(keys))
	seen := map[string]bool{}
	var place func(k string)
	place = func(k string) {
		if seen[k] {
			return
		}
		seen[k] = true
		var needs []string
		for _, n := range r.apps[k].Needs {
			if in[n.Key] {
				needs = append(needs, n.Key)
			}
		}
		slices.SortFunc(needs, first)
		for _, n := range needs {
			place(n)
		}
		out = append(out, k)
	}
	rest := slices.Clone(keys)
	slices.SortFunc(rest, first)
	for _, k := range rest {
		place(k)
	}
	return out
}

// sharedDisks says whether every disk of a guest stands on shared storage:
// its data survives the host.
func (r *recoverer) sharedDisks(g topo.Guest) bool {
	if r.w == nil || g.Config == nil || len(g.Config.Disks) == 0 {
		return false
	}
	for _, d := range g.Config.Disks {
		if d.Storage == "" || !r.w.Topo.Shared(g.Conn, d.Storage) {
			return false
		}
	}
	return true
}

// gone says whether a backup stood on what fails in the scenario. A storage
// the infrastructure does not know counts as local to the host the backup was
// read on: the plan rather calls a backup gone than promise one that went
// down with the host. Unless that storage was said to stand off-site: then it
// does not go down with a host here. A storage the infrastructure knows as a
// disk of the host that fails goes down with it, whatever was said about it.
func (r *recoverer) gone(b Backup) bool {
	t := r.out.Target
	if t == nil || r.w == nil {
		return false
	}
	shared := r.w.Topo.Shared(b.Conn, b.Storage)
	switch r.out.Scenario {
	case ScenarioStorage:
		return topo.StorageKey(b.Conn, b.Storage, b.Host, shared) == t.Key
	case ScenarioHost:
		if shared || topo.HostKey(b.Conn, b.Host) != t.Key {
			return false
		}
		return !b.Offsite || slices.ContainsFunc(r.w.Topo.Storages, func(st topo.Storage) bool {
			return st.Conn == b.Conn && st.Name == b.Storage && st.Host == b.Host
		})
	}
	return false
}

// lost says why a backup is not there to put back in the scenario; empty
// when it is. What takes the site leaves the backups that stand elsewhere.
// After ransomware only a backup that no server here could delete is there
// for sure, wherever it stands.
func (r *recoverer) lost(b Backup) string {
	switch {
	case r.out.Scenario == ScenarioSite && !b.Offsite:
		return NoBackupHere
	case r.out.Scenario == ScenarioRansomware && !b.Immutable:
		return NoBackupExposed
	case r.gone(b):
		return NoBackupGone
	}
	return ""
}

// nodeStep says how a node that is broken comes back.
func (r *recoverer) nodeStep(n AppNode) NodeStep {
	ns := NodeStep{ID: n.ID, Hostname: n.Hostname, How: HowRestore}
	if g, ok := r.guests[n.ID]; ok && r.out.Scenario == ScenarioHost && r.sharedDisks(g) {
		ns.How, ns.Minutes, ns.Basis = HowMove, r.as.minutes(AssumeMove), BasisAssumed
		return ns
	}
	nf := r.f.Nodes[n.ID]
	if nf.Check != nil {
		at := nf.Check.At
		ns.Minutes, ns.Basis, ns.CheckedAt = max(1, int(math.Ceil(nf.Check.Seconds/60))), BasisMeasured, &at
	} else {
		ns.Unknown = true
	}
	if r.f.Unread || nf.Unread {
		// The list may hold nothing to put back.
		ns.NoBackup, ns.AtLeast = NoBackupUnread, !ns.Unknown
		return ns
	}
	r.stale = r.stale || nf.Stale
	// The newest backup that is still there goes back. Of two that are
	// equally old the one here: it is the one the restore was timed with.
	var best *Backup
	ns.NoBackup = NoBackupNone
	for i := range nf.Backups {
		b := &nf.Backups[i]
		if why := r.lost(*b); why != "" {
			ns.NoBackup = why
			continue
		}
		if best == nil || b.Time.After(best.Time) || b.Time.Equal(best.Time) && best.Offsite && !b.Offsite {
			best = b
		}
	}
	switch {
	case best != nil:
		at := best.Time
		ns.BackupAt, ns.Storage, ns.SizeBytes, ns.Verify, ns.Offsite, ns.NoBackup = &at, best.Storage, best.Size, best.Verify, best.Offsite, ""
		// A copy elsewhere has to come over the line first: what a check
		// measured with a backup here is then a minimum.
		ns.AtLeast = best.Offsite && nf.Check != nil && nf.Check.Storage != best.Storage
	case ns.NoBackup == NoBackupExposed:
		// A backup may be left. The plan does not count on it, and does not
		// call the node lost either.
		ns.AtLeast = !ns.Unknown
	default:
		// Nothing to put back: how long building it again takes, nobody
		// knows.
		ns.How, ns.Minutes, ns.Unknown, ns.Basis, ns.CheckedAt = HowRebuild, 0, true, "", nil
	}
	return ns
}

// all says that every node of an app comes back from its backup.
func (r *recoverer) all(key string) {
	wk := &appWork{}
	for _, n := range r.apps[key].Nodes {
		wk.nodes = append(wk.nodes, r.nodeStep(n))
	}
	r.work[key] = wk
}

// gather reads from the outcome which nodes of each app are broken. A node
// that Proxmox HA restarts keeps its data and needs no step of its own.
func (r *recoverer) gather() {
	for _, o := range r.out.Apps {
		if len(o.NodesDown) == 0 {
			continue
		}
		wk := &appWork{}
		for _, n := range r.apps[o.Key].Nodes {
			i := slices.IndexFunc(o.NodesDown, func(d NodeDown) bool { return d.Hostname == n.Hostname })
			switch {
			case i < 0, o.NodesDown[i].RestartHost != "":
				wk.intact++
			default:
				ns := r.nodeStep(n)
				if ns.How == HowMove {
					wk.intact++
				}
				wk.nodes = append(wk.nodes, ns)
			}
		}
		r.work[o.Key] = wk
	}
}

// ha adds the step in which Proxmox HA restarts what it can.
func (r *recoverer) ha() {
	var nodes []NodeStep
	var apps []string
	for _, o := range r.out.Apps {
		found := false
		for _, d := range o.NodesDown {
			if d.RestartHost == "" {
				continue
			}
			ns := NodeStep{Hostname: d.Hostname, How: HowHA, Host: d.RestartHost}
			for _, n := range r.apps[o.Key].Nodes {
				if n.Hostname == d.Hostname {
					ns.ID = n.ID
				}
			}
			nodes, found = append(nodes, ns), true
		}
		if found {
			apps = append(apps, o.Key)
		}
	}
	if len(nodes) == 0 {
		return
	}
	nr := r.add(Step{Kind: StepWait, Title: stepHA, Detail: stepHAHow, Apps: r.refs(apps), Nodes: nodes, Assumption: AssumeHA})
	for _, k := range apps {
		if r.state[k].Returns == ReturnsHA {
			r.back[k] = nr
		}
	}
	r.last = nr
}

// canWait says that an app can wait until the rest works again: its plan
// says so, and the restores do not lean on it.
func (r *recoverer) canWait(key string) bool {
	a := r.apps[key]
	return a.Tier == Deferrable && infraRank(a.System) == infraRank("")
}

// restores adds a step per app that has nodes to bring back. First the apps
// that are down and cannot wait. Then the apps that work and miss a part:
// until they are whole, the next failure takes them down too. Only then what
// can wait, down or not: a test app does not go before the last node of a
// database that matters. What another app needs never waits for that app.
func (r *recoverer) restores() {
	var down, rest []string
	for _, o := range r.out.Apps {
		wk := r.work[o.Key]
		if wk == nil || len(wk.nodes) == 0 {
			continue
		}
		// What Proxmox HA or another app brings back, counts as it is after
		// that: the step of the app itself then only makes it whole.
		state := o.State
		if o.Returns != "" {
			state = o.After
		}
		if state == StateDown {
			down = append(down, o.Key)
		} else {
			rest = append(rest, o.Key)
		}
	}
	back := func(keys []string) {
		for _, k := range keys {
			r.back[k] = r.appStep(k, false)
			r.last = r.back[k]
			// Where only a part fails, the backups may stand on the backup
			// server that is down itself. Where everything is gone the steps
			// say that only a copy elsewhere helps.
			if r.apps[k].System == SystemBackup && r.out.Target != nil && !slices.Contains(r.notes, noteBackupServer) {
				r.notes = append(r.notes, noteBackupServer)
			}
		}
	}
	whole := func(keys []string, waits bool) {
		for _, k := range keys {
			if r.canWait(k) == waits {
				r.whole[k] = r.appStep(k, true)
			}
		}
	}
	// The order already puts what can wait last, unless another app needs
	// it: the apps at its end that can wait are the ones nobody waits for.
	first := r.order(down)
	cut := len(first)
	for cut > 0 && r.canWait(first[cut-1]) {
		cut--
	}
	rest = r.order(rest)
	back(first[:cut])
	whole(rest, false)
	back(first[cut:])
	whole(rest, true)
}

// appStep adds the step that brings the nodes of an app back.
func (r *recoverer) appStep(key string, whole bool) int {
	a, wk := r.apps[key], r.work[key]
	s := Step{Kind: StepRestore, Apps: r.refs([]string{key}), Nodes: wk.nodes, Changes: true, Page: r.restorePage,
		Title: fmt.Sprintf(r.restoreTitle, a.Name), Detail: r.restoreDetail, Basis: BasisMeasured}
	moves, rebuilds := 0, 0
	for _, n := range wk.nodes {
		s.Minutes += n.Minutes
		s.Unknown = s.Unknown || n.Unknown || n.AtLeast
		switch {
		case n.How == HowMove:
			moves++
		case n.How == HowRebuild:
			rebuilds++
		}
		if n.Minutes > 0 && n.Basis != BasisMeasured {
			s.Basis = BasisAssumed
		}
	}
	if s.Minutes == 0 {
		s.Basis = ""
	}
	// Nothing is put back when every node starts elsewhere or is built
	// again. An app that works keeps the name of its step: only a part of it
	// is missing.
	if moves == len(wk.nodes) || rebuilds == len(wk.nodes) {
		s.Kind, s.Page = StepManual, ""
	}
	switch {
	case whole && moves == len(wk.nodes):
		s.Title, s.Detail = fmt.Sprintf(stepWhole, a.Name), stepMoveHow
	case whole:
		s.Title, s.Detail = fmt.Sprintf(stepWhole, a.Name), stepWholeHow
	case moves == len(wk.nodes):
		s.Title, s.Detail = fmt.Sprintf(stepMove, a.Name), stepMoveHow
	case rebuilds == len(wk.nodes):
		s.Title, s.Detail = fmt.Sprintf(stepRebuild, a.Name), stepRebuildHow
	}
	return r.add(s)
}

// broken is the recovery when nodes are broken: Proxmox HA first, then the
// restores.
func (r *recoverer) broken() {
	r.gather()
	r.ha()
	r.restores()
}

// parts is the recovery for a node, a host or a storage that is broken.
func (r *recoverer) parts() {
	t := r.out.Target
	switch r.out.Scenario {
	case ScenarioHost:
		r.add(Step{Kind: StepCheck, Title: fmt.Sprintf(stepLook, t.Name), Detail: stepLookHost})
	case ScenarioStorage:
		r.add(Step{Kind: StepCheck, Title: fmt.Sprintf(stepLook, t.Name), Detail: stepLookStorage})
	}
	r.gather()
	r.ha()
	work := slices.ContainsFunc(r.out.Apps, func(o AppOutcome) bool { return r.work[o.Key] != nil && len(r.work[o.Key].nodes) > 0 })
	switch {
	case !work:
	case r.out.Scenario == ScenarioHost && r.onlyHost():
		r.add(Step{Kind: StepManual, Title: fmt.Sprintf(stepRepair, t.Name), Detail: stepRepairAlone, Assumption: AssumeRepair, Changes: true})
	case r.out.Scenario == ScenarioHost:
		r.restoreDetail = fmt.Sprintf(stepOtherHost, t.Name)
		r.notes = append(r.notes, noteRoom, noteAfterHost)
	case r.out.Scenario == ScenarioStorage:
		r.restoreDetail = fmt.Sprintf(stepOtherStore, t.Name)
		r.notes = append(r.notes, noteRoom, noteAfterStorage)
	}
	r.restores()
}

// onlyHost says whether the host that fails is the only one of its Proxmox
// connection: then nothing can take its guests.
func (r *recoverer) onlyHost() bool {
	if r.w == nil {
		return false
	}
	hosts := r.w.Topo.Hosts
	i := slices.IndexFunc(hosts, func(h topo.Host) bool { return topo.HostKey(h.Conn, h.Name) == r.out.Target.Key })
	if i < 0 {
		return false
	}
	return !slices.ContainsFunc(hosts, func(h topo.Host) bool { return h.Conn == hosts[i].Conn && h.Name != hosts[i].Name })
}

// database is the recovery of an app whose data is damaged: its nodes run,
// so nothing restarts it and every node goes back to the same moment.
func (r *recoverer) database() {
	key := r.out.Target.Key
	a, ok := r.apps[key]
	if !ok {
		return
	}
	r.add(Step{Kind: StepManual, Title: fmt.Sprintf(stepStop, a.Name), Detail: stepStopHow, Apps: r.refs([]string{key}),
		Assumption: AssumeStop, Changes: true})
	r.all(key)
	if len(r.work[key].nodes) == 0 {
		return
	}
	r.restoreTitle, r.restoreDetail = stepData, stepDataHow
	r.back[key] = r.appStep(key, false)
	r.last = r.back[key]
	// A node without a backup is still put back with the others: the step is
	// about the data, and the name says so.
	s := &r.steps[r.back[key]-1]
	s.Kind, s.Title, s.Detail, s.Page = StepRestore, fmt.Sprintf(stepData, a.Name), stepDataHow, PageBackups
}

// outage is the recovery when nothing is broken: every app that does not
// work is back with step nr, and a last step lists them to look at.
func (r *recoverer) outage(nr int, how string) {
	r.last = nr
	var keys []string
	for _, o := range r.out.Apps {
		if o.State != StateWorking {
			r.back[o.Key] = nr
			keys = append(keys, o.Key)
		}
	}
	if len(keys) > 0 {
		r.add(Step{Kind: StepCheck, Title: stepApps, Detail: how, Apps: r.refs(r.order(keys))})
	}
	r.checked = true
}

func (r *recoverer) power() {
	// How long the power stays away, nobody knows: every time after it is a
	// minimum, and no target is met for sure.
	r.add(Step{Kind: StepWait, Title: stepPower, Detail: stepPowerHow, Unknown: true})
	nr := r.add(Step{Kind: StepManual, Title: stepBoot, Detail: stepBootHow, Assumption: AssumeBoot, Changes: true})
	// A guest that does not start at boot, stays off until someone starts
	// it. Proxmox HA starts its guests whatever that setting says.
	var byHand []NodeStep
	var apps []string
	for _, o := range r.out.Apps {
		found := false
		for _, n := range r.apps[o.Key].Nodes {
			if g, ok := r.guests[n.ID]; ok && g.Config != nil && !g.Config.OnBoot && !g.HA() {
				byHand, found = append(byHand, NodeStep{ID: n.ID, Hostname: n.Hostname, How: HowStart}), true
			}
		}
		if found {
			apps = append(apps, o.Key)
		}
	}
	if len(byHand) > 0 {
		nr = r.add(Step{Kind: StepManual, Title: stepByHand, Detail: stepByHandOK, Apps: r.refs(apps), Nodes: byHand, Changes: true})
	}
	r.outage(nr, stepAppsPower)
}

// everything says that every node of every app is gone, and gives the nodes
// that come back for which ok holds.
func (r *recoverer) everything(ok func(NodeStep) bool) []NodeStep {
	var found []NodeStep
	for _, o := range r.out.Apps {
		r.all(o.Key)
		for _, n := range r.work[o.Key].nodes {
			if ok(n) {
				found = append(found, n)
			}
		}
	}
	return found
}

// slow adds the note that a restore from off-site takes longer than was
// measured here, when a step counts on such a restore.
func (r *recoverer) slow() {
	for _, wk := range r.work {
		if slices.ContainsFunc(wk.nodes, func(n NodeStep) bool { return n.Offsite && n.AtLeast }) {
			r.notes = append(r.notes, noteOffsiteSlow)
			return
		}
	}
}

func (r *recoverer) ransomware() {
	r.add(Step{Kind: StepManual, Title: stepIsolate, Detail: stepIsolateHow, Assumption: AssumeIsolate, Changes: true})
	r.add(Step{Kind: StepManual, Title: stepWhen, Detail: stepWhenHow, Unknown: true})
	r.add(Step{Kind: StepManual, Title: stepReinstall, Detail: stepReinstallHow, Assumption: AssumeInstall, Changes: true})
	kept := r.everything(func(n NodeStep) bool { return n.BackupAt != nil })
	r.restoreTitle = stepClean
	r.restores()
	r.add(Step{Kind: StepManual, Title: stepSecrets, Detail: stepSecretsHow, Unknown: true, Changes: true})
	if len(kept) > 0 {
		r.notes = append(r.notes, noteInfection)
	} else if r.reason(NoBackupExposed) {
		r.notes = append(r.notes, noteNoImmutable)
	}
	r.slow()
}

func (r *recoverer) site() {
	r.add(Step{Kind: StepManual, Title: stepHardware, Detail: stepHardwareHow, Assumption: AssumeHardware})
	r.add(Step{Kind: StepManual, Title: stepInstall, Assumption: AssumeInstall, Changes: true})
	// A node comes back from off-site when it has a backup there, or when
	// the plan could not read whether it has one.
	back := r.everything(func(n NodeStep) bool { return n.How == HowRestore })
	var names []string
	for _, n := range back {
		if n.BackupAt != nil && !slices.Contains(names, n.Storage) {
			names = append(names, n.Storage)
		}
	}
	slices.Sort(names)
	if len(back) > 0 {
		connect := Step{Kind: StepManual, Title: stepOffsite, Assumption: AssumeOffsite, Changes: true}
		if len(names) > 0 {
			connect.Detail = fmt.Sprintf(stepOffsiteHow, strings.Join(names, ", "))
		}
		r.add(connect)
	}
	if len(names) == 0 && r.reason(NoBackupHere) {
		r.notes = append(r.notes, noteNoOffsite)
	}
	r.restoreTitle = stepFromOffsite
	r.restores()
	r.slow()
}

// reason says whether a node has no backup to put back for this reason.
func (r *recoverer) reason(why string) bool {
	for _, wk := range r.work {
		if slices.ContainsFunc(wk.nodes, func(n NodeStep) bool { return n.NoBackup == why }) {
			return true
		}
	}
	return false
}

// self is the recovery of ClusterForge itself: the backups of its nodes, or
// a new installation with the dump of its database.
func (r *recoverer) self() {
	for _, o := range r.out.Apps {
		if o.System == SystemSelf && o.State == StateDown {
			r.all(o.Key)
		}
	}
	r.restoreDetail = stepSelfHow
	r.restores()
	if len(r.steps) == 0 {
		r.last = r.add(Step{Kind: StepManual, Title: stepSelfInstall, Detail: stepSelfKey, Assumption: AssumeSelf, Changes: true})
	}
}

// followers adds the step that looks at the apps that come back by
// themselves.
func (r *recoverer) followers() {
	if r.checked {
		return
	}
	var keys []string
	for _, o := range r.out.Apps {
		if o.Returns == ReturnsFollows {
			keys = append(keys, o.Key)
		}
	}
	if len(keys) > 0 && r.last > 0 {
		r.add(Step{Kind: StepCheck, Title: stepFollow, Detail: stepFollowHow, Apps: r.refs(r.order(keys))})
	}
}

// backStep gives the step with which an app that is down works again: its
// own step, and not before the apps it does not work without are back. An
// app without a step of its own and without such an app comes back with the
// last step that brings something back.
func (r *recoverer) backStep(key string, seen map[string]bool) int {
	if seen[key] {
		return 0
	}
	seen[key] = true
	step := r.back[key]
	for _, n := range r.apps[key].Needs {
		if r.state[n.Key].State == StateDown {
			step = max(step, r.backStep(n.Key, seen))
		}
	}
	if step == 0 {
		step = r.last
	}
	return step
}

func (r *recoverer) moment(step int) *Moment {
	if step < 1 || step > len(r.steps) {
		return nil
	}
	s := r.steps[step-1]
	return &Moment{Step: step, Minutes: s.After, Open: s.Open}
}

// loss says what data of an app is gone once it is back.
func (r *recoverer) loss(key string) (string, float64) {
	wk := r.work[key]
	if wk == nil || len(wk.nodes) == 0 || wk.intact > 0 {
		return LossNone, 0
	}
	// Every node comes back from a backup: what the oldest of those misses,
	// is gone.
	var oldest *time.Time
	unknown := false
	for _, n := range wk.nodes {
		switch {
		case n.BackupAt != nil && (oldest == nil || n.BackupAt.Before(*oldest)):
			oldest = n.BackupAt
		case n.NoBackup == NoBackupExposed || n.NoBackup == NoBackupUnread:
			unknown = true
		}
	}
	switch {
	case unknown:
		return LossUnknown, 0
	case oldest == nil:
		return LossAll, 0
	}
	return LossBackup, math.Round(max(0, r.now.Sub(*oldest).Hours())*10) / 10
}

// finish counts the time and says what the steps mean for each app.
func (r *recoverer) finish() {
	total, open, timed, untimed := 0, false, 0, 0
	for i := range r.steps {
		s := &r.steps[i]
		total += s.Minutes
		open = open || s.Unknown
		s.After, s.Open = total, open
		if s.Minutes > 0 {
			timed++
		}
		for _, n := range s.Nodes {
			if n.How == HowRestore && n.Unknown {
				untimed++
			}
		}
	}
	if len(r.out.Guests) > 0 && len(r.steps) > 0 {
		r.notes = append(r.notes, noteOutside)
	}
	if r.stale {
		r.notes = append(r.notes, noteStale)
	}
	switch {
	case r.f.Unread:
		r.notes = append(r.notes, noteUnread)
	case untimed == 1:
		r.notes = append(r.notes, noteUntimedOne)
	case untimed > 1:
		r.notes = append(r.notes, fmt.Sprintf(noteUntimedMany, untimed))
	}
	if timed > 1 {
		r.notes = append(r.notes, noteOneByOne)
	}
	if r.steps == nil {
		r.steps = []Step{}
	}
	// The assumptions the steps lean on: those of the steps themselves, and
	// that of a guest that is started on another host.
	used := []string{}
	for _, p := range proposed {
		if slices.ContainsFunc(r.steps, func(s Step) bool {
			return s.Assumption == p.Key ||
				p.Key == AssumeMove && slices.ContainsFunc(s.Nodes, func(n NodeStep) bool { return n.How == HowMove })
		}) {
			used = append(used, p.Key)
		}
	}
	r.out.Recovery = &Recovery{Steps: r.steps, Minutes: total, Open: open, Assumptions: used, Notes: r.notes}

	for i := range r.out.Apps {
		o := &r.out.Apps[i]
		if o.State == StateWorking && r.whole[o.Key] == 0 {
			continue
		}
		rec := &AppRecovery{}
		back := 0
		if o.State == StateDown {
			back = r.backStep(o.Key, map[string]bool{})
			rec.Back = r.moment(back)
		}
		// Whole: its own nodes are back, and so is what it waited for.
		whole := r.whole[o.Key]
		if o.State == StateDegraded {
			whole = max(whole, r.back[o.Key])
			if o.Returns == ReturnsFollows {
				whole = max(whole, r.last)
			}
		}
		if whole > back {
			rec.Whole = r.moment(whole)
		}
		if o.State == StateDown && o.RTOMinutes > 0 {
			switch {
			case rec.Back == nil:
				rec.RTO = VerdictUnknown
			case rec.Back.Minutes > o.RTOMinutes:
				rec.RTO = VerdictMissed
			case rec.Back.Open:
				rec.RTO = VerdictUnknown
			default:
				rec.RTO = VerdictMet
			}
		}
		rec.Loss, rec.LossHours = r.loss(o.Key)
		if o.RPOHours > 0 {
			switch {
			case rec.Loss == LossNone, rec.Loss == LossBackup && rec.LossHours <= float64(o.RPOHours):
				rec.RPO = VerdictMet
			case rec.Loss == LossUnknown:
				rec.RPO = VerdictUnknown
			default:
				rec.RPO = VerdictMissed
			}
		}
		o.Recovery = rec
	}
}
