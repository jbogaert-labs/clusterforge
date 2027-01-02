package drp

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// The scenarios of the plan: for every kind of disaster which apps fail and
// which keep working. Everything in this file is pure.
//
// What fails is worked out by the what-if of package risk, as if everything
// is healthy now: a plan is about how things are built, not about what
// happens to be down today. Three scenarios take everything at once (the
// power, ransomware, the site), and there the what-if has nothing to add.

// The scenarios.
const (
	// ScenarioNode: one node is broken.
	ScenarioNode = "node"
	// ScenarioHost: a Proxmox host is broken.
	ScenarioHost = "host"
	// ScenarioStorage: a storage is broken.
	ScenarioStorage = "storage"
	// ScenarioDatabase: the data of an app is damaged.
	ScenarioDatabase = "database"
	// ScenarioNetwork: the network, the firewall or a bridge is gone.
	ScenarioNetwork = "network"
	// ScenarioPower: the power is out.
	ScenarioPower = "power"
	// ScenarioRansomware: everything a compromised server reaches is
	// encrypted or cannot be trusted.
	ScenarioRansomware = "ransomware"
	// ScenarioSite: fire or theft, the hardware is gone.
	ScenarioSite = "site"
	// ScenarioSelf: ClusterForge itself is gone.
	ScenarioSelf = "self"
)

// ScenarioKeys are the scenarios in the order of the page: from one node to
// everything, and ClusterForge itself last.
var ScenarioKeys = []string{ScenarioNode, ScenarioHost, ScenarioStorage, ScenarioDatabase, ScenarioNetwork,
	ScenarioPower, ScenarioRansomware, ScenarioSite, ScenarioSelf}

// needsTarget says whether a scenario asks which part fails.
func needsTarget(scenario string) bool {
	switch scenario {
	case ScenarioNode, ScenarioHost, ScenarioStorage, ScenarioDatabase, ScenarioNetwork:
		return true
	}
	return false
}

// What happens to an app in a scenario.
const (
	// StateDown: the app does not work.
	StateDown = "down"
	// StateDegraded: the app works, with less than it had.
	StateDegraded = "degraded"
	// StateWorking: the app keeps working.
	StateWorking = "working"
)

// How an app that is hit gets better without anyone recovering it.
const (
	// ReturnsHA: Proxmox HA starts guests on another host.
	ReturnsHA = "ha"
	// ReturnsFollows: nothing of the app itself is broken, it waits for
	// what it needs.
	ReturnsFollows = "follows"
)

// The kinds of parts that can fail.
const (
	TargetNode    = "node"
	TargetHost    = "host"
	TargetStorage = "storage"
	// TargetDatabase is an app with a database ClusterForge knows, TargetApp
	// any other app: its data can be damaged just the same.
	TargetDatabase = "database"
	TargetApp      = "app"
	// TargetNetwork is the whole network: the switch or router everything
	// hangs on.
	TargetNetwork  = "network"
	TargetFirewall = "firewall"
	TargetBridge   = "bridge"
)

// NetworkAll is the key of the whole network among the targets.
const NetworkAll = "all"

// ErrNoScenario: no scenario with that key.
var ErrNoScenario = errors.New("dit scenario bestaat niet")

// ErrNoTarget: the part that should fail is not there.
var ErrNoTarget = errors.New("dit onderdeel bestaat niet (meer): kies opnieuw wat er uitvalt")

// ErrNoWorld: the infrastructure could not be read, so there is nothing to
// work a scenario out with.
var ErrNoWorld = errors.New("de infrastructuur was niet te lezen: probeer het zo opnieuw")

// Target is a part that can fail in a scenario.
type Target struct {
	Key  string `json:"key"`
	Kind string `json:"kind"`
	// Name is empty for the whole network.
	Name string `json:"name"`
	// Host is the Proxmox host of a bridge or of a storage that is not
	// shared.
	Host string `json:"host"`
	// Group is what the part belongs to: the app of a node, the Proxmox
	// connection of a host, a storage or a bridge.
	Group string `json:"group"`
}

// ScenarioInfo is a scenario with the parts it can be worked out for.
type ScenarioInfo struct {
	Key string `json:"key"`
	// NeedsTarget says whether the scenario asks which part fails.
	NeedsTarget bool     `json:"needs_target"`
	Targets     []Target `json:"targets"`
}

