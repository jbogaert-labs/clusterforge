package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/drp"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type drpStoragesView struct {
	Storages []struct {
		ConnectionID string     `json:"connection_id"`
		Connection   string     `json:"connection"`
		Name         string     `json:"name"`
		Type         string     `json:"type"`
		Shared       bool       `json:"shared"`
		Hosts        []string   `json:"hosts"`
		Offsite      bool       `json:"offsite"`
		Immutable    bool       `json:"immutable"`
		Backups      int        `json:"backups"`
		Nodes        int        `json:"nodes"`
		Newest       *time.Time `json:"newest"`
	} `json:"storages"`
	Apps          int      `json:"apps"`
	AppsOffsite   int      `json:"apps_offsite"`
	AppsImmutable int      `json:"apps_immutable"`
	AppsLeftOut   int      `json:"apps_left_out"`
	Unread        []string `json:"unread"`
}

// lines says every storage in one line.
func (v drpStoragesView) lines() string {
	var out []string
	for _, st := range v.Storages {
		l := fmt.Sprintf("%s/%s %s", st.Connection, st.Name, st.Type)
		if st.Shared {
			l += " shared"
		}
		if len(st.Hosts) > 0 {
			l += " on " + strings.Join(st.Hosts, ",")
		}
		l += fmt.Sprintf(" backups=%d nodes=%d", st.Backups, st.Nodes)
		if st.Offsite {
			l += " off-site"
		}
		if st.Immutable {
			l += " immutable"
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// TestDisasterRecoveryStoragesAPI: where the backups stand is part of the
// plan. It is off with the plugin, everyone who is signed in reads it, only
// an administrator says what stands off-site, and the scenarios that take
// everything count with it.
func TestDisasterRecoveryStoragesAPI(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()

	var web cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web-prod", "name": "web-prod", "type": "nginx", "environment": "prod"}, &web)
	var web01, loose node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": web.ID}, &web01)
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "los01"}, &loose); s != http.StatusCreated {
		t.Fatalf("a node without a cluster: %d", s)
	}
	// web01 has a backup on the backup server and a copy of it on another
	// storage; los01 has one on the backup server only.
	conn := uuid.New()
	for _, q := range []string{
		`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at, backup_checked_at)
			VALUES ($1, 'home', 'https://pve.example.com:8006', 't', 'x', 'k', now(), now())`,
		`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
			($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{}', now()),
			($1, 'lxc/102', 'lxc', 'pve1', 102, 'web01', 'running', '{}', now()),
			($1, 'lxc/104', 'lxc', 'pve1', 104, 'los01', 'running', '{}', now()),
			($1, 'storage/pve1/pbs', 'storage', 'pve1', NULL, 'pbs', 'available', '{"shared": 1, "plugintype": "pbs"}', now()),
			($1, 'storage/pve1/pbs-away', 'storage', 'pve1', NULL, 'pbs-away', 'available', '{"shared": 1, "plugintype": "pbs"}', now())`,
		`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at) VALUES
			($1, 'pbs:backup/ct/102/a', 'pbs', 'pve1', 102, 'lxc', now() - interval '10 hours', 2147483648, 'ok', now()),
			($1, 'pbs-away:backup/ct/102/a', 'pbs-away', 'pve1', 102, 'lxc', now() - interval '10 hours', 2147483648, 'ok', now()),
			($1, 'pbs:backup/ct/104/a', 'pbs', 'pve1', 104, 'lxc', now() - interval '10 hours', 1073741824, '', now())`,
	} {
		if _, err := e.pool.Exec(ctx, q, conn); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for vmid, n := range map[int]node{102: web01, 104: loose} {
		if _, err := e.pool.Exec(ctx, `UPDATE nodes SET proxmox_id = $1, pve_vmid = $2, lifecycle = 'active' WHERE id = $3`, conn, vmid, n.ID); err != nil {
			t.Fatal(err)
		}
	}
	away := "/api/v1/drp/storages/" + conn.String() + "/pbs-away"
	both := map[string]any{"offsite": true, "immutable": true}

	// Off by default: the API is not there.
	for what, call := range map[string]func(out any) int{
		"read": func(out any) int { return c.do("GET", "/api/v1/drp/storages", nil, out) },
		"mark": func(out any) int { return c.do("PUT", away, both, out) },
	} {
		var off aiErr
		if s := call(&off); s != http.StatusNotFound || off.Error != "plugin_off" {
			t.Fatalf("%s with the plugin off: %d %+v", what, s, off)
		}
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	// The storages that hold backups. Nothing is marked yet.
	var v drpStoragesView
	if s := c.do("GET", "/api/v1/drp/storages", nil, &v); s != http.StatusOK || v.Unread == nil || len(v.Unread) != 0 {
		t.Fatalf("storages: %d %+v", s, v)
	}
	if got, want := v.lines(), "home/pbs pbs shared backups=2 nodes=2\nhome/pbs-away pbs shared backups=1 nodes=1"; got != want {
		t.Fatalf("storages:\n got %s\nwant %s", got, want)
	}
	if v.Apps != 2 || v.AppsOffsite != 0 || v.AppsImmutable != 0 || v.Storages[0].Hosts == nil || v.Storages[0].Newest == nil || v.Storages[0].ConnectionID != conn.String() {
		t.Fatalf("storages: %+v", v)
	}
	// So a fire takes every backup: nothing to put back, and all data gone.
	site := drpScenario(t, c, drp.ScenarioSite, "", "en")
	if got, want := site.steps(), `1 manual "Get new hardware" 4320m assumed =4320m
2 manual "Install Proxmox and connect the storage" 120m assumed ! =4440m
3 manual "Build web-prod again" [web-prod] {web01 rebuild no:here ?} ? ! =4440m+
4 manual "Build los01 again" [los01] {los01 rebuild no:here ?} ? ! =4440m+`; got != want {
		t.Fatalf("site, nothing marked:\n got %s\nwant %s", got, want)
	}
	if got, want := site.recovered(), "web-prod back=3@4440m+ whole=- rto=missed loss=all rpo=missed\nlos01 back=4@4440m+ whole=- rto=missed loss=all rpo=missed"; got != want {
		t.Fatalf("site, nothing marked:\n got %s\nwant %s", got, want)
	}
	if n := site.Recovery.Notes; len(n) == 0 || n[0] != "The plan knows no off-site backup at all and assumes that every backup is gone with the site. "+
		"If there is a copy elsewhere, say which storage that is on the tab Off-site." {
		t.Fatalf("site, nothing marked: %q", n)
	}

	// What cannot be marked says why.
	for what, c2 := range map[string]struct {
		path   string
		body   any
		status int
		code   string
	}{
		"a storage that is not there": {"/api/v1/drp/storages/" + conn.String() + "/tape", both, http.StatusNotFound, "not_found"},
		"a connection that is not":    {"/api/v1/drp/storages/" + uuid.NewString() + "/pbs-away", both, http.StatusNotFound, "not_found"},
		"a connection that is no id":  {"/api/v1/drp/storages/home/pbs-away", both, http.StatusBadRequest, "bad_request"},
		"half an answer":              {away, map[string]any{"offsite": true}, http.StatusBadRequest, "invalid"},
		"a word for a yes":            {away, map[string]any{"offsite": "yes", "immutable": true}, http.StatusBadRequest, "bad_request"},
		"no body":                     {away, nil, http.StatusBadRequest, "bad_request"},
	} {
		var er apiErr
		if s := c.do("PUT", c2.path, c2.body, &er); s != c2.status || er.Code != c2.code || er.Message == "" {
			t.Errorf("%s: %d %+v", what, s, er)
		}
	}
	var er apiErr
	if s := c.do("PUT", "/api/v1/drp/storages/"+conn.String()+"/tape?lang=en", both, &er); s != http.StatusNotFound || er.Message != "this storage with backups does not exist (any more)" {
		t.Errorf("an unknown storage in English: %d %+v", s, er)
	}
	if s := c.do("PUT", away+"?lang=en", map[string]any{"immutable": true}, &er); s != http.StatusBadRequest ||
		er.Message != "say whether the storage is off-site and whether it can be deleted from here" {
		t.Errorf("half an answer in English: %d %+v", s, er)
	}

	// Without a session there is nothing; a viewer reads and does not mark.
	if s := e.client().do("GET", "/api/v1/drp/storages", nil, nil); s != http.StatusUnauthorized {
		t.Errorf("without a session: %d", s)
	}
	if s := e.client().do("PUT", away, both, nil); s != http.StatusUnauthorized && s != http.StatusForbidden {
		t.Errorf("marking without a session: %d", s)
	}
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var seen drpStoragesView
	if s := piet.do("GET", "/api/v1/drp/storages", nil, &seen); s != http.StatusOK || len(seen.Storages) != 2 {
		t.Fatalf("viewer reads: %d %+v", s, seen)
	}
	if s := piet.do("PUT", away, both, nil); s != http.StatusForbidden {
		t.Fatalf("viewer marks: %d", s)
	}
	var rows, logged int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM drp_storages), (SELECT count(*) FROM events WHERE action LIKE 'drp.%')`).Scan(&rows, &logged); err != nil || rows != 0 || logged != 0 {
		t.Fatalf("reading and refusals wrote %d rows and %d events: %v", rows, logged, err)
	}

	// The copy stands elsewhere, and a server here can still delete it.
	if s := c.do("PUT", away, map[string]any{"offsite": true, "immutable": false}, &v); s != http.StatusOK {
		t.Fatalf("mark off-site: %d", s)
	}
	if got, want := v.lines(), "home/pbs pbs shared backups=2 nodes=2\nhome/pbs-away pbs shared backups=1 nodes=1 off-site"; got != want {
		t.Fatalf("marked off-site:\n got %s\nwant %s", got, want)
	}
	if v.Apps != 2 || v.AppsOffsite != 1 || v.AppsImmutable != 0 {
		t.Fatalf("marked off-site: %+v", v)
	}
	// After a fire web01 comes back from it, and loses what changed since
	// that copy; los01 has no copy and is built again.
	site = drpScenario(t, c, drp.ScenarioSite, "", "en")
	if got, want := site.steps(), `1 manual "Get new hardware" 4320m assumed =4320m
2 manual "Install Proxmox and connect the storage" 120m assumed ! =4440m
3 manual "Connect the off-site copy of the backups" 30m assumed ! =4470m
4 restore "Restore web-prod from the off-site copy" [web-prod] {web01 restore from pbs-away ?} ? ! @backups =4470m+
5 manual "Build los01 again" [los01] {los01 rebuild no:here ?} ? ! =4470m+`; got != want {
		t.Fatalf("site, marked:\n got %s\nwant %s", got, want)
	}
	if got, want := site.recovered(), "web-prod back=4@4470m+ whole=- rto=missed loss=backup:10h rpo=met\nlos01 back=5@4470m+ whole=- rto=missed loss=all rpo=missed"; got != want {
		t.Fatalf("site, marked:\n got %s\nwant %s", got, want)
	}
	if st := site.Recovery.Steps; st[2].Detail != "The off-site backups are on pbs-away: make that storage reachable for the new hosts." || !st[3].Nodes[0].Offsite {
		t.Fatalf("site, marked: %+v", st)
	}
	// Ransomware: the plan does not count on a copy that can be deleted
	// from here.
	if got := drpScenario(t, c, drp.ScenarioRansomware, "", "en"); !strings.Contains(got.steps(), "{web01 restore no:exposed ?}") || strings.Contains(got.steps(), "pbs-away") ||
		got.Recovery.Notes[0] != "The plan knows of no backup that a server here cannot delete: what is left after ransomware cannot be said. "+
			"Say on the tab Off-site which storage cannot be deleted from here." {
		t.Fatalf("ransomware, off-site only:\n%s\n%q", got.steps(), got.Recovery.Notes)
	}
	// The other side fetches the backups itself: that copy is left.
	if s := c.do("PUT", away, both, &v); s != http.StatusOK || v.AppsImmutable != 1 || !v.Storages[1].Immutable {
		t.Fatalf("mark immutable: %d %+v", s, v)
	}
	got := drpScenario(t, c, drp.ScenarioRansomware, "", "en")
	if !strings.Contains(got.steps(), `restore "Restore web-prod from a backup from before the infection" [web-prod] {web01 restore from pbs-away ?}`) ||
		!strings.Contains(got.recovered(), "loss=backup:10h rpo=met") ||
		got.Recovery.Notes[0] != "The data loss counts from the newest backup that is left. If the infection began earlier, an older one goes back and more is gone." {
		t.Fatalf("ransomware, immutable:\n%s\n%s\n%q", got.steps(), got.recovered(), got.Recovery.Notes)
	}
	// A node that is broken by itself still comes back from the backup
	// here: it is as new, and nearer.
	if got := drpScenario(t, c, drp.ScenarioNode, "node:"+web01.ID, ""); !strings.Contains(got.steps(), "{web01 restore from pbs ?}") {
		t.Fatalf("a node by itself:\n%s", got.steps())
	}

	// Each change is a line in the log, with a sentence in both languages.
	for lang, want := range map[string]string{
		"nl": "Rampenplan: opslag pbs-away van home staat buitenshuis en is van hieruit niet te wissen | Rampenplan: opslag pbs-away van home staat buitenshuis en is van hieruit te wissen",
		"en": "Disaster recovery plan: storage pbs-away of home is off-site and cannot be deleted from here | Disaster recovery plan: storage pbs-away of home is off-site and can be deleted from here",
	} {
		var audit struct {
			Items []struct {
				Action  string `json:"action"`
				Summary string `json:"summary"`
			} `json:"items"`
		}
		if s := c.do("GET", "/api/v1/audit?limit=100&lang="+lang, nil, &audit); s != http.StatusOK {
			t.Fatalf("audit: %d", s)
		}
		var lines []string
		for _, it := range audit.Items {
			if it.Action == "drp.storage_updated" {
				lines = append(lines, it.Summary)
			}
		}
		if strings.Join(lines, " | ") != want {
			t.Fatalf("log (%s): %q", lang, lines)
		}
	}

	// With the plugin off again the storages are gone; what was said stays.
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin off: %d", s)
	}
	var off aiErr
	if s := c.do("GET", "/api/v1/drp/storages", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("storages with the plugin off again: %d %+v", s, off)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM drp_storages WHERE offsite AND immutable`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("after the plugin went off: %d rows, %v", rows, err)
	}
}
