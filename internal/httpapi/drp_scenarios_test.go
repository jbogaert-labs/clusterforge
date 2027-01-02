package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/drp"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

type drpTargetView struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Host  string `json:"host"`
	Group string `json:"group"`
}

type drpScenariosView struct {
	Scenarios []struct {
		Key         string          `json:"key"`
		NeedsTarget bool            `json:"needs_target"`
		Targets     []drpTargetView `json:"targets"`
	} `json:"scenarios"`
	Notes []string `json:"notes"`
}

// targets says in one line what a scenario offers.
func (v drpScenariosView) targets(key string) string {
	for _, sc := range v.Scenarios {
		if sc.Key != key {
			continue
		}
		var out []string
		for _, t := range sc.Targets {
			name := t.Name
			if t.Host != "" {
				name += "@" + t.Host
			}
			if t.Group != "" {
				name = t.Group + "/" + name
			}
			out = append(out, strings.TrimSpace(t.Kind+" "+name))
		}
		return strings.Join(out, ", ")
	}
	return "no scenario " + key
}

type drpMomentView struct {
	Step    int  `json:"step"`
	Minutes int  `json:"minutes"`
	Open    bool `json:"open"`
}

func (m *drpMomentView) String() string {
	if m == nil {
		return "-"
	}
	s := fmt.Sprintf("%d@%dm", m.Step, m.Minutes)
	if m.Open {
		s += "+"
	}
	return s
}

type drpStepView struct {
	Nr     int    `json:"nr"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Apps   []struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"apps"`
	Nodes []struct {
		ID        string     `json:"id"`
		Hostname  string     `json:"hostname"`
		How       string     `json:"how"`
		Host      string     `json:"host"`
		BackupAt  *time.Time `json:"backup_at"`
		Storage   string     `json:"storage"`
		SizeBytes int64      `json:"size_bytes"`
		Verify    string     `json:"verify"`
		Offsite   bool       `json:"offsite"`
		NoBackup  string     `json:"no_backup"`
		Minutes   int        `json:"minutes"`
		Unknown   bool       `json:"unknown"`
		AtLeast   bool       `json:"at_least"`
		Basis     string     `json:"basis"`
		CheckedAt *time.Time `json:"checked_at"`
	} `json:"nodes"`
	Minutes int    `json:"minutes"`
	Unknown bool   `json:"unknown"`
	Basis   string `json:"basis"`
	Changes bool   `json:"changes"`
	Page    string `json:"page"`
	After   int    `json:"after"`
	Open    bool   `json:"open"`
}

type drpRecoveryView struct {
	Steps       []drpStepView `json:"steps"`
	Minutes     int           `json:"minutes"`
	Open        bool          `json:"open"`
	Assumptions []string      `json:"assumptions"`
	Notes       []string      `json:"notes"`
}

type drpOutcomeView struct {
	Scenario string         `json:"scenario"`
	Target   *drpTargetView `json:"target"`
	Apps     []struct {
		Key        string `json:"key"`
		Name       string `json:"name"`
		Slug       string `json:"slug"`
		Tier       string `json:"tier"`
		RTOMinutes int    `json:"rto_minutes"`
		RPOHours   int    `json:"rpo_hours"`
		Recovery   *struct {
			Back      *drpMomentView `json:"back"`
			Whole     *drpMomentView `json:"whole"`
			RTO       string         `json:"rto"`
			Loss      string         `json:"loss"`
			LossHours float64        `json:"loss_hours"`
			RPO       string         `json:"rpo"`
		} `json:"recovery"`
		State     string `json:"state"`
		Returns   string `json:"returns"`
		After     string `json:"after"`
		Reason    string `json:"reason"`
		Nodes     int    `json:"nodes"`
		NodesDown []struct {
			Hostname    string `json:"hostname"`
			Reason      string `json:"reason"`
			RestartHost string `json:"restart_host"`
		} `json:"nodes_down"`
		Services []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			Reason string `json:"reason"`
		} `json:"services"`
	} `json:"apps"`
	Down     int `json:"down"`
	Degraded int `json:"degraded"`
	Working  int `json:"working"`
	Guests   []struct {
		Connection string `json:"connection"`
		VMID       int    `json:"vmid"`
		Name       string `json:"name"`
		Host       string `json:"host"`
		Type       string `json:"type"`
		Running    bool   `json:"running"`
		Reason     string `json:"reason"`
	} `json:"guests"`
	Self     string           `json:"self"`
	Lost     []string         `json:"lost"`
	Notes    []string         `json:"notes"`
	Recovery *drpRecoveryView `json:"recovery"`
}

