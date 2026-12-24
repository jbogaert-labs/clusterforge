package monitor

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// Every monitoring template that a shipped cluster template names is a
// shipped monitoring template: a name that is off by a letter would leave
// the clusters of that template unwatched without anyone noticing.
func TestShippedClusterTemplatesNameShippedMonitoring(t *testing.T) {
	shipped := map[string]bool{}
	for _, st := range shippedTemplates() {
		shipped[st.input.Name] = true
	}
	named := 0
	reg := templates.BuiltinRegistry()
	for _, latest := range templates.Builtin() {
		for _, v := range reg.Versions(latest.Name) {
			tpl, _ := reg.Get(latest.Name, v)
			for _, m := range tpl.Monitoring {
				named++
				if !shipped[m] {
					t.Errorf("cluster template %s %s names the monitoring template %q, which is not shipped", tpl.Name, v, m)
				}
			}
		}
	}
	if named == 0 {
		t.Error("no shipped cluster template names a monitoring template")
	}
}

type autolinkWorld struct {
	t     *testing.T
	ctx   context.Context
	s     *Service
	admin events.Actor
}

func newAutolinkWorld(t *testing.T) *autolinkWorld {
	pool := storetest.DB(t)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return &autolinkWorld{t: t, ctx: context.Background(), s: NewService(pool, events.NewWriter(store.New(pool), log), log),
		admin: events.Actor{Type: "user", ID: uuid.NewString()}}
}

// cluster makes a cluster with one node, rolled out with success; template
// "" is a cluster that was not rolled out from a template.
func (w *autolinkWorld) cluster(slug, name, template string) uuid.UUID {
	w.t.Helper()
	id := w.building(slug, name, template)
	w.rolledOut(id)
	return id
}

// rolledOut is what the end of a rollout that succeeded leaves.
func (w *autolinkWorld) rolledOut(id uuid.UUID) {
	w.t.Helper()
	if _, err := w.s.pool.Exec(w.ctx, `UPDATE clusters SET applied_revision = spec_revision WHERE id = $1`, id); err != nil {
		w.t.Fatal(err)
	}
}

