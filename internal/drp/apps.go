package drp

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Everything in this file is pure: the service reads the apps and what they
// need from the database and the dependency graph, and the plan is worked
// out here, so the tests need neither.

// AppNode is a node of an app.
type AppNode struct {
	ID       uuid.UUID `json:"id"`
	Hostname string    `json:"hostname"`
	// Host is the Proxmox host the node runs on; empty when it is not
	// linked to a guest.
	Host string `json:"host"`
}

// AppInput is an app as the database has it, before the plan looks at it.
type AppInput struct {
	Kind string
	ID   uuid.UUID
	Name string
	// Slug is the name of a cluster in an address; empty for a node.
	Slug string
	// Environment is prod, test or lab; empty for a node without a cluster.
	Environment string
	Template    string
	// System is what the app is when it is more than an app, see SystemSelf
	// and the others.
	System string
	Nodes  []AppNode
	// What an administrator chose; nil is not chosen.
	Tier       *string
	RTOMinutes *int
	RPOHours   *int
}

// Key recognises an app: cluster:<id> or node:<id>, as on the map.
func Key(kind string, id uuid.UUID) string { return kind + ":" + id.String() }

// Need says that the app From does not work without the app To.
type Need struct {
	From, To string
}

// Ref points to another app.
type Ref struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Proposal is what the plan proposes for an app, with the reason. The
// targets are those of the tier the app has now: the chosen one, or else
// the proposed one.
type Proposal struct {
	Tier       string `json:"tier"`
	Reason     string `json:"reason"`
	RTOMinutes int    `json:"rto_minutes"`
	RPOHours   int    `json:"rpo_hours"`
}

// Chosen says which values an administrator chose. What is not chosen
// shows the proposal.
type Chosen struct {
	Tier bool `json:"tier"`
	RTO  bool `json:"rto"`
	RPO  bool `json:"rpo"`
}

// All says whether nothing of the app is a proposal any more.
func (c Chosen) All() bool { return c.Tier && c.RTO && c.RPO }

// App is an app in the plan.
type App struct {
	Key  string    `json:"key"`
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Slug is the name of a cluster in an address, as the documentation
	// uses it; empty for a node.
	Slug        string    `json:"slug"`
	Environment string    `json:"environment"`
	Template    string    `json:"template"`
	System      string    `json:"system"`
	Nodes       []AppNode `json:"nodes"`
	// Needs are the apps this one does not work without; NeededBy the apps
	// that stop when this one is down, also through another app.
	Needs    []Ref `json:"needs"`
	NeededBy []Ref `json:"needed_by"`

	// Tier, RTOMinutes and RPOHours are what counts now: the chosen value,
	// or the proposal while nobody chose. A target of zero is no target.
	Tier       string   `json:"tier"`
	RTOMinutes int      `json:"rto_minutes"`
	RPOHours   int      `json:"rpo_hours"`
	Chosen     Chosen   `json:"chosen"`
	Proposal   Proposal `json:"proposal"`
}

