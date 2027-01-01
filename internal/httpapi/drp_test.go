package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/drp"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type drpAppView struct {
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Environment string `json:"environment"`
	System      string `json:"system"`
	Tier        string `json:"tier"`
	RTOMinutes  int    `json:"rto_minutes"`
	RPOHours    int    `json:"rpo_hours"`
	Chosen      struct {
		Tier bool `json:"tier"`
		RTO  bool `json:"rto"`
		RPO  bool `json:"rpo"`
	} `json:"chosen"`
	Proposal struct {
		Tier       string `json:"tier"`
		Reason     string `json:"reason"`
		RTOMinutes int    `json:"rto_minutes"`
		RPOHours   int    `json:"rpo_hours"`
	} `json:"proposal"`
	Needs []struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"needs"`
	NeededBy []struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"needed_by"`
	Nodes []struct {
		ID       string `json:"id"`
		Hostname string `json:"hostname"`
		Host     string `json:"host"`
	} `json:"nodes"`
}

func (a drpAppView) chosen() bool { return a.Chosen.Tier && a.Chosen.RTO && a.Chosen.RPO }

type drpAppsView struct {
	Tiers []struct {
		Key        string `json:"key"`
		RTOMinutes int    `json:"rto_minutes"`
		RPOHours   int    `json:"rpo_hours"`
	} `json:"tiers"`
	Apps      []drpAppView `json:"apps"`
	Open      int          `json:"open"`
	Unplanned []struct {
		Connection string `json:"connection"`
		VMID       int    `json:"vmid"`
		Name       string `json:"name"`
		Host       string `json:"host"`
		Type       string `json:"type"`
		Running    bool   `json:"running"`
	} `json:"unplanned"`
	Notes         []string `json:"notes"`
	MaxRTOMinutes int      `json:"max_rto_minutes"`
	MaxRPOHours   int      `json:"max_rpo_hours"`
}

