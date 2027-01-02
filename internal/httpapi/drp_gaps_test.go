package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/drp"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type drpGapsView struct {
	Apps []struct {
		Key      string `json:"key"`
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Slug     string `json:"slug"`
		Tier     string `json:"tier"`
		RPOHours int    `json:"rpo_hours"`
		LeftOut  bool   `json:"left_out"`
		Gaps     []struct {
			Kind  string   `json:"kind"`
			Code  string   `json:"code"`
			Nodes []string `json:"nodes"`
			Hosts []string `json:"hosts"`
			Hours float64  `json:"hours"`
		} `json:"gaps"`
	} `json:"apps"`
	WithGaps       int      `json:"with_gaps"`
	RPO            int      `json:"rpo"`
	Test           int      `json:"test"`
	Offsite        int      `json:"offsite"`
	Host           int      `json:"host"`
	TestDays       int      `json:"test_days"`
	StoragesMarked bool     `json:"storages_marked"`
	Notes          []string `json:"notes"`
}

// lines says the gaps of every app in one line.
func (v drpGapsView) lines() string {
	var out []string
	for _, a := range v.Apps {
		l := a.Name + ":"
		for _, g := range a.Gaps {
			l += fmt.Sprintf(" %s/%s[%s]", g.Kind, g.Code, strings.Join(g.Nodes, ","))
			if len(g.Hosts) > 0 {
				l += "@" + strings.Join(g.Hosts, ",")
			}
			if g.Hours > 0 {
				l += fmt.Sprintf("=%.0fh", g.Hours)
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func (v drpGapsView) counts() string {
	return fmt.Sprintf("%d apps, %d with gaps: rpo %d, test %d, offsite %d, host %d", len(v.Apps), v.WithGaps, v.RPO, v.Test, v.Offsite, v.Host)
}

// TestDisasterRecoveryGapsAPI: what is missing for every app is part of the
// plan. It is off with the plugin, everyone who is signed in reads it, and
// reading it changes nothing.
func TestDisasterRecoveryGapsAPI(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()

	var web cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web-prod", "name": "web-prod", "type": "nginx", "environment": "prod"}, &web)
	var web01, web02, loose node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": web.ID}, &web01)
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web02", "cluster_id": web.ID}, &web02)
	if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "los01"}, &loose); s != http.StatusCreated {
		t.Fatalf("a node without a cluster: %d", s)
	}
	// web01 has a backup every two days on the backup server and a copy of
	// the newest on another storage. web02 has an old one on the disk of
	// its host, and los01 has none.
	conn := uuid.New()
	for _, q := range []string{
		`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at, backup_checked_at)
			VALUES ($1, 'home', 'https://pve.example.com:8006', 't', 'x', 'k', now(), now())`,
		`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
			($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{}', now()),
			($1, 'lxc/102', 'lxc', 'pve1', 102, 'web01', 'running', '{}', now()),
			($1, 'lxc/103', 'lxc', 'pve1', 103, 'web02', 'running', '{}', now()),
			($1, 'lxc/104', 'lxc', 'pve1', 104, 'los01', 'running', '{}', now()),
			($1, 'storage/pve1/local', 'storage', 'pve1', NULL, 'local', 'available', '{"shared": 0, "plugintype": "dir"}', now()),
			($1, 'storage/pve1/pbs', 'storage', 'pve1', NULL, 'pbs', 'available', '{"shared": 1, "plugintype": "pbs"}', now()),
			($1, 'storage/pve1/pbs-away', 'storage', 'pve1', NULL, 'pbs-away', 'available', '{"shared": 1, "plugintype": "pbs"}', now())`,
		`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at) VALUES
			($1, 'pbs:backup/ct/102/a', 'pbs', 'pve1', 102, 'lxc', now() - interval '10 hours', 2147483648, 'ok', now()),
			($1, 'pbs:backup/ct/102/b', 'pbs', 'pve1', 102, 'lxc', now() - interval '58 hours', 2147483648, 'ok', now()),
			($1, 'pbs:backup/ct/102/c', 'pbs', 'pve1', 102, 'lxc', now() - interval '106 hours', 2147483648, 'ok', now()),
			($1, 'pbs-away:backup/ct/102/a', 'pbs-away', 'pve1', 102, 'lxc', now() - interval '10 hours', 2147483648, 'ok', now()),
			($1, 'local:backup/vzdump-lxc-103-a.tar.zst', 'local', 'pve1', 103, 'lxc', now() - interval '50 hours', 1073741824, '', now())`,
	} {
		if _, err := e.pool.Exec(ctx, q, conn); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for vmid, n := range map[int]node{102: web01, 103: web02, 104: loose} {
		if _, err := e.pool.Exec(ctx, `UPDATE nodes SET proxmox_id = $1, pve_vmid = $2, lifecycle = 'active' WHERE id = $3`, conn, vmid, n.ID); err != nil {
			t.Fatal(err)
		}
	}

	// Off by default: the API is not there.
	var off aiErr
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("with the plugin off: %d %+v", s, off)
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	// The web cluster may lose 26 hours. web01 has a backup every two days,
	// web02 one that is too old and stands on its own host, nothing was
	// ever put back as a test and nothing is said to stand elsewhere. Both
	// nodes run on the one host there is. los01 has no backup at all, and
	// so no restore that was tested and no copy elsewhere either.
	var v drpGapsView
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &v); s != http.StatusOK {
		t.Fatalf("gaps: %d", s)
	}
	if got, want := v.lines(), "web-prod: rpo/backup_rhythm[web01]=48h rpo/backup_old[web02]=50h test/test_never[web01,web02] offsite/copy_none[web01,web02] "+
		"host/host_nodes[web01,web02]@pve1 host/host_backups[web02]@pve1\n"+
		"los01: rpo/no_backup[los01] test/test_never[los01] offsite/copy_none[los01]"; got != want {
		t.Fatalf("gaps:\n got %s\nwant %s", got, want)
	}
	if got, want := v.counts(), "2 apps, 2 with gaps: rpo 2, test 2, offsite 2, host 1"; got != want {
		t.Fatalf("gaps: got %s, want %s", got, want)
	}
	if v.TestDays != 90 || v.StoragesMarked || v.Notes == nil || len(v.Notes) != 0 || v.Apps[0].Slug != "web-prod" || v.Apps[0].Kind != "cluster" ||
		v.Apps[0].RPOHours != 26 || v.Apps[1].Kind != "node" || v.Apps[1].Key != "node:"+loose.ID {
		t.Fatalf("gaps: %+v", v)
	}
	for _, a := range v.Apps {
		for _, g := range a.Gaps {
			if g.Nodes == nil || g.Hosts == nil {
				t.Fatalf("%s: a list that is null in JSON: %+v", a.Name, g)
			}
		}
	}

	// Without a session there is nothing; a viewer reads like everyone.
	if s := e.client().do("GET", "/api/v1/drp/gaps", nil, nil); s != http.StatusUnauthorized {
		t.Errorf("without a session: %d", s)
	}
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var seen drpGapsView
	if s := piet.do("GET", "/api/v1/drp/gaps", nil, &seen); s != http.StatusOK || seen.lines() != v.lines() {
		t.Fatalf("viewer reads: %d %s", s, seen.lines())
	}
	var rows, logged int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM drp_storages) + (SELECT count(*) FROM drp_apps), (SELECT count(*) FROM events WHERE action LIKE 'drp.%')`).
		Scan(&rows, &logged); err != nil || rows != 0 || logged != 0 {
		t.Fatalf("reading wrote %d rows and %d events: %v", rows, logged, err)
	}

	// A backup check put web01 back yesterday, and a DR rehearsal both
	// nodes last week. The copy stands elsewhere and out of reach.
	rehearsal := `{"cluster_id": "` + web.ID + `", "nodes": [{"node_id": "` + web01.ID + `"}, {"node_id": "` + web02.ID + `"}]}`
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO test_runs (kind, node_id, hostname, definition, result, finished_at) VALUES ('backup.verify', $1, 'web01', '{}', 'pass', now() - interval '1 day')`,
			[]any{web01.ID}},
		{`INSERT INTO test_runs (kind, cluster_id, hostname, definition, result, finished_at) VALUES ('dr.rehearsal', $1, '', $2::jsonb, 'pass', now() - interval '7 days')`,
			[]any{web.ID, rehearsal}},
	} {
		if _, err := e.pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	if s := c.do("PUT", "/api/v1/drp/storages/"+conn.String()+"/pbs-away", map[string]any{"offsite": true, "immutable": true}, nil); s != http.StatusOK {
		t.Fatalf("mark the copy: %d", s)
	}
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &v); s != http.StatusOK {
		t.Fatalf("gaps: %d", s)
	}
	if got, want := v.lines(), "web-prod: rpo/backup_rhythm[web01]=48h rpo/backup_old[web02]=50h offsite/copy_none[web02] "+
		"host/host_nodes[web01,web02]@pve1 host/host_backups[web02]@pve1\n"+
		"los01: rpo/no_backup[los01] test/test_never[los01] offsite/copy_none[los01]"; got != want {
		t.Fatalf("tested and copied:\n got %s\nwant %s", got, want)
	}
	if got, want := v.counts(), "2 apps, 2 with gaps: rpo 2, test 1, offsite 2, host 1"; got != want || !v.StoragesMarked {
		t.Fatalf("tested and copied: got %s (marked %v), want %s", got, v.StoragesMarked, want)
	}

	// The cluster gets a week for its data: the backups meet that, and the
	// placement is still what it is.
	if s := c.do("PUT", "/api/v1/drp/apps/cluster/"+web.ID, map[string]any{"tier": "important", "rto_minutes": 240, "rpo_hours": 168}, nil); s != http.StatusOK {
		t.Fatalf("another target: %d", s)
	}
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &v); s != http.StatusOK {
		t.Fatalf("gaps: %d", s)
	}
	if got, want := v.lines(), "web-prod: offsite/copy_none[web02] host/host_nodes[web01,web02]@pve1 host/host_backups[web02]@pve1\n"+
		"los01: rpo/no_backup[los01] test/test_never[los01] offsite/copy_none[los01]"; got != want {
		t.Fatalf("another target:\n got %s\nwant %s", got, want)
	}

	// What the list could not look at, it says, in the language that is
	// asked.
	if _, err := e.pool.Exec(ctx, `UPDATE proxmox_connections SET backup_checked_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if s := c.do("GET", "/api/v1/drp/gaps?lang=en", nil, &v); s != http.StatusOK {
		t.Fatalf("unread: %d", s)
	}
	if got, want := v.lines(), "web-prod: host/host_nodes[web01,web02]@pve1\nlos01:"; got != want {
		t.Fatalf("unread:\n got %s\nwant %s", got, want)
	}
	if len(v.Notes) != 1 || v.Notes[0] != "The backups of a part of the nodes could not be read: this list says nothing about their backups." {
		t.Fatalf("unread: %q", v.Notes)
	}
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &v); s != http.StatusOK || len(v.Notes) != 1 ||
		v.Notes[0] != "Van een deel van de nodes waren de back-ups niet te lezen: over hun back-ups zegt deze lijst niets." {
		t.Fatalf("unread in Dutch: %d %q", s, v.Notes)
	}

	// Off again: the API goes.
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin off: %d", s)
	}
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("with the plugin off again: %d %+v", s, off)
	}
}