// steps says every step of the recovery in one line.
func (v drpOutcomeView) steps() string {
	var out []string
	for _, st := range v.Recovery.Steps {
		l := fmt.Sprintf("%d %s %q", st.Nr, st.Kind, st.Title)
		var apps []string
		for _, a := range st.Apps {
			apps = append(apps, a.Name)
		}
		if len(apps) > 0 {
			l += " [" + strings.Join(apps, " ") + "]"
		}
		for _, n := range st.Nodes {
			l += " {" + n.Hostname + " " + n.How
			switch {
			case n.BackupAt != nil:
				l += " from " + n.Storage
			case n.NoBackup != "":
				l += " no:" + n.NoBackup
			}
			switch {
			case n.Minutes > 0:
				l += fmt.Sprintf(" %dm %s", n.Minutes, n.Basis)
			case n.Unknown:
				l += " ?"
			}
			l += "}"
		}
		switch {
		case st.Minutes > 0:
			l += fmt.Sprintf(" %dm %s", st.Minutes, st.Basis)
		case st.Unknown:
			l += " ?"
		}
		if st.Changes {
			l += " !"
		}
		if st.Page != "" {
			l += " @" + st.Page
		}
		l += fmt.Sprintf(" =%dm", st.After)
		if st.Open {
			l += "+"
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// recovered says per app that does not keep working when it is back and
// what data is gone.
func (v drpOutcomeView) recovered() string {
	var out []string
	for _, a := range v.Apps {
		r := a.Recovery
		if r == nil {
			continue
		}
		l := fmt.Sprintf("%s back=%s whole=%s rto=%s loss=%s", a.Name, r.Back, r.Whole, r.RTO, r.Loss)
		if r.Loss == drp.LossBackup {
			l += fmt.Sprintf(":%gh", r.LossHours)
		}
		out = append(out, l+" rpo="+r.RPO)
	}
	return strings.Join(out, "\n")
}

// lines says per app that does not keep working what happens to it.
func (v drpOutcomeView) lines() string {
	var out []string
	for _, a := range v.Apps {
		if a.State == drp.StateWorking {
			continue
		}
		l := a.Name + " " + a.State
		if a.Returns != "" {
			l += " (" + a.Returns + "→" + a.After + ")"
		}
		var nodes []string
		for _, n := range a.NodesDown {
			nodes = append(nodes, strings.TrimSuffix(n.Hostname+": "+n.Reason, ": "))
		}
		if len(nodes) > 0 {
			l += fmt.Sprintf(" [%d/%d %s]", len(nodes), a.Nodes, strings.Join(nodes, " | "))
		}
		for _, s := range a.Services {
			l += " {" + s.Name + " " + s.State + ": " + s.Reason + "}"
		}
		if a.Reason != "" {
			l += ": " + a.Reason
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func drpScenario(t *testing.T, c *client, scenario, target, lang string) drpOutcomeView {
	t.Helper()
	q := url.Values{}
	if target != "" {
		q.Set("target", target)
	}
	if lang != "" {
		q.Set("lang", lang)
	}
	var v drpOutcomeView
	if s := c.do("GET", "/api/v1/drp/scenarios/"+scenario+"?"+q.Encode(), nil, &v); s != http.StatusOK {
		t.Fatalf("scenario %s %s: %d", scenario, target, s)
	}
	if v.Scenario != scenario || v.Down+v.Degraded+v.Working != len(v.Apps) || v.Guests == nil || v.Lost == nil || v.Notes == nil {
		t.Fatalf("scenario %s %s: %+v", scenario, target, v)
	}
	// The recovery is always there, and a list is never null: the page reads
	// them without asking.
	if v.Recovery == nil || v.Recovery.Steps == nil || v.Recovery.Notes == nil {
		t.Fatalf("scenario %s %s: recovery %+v", scenario, target, v.Recovery)
	}
	for i, st := range v.Recovery.Steps {
		if st.Nr != i+1 || st.Title == "" || st.Apps == nil || st.Nodes == nil {
			t.Fatalf("scenario %s %s: step %d: %+v", scenario, target, i+1, st)
		}
	}
	for _, a := range v.Apps {
		if (a.Recovery == nil) != (a.State == drp.StateWorking) {
			t.Fatalf("scenario %s %s: recovery of %s, which is %s: %+v", scenario, target, a.Name, a.State, a.Recovery)
		}
	}
	return v
}

// TestDisasterRecoveryScenariosAPI: the scenarios are part of the plan. They
// are off with the plugin, everyone who is signed in reads them, and working
// one out changes nothing.
func TestDisasterRecoveryScenariosAPI(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()

	var web, db cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web-prod", "name": "web-prod", "type": "nginx", "environment": "prod"}, &web)
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "db-prod", "name": "db-prod", "type": "generic", "environment": "prod"}, &db)
	var web01, db01, db02, loose node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": web.ID}, &web01)
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "db01", "cluster_id": db.ID}, &db01)
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "db02", "cluster_id": db.ID}, &db02)
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "los01"}, &loose); s != http.StatusCreated {
		t.Fatalf("a node without a cluster: %d", s)
	}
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
	// Two Proxmox hosts: web01 and db01 on pve1 next to a VM without a
	// node, db02 on pve2.
	conn := uuid.New()
	for _, q := range []string{
		`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at) VALUES ($1, 'home', 'https://pve.example.com:8006', 't', 'x', 'k', now())`,
		`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
			($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{}', now()),
			($1, 'node/pve2', 'node', 'pve2', NULL, 'pve2', 'online', '{}', now()),
			($1, 'lxc/101', 'lxc', 'pve1', 101, 'db01', 'running', '{}', now()),
			($1, 'lxc/102', 'lxc', 'pve1', 102, 'web01', 'running', '{}', now()),
			($1, 'lxc/103', 'lxc', 'pve2', 103, 'db02', 'running', '{}', now()),
			($1, 'qemu/140', 'qemu', 'pve1', 140, 'windows', 'running', '{}', now())`,
	} {
		if _, err := e.pool.Exec(ctx, q, conn); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for vmid, n := range map[int]node{101: db01, 102: web01, 103: db02} {
		if _, err := e.pool.Exec(ctx, `UPDATE nodes SET proxmox_id = $1, pve_vmid = $2, lifecycle = 'active' WHERE id = $3`, conn, vmid, n.ID); err != nil {
			t.Fatal(err)
		}
	}
	pve1 := topo.HostKey(conn, "pve1")

	// Off by default: the API is not there.
	for what, path := range map[string]string{"the list": "/api/v1/drp/scenarios", "a scenario": "/api/v1/drp/scenarios/power"} {
		var off aiErr
		if s := c.do("GET", path, nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
			t.Fatalf("%s with the plugin off: %d %+v", what, s, off)
		}
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	// Nine scenarios, each with what can fail in it.
	var list drpScenariosView
	if s := c.do("GET", "/api/v1/drp/scenarios", nil, &list); s != http.StatusOK || len(list.Scenarios) != 9 || list.Notes == nil {
		t.Fatalf("scenarios: %d %+v", s, list)
	}
	for i, key := range drp.ScenarioKeys {
		if sc := list.Scenarios[i]; sc.Key != key || sc.Targets == nil {
			t.Fatalf("scenario %d: %+v, want %s", i, sc, key)
		}
	}
	for key, want := range map[string]string{
		drp.ScenarioNode:     "node db-prod/db01, node db-prod/db02, node web-prod/web01, node los01/los01",
		drp.ScenarioHost:     "host home/pve1, host home/pve2",
		drp.ScenarioStorage:  "",
		drp.ScenarioDatabase: "database db-prod, app web-prod, app los01",
		drp.ScenarioNetwork:  "network",
		drp.ScenarioPower:    "",
	} {
		if got := list.targets(key); got != want {
			t.Errorf("targets of %s:\n got %s\nwant %s", key, got, want)
		}
	}

	// A host: the only node of the web cluster is on it, and one of the two
	// nodes of the database. The VM without a node goes down with it.
	out := drpScenario(t, c, drp.ScenarioHost, pve1, "")
	if got, want := out.lines(), "web-prod down [1/1 web01: draait op pve1]\ndb-prod degraded [1/2 db01: draait op pve1]"; got != want {
		t.Fatalf("pve1:\n got %s\nwant %s", got, want)
	}
	if out.Down != 1 || out.Degraded != 1 || out.Working != 1 || len(out.Lost) != 1 || len(out.Notes) != 0 || out.Self != "" {
		t.Fatalf("pve1: %+v", out)
	}
	if tg := out.Target; tg == nil || tg.Key != pve1 || tg.Kind != drp.TargetHost || tg.Name != "pve1" || tg.Group != "home" {
		t.Fatalf("pve1: target %+v", out.Target)
	}
	if len(out.Guests) != 1 || out.Guests[0].Name != "windows" || out.Guests[0].VMID != 140 || out.Guests[0].Type != "qemu" || out.Guests[0].Reason != "draait op pve1" {
		t.Fatalf("pve1: guests %+v", out.Guests)
	}
	// The outcome carries the importance and the target of the plan.
	if a := out.Apps[0]; a.Name != "web-prod" || a.Tier != drp.Important || a.RTOMinutes != 240 || a.Key != "cluster:"+web.ID {
		t.Fatalf("pve1: web-prod %+v", a)
	}
	// On an English screen every sentence reads in English.
	en := drpScenario(t, c, drp.ScenarioHost, pve1, "en")
	if got, want := en.lines(), "web-prod down [1/1 web01: runs on pve1]\ndb-prod degraded [1/2 db01: runs on pve1]"; got != want {
		t.Fatalf("pve1 in English:\n got %s\nwant %s", got, want)
	}
	if en.Guests[0].Reason != "runs on pve1" || en.Lost[0] != "What was only on the local storage of this host: gone until the host is repaired, and for good if its disks are broken." {
		t.Fatalf("pve1 in English: %+v %q", en.Guests, en.Lost)
	}

	// The recovery of the host. The backups of the connection were never
	// read, so the plan does not say which backup is put back, and nobody
	// timed a restore, so it gives no duration. The app that is down comes
	// first; the one that works on its other node is made whole after it.
	if got, want := out.steps(), `1 check "Kijk of pve1 snel terug te krijgen is" =0m
2 restore "Zet web-prod terug uit de back-up" [web-prod] {web01 restore no:unread ?} ? ! @backups =0m+
3 restore "Maak db-prod weer volledig" [db-prod] {db01 restore no:unread ?} ? ! @backups =0m+`; got != want {
		t.Fatalf("pve1, the steps:\n got %s\nwant %s", got, want)
	}
	if got, want := out.recovered(), "web-prod back=2@0m+ whole=- rto=unknown loss=unknown rpo=unknown\ndb-prod back=- whole=3@0m+ rto= loss=none rpo=met"; got != want {
		t.Fatalf("pve1, the apps:\n got %s\nwant %s", got, want)
	}
	if r := out.Recovery; r.Minutes != 0 || !r.Open || len(r.Notes) != 4 || r.Steps[1].Detail != "Op een andere host: pve1 is stuk." {
		t.Fatalf("pve1, the recovery: %+v", r)
	}
	// A cluster is named as the documentation names it, so the page can link
	// its runbook; a node without a cluster has no such name.
	if a := out.Apps[0]; a.Slug != "web-prod" || a.RPOHours != 26 {
		t.Fatalf("pve1: web-prod %+v", a)
	}
	if a := out.Apps[2]; a.Name != "los01" || a.Slug != "" {
		t.Fatalf("pve1: los01 %+v", a)
	}
	if got, want := en.steps(), `1 check "See whether pve1 can be brought back quickly" =0m
2 restore "Restore web-prod from the backup" [web-prod] {web01 restore no:unread ?} ? ! @backups =0m+
3 restore "Make db-prod whole again" [db-prod] {db01 restore no:unread ?} ? ! @backups =0m+`; got != want {
		t.Fatalf("pve1 in English, the steps:\n got %s\nwant %s", got, want)
	}
	if r := en.Recovery; r.Steps[0].Detail != "If the host starts again and its disks are intact, everything comes back as it was, without data loss. Otherwise go on with the steps below." ||
		r.Steps[1].Detail != "On another host: pve1 is broken." ||
		strings.Join(r.Notes, " | ") != "The plan counts on room elsewhere to restore to. | After that: repair or replace the host and spread the guests again. | "+
			"What runs outside the plan is not in these steps. | The recovery time of 2 nodes was never measured: a backup check measures it, and for a container a restore test in Proxmox." {
		t.Fatalf("pve1 in English, the recovery: %+v", r)
	}

	// With the backups read and a backup check that timed the restore, the
	// plan says which backup is put back and how long that takes. The newest
	// backup of web01 is on the local storage of the host that fails, so the
	// one on the backup server counts.
	for _, q := range []string{
		`UPDATE proxmox_connections SET backup_checked_at = now() WHERE id = $1`,
		`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
			($1, 'storage/pve1/local', 'storage', 'pve1', NULL, 'local', 'available', '{"plugintype": "dir"}', now()),
			($1, 'storage/pve1/pbs', 'storage', 'pve1', NULL, 'pbs', 'available', '{"shared": 1, "plugintype": "pbs"}', now())`,
		`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at) VALUES
			($1, 'local:backup/vzdump-lxc-102-a.tar.zst', 'local', 'pve1', 102, 'lxc', now() - interval '2 hours', 1073741824, '', now()),
			($1, 'pbs:backup/ct/102/a', 'pbs', 'pve1', 102, 'lxc', now() - interval '30 hours', 2147483648, 'ok', now())`,
	} {
		if _, err := e.pool.Exec(ctx, q, conn); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO test_runs (kind, node_id, hostname, definition, result, measurements, finished_at)
		VALUES ('backup.verify', $1, 'web01', '{}', 'pass', '{"restore_seconds": 400, "boot_seconds": 45}', now() - interval '3 days')`, web01.ID); err != nil {
		t.Fatal(err)
	}
	out = drpScenario(t, c, drp.ScenarioHost, pve1, "en")
	if got, want := out.steps(), `1 check "See whether pve1 can be brought back quickly" =0m
2 restore "Restore web-prod from the backup" [web-prod] {web01 restore from pbs 8m measured} 8m measured ! @backups =8m
3 manual "Make db-prod whole again" [db-prod] {db01 rebuild no:none ?} ? ! =8m+`; got != want {
		t.Fatalf("pve1 with backups, the steps:\n got %s\nwant %s", got, want)
	}
	// Eight minutes is within the four hours of an important app, and a
	// backup of 30 hours is older than the 26 hours it may lose.
	if got, want := out.recovered(), "web-prod back=2@8m whole=- rto=met loss=backup:30h rpo=missed\ndb-prod back=- whole=3@8m+ rto= loss=none rpo=met"; got != want {
		t.Fatalf("pve1 with backups, the apps:\n got %s\nwant %s", got, want)
	}
	if n := out.Recovery.Steps[1].Nodes[0]; n.ID != web01.ID || n.SizeBytes != 2147483648 || n.Verify != "ok" || n.CheckedAt == nil || n.BackupAt == nil {
		t.Fatalf("pve1 with backups: web01 %+v", n)
	}
	// The node broken by itself keeps the backup that stands on its host.
	if got, want := drpScenario(t, c, drp.ScenarioNode, topo.NodeKey(uuid.MustParse(web01.ID)), "").steps(),
		`1 restore "Zet web-prod terug uit de back-up" [web-prod] {web01 restore from local 8m measured} 8m measured ! @backups =8m`; got != want {
		t.Fatalf("web01, the steps:\n got %s\nwant %s", got, want)
	}
	// The power: the outage itself has no duration, so every time is a
	// minimum and no target is met for sure.
	power := drpScenario(t, c, drp.ScenarioPower, "", "en")
	if got, want := power.steps(), `1 wait "Wait until the power is back" ? =0m+
2 manual "Start the hosts and the storage" 15m assumed ! =15m+
3 check "Check the apps in this order" [db-prod web-prod los01] =15m+`; got != want {
		t.Fatalf("power, the steps:\n got %s\nwant %s", got, want)
	}
	if got, want := power.recovered(), "db-prod back=2@15m+ whole=- rto=unknown loss=none rpo=met\nweb-prod back=2@15m+ whole=- rto=unknown loss=none rpo=met\n"+
		"los01 back=2@15m+ whole=- rto=unknown loss=none rpo=met"; got != want {
		t.Fatalf("power, the apps:\n got %s\nwant %s", got, want)
	}

	// Damaged data: the database is down whatever its nodes do, and the web
	// cluster that needs it waits for it.
	out = drpScenario(t, c, drp.ScenarioDatabase, "cluster:"+db.ID, "en")
	if got, want := out.lines(), "db-prod down: the data is damaged: replication copies the error to every node, so another node or HA does not help\n"+
		"web-prod down (follows→working) {nginx down: depends hard on mariadb in db-prod · manual}"; got != want {
		t.Fatalf("database:\n got %s\nwant %s", got, want)
	}
	if out.Target.Kind != drp.TargetDatabase || out.Working != 1 || out.Lost[0] != "The data of the app since its last usable backup." {
		t.Fatalf("database: %+v", out)
	}

	// The power takes everything, also what is outside the plan.
	out = drpScenario(t, c, drp.ScenarioPower, "", "")
	if got, want := out.lines(), "db-prod down [2/2 db01 | db02]: de stroom is weg: alles op deze locatie valt tegelijk uit\n"+
		"web-prod down [1/1 web01]: de stroom is weg: alles op deze locatie valt tegelijk uit\n"+
		"los01 down [1/1 los01]: de stroom is weg: alles op deze locatie valt tegelijk uit"; got != want {
		t.Fatalf("power:\n got %s\nwant %s", got, want)
	}
	if out.Target != nil || out.Self != drp.StateDown || len(out.Guests) != 1 || len(out.Lost) != 1 || len(out.Notes) != 1 {
		t.Fatalf("power: %+v", out)
	}
	// The whole network needs no part of Proxmox.
	if out = drpScenario(t, c, drp.ScenarioNetwork, drp.NetworkAll, ""); out.Down != 3 || out.Apps[0].Returns != drp.ReturnsFollows || out.Target.Kind != drp.TargetNetwork {
		t.Fatalf("network: %+v", out)
	}
	// Nobody said where ClusterForge runs: the scenario says so.
	out = drpScenario(t, c, drp.ScenarioSelf, "", "en")
	if out.Working != 3 || len(out.Lost) != 3 || len(out.Notes) != 1 || !strings.HasPrefix(out.Notes[0], "ClusterForge does not know where it runs itself") {
		t.Fatalf("self: %+v", out)
	}

	// What cannot be worked out says why.
	for what, c2 := range map[string]struct {
		path   string
		status int
		code   string
	}{
		"an unknown scenario":          {"/api/v1/drp/scenarios/flood", http.StatusNotFound, "not_found"},
		"a host without saying which":  {"/api/v1/drp/scenarios/host", http.StatusBadRequest, "invalid"},
		"an empty target":              {"/api/v1/drp/scenarios/node?target=", http.StatusBadRequest, "invalid"},
		"a host that is not there":     {"/api/v1/drp/scenarios/host?target=" + url.QueryEscape(topo.HostKey(conn, "pve9")), http.StatusNotFound, "not_found"},
		"a host where a node is asked": {"/api/v1/drp/scenarios/node?target=" + url.QueryEscape(pve1), http.StatusNotFound, "not_found"},
		"a node in a cluster as app":   {"/api/v1/drp/scenarios/database?target=node:" + web01.ID, http.StatusNotFound, "not_found"},
		"a target that is no key":      {"/api/v1/drp/scenarios/storage?target=" + url.QueryEscape("'; DROP TABLE nodes; --"), http.StatusNotFound, "not_found"},
	} {
		var er apiErr
		if s := c.do("GET", c2.path, nil, &er); s != c2.status || er.Code != c2.code || er.Message == "" {
			t.Errorf("%s: %d %+v", what, s, er)
		}
	}
	var er apiErr
	if s := c.do("GET", "/api/v1/drp/scenarios/flood?lang=en", nil, &er); s != http.StatusNotFound || er.Message != "this scenario does not exist" {
		t.Errorf("an unknown scenario in English: %d %+v", s, er)
	}
	// A target is ignored where none is asked.
	if out = drpScenario(t, c, drp.ScenarioSite, pve1, ""); out.Target != nil || out.Down != 3 {
		t.Errorf("site with a target: %+v", out)
	}
	// There is nothing to change: a scenario is only read.
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if s := c.do(method, "/api/v1/drp/scenarios/power", map[string]any{}, nil); s != http.StatusMethodNotAllowed {
			t.Errorf("%s on a scenario: %d", method, s)
		}
	}

	// Without a session there is nothing to read; a viewer reads it all.
	for _, path := range []string{"/api/v1/drp/scenarios", "/api/v1/drp/scenarios/power"} {
		if s := e.client().do("GET", path, nil, nil); s != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", path, s)
		}
	}
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var seen drpScenariosView
	if s := piet.do("GET", "/api/v1/drp/scenarios", nil, &seen); s != http.StatusOK || len(seen.Scenarios) != 9 {
		t.Fatalf("viewer reads the list: %d", s)
	}
	if got := drpScenario(t, piet, drp.ScenarioHost, pve1, ""); got.Down != 1 || got.Degraded != 1 {
		t.Fatalf("viewer reads a scenario: %+v", got)
	}

	// Working scenarios out kept nothing and logged nothing.
	var rows, logged int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM drp_apps), (SELECT count(*) FROM events WHERE action LIKE 'drp.%')`).Scan(&rows, &logged); err != nil || rows != 0 || logged != 0 {
		t.Fatalf("scenarios wrote %d rows and %d events: %v", rows, logged, err)
	}

	// With the plugin off again the scenarios are gone.
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin off: %d", s)
	}
	var off aiErr
	if s := c.do("GET", "/api/v1/drp/scenarios/power", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("a scenario with the plugin off again: %d %+v", s, off)
	}
}
