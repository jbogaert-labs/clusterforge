package drp

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/locale"
)

func id(n byte) uuid.UUID { return uuid.UUID{15: n} }

func ptr[T any](v T) *T { return &v }

// world is a small environment: ClusterForge itself, a login everything
// signs in with, a database two apps share, apps in prod, test and lab, and
// the systems around them.
func world() ([]AppInput, []Need) {
	cluster := func(n byte, name, env, template string) AppInput {
		return AppInput{Kind: KindCluster, ID: id(n), Name: name, Environment: env, Template: template}
	}
	node := func(n byte, name, system string) AppInput {
		return AppInput{Kind: KindNode, ID: id(n), Name: name, System: system}
	}
	cf := cluster(1, "clusterforge", "prod", "clusterforge")
	cf.System = SystemSelf
	in := []AppInput{
		cf,
		cluster(2, "login", "prod", "authentik"),
		cluster(3, "shop", "prod", "web"),
		cluster(4, "wiki", "prod", "web"),
		cluster(5, "shared-db", "test", "postgres"),
		cluster(6, "playground", "lab", "web"),
		cluster(7, "staging", "test", "web"),
		cluster(8, "cache", "prod", "redis"),
		node(20, "fw1", SystemFirewall),
		node(21, "pbs1", SystemBackup),
		node(22, "nas1", SystemStorage),
		node(23, "printer", ""),
	}
	key := func(n byte) string {
		i := slices.IndexFunc(in, func(a AppInput) bool { return a.ID == id(n) })
		return Key(in[i].Kind, in[i].ID)
	}
	needs := []Need{
		{From: key(3), To: key(2)}, // shop needs login
		{From: key(4), To: key(2)}, // wiki needs login
		{From: key(3), To: key(5)}, // shop needs the shared database
		{From: key(7), To: key(8)}, // staging needs the cache
		{From: key(6), To: key(23)},
		// Twice the same, an app that needs itself and one that does not
		// exist: none of them counts.
		{From: key(3), To: key(2)},
		{From: key(3), To: key(3)},
		{From: key(3), To: Key(KindCluster, id(99))},
	}
	return in, needs
}

func byName(t *testing.T, apps []App, name string) App {
	t.Helper()
	i := slices.IndexFunc(apps, func(a App) bool { return a.Name == name })
	if i < 0 {
		t.Fatalf("no app %q in the plan", name)
	}
	return apps[i]
}

func refs(list []Ref) string {
	var out []string
	for _, r := range list {
		out = append(out, r.Name)
	}
	return strings.Join(out, ",")
}

func TestPlanProposes(t *testing.T) {
	apps := Plan(world())
	for _, c := range []struct {
		name, tier, reason string
	}{
		{"clusterforge", Critical, "ClusterForge zelf: zonder ClusterForge is er geen bewaking, geen melding en geen hulp bij het herstel"},
		{"fw1", Critical, "de firewall: alles wat erachter staat, hangt ervan af"},
		{"pbs1", Critical, "de back-upserver: zonder hem valt er niets terug te zetten"},
		{"login", Critical, "2 prod-apps werken niet zonder: shop, wiki"},
		// A database in test that a prod app needs is as important as
		// that app.
		{"shared-db", Critical, "de prod-app shop werkt niet zonder"},
		{"nas1", Important, "een opslagserver: kies het belang naar wat erop staat"},
		{"shop", Important, "prod, en geen andere prod-app hangt ervan af"},
		{"wiki", Important, "prod, en geen andere prod-app hangt ervan af"},
		// Only a test cluster needs the cache: that does not make it
		// critical.
		{"cache", Important, "prod, en geen andere prod-app hangt ervan af"},
		{"staging", Deferrable, "omgeving test: mag wachten tot prod weer werkt"},
		{"playground", Deferrable, "omgeving lab: mag wachten tot prod weer werkt"},
		{"printer", Deferrable, "een losse node zonder cluster: ClusterForge kent zijn omgeving niet"},
	} {
		a := byName(t, apps, c.name)
		if a.Proposal.Tier != c.tier || a.Proposal.Reason != c.reason {
			t.Errorf("%s: proposed %s because %q, want %s because %q", c.name, a.Proposal.Tier, a.Proposal.Reason, c.tier, c.reason)
		}
		// Nobody chose: what counts is the proposal, with the targets of
		// its tier.
		tier, _ := TierOf(c.tier)
		if a.Tier != c.tier || a.RTOMinutes != tier.RTOMinutes || a.RPOHours != tier.RPOHours || a.Chosen != (Chosen{}) {
			t.Errorf("%s: counts as %s, %d minutes, %d hours, chosen %+v", c.name, a.Tier, a.RTOMinutes, a.RPOHours, a.Chosen)
		}
		if en := locale.Translate("en", a.Proposal.Reason); en == a.Proposal.Reason {
			t.Errorf("%s: the reason %q has no English", c.name, a.Proposal.Reason)
		}
	}
	if len(apps) != 12 {
		t.Fatalf("%d apps in the plan, want 12", len(apps))
	}
}