// NodeDown is a node of an app that fails.
type NodeDown struct {
	Hostname string `json:"hostname"`
	// Reason says why; empty for a node that is what fails in the scenario.
	Reason string `json:"reason"`
	// RestartHost is the host Proxmox HA starts its VM on; empty when it
	// stays down.
	RestartHost string `json:"restart_host"`
}

// ServiceHit is a service of an app that stops or runs with less.
type ServiceHit struct {
	Name string `json:"name"`
	// State is down or degraded.
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// AppOutcome is what happens to an app in a scenario.
type AppOutcome struct {
	Key  string    `json:"key"`
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Slug is the name of a cluster in an address; empty for a node.
	Slug        string `json:"slug"`
	Environment string `json:"environment"`
	System      string `json:"system"`
	Tier        string `json:"tier"`
	// RTOMinutes and RPOHours are the targets of the plan: how long the app
	// may be down and how much data it may lose.
	RTOMinutes int `json:"rto_minutes"`
	RPOHours   int `json:"rpo_hours"`
	// State is down, degraded or working.
	State string `json:"state"`
	// Returns says how the app gets better by itself: ha or follows. Empty
	// when someone has to recover it, and for an app that keeps working.
	Returns string `json:"returns"`
	// After is the state the app gets to by itself: once Proxmox HA
	// restarted what it can (ha), or once what the app needs is back
	// (follows). Degraded with follows says that a part of the app itself is
	// broken too. Empty without Returns.
	After string `json:"after"`
	// Reason says what the nodes and services below do not: the scenario
	// itself, or why a cluster stops while some of its nodes still run.
	Reason string `json:"reason"`
	// Nodes is how many nodes the app has, NodesDown which of them fail.
	Nodes     int        `json:"nodes"`
	NodesDown []NodeDown `json:"nodes_down"`
	// Services are the services of the app that are hit.
	Services []ServiceHit `json:"services"`
	// Recovery is what the recovery means for the app; nil for an app that
	// keeps working, and before the recovery is worked out.
	Recovery *AppRecovery `json:"recovery"`
}

// GuestDown is a guest outside the plan that fails too.
type GuestDown struct {
	Guest
	Reason      string `json:"reason"`
	RestartHost string `json:"restart_host"`
}

// Outcome is a scenario worked out.
type Outcome struct {
	Scenario string  `json:"scenario"`
	Target   *Target `json:"target"`
	// Apps are all apps of the plan: what is down first, then what works
	// with less, then what keeps working. Within those an app with something
	// broken itself comes before one that only waits for what it needs, and
	// the most important first.
	Apps     []AppOutcome `json:"apps"`
	Down     int          `json:"down"`
	Degraded int          `json:"degraded"`
	Working  int          `json:"working"`
	// Guests are the guests outside the plan that fail too.
	Guests []GuestDown `json:"guests"`
	// Self is what happens to ClusterForge itself: down, degraded or
	// working. Empty when the plan does not know where it runs.
	Self string `json:"self"`
	// Lost is what is gone besides the apps that are down.
	Lost []string `json:"lost"`
	// Notes say what makes the outcome uncertain.
	Notes []string `json:"notes"`
	// Recovery are the steps that bring back what failed; nil before the
	// recovery is worked out (Recover).
	Recovery *Recovery `json:"recovery"`
}

// appIndex finds the app of a node or a service.
type appIndex struct {
	known     map[string]bool
	clusterOf map[uuid.UUID]uuid.UUID
}

func indexApps(apps []App, g *deps.Graph) appIndex {
	ix := appIndex{known: map[string]bool{}, clusterOf: map[uuid.UUID]uuid.UUID{}}
	for _, a := range apps {
		ix.known[a.Key] = true
	}
	if g != nil {
		for _, n := range g.Nodes {
			if n.ClusterID != nil {
				ix.clusterOf[n.ID] = *n.ClusterID
			}
		}
	}
	return ix
}

// ofService gives the key of the app a service belongs to: that of its
// cluster, or of its node when that node is an app of its own. Empty for a
// service outside the plan.
func (ix appIndex) ofService(sv deps.Svc) string {
	key := ""
	switch {
	case sv.ClusterID != nil:
		key = Key(KindCluster, *sv.ClusterID)
	case sv.NodeID != nil:
		if c, ok := ix.clusterOf[*sv.NodeID]; ok {
			key = Key(KindCluster, c)
		} else {
			key = Key(KindNode, *sv.NodeID)
		}
	}
	if !ix.known[key] {
		return ""
	}
	return key
}

// ScenarioList gives the scenarios with the parts each can be worked out
// for.
func ScenarioList(apps []App, w *risk.WhatIfWorld) []ScenarioInfo {
	out := make([]ScenarioInfo, 0, len(ScenarioKeys))
	for _, key := range ScenarioKeys {
		out = append(out, ScenarioInfo{Key: key, NeedsTarget: needsTarget(key), Targets: targetsOf(apps, w, key)})
	}
	return out
}

// targetsOf lists what can fail in a scenario. Only parts the what-if knows
// are offered, so every choice can be worked out. The whole network needs
// no what-if: it is always there to choose.
func targetsOf(apps []App, w *risk.WhatIfWorld, scenario string) []Target {
	out := []Target{}
	if scenario == ScenarioNetwork {
		out = append(out, Target{Key: NetworkAll, Kind: TargetNetwork})
	}
	if w == nil || !needsTarget(scenario) {
		return out
	}
	known := map[string]bool{}
	for _, c := range w.Components() {
		known[c.Key] = true
	}
	m := w.Topo
	// infra adds the parts of Proxmox: per connection, by name and host.
	infra := func(list []Target) {
		slices.SortStableFunc(list, func(a, b Target) int {
			return cmp.Or(cmp.Compare(strings.ToLower(a.Group), strings.ToLower(b.Group)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
				cmp.Compare(a.Host, b.Host))
		})
		for i, t := range list {
			if known[t.Key] && (i == 0 || list[i-1].Key != t.Key) {
				out = append(out, t)
			}
		}
	}
	switch scenario {
	case ScenarioNode:
		for _, a := range apps {
			for _, n := range a.Nodes {
				if key := topo.NodeKey(n.ID); known[key] {
					out = append(out, Target{Key: key, Kind: TargetNode, Name: n.Hostname, Group: a.Name})
				}
			}
		}
	case ScenarioHost:
		var list []Target
		for _, h := range m.Hosts {
			list = append(list, Target{Key: topo.HostKey(h.Conn, h.Name), Kind: TargetHost, Name: h.Name, Group: m.ConnName(h.Conn)})
		}
		infra(list)
	case ScenarioStorage:
		// A shared storage is one part for the whole connection, a local
		// one a part per host.
		var list []Target
		for _, st := range m.Storages {
			t := Target{Kind: TargetStorage, Name: st.Name, Group: m.ConnName(st.Conn)}
			if m.Shared(st.Conn, st.Name) {
				t.Key = topo.StorageKey(st.Conn, st.Name, "", true)
			} else {
				t.Key, t.Host = topo.StorageKey(st.Conn, st.Name, st.Host, false), st.Host
			}
			list = append(list, t)
		}
		infra(list)
	case ScenarioDatabase:
		// First the apps with a database ClusterForge knows, then the other
		// apps: the data of any app can be damaged. A firewall, a backup
		// server and a storage server have their own scenarios.
		db := withDatabase(apps, w)
		var rest []Target
		for _, a := range apps {
			switch {
			case !known[a.Key]:
			case db[a.Key]:
				out = append(out, Target{Key: a.Key, Kind: TargetDatabase, Name: a.Name})
			case a.System == "" || a.System == SystemSelf:
				rest = append(rest, Target{Key: a.Key, Kind: TargetApp, Name: a.Name})
			}
		}
		out = append(out, rest...)
	case ScenarioNetwork:
		for _, a := range apps {
			if a.System == SystemFirewall && known[a.Key] {
				out = append(out, Target{Key: a.Key, Kind: TargetFirewall, Name: a.Name})
			}
		}
		var list []Target
		for _, b := range m.Bridges() {
			list = append(list, Target{Key: topo.BridgeKey(b.Conn, b.Host, b.Name), Kind: TargetBridge, Name: b.Name, Host: b.Host, Group: m.ConnName(b.Conn)})
		}
		infra(list)
	}
	return out
}

// withDatabase gives the apps that keep data in a database ClusterForge
// knows: a database of the cluster itself, or a confirmed service of that
// kind.
func withDatabase(apps []App, w *risk.WhatIfWorld) map[string]bool {
	out := map[string]bool{}
	for _, a := range apps {
		if a.Kind == KindCluster && len(w.Databases[a.ID]) > 0 {
			out[a.Key] = true
		}
	}
	if w.Graph == nil {
		return out
	}
	ix := indexApps(apps, w.Graph)
	for _, sv := range w.Graph.Services {
		if sv.Kind == "database" && sv.State == deps.StateConfirmed {
			if key := ix.ofService(sv); key != "" {
				out[key] = true
			}
		}
	}
	return out
}

// The sentences of the scenarios.
const (
	reasonPower      = "de stroom is weg: alles op deze locatie valt tegelijk uit"
	reasonRansomware = "besmet of niet meer te vertrouwen: het plan rekent met het ergste geval"
	reasonSite       = "stond op deze locatie: de hardware is weg"
	reasonDatabase   = "de data is kapot: replicatie kopieert de fout naar elke node, dus een andere node of HA helpt niet"
	reasonSelf       = "ClusterForge zelf is weg: de server en zijn database"
	reasonFirewall   = "de firewall is weg"
	reasonNoFirewall = "draait door, maar is van buiten en vanuit andere netwerken niet bereikbaar zolang de firewall weg is"
	reasonNoNetwork  = "draait door, maar niemand bereikt het zolang het netwerk weg is"
	// reasonRestIdle: every node that counts is down, and the app has more
	// nodes than those.
	reasonRestIdle = "wat overblijft, doet nu niet mee: in onderhoud of nog niet in gebruik"

	noteOneSite   = "ClusterForge kent geen locaties: dit scenario rekent alsof alles op één plek staat."
	noteWorstCase = "Dit is het ergste geval: elke server op deze locatie telt als besmet, ook ClusterForge en de back-upserver."
	// noteNoSelf: nobody knows where ClusterForge runs. noteSelfNoNode: the
	// guest is known, but it is no node, so no app stands for it.
	noteNoSelf     = "ClusterForge weet niet waar het zelf draait, dus het staat niet als app in dit plan. Kies onder Instellingen op welke VM of container het draait."
	noteSelfNoNode = "De VM of container van ClusterForge is geen node in ClusterForge, dus ClusterForge staat niet als app in dit plan. Zet er de agent op."
	noteSplit      = "Nodes van één cluster op verschillende hosts zien elkaar niet meer: een database kan daarna eerst moeten bijkomen en een VIP kan op twee nodes gestaan hebben."
	noteOtherFW    = "Er is nog een firewall (%s): neemt die het over, dan blijft het netwerk werken."

	fieldNoTarget = "kies wat er uitvalt"
)

// How the what-if words what the plan reads from it.
const (
	whatIfAllDown = "alle nodes zijn down"
	whatIfFails   = ": valt uit: "
	whatIfChosen  = "gekozen"
	whatIfCluster = "het cluster valt uit"
	whatIfPartial = "partial"
	whatIfRestart = "restarted"
)

// lost says what is gone in a scenario besides the apps that are down.
func lost(scenario string, t *Target) []string {
	switch scenario {
	case ScenarioNode:
		return []string{"De data op de node sinds zijn laatste back-up, als zijn schijf mee stuk is."}
	case ScenarioHost:
		return []string{"Wat alleen op de lokale opslag van deze host stond: weg tot de host hersteld is, en voorgoed als zijn schijven stuk zijn."}
	case ScenarioStorage:
		return []string{"De data op deze opslag: de schijven van VM's en containers, en de back-ups die er stonden."}
	case ScenarioDatabase:
		return []string{"De data van de app sinds haar laatste bruikbare back-up."}
	case ScenarioNetwork:
		switch {
		case t == nil || t.Kind == TargetBridge:
			return []string{}
		case t.Kind == TargetNetwork:
			return []string{
				"Elke verbinding: tussen de hosts, naar gedeelde opslag en naar buiten.",
				"Back-ups en replicatie: die lopen niet zolang het netwerk weg is.",
			}
		}
		return []string{
			"Internet, VPN en verkeer tussen netwerken.",
			"DHCP en DNS, als de firewall die levert: toestellen vinden de apps dan niet meer.",
		}
	case ScenarioPower:
		return []string{"Wat nog niet op schijf stond toen de stroom wegviel. Een database kan na een harde stop eerst moeten herstellen."}
	case ScenarioRansomware:
		return []string{
			"De data van elke app sinds de laatste back-up van vóór de besmetting.",
			"De back-ups op deze locatie: een gehackte server kan ze wissen of versleutelen.",
			"Het vertrouwen in elke server: alles wordt opnieuw geïnstalleerd.",
		}
	case ScenarioSite:
		return []string{
			"De hardware: hosts, opslag en netwerk.",
			"De back-ups op deze locatie.",
			"De data van elke app sinds de laatste kopie buitenshuis.",
		}
	case ScenarioSelf:
		return []string{
			"Bewaking en meldingen: niemand hoort het als er nog iets uitvalt.",
			"Automatische taken: updates, back-upcontroles en zelfherstel.",
			"Dit plan zelf: het staat in ClusterForge.",
		}
	}
	return []string{}
}

// Predict works out a scenario: what happens to every app when target
// fails. target is empty for a scenario that takes everything, and for
// ClusterForge itself.
func Predict(apps []App, w *risk.WhatIfWorld, scenario, target string) (Outcome, error) {
	if !slices.Contains(ScenarioKeys, scenario) {
		return Outcome{}, ErrNoScenario
	}
	out := Outcome{Scenario: scenario, Guests: []GuestDown{}, Notes: []string{}}
	all := make([]AppOutcome, len(apps))
	for i, a := range apps {
		all[i] = AppOutcome{Key: a.Key, Kind: a.Kind, ID: a.ID, Name: a.Name, Slug: a.Slug, Environment: a.Environment, System: a.System, Tier: a.Tier,
			RTOMinutes: a.RTOMinutes, RPOHours: a.RPOHours, State: StateWorking, Nodes: len(a.Nodes), NodesDown: []NodeDown{}, Services: []ServiceHit{}}
	}
	if needsTarget(scenario) {
		if target == "" {
			return Outcome{}, &FieldError{fieldNoTarget}
		}
		t, ok := findTarget(targetsOf(apps, w, scenario), target)
		switch {
		case ok:
			out.Target = &t
		case w == nil || w.Graph == nil:
			return Outcome{}, ErrNoWorld
		default:
			return Outcome{}, ErrNoTarget
		}
	}
	// everything takes every app down at once, with all its nodes.
	everything := func(reason, returns string) {
		for i, a := range apps {
			all[i].State, all[i].Reason, all[i].Returns = StateDown, reason, returns
			for _, n := range a.Nodes {
				all[i].NodesDown = append(all[i].NodesDown, NodeDown{Hostname: n.Hostname})
			}
		}
		out.Self = StateDown
	}

	switch {
	case scenario == ScenarioPower || scenario == ScenarioRansomware || scenario == ScenarioSite:
		everything(map[string]string{ScenarioPower: reasonPower, ScenarioRansomware: reasonRansomware, ScenarioSite: reasonSite}[scenario], "")
		for _, g := range unplanned(apps, w) {
			if g.Running {
				out.Guests = append(out.Guests, GuestDown{Guest: g})
			}
		}
		out.Notes = append(out.Notes, noteOneSite)
		if scenario == ScenarioRansomware {
			out.Notes = append(out.Notes, noteWorstCase)
		}
	case out.Target != nil && out.Target.Kind == TargetNetwork:
		// Nothing is broken: every app runs on and comes back with the
		// network, so no node is listed as failing.
		for i := range all {
			all[i].State, all[i].Reason, all[i].Returns, all[i].After = StateDown, reasonNoNetwork, ReturnsFollows, StateWorking
		}
		out.Self = StateDown
		out.Notes = append(out.Notes, noteSplit)
	default:
		if w == nil || w.Graph == nil {
			return Outcome{}, ErrNoWorld
		}
		keys := []string{target}
		if scenario == ScenarioSelf {
			keys = keys[:0]
			for _, a := range apps {
				if a.System == SystemSelf {
					keys = append(keys, a.Key)
				}
			}
			switch {
			case len(keys) > 0:
			case w.Topo.Self.Found():
				out.Notes = append(out.Notes, noteSelfNoNode)
			default:
				out.Notes = append(out.Notes, noteNoSelf)
			}
		}
		comps, err := w.Resolve(keys)
		if err != nil {
			return Outcome{}, ErrNoTarget
		}
		r := w.Run(comps, true)
		first := impacts(apps, w, r)
		last := settled(apps, w, comps, r)
		for i := range all {
			o, im := &all[i], first[all[i].Key]
			o.State, o.Reason, o.NodesDown, o.Services = im.state, im.reason, im.nodes, im.services
			switch {
			case last != nil && stateRank(last[o.Key].state) > stateRank(im.state):
				o.Returns, o.After = ReturnsHA, last[o.Key].state
			case im.state != StateWorking && !im.own:
				o.Returns, o.After = ReturnsFollows, im.alone
			}
		}
		out.Guests = guestsDown(apps, w, r)
		out.Notes = append(out.Notes, r.Notes...)

		chosen := func(key string) *AppOutcome {
			if i := slices.IndexFunc(all, func(o AppOutcome) bool { return o.Key == key }); i >= 0 {
				return &all[i]
			}
			return nil
		}
		switch {
		case scenario == ScenarioDatabase:
			// The what-if says that the app fails; the scenario says why.
			// Its nodes keep running: it is the data that is broken.
			if o := chosen(target); o != nil {
				*o = AppOutcome{Key: o.Key, Kind: o.Kind, ID: o.ID, Name: o.Name, Slug: o.Slug, Environment: o.Environment, System: o.System, Tier: o.Tier,
					RTOMinutes: o.RTOMinutes, RPOHours: o.RPOHours, State: StateDown, Reason: reasonDatabase, Nodes: o.Nodes,
					NodesDown: []NodeDown{}, Services: []ServiceHit{}}
			}
		case scenario == ScenarioSelf:
			for _, k := range keys {
				if o := chosen(k); o != nil {
					o.State, o.Returns, o.After, o.Reason, o.Services = StateDown, "", "", reasonSelf, []ServiceHit{}
				}
			}
		case out.Target.Kind == TargetFirewall:
			// Without the firewall every other app runs on, but nobody
			// reaches it from outside its own network.
			var others []string
			for i := range all {
				o := &all[i]
				switch {
				case o.Key == target:
					o.Reason = reasonFirewall
				case o.System == SystemFirewall:
					others = append(others, o.Name)
				case o.State == StateWorking:
					o.State, o.Reason, o.Returns, o.After = StateDegraded, reasonNoFirewall, ReturnsFollows, StateWorking
				}
			}
			if len(others) > 0 {
				out.Notes = append(out.Notes, fmt.Sprintf(noteOtherFW, strings.Join(others, ", ")))
			}
		}
		out.Self = selfState(all, w, r)
		if scenario == ScenarioSelf {
			out.Self = StateDown
		}
	}

	out.Lost = lost(scenario, out.Target)
	// What is broken itself comes before what only waits for it: that is
	// where recovery starts.
	waits := func(o AppOutcome) int {
		if o.Returns == ReturnsFollows && o.After == StateWorking {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(all, func(a, b AppOutcome) int {
		return cmp.Or(cmp.Compare(stateRank(a.State), stateRank(b.State)), cmp.Compare(waits(a), waits(b)), cmp.Compare(rank(a.Tier), rank(b.Tier)),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Key, b.Key))
	})
	for _, o := range all {
		switch o.State {
		case StateDown:
			out.Down++
		case StateDegraded:
			out.Degraded++
		default:
			out.Working++
		}
	}
	out.Apps = all
	return out, nil
}

// stateRank orders the states from worst to best.
func stateRank(state string) int {
	return slices.Index([]string{StateDown, StateDegraded, StateWorking}, state)
}

func findTarget(list []Target, key string) (Target, bool) {
	i := slices.IndexFunc(list, func(t Target) bool { return t.Key == key })
	if i < 0 {
		return Target{}, false
	}
	return list[i], true
}

// selfState says what happens to ClusterForge itself: the state of its app,
// or without one what the what-if says about the guest it runs on.
func selfState(all []AppOutcome, w *risk.WhatIfWorld, r risk.WhatIf) string {
	state := ""
	for _, o := range all {
		if o.System == SystemSelf && (state == "" || stateRank(o.State) < stateRank(state)) {
			state = o.State
		}
	}
	switch {
	case state != "":
		return state
	case r.Self != nil:
		return StateDown
	case w.Topo.Self.Found():
		return StateWorking
	}
	return ""
}

// impact is what a what-if does to an app.
type impact struct {
	state  string
	reason string
	// own: the app is in this state through its own nodes or services, not
	// through what it needs.
	own bool
	// alone is the state through the nodes of the app alone: what is left
	// once what it needs is back.
	alone    string
	nodes    []NodeDown
	services []ServiceHit
}

// impacts turns the outcome of the what-if into what happens to every app.
// An app is hit in two ways: its own nodes fail, or a service of it stops
// because of what it depends on.
func impacts(apps []App, w *risk.WhatIfWorld, r risk.WhatIf) map[string]*impact {
	nodes := map[uuid.UUID]risk.NodeOutcome{}
	for _, n := range r.Nodes {
		nodes[n.ID] = n
	}
	guests := map[uuid.UUID]risk.GuestOutcome{}
	for _, g := range r.Guests {
		if g.NodeID != nil && g.Outcome != whatIfPartial {
			guests[*g.NodeID] = g
		}
	}
	clusters := map[uuid.UUID]risk.ClusterOutcome{}
	for _, c := range r.Clusters {
		clusters[c.ID] = c
	}

	// 1. The nodes that fail, and what that does to their cluster.
	out := make(map[string]*impact, len(apps))
	for _, a := range apps {
		im := &impact{state: StateWorking, nodes: []NodeDown{}, services: []ServiceHit{}}
		out[a.Key] = im
		// said is how the what-if words each failing node in the reason of
		// the cluster.
		var said []string
		for _, n := range a.Nodes {
			no, ok := nodes[n.ID]
			if !ok {
				continue
			}
			d := NodeDown{Hostname: n.Hostname}
			if g, ok := guests[n.ID]; ok {
				d.Reason, d.RestartHost = g.Reason, g.RestartHost
				said = append(said, no.Hostname+whatIfFails+g.Reason)
			} else {
				said = append(said, no.Hostname+whatIfFails+whatIfChosen, no.Hostname+whatIfFails+whatIfCluster)
			}
			im.nodes = append(im.nodes, d)
		}
		slices.SortFunc(im.nodes, func(a, b NodeDown) int { return cmp.Compare(a.Hostname, b.Hostname) })
		switch a.Kind {
		case KindCluster:
			// A cluster whose prediction does not change is not hit: the
			// node that fails did not count.
			if c, ok := clusters[a.ID]; ok && c.During != c.Before {
				im.state = clusterState(c.During.Status)
				im.reason = beyond(c.During.Reason, said, len(im.nodes) == len(a.Nodes))
			}
		case KindNode:
			if _, ok := nodes[a.ID]; ok {
				im.state = StateDown
			}
		}
		im.own, im.alone = im.state != StateWorking, im.state
	}

	// 2. The services that stop. A service that is hit through an arrow
	// takes its app down while the app itself is whole: it comes back when
	// what it needs is back.
	if w.Graph == nil {
		return out
	}
	ix := indexApps(apps, w.Graph)
	for _, s := range r.Services {
		sv, ok := w.Graph.Service(s.ID)
		if !ok {
			continue
		}
		im := out[ix.ofService(sv)]
		if im == nil {
			continue
		}
		state := StateDegraded
		if s.Impact == string(deps.ImpactDown) {
			state = StateDown
		}
		// That every service of an app stops with all its nodes needs no
		// saying.
		if !s.Direct || !(im.own && im.state == StateDown) {
			im.services = append(im.services, ServiceHit{Name: s.Name, State: state, Reason: s.Reason})
		}
		switch {
		case state == StateDown && !s.Direct && im.state != StateDown:
			im.state, im.own = StateDown, false
		case im.state == StateWorking:
			im.state, im.own = StateDegraded, s.Direct
		}
	}
	return out
}

// settled works the scenario out again with only what stays down once
// Proxmox HA restarted what it can. nil when HA restarts nothing.
func settled(apps []App, w *risk.WhatIfWorld, comps []risk.Component, r risk.WhatIf) map[string]*impact {
	var keys []string
	restarts := false
	for _, n := range r.Nodes {
		if n.Outcome == whatIfRestart {
			restarts = true
			continue
		}
		keys = append(keys, topo.NodeKey(n.ID))
	}
	if !restarts {
		return nil
	}
	for _, c := range comps {
		if c.Kind == risk.KindCluster || c.Kind == risk.KindService {
			keys = append(keys, c.Key)
		}
	}
	rest, err := w.Resolve(keys)
	if err != nil {
		return nil
	}
	return impacts(apps, w, w.Run(rest, true))
}

// beyond gives what the what-if says about a cluster besides that its nodes
// fail: that a VIP has no owner left, or that a database stops without a
// majority. The nodes themselves are in the list of the app, so their
// sentences are taken out.
func beyond(reason string, said []string, allDown bool) string {
	if reason == whatIfAllDown {
		if allDown {
			return ""
		}
		return reasonRestIdle
	}
	for _, s := range said {
		reason = without(reason, s)
	}
	return reason
}

// without takes one part out of a list of parts joined with "; ".
func without(list, part string) string {
	switch {
	case list == part:
		return ""
	case strings.HasPrefix(list, part+"; "):
		return list[len(part)+2:]
	case strings.HasSuffix(list, "; "+part):
		return list[:len(list)-len(part)-2]
	}
	if i := strings.Index(list, "; "+part+"; "); i >= 0 {
		return list[:i] + list[i+len(part)+2:]
	}
	return list
}

// clusterState is the state of an app for a predicted status of its
// cluster. A split brain is down: nobody should write to it.
func clusterState(status string) string {
	switch status {
	case "down", "split_brain":
		return StateDown
	case "degraded", "unknown":
		return StateDegraded
	}
	return StateWorking
}

// guestsDown lists the guests outside the plan that the what-if takes down.
func guestsDown(apps []App, w *risk.WhatIfWorld, r risk.WhatIf) []GuestDown {
	out := []GuestDown{}
	planned := plannedNodes(apps)
	kind := map[string]string{}
	for _, g := range w.Topo.Guests {
		kind[w.Topo.ConnName(g.Conn)+"/"+fmt.Sprint(g.VMID)] = g.Type
	}
	for _, g := range r.Guests {
		if g.Outcome == whatIfPartial || (g.NodeID != nil && planned[*g.NodeID]) {
			continue
		}
		out = append(out, GuestDown{Guest: Guest{Connection: g.Connection, VMID: g.VMID, Name: g.Name, Host: g.Host,
			Type: kind[g.Connection+"/"+fmt.Sprint(g.VMID)], Running: true}, Reason: g.Reason, RestartHost: g.RestartHost})
	}
	slices.SortFunc(out, func(a, b GuestDown) int { return compareGuests(a.Guest, b.Guest) })
	return out
}

// plannedNodes are the nodes that are part of an app.
func plannedNodes(apps []App) map[uuid.UUID]bool {
	planned := map[uuid.UUID]bool{}
	for _, a := range apps {
		for _, n := range a.Nodes {
			planned[n.ID] = true
		}
	}
	return planned
}

func compareGuests(a, b Guest) int {
	return cmp.Or(cmp.Compare(a.Connection, b.Connection), cmp.Compare(a.Host, b.Host), cmp.Compare(a.VMID, b.VMID))
}

// unplanned lists the guests in Proxmox that no app covers: a VM or
// container without a node of ClusterForge, or with a node that is not in
// the plan. A template and a sandbox of the backup check are nothing to
// plan for.
func unplanned(apps []App, w *risk.WhatIfWorld) []Guest {
	out := []Guest{}
	if w == nil {
		return out
	}
	planned := plannedNodes(apps)
	m := w.Topo
	for _, g := range m.Guests {
		if g.Template || g.Pool == proxmox.SandboxPool || (g.NodeID != nil && planned[*g.NodeID]) {
			continue
		}
		out = append(out, Guest{Connection: m.ConnName(g.Conn), VMID: g.VMID, Name: g.Name, Host: g.Host, Type: g.Type, Running: g.Status == "running"})
	}
	slices.SortFunc(out, compareGuests)
	return out
}