// Plan works out the apps of the plan: who needs whom, what the plan
// proposes and what counts now. The most important apps come first.
func Plan(in []AppInput, needs []Need) []App {
	apps := make([]App, 0, len(in))
	byKey := map[string]int{}
	for _, a := range in {
		nodes := a.Nodes
		if nodes == nil {
			nodes = []AppNode{}
		}
		byKey[Key(a.Kind, a.ID)] = len(apps)
		apps = append(apps, App{
			Key: Key(a.Kind, a.ID), Kind: a.Kind, ID: a.ID, Name: a.Name, Slug: a.Slug, Environment: a.Environment,
			Template: a.Template, System: a.System, Nodes: nodes, Needs: []Ref{}, NeededBy: []Ref{},
		})
	}
	// providers[x] are the apps x needs; consumers[x] the apps that need x.
	providers, consumers := map[string][]string{}, map[string][]string{}
	seen := map[Need]bool{}
	for _, n := range needs {
		_, from := byKey[n.From]
		_, to := byKey[n.To]
		if !from || !to || n.From == n.To || seen[n] {
			continue
		}
		seen[n] = true
		providers[n.From] = append(providers[n.From], n.To)
		consumers[n.To] = append(consumers[n.To], n.From)
	}
	ref := func(key string) Ref { return Ref{Key: key, Name: apps[byKey[key]].Name} }
	byName := func(a, b Ref) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Key, b.Key))
	}
	for i := range apps {
		a := &apps[i]
		for _, k := range providers[a.Key] {
			a.Needs = append(a.Needs, ref(k))
		}
		for _, k := range reach(a.Key, consumers) {
			a.NeededBy = append(a.NeededBy, ref(k))
		}
		slices.SortFunc(a.Needs, byName)
		slices.SortFunc(a.NeededBy, byName)
	}
	for i, a := range in {
		app := &apps[i]
		// Only an app that matters makes what it needs critical: a prod
		// cluster, or ClusterForge itself.
		var prod []string
		for _, r := range app.NeededBy {
			if other := in[byKey[r.Key]]; other.Environment == "prod" || other.System == SystemSelf {
				prod = append(prod, r.Name)
			}
		}
		tier, reason := propose(a, prod)
		app.Tier, app.Chosen.Tier = tier, false
		if a.Tier != nil {
			if _, ok := TierOf(*a.Tier); ok {
				app.Tier, app.Chosen.Tier = *a.Tier, true
			}
		}
		t, _ := TierOf(app.Tier)
		app.Proposal = Proposal{Tier: tier, Reason: reason, RTOMinutes: t.RTOMinutes, RPOHours: t.RPOHours}
		app.RTOMinutes, app.RPOHours = t.RTOMinutes, t.RPOHours
		if a.RTOMinutes != nil {
			app.RTOMinutes, app.Chosen.RTO = *a.RTOMinutes, true
		}
		if a.RPOHours != nil {
			app.RPOHours, app.Chosen.RPO = *a.RPOHours, true
		}
	}
	slices.SortStableFunc(apps, func(a, b App) int {
		return cmp.Or(cmp.Compare(rank(a.Tier), rank(b.Tier)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Key, b.Key))
	})
	return apps
}

// reach gives every app that can be reached from start over edges, without
// start itself. A loop in the dependencies ends where it began.
func reach(start string, edges map[string][]string) []string {
	seen := map[string]bool{start: true}
	var out []string
	todo := []string{start}
	for len(todo) > 0 {
		cur := todo[0]
		todo = todo[1:]
		for _, next := range edges[cur] {
			if !seen[next] {
				seen[next] = true
				out = append(out, next)
				todo = append(todo, next)
			}
		}
	}
	return out
}

// propose gives the tier the plan proposes for an app, and why. prod are the
// names of the prod apps that do not work without it.
func propose(a AppInput, prod []string) (tier, reason string) {
	switch {
	case a.System == SystemSelf:
		return Critical, "ClusterForge zelf: zonder ClusterForge is er geen bewaking, geen melding en geen hulp bij het herstel"
	case a.System == SystemFirewall:
		return Critical, "de firewall: alles wat erachter staat, hangt ervan af"
	case a.System == SystemBackup:
		return Critical, "de back-upserver: zonder hem valt er niets terug te zetten"
	case len(prod) == 1:
		return Critical, fmt.Sprintf("de prod-app %s werkt niet zonder", prod[0])
	case len(prod) > 1:
		return Critical, fmt.Sprintf("%d prod-apps werken niet zonder: %s", len(prod), names(prod, 3))
	case a.System == SystemStorage:
		return Important, "een opslagserver: kies het belang naar wat erop staat"
	case a.Environment == "prod":
		return Important, "prod, en geen andere prod-app hangt ervan af"
	case a.Kind == KindCluster:
		return Deferrable, fmt.Sprintf("omgeving %s: mag wachten tot prod weer werkt", a.Environment)
	}
	return Deferrable, "een losse node zonder cluster: ClusterForge kent zijn omgeving niet"
}

// names lists at most max names and says how many are left out. One name
// more is listed as well: "and 1 other" is no shorter than the name itself.
func names(list []string, max int) string {
	if len(list) <= max+1 {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s en %d andere", strings.Join(list[:max], ", "), len(list)-max)
}