func TestPlanOrderAndNeeds(t *testing.T) {
	apps := Plan(world())
	var order []string
	for _, a := range apps {
		order = append(order, a.Name)
	}
	// The most important first, then by name.
	want := "clusterforge,fw1,login,pbs1,shared-db,cache,nas1,shop,wiki,playground,printer,staging"
	if got := strings.Join(order, ","); got != want {
		t.Errorf("order %s, want %s", got, want)
	}
	shop, login := byName(t, apps, "shop"), byName(t, apps, "login")
	if refs(shop.Needs) != "login,shared-db" || refs(shop.NeededBy) != "" {
		t.Errorf("shop needs %q and is needed by %q", refs(shop.Needs), refs(shop.NeededBy))
	}
	if refs(login.NeededBy) != "shop,wiki" || refs(login.Needs) != "" {
		t.Errorf("login is needed by %q and needs %q", refs(login.NeededBy), refs(login.Needs))
	}
	for _, a := range apps {
		if a.Nodes == nil || a.Needs == nil || a.NeededBy == nil {
			t.Errorf("%s: a list that is null in JSON", a.Name)
		}
	}
}

// What stops when an app is down also stops through another app, and a
// loop in the dependencies ends.
func TestPlanFollowsTheChain(t *testing.T) {
	in := []AppInput{
		{Kind: KindCluster, ID: id(1), Name: "db", Environment: "lab"},
		{Kind: KindCluster, ID: id(2), Name: "api", Environment: "test"},
		{Kind: KindCluster, ID: id(3), Name: "site", Environment: "prod"},
		{Kind: KindCluster, ID: id(4), Name: "a", Environment: "prod"},
		{Kind: KindCluster, ID: id(5), Name: "b", Environment: "prod"},
	}
	k := func(n byte) string { return Key(KindCluster, id(n)) }
	apps := Plan(in, []Need{
		{From: k(3), To: k(2)}, {From: k(2), To: k(1)},
		{From: k(4), To: k(5)}, {From: k(5), To: k(4)},
	})
	db := byName(t, apps, "db")
	if refs(db.NeededBy) != "api,site" || db.Proposal.Tier != Critical || db.Proposal.Reason != "de prod-app site werkt niet zonder" {
		t.Errorf("db: needed by %q, proposed %s because %q", refs(db.NeededBy), db.Proposal.Tier, db.Proposal.Reason)
	}
	if api := byName(t, apps, "api"); api.Proposal.Tier != Critical {
		t.Errorf("api is between a prod app and its database, proposed %s", api.Proposal.Tier)
	}
	a := byName(t, apps, "a")
	if refs(a.NeededBy) != "b" || a.Proposal.Tier != Critical {
		t.Errorf("a: needed by %q, proposed %s", refs(a.NeededBy), a.Proposal.Tier)
	}
}