// building makes a cluster as it is while its first rollout runs, and after
// a rollout that failed: it has its template, nothing was applied.
func (w *autolinkWorld) building(slug, name, template string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	err := w.s.pool.QueryRow(w.ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, template_version, spec_revision)
		VALUES ($1, $2, 'generic', 'prod', nullif($3, ''), CASE WHEN $3 = '' THEN NULL ELSE '1.0.0' END, 1) RETURNING id`, slug, name, template).Scan(&id)
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.s.pool.Exec(w.ctx, `INSERT INTO nodes (hostname, role, cluster_id) VALUES ($1, 'node', $2)`, slug+"-01", id); err != nil {
		w.t.Fatal(err)
	}
	if err := w.s.SyncNodes(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// template makes a monitoring template that brings the named ones along.
func (w *autolinkWorld) template(name string, brings ...string) Template {
	w.t.Helper()
	tpl, err := w.s.CreateTemplate(w.ctx, w.admin, TemplateInput{Name: name, Linked: brings})
	if err != nil {
		w.t.Fatal(err)
	}
	return tpl
}

// database gives a cluster a database of ClusterForge: asked for, and with
// applied also there.
func (w *autolinkWorld) database(cluster uuid.UUID, engine string, applied bool) {
	w.t.Helper()
	if _, err := w.s.pool.Exec(w.ctx, `INSERT INTO cluster_components (cluster_id, engine, spec, applied_revision)
		VALUES ($1, $2, '{}', CASE WHEN $3 THEN 1 END)
		ON CONFLICT (cluster_id, engine) DO UPDATE SET applied_revision = excluded.applied_revision`, cluster, engine, applied); err != nil {
		w.t.Fatal(err)
	}
}

// unlink removes the link of a template to a cluster, as an administrator.
func (w *autolinkWorld) unlink(tpl Template, cluster uuid.UUID) {
	w.t.Helper()
	links, err := w.s.links(w.ctx, tpl.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, l := range links {
		if l.ClusterID != nil && *l.ClusterID == cluster {
			if err := w.s.DeleteLink(w.ctx, w.admin, l.ID); err != nil {
				w.t.Fatal(err)
			}
			return
		}
	}
	w.t.Fatalf("%s is not linked to the cluster", tpl.Name)
}

// names is what the cluster templates of the test name.
func autolinkNames(template, _ string) []string {
	switch template {
	case "homepage":
		return []string{"App", "Extra"}
	case "authentik":
		return []string{"Extra"}
	case "later":
		return []string{"Not there yet"}
	case "site":
		return []string{"Site"}
	case "deep":
		return []string{"Top"}
	}
	return nil
}

// link runs one round and gives what it linked, as "template to cluster".
func (w *autolinkWorld) link() []string {
	w.t.Helper()
	links, err := w.s.LinkClusterTemplates(w.ctx, autolinkNames)
	if err != nil {
		w.t.Fatal(err)
	}
	names := map[uuid.UUID]string{}
	rows, err := w.s.pool.Query(w.ctx, `SELECT id, name FROM mon_templates`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			w.t.Fatal(err)
		}
		names[id] = name
	}
	out := []string{}
	for _, l := range links {
		if l.ClusterID == nil || l.ID == uuid.Nil {
			w.t.Errorf("a link without a cluster or an id: %+v", l)
		}
		out = append(out, names[l.TemplateID]+" to "+l.Target)
	}
	return out
}

// applied gives the templates the engine applies to the node of a cluster.
func (w *autolinkWorld) applied(slug string) []string {
	w.t.Helper()
	cfg, err := w.s.loadConfig(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	out := []string{}
	for _, h := range cfg.hosts {
		if h.name != slug+"-01" {
			continue
		}
		for _, id := range h.templates {
			out = append(out, cfg.templates[id].name)
		}
	}
	slices.Sort(out)
	return out
}

func (w *autolinkWorld) same(what string, got, want []string) {
	w.t.Helper()
	if !slices.Equal(got, want) {
		w.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// The monitoring templates that a cluster template names are linked to
// every cluster rolled out from it, once, also to a cluster that comes
// later.
func TestLinkClusterTemplates(t *testing.T) {
	w := newAutolinkWorld(t)
	app, extra := w.template("App"), w.template("Extra")
	web := w.cluster("web", "Web", "homepage")
	w.cluster("auth", "Auth", "authentik")
	w.cluster("plain", "Plain", "")
	w.cluster("gen", "Gen", "generic")
	w.cluster("wait", "Wait", "later")

	w.same("the first round", w.link(), []string{"Extra to Auth", "App to Web", "Extra to Web"})
	w.same("web", w.applied("web"), []string{"App", "Extra"})
	w.same("auth", w.applied("auth"), []string{"Extra"})
	w.same("a cluster without a template", w.applied("plain"), []string{})
	w.same("a template that names nothing", w.applied("gen"), []string{})
	w.same("a monitoring template that is not there", w.applied("wait"), []string{})
	// The logbook says which cluster got which template, on that cluster.
	var n int
	if err := w.s.pool.QueryRow(w.ctx, `SELECT count(*) FROM events WHERE action = $1 AND cluster_id = $2 AND subject_id = $3
		AND payload->>'target' = 'Web' AND payload->>'template' = 'App' AND payload->>'cluster_template' = 'homepage' AND actor_type = 'system'`,
		EventLinkSaved, web, app.ID.String()).Scan(&n); err != nil || n != 1 {
		t.Errorf("the logbook has %d lines for App on Web (%v)", n, err)
	}
	// The links are ordinary links of a cluster.
	links, err := w.s.links(w.ctx, extra.ID)
	if err != nil || len(links) != 2 || links[0].Target != "Auth" || links[1].Target != "Web" || links[1].ClusterID == nil || *links[1].ClusterID != web {
		t.Fatalf("the links of Extra: %+v (%v)", links, err)
	}

	w.same("a second round", w.link(), []string{})

	// A link that someone removes stays away.
	w.unlink(extra, web)
	w.same("after removing a link", w.link(), []string{})
	w.same("web without the removed link", w.applied("web"), []string{"App"})

	// A cluster that comes later gets its templates once its rollout
	// succeeded: not while its nodes are being built, and not after a
	// rollout that failed.
	web2 := w.building("web2", "Web 2", "homepage")
	w.same("a cluster that is being rolled out", w.link(), []string{})
	w.same("web2 during its rollout", w.applied("web2"), []string{})
	w.rolledOut(web2)
	w.same("a new cluster", w.link(), []string{"App to Web 2", "Extra to Web 2"})
	w.same("web2", w.applied("web2"), []string{"App", "Extra"})

	// A template that was linked by hand stays as it is, and counts as
	// handled: when that link goes, it does not come back either.
	hand := w.cluster("hand", "Hand", "authentik")
	own, err := w.s.CreateLink(w.ctx, w.admin, extra.ID, LinkInput{ClusterID: &hand})
	if err != nil {
		t.Fatal(err)
	}
	w.same("linked by hand before", w.link(), []string{})
	w.same("hand", w.applied("hand"), []string{"Extra"})
	if err := w.s.DeleteLink(w.ctx, w.admin, own.ID); err != nil {
		t.Fatal(err)
	}
	w.same("the link by hand removed", w.link(), []string{})
	w.same("hand without its link", w.applied("hand"), []string{})

	// A monitoring template that comes later is linked then.
	late := w.template("Not there yet")
	w.same("the template arrived", w.link(), []string{"Not there yet to Wait"})
	// Made again under the same name, it is a new template: linked again.
	if err := w.s.DeleteTemplate(w.ctx, w.admin, late.ID); err != nil {
		t.Fatal(err)
	}
	w.template("Not there yet")
	w.same("the template made again", w.link(), []string{"Not there yet to Wait"})
}

// A cluster with a database that ClusterForge put there gets the database
// template, whatever its cluster template names, and not a second time when
// the template of its application brings it along.
func TestLinkDatabaseTemplate(t *testing.T) {
	w := newAutolinkWorld(t)
	db := w.template(TemplateDatabase)
	site := w.template("Site", TemplateDatabase)
	w.template("Middle", TemplateDatabase)
	w.template("Top", "Middle")
	const linked = TemplateDatabase + " to "

	// A cluster from a template that names nothing, with a database.
	docker := w.cluster("docker", "Docker", "generic")
	w.database(docker, "mariadb", true)
	// A cluster that ClusterForge did not roll out, with a database it did.
	hand := w.cluster("hand", "Hand", "")
	w.database(hand, "postgresql", true)
	// No database, and a database that is asked for and not there yet.
	w.cluster("none", "None", "generic")
	wait := w.cluster("wait", "Wait", "generic")
	w.database(wait, "mariadb", false)
	// A cluster whose template brings its database: the database is there
	// before the rollout ends.
	build := w.building("build", "Build", "generic")
	w.database(build, "mariadb", true)
	// The template of the application brings the database template along,
	// directly and through another template.
	web := w.cluster("web", "Web", "site")
	w.database(web, "postgresql", true)
	deep := w.cluster("deep", "Deep", "deep")
	w.database(deep, "mariadb", true)

	w.same("the first round", w.link(), []string{"Top to Deep", linked + "Docker", linked + "Hand", "Site to Web"})
	w.same("a second round", w.link(), []string{})
	// The logbook names the cluster template only where there is one.
	for name, want := range map[string]string{"Docker": "generic", "Hand": ""} {
		var got *string
		if err := w.s.pool.QueryRow(w.ctx, `SELECT payload->>'cluster_template' FROM events WHERE action = $1 AND subject_id = $2 AND payload->>'target' = $3`,
			EventLinkSaved, db.ID.String(), name).Scan(&got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if (got == nil) != (want == "") || (got != nil && *got != want) {
			t.Errorf("%s: cluster template %v in the logbook, want %q", name, got, want)
		}
	}

	// The database arrives, and the rollout ends.
	w.database(wait, "mariadb", true)
	w.same("the database is there", w.link(), []string{linked + "Wait"})
	w.rolledOut(build)
	w.same("the rollout ended", w.link(), []string{linked + "Build"})

	// The link of the application goes: the database stays watched.
	w.unlink(site, web)
	w.same("without the template of the application", w.link(), []string{linked + "Web"})
	// And when that link goes too, it stays away.
	w.unlink(db, web)
	w.same("without the database template", w.link(), []string{})
}

// What a template brings along is followed through other templates, and a
// circle of templates ends.
func TestAutolinkBrought(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	st := &autolinkState{
		brings: map[string][]string{"Top": {"Other", "Middle"}, "Middle": {"Deep"}, "Round": {"About"}, "About": {"Round"}, "Deep": nil},
		linked: map[uuid.UUID][]string{a: {"Plain", "Top"}, b: {"Round", "Deep"}},
	}
	for _, c := range []struct {
		cluster uuid.UUID
		name    string
		want    bool
	}{
		{a, "Middle", true},
		{a, "Deep", true},
		{a, "Other", true},
		{a, "Top", false},   // linked itself, not brought
		{a, "Plain", false}, // linked itself
		{a, "Round", false},
		{b, "About", true},
		{b, "Round", true}, // through the circle
		{b, "Deep", false}, // linked itself, nothing brings it
		{b, "Middle", false},
		{uuid.New(), "Deep", false},
	} {
		if got := st.brought(c.cluster, c.name); got != c.want {
			t.Errorf("%s on %s: %v, want %v", c.name, c.cluster, got, c.want)
		}
	}
}

// Two servers that look at the same moment make every link once, and the
// logbook gets one line for it.
func TestLinkClusterTemplatesTogether(t *testing.T) {
	w := newAutolinkWorld(t)
	w.template("App")
	w.template("Extra")
	for _, slug := range []string{"a", "b", "c"} {
		w.cluster(slug, "Cluster "+slug, "homepage")
	}
	const servers = 6
	made := make(chan int, servers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			links, err := w.s.LinkClusterTemplates(w.ctx, autolinkNames)
			if err != nil {
				t.Error(err)
			}
			made <- len(links)
		}()
	}
	close(start)
	wg.Wait()
	close(made)
	total := 0
	for n := range made {
		total += n
	}
	var links, lines, marks int
	if err := w.s.pool.QueryRow(w.ctx, `SELECT (SELECT count(*) FROM mon_template_links WHERE cluster_id IS NOT NULL),
		(SELECT count(*) FROM events WHERE action = $1), (SELECT count(*) FROM mon_cluster_autolinks)`, EventLinkSaved).Scan(&links, &lines, &marks); err != nil {
		t.Fatal(err)
	}
	if total != 6 || links != 6 || lines != 6 || marks != 6 {
		t.Errorf("the servers say they made %d links; there are %d links, %d lines in the logbook and %d marks; want 6 of each", total, links, lines, marks)
	}
}

// The engine links only while the plugin is on, and looks twice a minute.
func TestAutolinkStep(t *testing.T) {
	w := newAutolinkWorld(t)
	w.template("App")
	w.template("Extra")
	w.cluster("web", "Web", "homepage")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	step := func() {
		t.Helper()
		if err := w.s.autolinkStep(w.ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	asked := 0
	names := func(template, version string) []string {
		asked++
		return autolinkNames(template, version)
	}

	step()
	w.same("nothing set", w.applied("web"), []string{})
	on := false
	w.s.SetClusterTemplates(func() bool { return on }, names)
	step()
	if asked != 0 {
		t.Errorf("with the plugin off the clusters were read %d times", asked)
	}
	w.same("the plugin off", w.applied("web"), []string{})

	on = true
	step()
	w.same("the plugin on", w.applied("web"), []string{"App", "Extra"})
	if asked != 1 {
		t.Fatalf("asked %d times, want once for the one cluster", asked)
	}
	// It does not look again at once; when the time is up, it does.
	now = now.Add(autolinkEvery - time.Second)
	step()
	if asked != 1 {
		t.Errorf("looked again too soon (%d)", asked)
	}
	now = now.Add(time.Second)
	step()
	if asked != 2 {
		t.Errorf("did not look again when the time was up (%d)", asked)
	}
	// A clock that was set back does not keep it waiting.
	now = now.Add(-time.Hour)
	step()
	if asked != 3 {
		t.Errorf("did not look after the clock went back (%d)", asked)
	}
	// A round of the engine looks too, before it reads what applies where.
	w.cluster("web2", "Web 2", "homepage")
	now = now.Add(time.Hour)
	if err := w.s.Tick(w.ctx, now); err != nil {
		t.Fatal(err)
	}
	w.same("after a round of the engine", w.applied("web2"), []string{"App", "Extra"})
	// Turning the plugin off removes nothing, and links nothing new.
	on = false
	w.cluster("web3", "Web 3", "homepage")
	now = now.Add(time.Hour)
	if err := w.s.Tick(w.ctx, now); err != nil {
		t.Fatal(err)
	}
	w.same("the plugin off again", w.applied("web"), []string{"App", "Extra"})
	w.same("a new cluster with the plugin off", w.applied("web3"), []string{})
}

// Linking one cluster and template happens once, also when the server that
// asks does not know that another one was first: a link that was removed in
// between does not come back.
func TestAutolinkOneOnce(t *testing.T) {
	w := newAutolinkWorld(t)
	tpl := w.template("App")
	web := w.cluster("web", "Web", "homepage")
	l, made, err := w.s.autolinkOne(w.ctx, web, tpl.ID)
	if err != nil || !made || l.ID == uuid.Nil || l.TemplateID != tpl.ID || l.ClusterID == nil || *l.ClusterID != web {
		t.Fatalf("the first time: %+v, made %v (%v)", l, made, err)
	}
	if _, made, err = w.s.autolinkOne(w.ctx, web, tpl.ID); err != nil || made {
		t.Fatalf("a second time: made %v (%v)", made, err)
	}
	w.unlink(tpl, web)
	if _, made, err = w.s.autolinkOne(w.ctx, web, tpl.ID); err != nil || made {
		t.Fatalf("after the link was removed: made %v (%v)", made, err)
	}
	w.same("the link stays away", w.applied("web"), []string{})
}