func (v drpAppsView) app(t *testing.T, name string) drpAppView {
	t.Helper()
	for _, a := range v.Apps {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no app %s in %+v", name, v.Apps)
	return drpAppView{}
}

func (v drpAppsView) names() string {
	var out []string
	for _, a := range v.Apps {
		out = append(out, a.Name)
	}
	return strings.Join(out, " ")
}

func drpApps(t *testing.T, c *client, query string) drpAppsView {
	t.Helper()
	var v drpAppsView
	if s := c.do("GET", "/api/v1/drp/apps"+query, nil, &v); s != http.StatusOK {
		t.Fatalf("apps: %d", s)
	}
	return v
}

// TestDisasterRecoveryPlanAPI: the plan is off until someone turns it on,
// everyone reads it, and only an administrator chooses.
func TestDisasterRecoveryPlanAPI(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()

	var web, db, test cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web-prod", "name": "web-prod", "type": "nginx", "environment": "prod"}, &web)
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "db-prod", "name": "db-prod", "type": "mariadb_ha", "environment": "prod"}, &db)
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "app-test", "name": "app-test", "type": "generic", "environment": "test"}, &test)
	var web01, db01, loose node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": web.ID}, &web01)
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "db01", "cluster_id": db.ID}, &db01)
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "los01"}, &loose); s != http.StatusCreated {
		t.Fatalf("a node without a cluster: %d", s)
	}
	// The web cluster does not work without the database.
	var nginx, mariadb depSvcView
	if s := c.do("POST", "/api/v1/services", map[string]any{"cluster_id": web.ID, "name": "nginx", "kind": "web"}, &nginx); s != http.StatusCreated {
		t.Fatalf("service nginx: %d", s)
	}
	if s := c.do("POST", "/api/v1/services", map[string]any{"cluster_id": db.ID, "name": "mariadb", "kind": "database"}, &mariadb); s != http.StatusCreated {
		t.Fatalf("service mariadb: %d", s)
	}
	if s := c.do("POST", "/api/v1/dependencies", map[string]any{"from_service_id": nginx.ID, "to_service_id": mariadb.ID, "strength": "hard"}, nil); s != http.StatusCreated {
		t.Fatalf("dependency: %d", s)
	}

	// Off by default: the API is not there.
	appURL := "/api/v1/drp/apps/cluster/" + web.ID
	choice := map[string]any{"tier": drp.Critical, "rto_minutes": 30, "rpo_hours": 4}
	for what, call := range map[string]func(out any) int{
		"read":   func(out any) int { return c.do("GET", "/api/v1/drp/apps", nil, out) },
		"set":    func(out any) int { return c.do("PUT", appURL, choice, out) },
		"reset":  func(out any) int { return c.do("DELETE", appURL, nil, out) },
		"accept": func(out any) int { return c.do("POST", "/api/v1/drp/apps/accept", nil, out) },
	} {
		var off aiErr
		if s := call(&off); s != http.StatusNotFound || off.Error != "plugin_off" {
			t.Fatalf("%s with the plugin off: %d %+v", what, s, off)
		}
	}
	var rows int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM drp_apps`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows with the plugin off: %d %v", rows, err)
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	// The proposals: the database is critical because prod needs it.
	v := drpApps(t, c, "")
	if got, want := v.names(), "db-prod web-prod app-test los01"; got != want {
		t.Fatalf("apps: %q, want %q", got, want)
	}
	if v.Open != 4 || len(v.Tiers) != 3 || v.Tiers[0].Key != drp.Critical || v.MaxRTOMinutes != drp.MaxRTOMinutes || v.MaxRPOHours != drp.MaxRPOHours || len(v.Notes) != 0 {
		t.Fatalf("view: %+v", v)
	}
	dbApp := v.app(t, "db-prod")
	if dbApp.Tier != drp.Critical || dbApp.RTOMinutes != 60 || dbApp.RPOHours != 26 || dbApp.chosen() || dbApp.Proposal.Reason != "de prod-app web-prod werkt niet zonder" ||
		len(dbApp.NeededBy) != 1 || dbApp.NeededBy[0].Name != "web-prod" || len(dbApp.Nodes) != 1 || dbApp.Nodes[0].Hostname != "db01" {
		t.Fatalf("db-prod: %+v", dbApp)
	}
	if a := v.app(t, "web-prod"); a.Tier != drp.Important || a.RTOMinutes != 240 || a.Environment != "prod" || a.Kind != drp.KindCluster ||
		len(a.Needs) != 1 || a.Needs[0].Key != dbApp.Key {
		t.Fatalf("web-prod: %+v", a)
	}
	if a := v.app(t, "los01"); a.Tier != drp.Deferrable || a.Kind != drp.KindNode || a.ID != loose.ID || a.RTOMinutes != 4320 || a.RPOHours != 192 {
		t.Fatalf("los01: %+v", a)
	}
	// The reason reads in English on an English screen.
	if a := drpApps(t, c, "?lang=en").app(t, "db-prod"); a.Proposal.Reason != "the prod app web-prod does not work without it" {
		t.Fatalf("reason in English: %q", a.Proposal.Reason)
	}

	// A VM in Proxmox without a node is not in the plan, and the plan says
	// so. The guest of a node that is in the plan is not listed.
	if v.Unplanned == nil || len(v.Unplanned) != 0 {
		t.Fatalf("guests outside the plan without Proxmox: %+v", v.Unplanned)
	}
	conn := uuid.New()
	for _, q := range []string{
		`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'home', 'https://pve.example.com:8006', 't', 'x', 'k')`,
		`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
			($1, 'qemu/140', 'qemu', 'pve1', 140, 'windows', 'running', '{}', now()),
			($1, 'lxc/101', 'lxc', 'pve1', 101, 'db01', 'running', '{}', now()),
			($1, 'qemu/9000', 'qemu', 'pve1', 9000, 'debian', 'stopped', '{}', now())`,
		`UPDATE proxmox_resources SET template = true WHERE connection_id = $1 AND vmid = 9000`,
	} {
		if _, err := e.pool.Exec(ctx, q, conn); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET proxmox_id = $1, pve_vmid = 101 WHERE id = $2`, conn, db01.ID); err != nil {
		t.Fatal(err)
	}
	v = drpApps(t, c, "")
	if len(v.Unplanned) != 1 {
		t.Fatalf("guests outside the plan: %+v", v.Unplanned)
	}
	if g := v.Unplanned[0]; g.Connection != "home" || g.VMID != 140 || g.Name != "windows" || g.Host != "pve1" || g.Type != "qemu" || !g.Running {
		t.Fatalf("the guest outside the plan: %+v", g)
	}
	if a := v.app(t, "db-prod"); len(a.Nodes) != 1 || a.Nodes[0].Host != "pve1" {
		t.Fatalf("db-prod on its host: %+v", a.Nodes)
	}

	// Without a session there is no plan to read.
	if s := e.client().do("GET", "/api/v1/drp/apps", nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("read without a session: %d", s)
	}

	// A viewer reads the plan but chooses nothing.
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	if got := drpApps(t, piet, ""); got.Open != 4 {
		t.Fatalf("viewer reads: %+v", got)
	}
	for what, s := range map[string]int{
		"set":    piet.do("PUT", appURL, choice, nil),
		"reset":  piet.do("DELETE", appURL, nil, nil),
		"accept": piet.do("POST", "/api/v1/drp/apps/accept", nil, nil),
	} {
		if s != http.StatusForbidden {
			t.Fatalf("viewer %s: %d", what, s)
		}
	}

	// What the form refuses.
	for what, body := range map[string]map[string]any{
		"nothing":      {},
		"no tier":      {"rto_minutes": 30, "rpo_hours": 4},
		"no rto":       {"tier": drp.Critical, "rpo_hours": 4},
		"no rpo":       {"tier": drp.Critical, "rto_minutes": 30},
		"unknown tier": {"tier": "urgent", "rto_minutes": 30, "rpo_hours": 4},
		"negative rto": {"tier": drp.Critical, "rto_minutes": -1, "rpo_hours": 4},
		"rto too long": {"tier": drp.Critical, "rto_minutes": drp.MaxRTOMinutes + 1, "rpo_hours": 4},
		"rpo too long": {"tier": drp.Critical, "rto_minutes": 30, "rpo_hours": drp.MaxRPOHours + 1},
	} {
		var er apiErr
		if s := c.do("PUT", appURL, body, &er); s != http.StatusBadRequest || er.Code != "invalid" || er.Message == "" {
			t.Fatalf("%s: %d %+v", what, s, er)
		}
	}
	for what, url := range map[string]string{
		"a node in a cluster": "/api/v1/drp/apps/node/" + web01.ID,
		"no such cluster":     "/api/v1/drp/apps/cluster/" + uuid.NewString(),
		"a cluster as a node": "/api/v1/drp/apps/node/" + web.ID,
		"an unknown kind":     "/api/v1/drp/apps/host/" + web.ID,
	} {
		var er apiErr
		if s := c.do("PUT", url, choice, &er); s != http.StatusNotFound || er.Code != "not_found" {
			t.Fatalf("set %s: %d %+v", what, s, er)
		}
		if s := c.do("DELETE", url, nil, &er); s != http.StatusNotFound || er.Code != "not_found" {
			t.Fatalf("reset %s: %d %+v", what, s, er)
		}
	}
	if s := c.do("PUT", "/api/v1/drp/apps/cluster/not-an-id", choice, nil); s != http.StatusBadRequest {
		t.Fatalf("an id that is none: %d", s)
	}
	if got := drpApps(t, c, ""); got.Open != 4 {
		t.Fatalf("what was refused was kept: %+v", got)
	}

	// An administrator chooses for the web cluster. The targets are those
	// of the cluster itself.
	var a drpAppView
	if s := c.do("PUT", appURL, choice, &a); s != http.StatusOK || a.Tier != drp.Critical || a.RTOMinutes != 30 || a.RPOHours != 4 || !a.chosen() || a.Proposal.Tier != drp.Important {
		t.Fatalf("set: %d %+v", s, a)
	}
	var rto, rpo *int
	if err := e.pool.QueryRow(ctx, `SELECT rto_target_minutes, rpo_target_hours FROM clusters WHERE id = $1`, web.ID).Scan(&rto, &rpo); err != nil || rto == nil || *rto != 30 || rpo == nil || *rpo != 4 {
		t.Fatalf("targets of the cluster: %v %v %v", rto, rpo, err)
	}
	// And the other way round: a target set on the page of the cluster is
	// the target in the plan.
	if s := c.do("PUT", "/api/v1/clusters/"+web.ID+"/recovery-targets", map[string]any{"rto_minutes": 45, "rpo_hours": 2}, nil); s != http.StatusOK {
		t.Fatalf("targets on the cluster: %d", s)
	}
	if a := drpApps(t, c, "").app(t, "web-prod"); a.RTOMinutes != 45 || a.RPOHours != 2 || a.Tier != drp.Critical || !a.chosen() {
		t.Fatalf("web-prod after the cluster page: %+v", a)
	}
	// A node without a cluster keeps its targets in the plan.
	nodeURL := "/api/v1/drp/apps/node/" + loose.ID
	if s := c.do("PUT", nodeURL, map[string]any{"tier": drp.Important, "rto_minutes": 0, "rpo_hours": 72}, &a); s != http.StatusOK ||
		a.Tier != drp.Important || a.RTOMinutes != 0 || a.RPOHours != 72 || !a.chosen() {
		t.Fatalf("set a node: %d %+v", s, a)
	}
	if got := drpApps(t, c, ""); got.Open != 2 || got.names() != "db-prod web-prod los01 app-test" {
		t.Fatalf("after choosing: %d open, %s", got.Open, got.names())
	}

	// Forgetting the choice shows the proposal again.
	if s := c.do("DELETE", nodeURL, nil, &a); s != http.StatusOK || a.Tier != drp.Deferrable || a.RTOMinutes != 4320 || a.chosen() {
		t.Fatalf("reset a node: %d %+v", s, a)
	}
	if s := c.do("DELETE", appURL, nil, &a); s != http.StatusOK || a.Tier != drp.Important || a.RTOMinutes != 240 || a.RPOHours != 26 || a.Chosen.RTO {
		t.Fatalf("reset a cluster: %d %+v", s, a)
	}
	if err := e.pool.QueryRow(ctx, `SELECT rto_target_minutes, rpo_target_hours FROM clusters WHERE id = $1`, web.ID).Scan(&rto, &rpo); err != nil || rto != nil || rpo != nil {
		t.Fatalf("targets of the cluster after reset: %v %v %v", rto, rpo, err)
	}

	// Accepting keeps every open proposal as it shows.
	if s := c.do("PUT", "/api/v1/drp/apps/cluster/"+test.ID, map[string]any{"tier": drp.Important, "rto_minutes": 600, "rpo_hours": 48}, nil); s != http.StatusOK {
		t.Fatalf("set app-test: %d", s)
	}
	var after drpAppsView
	if s := c.do("POST", "/api/v1/drp/apps/accept", nil, &after); s != http.StatusOK || after.Open != 0 || len(after.Apps) != 4 {
		t.Fatalf("accept: %d %+v", s, after)
	}
	if a := after.app(t, "app-test"); a.Tier != drp.Important || a.RTOMinutes != 600 || a.RPOHours != 48 {
		t.Fatalf("app-test after accept: %+v", a)
	}
	if a := after.app(t, "db-prod"); a.Tier != drp.Critical || a.RTOMinutes != 60 || a.RPOHours != 26 || !a.chosen() {
		t.Fatalf("db-prod after accept: %+v", a)
	}

	// Each change is a line in the log, with a sentence in both languages.
	for lang, word := range map[string]string{"nl": "Rampenplan", "en": "Disaster recovery plan"} {
		var audit struct {
			Items []struct {
				Action  string `json:"action"`
				Summary string `json:"summary"`
			} `json:"items"`
		}
		if s := c.do("GET", "/api/v1/audit?limit=100&lang="+lang, nil, &audit); s != http.StatusOK {
			t.Fatalf("audit: %d", s)
		}
		var got []string
		for _, it := range audit.Items {
			if strings.HasPrefix(it.Action, "drp.") {
				got = append(got, it.Action)
				if !strings.HasPrefix(it.Summary, word) {
					t.Fatalf("sentence of %s in %s: %q", it.Action, lang, it.Summary)
				}
			}
		}
		// Newest first: accept, app-test, two resets, the node, the cluster.
		want := "drp.proposals_accepted drp.app_updated drp.app_reset drp.app_reset drp.app_updated drp.app_updated"
		if strings.Join(got, " ") != want {
			t.Fatalf("log (%s): %v", lang, got)
		}
	}

	// Off again: the choices stay, the API goes.
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin off: %d", s)
	}
	if s := c.do("GET", "/api/v1/drp/apps", nil, nil); s != http.StatusNotFound {
		t.Fatalf("read with the plugin off again: %d", s)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM drp_apps`).Scan(&rows); err != nil || rows != 4 {
		t.Fatalf("rows after the plugin went off: %d %v", rows, err)
	}
}