func TestPlanKeepsWhatWasChosen(t *testing.T) {
	in, needs := world()
	set := func(name string, f func(*AppInput)) {
		i := slices.IndexFunc(in, func(a AppInput) bool { return a.Name == name })
		f(&in[i])
	}
	// Only the tier: the targets follow the chosen tier, not the proposed one.
	set("shop", func(a *AppInput) { a.Tier = ptr(Critical) })
	// Only the targets, as a cluster that had them before the plan.
	set("wiki", func(a *AppInput) { a.RTOMinutes, a.RPOHours = ptr(30), ptr(0) })
	// Everything, lower than proposed.
	set("login", func(a *AppInput) { a.Tier, a.RTOMinutes, a.RPOHours = ptr(Deferrable), ptr(600), ptr(48) })
	// A tier that does not exist counts as not chosen.
	set("cache", func(a *AppInput) { a.Tier = ptr("urgent") })
	apps := Plan(in, needs)

	shop := byName(t, apps, "shop")
	if shop.Tier != Critical || shop.RTOMinutes != 60 || shop.RPOHours != 26 || shop.Chosen != (Chosen{Tier: true}) {
		t.Errorf("shop: %s %d %d %+v", shop.Tier, shop.RTOMinutes, shop.RPOHours, shop.Chosen)
	}
	if shop.Proposal.Tier != Important || shop.Proposal.RTOMinutes != 60 || shop.Proposal.RPOHours != 26 {
		t.Errorf("shop: proposal %+v, want important with the targets of critical", shop.Proposal)
	}
	wiki := byName(t, apps, "wiki")
	if wiki.Tier != Important || wiki.RTOMinutes != 30 || wiki.RPOHours != 0 || wiki.Chosen != (Chosen{RTO: true, RPO: true}) {
		t.Errorf("wiki: %s %d %d %+v", wiki.Tier, wiki.RTOMinutes, wiki.RPOHours, wiki.Chosen)
	}
	login := byName(t, apps, "login")
	if login.Tier != Deferrable || login.RTOMinutes != 600 || login.RPOHours != 48 || !login.Chosen.All() || login.Proposal.Tier != Critical {
		t.Errorf("login: %s %d %d %+v, proposal %s", login.Tier, login.RTOMinutes, login.RPOHours, login.Chosen, login.Proposal.Tier)
	}
	if cache := byName(t, apps, "cache"); cache.Tier != Important || cache.Chosen.Tier {
		t.Errorf("cache: %s, chosen %+v", cache.Tier, cache.Chosen)
	}
	// login is chosen lower, so it comes after the apps that are important.
	if slices.IndexFunc(apps, func(a App) bool { return a.Name == "login" }) < slices.IndexFunc(apps, func(a App) bool { return a.Name == "wiki" }) {
		t.Error("an app chosen as deferrable comes before an important one")
	}
}

func TestTiers(t *testing.T) {
	if len(Tiers) != 3 || Tiers[0].Key != Critical || Tiers[2].Key != Deferrable {
		t.Fatalf("tiers %+v", Tiers)
	}
	for i, tier := range Tiers {
		if tier.RTOMinutes <= 0 || tier.RTOMinutes > MaxRTOMinutes || tier.RPOHours <= 0 || tier.RPOHours > MaxRPOHours {
			t.Errorf("%s: targets %d minutes and %d hours are outside the bounds", tier.Key, tier.RTOMinutes, tier.RPOHours)
		}
		// A more important app may not be down longer or lose more.
		if i > 0 && (tier.RTOMinutes < Tiers[i-1].RTOMinutes || tier.RPOHours < Tiers[i-1].RPOHours) {
			t.Errorf("%s asks more than %s", tier.Key, Tiers[i-1].Key)
		}
		if got, ok := TierOf(tier.Key); !ok || got != tier {
			t.Errorf("TierOf(%q) = %+v, %v", tier.Key, got, ok)
		}
	}
	if _, ok := TierOf("urgent"); ok {
		t.Error("an unknown tier is found")
	}
}

func TestNames(t *testing.T) {
	for _, c := range []struct {
		list []string
		want string
	}{
		{[]string{"a"}, "a"},
		{[]string{"a", "b", "c"}, "a, b, c"},
		{[]string{"a", "b", "c", "d"}, "a, b, c, d"},
		{[]string{"a", "b", "c", "d", "e"}, "a, b, c en 2 andere"},
	} {
		if got := names(c.list, 3); got != c.want {
			t.Errorf("names(%v) = %q, want %q", c.list, got, c.want)
		}
	}
}
