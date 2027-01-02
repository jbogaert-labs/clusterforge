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

type drpCopy struct {
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Fingerprint     string `json:"fingerprint"`
	Datastore       string `json:"datastore"`
	Namespace       string `json:"namespace"`
	AuthID          string `json:"auth_id"`
	TargetDatastore string `json:"target_datastore"`
	TargetNamespace string `json:"target_namespace"`
	SyncAt          string `json:"sync_at"`
	KeepDaily       int    `json:"keep_daily"`
	KeepWeekly      int    `json:"keep_weekly"`
	KeepMonthly     int    `json:"keep_monthly"`
	RateKbit        int    `json:"rate_kbit"`
}

type drpCopiesView struct {
	Sources []struct {
		ConnectionID string   `json:"connection_id"`
		Connection   string   `json:"connection"`
		Storage      string   `json:"storage"`
		Backups      int      `json:"backups"`
		Name         string   `json:"name"`
		Copy         *drpCopy `json:"copy"`
	} `json:"sources"`
	Proposal    drpCopy `json:"proposal"`
	MaxKeep     int     `json:"max_keep"`
	MinRateKbit int     `json:"min_rate_kbit"`
	MaxRateKbit int     `json:"max_rate_kbit"`
}

// lines says per storage how many backups go along and where the copy goes.
func (v drpCopiesView) lines() string {
	var out []string
	for _, src := range v.Sources {
		l := fmt.Sprintf("%s/%s %d", src.Connection, src.Storage, src.Backups)
		if c := src.Copy; c != nil {
			l += fmt.Sprintf(" -> %s/%s at %s from %s", c.TargetDatastore, c.TargetNamespace, c.SyncAt, c.Host)
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// The set-up of the copy off-site through the API: an administrator keeps
// how a backup server elsewhere fetches, and gets the script for that
// server. A viewer reads the settings and gets no script.
func TestDisasterRecoveryOffsiteCopyAPI(t *testing.T) {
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
	// web01 and los01 have a backup on the backup server, web02 only a file
	// on its host. The VM 140 is no node of the plan.
	conn := uuid.New()
	for _, q := range []string{
		`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at, backup_checked_at)
			VALUES ($1, 'home', 'https://pve.example.com:8006', 't', 'x', 'k', now(), now())`,
		`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at) VALUES
			($1, 'pbs:backup/ct/102/a', 'pbs', 'pve1', 102, 'lxc', now() - interval '10 hours', 3221225472, 'ok', now()),
			($1, 'local:backup/vzdump-lxc-103-a.tar.zst', 'local', 'pve1', 103, 'lxc', now() - interval '2 hours', 2147483648, '', now()),
			($1, 'pbs:backup/ct/104/a', 'pbs', 'pve1', 104, 'lxc', now() - interval '10 hours', 1073741824, '', now()),
			($1, 'pbs:backup/vm/140/a', 'pbs', 'pve1', 140, 'qemu', now() - interval '10 hours', 34359738368, '', now())`,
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
	const listPath = "/api/v1/drp/offsite/copies"
	copyPath := listPath + "/" + conn.String() + "/pbs"
	scriptPath := copyPath + "/script"
	fingerprint := strings.TrimSuffix(strings.Repeat("0a:", 32), ":")
	good := drpCopy{Host: "10.42.0.10", Fingerprint: fingerprint, Datastore: "backups", AuthID: "cf-offsite@pbs!pull",
		TargetDatastore: "offsite", TargetNamespace: "clusterforge", SyncAt: "05:00", KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}
	with := func(change func(c *drpCopy)) drpCopy {
		c := good
		change(&c)
		return c
	}

	// Off by default: the API is not there.
	for what, call := range map[string]func(out any) int{
		"read":   func(out any) int { return c.do("GET", listPath, nil, out) },
		"set up": func(out any) int { return c.do("PUT", copyPath, good, out) },
		"remove": func(out any) int { return c.do("DELETE", copyPath, nil, out) },
		"script": func(out any) int { return c.do("GET", scriptPath, nil, out) },
	} {
		var off aiErr
		if s := call(&off); s != http.StatusNotFound || off.Error != "plugin_off" {
			t.Fatalf("%s with the plugin off: %d %+v", what, s, off)
		}
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	// One storage on a backup server; three backups go along from it. The
	// proposal leaves open what only an administrator knows.
	var v drpCopiesView
	if s := c.do("GET", listPath, nil, &v); s != http.StatusOK {
		t.Fatalf("copies: %d", s)
	}
	if v.lines() != "home/pbs 3" || v.Sources[0].ConnectionID != conn.String() || !strings.HasPrefix(v.Sources[0].Name, "cf-pbs-") ||
		v.Proposal != (drpCopy{AuthID: "cf-offsite@pbs!pull", TargetNamespace: "clusterforge", SyncAt: "05:00", KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}) ||
		v.MaxKeep != drp.MaxCopyKeep || v.MinRateKbit != drp.MinUploadKbit || v.MaxRateKbit != drp.MaxUploadKbit {
		t.Fatalf("copies: %s %+v", v.lines(), v)
	}

	// What cannot be kept says why, and nothing that could run as a command
	// gets in.
	for what, c2 := range map[string]struct {
		method, path string
		body         any
		status       int
		code         string
	}{
		"a storage that is not there":    {"PUT", listPath + "/" + conn.String() + "/nowhere", good, http.StatusNotFound, "not_found"},
		"a storage with files":           {"PUT", listPath + "/" + conn.String() + "/local", good, http.StatusNotFound, "not_found"},
		"a connection that is not there": {"PUT", listPath + "/" + uuid.NewString() + "/pbs", good, http.StatusNotFound, "not_found"},
		"a connection that is no id":     {"PUT", listPath + "/home/pbs", good, http.StatusBadRequest, "bad_request"},
		"no body":                        {"PUT", copyPath, nil, http.StatusBadRequest, "bad_request"},
		"nothing filled in":              {"PUT", copyPath, map[string]any{}, http.StatusBadRequest, "invalid"},
		"a field that does not exist":    {"PUT", copyPath, map[string]any{"host": "10.42.0.10", "password": "x"}, http.StatusBadRequest, "bad_request"},
		"a secret":                       {"PUT", copyPath, map[string]any{"host": "10.42.0.10", "secret": "x"}, http.StatusBadRequest, "bad_request"},
		"a word for a port":              {"PUT", copyPath, map[string]any{"host": "10.42.0.10", "port": "https"}, http.StatusBadRequest, "bad_request"},
		"a command as address":           {"PUT", copyPath, with(func(c *drpCopy) { c.Host = "10.42.0.10; reboot" }), http.StatusBadRequest, "invalid"},
		"a command in the datastore":     {"PUT", copyPath, with(func(c *drpCopy) { c.Datastore = "$(reboot)" }), http.StatusBadRequest, "invalid"},
		"a quote in the namespace":       {"PUT", copyPath, with(func(c *drpCopy) { c.TargetNamespace = "a'b" }), http.StatusBadRequest, "invalid"},
		"a user without a token":         {"PUT", copyPath, with(func(c *drpCopy) { c.AuthID = "root@pam" }), http.StatusBadRequest, "invalid"},
		"a schedule of its own":          {"PUT", copyPath, with(func(c *drpCopy) { c.SyncAt = "*:0/5" }), http.StatusBadRequest, "invalid"},
		"nothing kept":                   {"PUT", copyPath, with(func(c *drpCopy) { c.KeepDaily, c.KeepWeekly, c.KeepMonthly = 0, 0, 0 }), http.StatusBadRequest, "invalid"},
		"a script before it is set up":   {"GET", scriptPath, nil, http.StatusNotFound, "not_found"},
		"removing what is not there":     {"DELETE", copyPath, nil, http.StatusNotFound, "not_found"},
		"a script of no storage":         {"GET", listPath + "/" + conn.String() + "/nowhere/script", nil, http.StatusNotFound, "not_found"},
	} {
		var er apiErr
		if s := c.do(c2.method, c2.path, c2.body, &er); s != c2.status || er.Code != c2.code || er.Message == "" {
			t.Errorf("%s: %d %+v", what, s, er)
		}
	}
	var er apiErr
	if s := c.do("PUT", copyPath+"?lang=en", with(func(c *drpCopy) { c.SyncAt = "5 uur" }), &er); s != http.StatusBadRequest ||
		er.Message != "give the time of the daily copy as hh:mm, such as 05:00" {
		t.Errorf("a time that is none in English: %d %+v", s, er)
	}
	if s := c.do("GET", scriptPath+"?lang=en", nil, &er); s != http.StatusNotFound || er.Message != "no copy off-site is set up for this storage" {
		t.Errorf("no copy in English: %d %+v", s, er)
	}
	var rows, logged int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM drp_offsite_copies), (SELECT count(*) FROM events WHERE action LIKE 'drp.%')`).Scan(&rows, &logged); err != nil || rows != 0 || logged != 0 {
		t.Fatalf("reading and refusals wrote %d rows and %d events: %v", rows, logged, err)
	}

	// Without a session there is nothing.
	for _, call := range [][2]string{{"GET", listPath}, {"PUT", copyPath}, {"DELETE", copyPath}, {"GET", scriptPath}} {
		if s := e.client().do(call[0], call[1], good, nil); s != http.StatusUnauthorized && s != http.StatusForbidden {
			t.Errorf("%s %s without a session: %d", call[0], call[1], s)
		}
	}

	// Set up. The answer is the list as it is now.
	if s := c.do("PUT", copyPath, with(func(c *drpCopy) { c.Host, c.Fingerprint = " pbs.example.com ", strings.ToUpper(fingerprint) }), &v); s != http.StatusOK {
		t.Fatalf("set up: %d", s)
	}
	if v.lines() != "home/pbs 3 -> offsite/clusterforge at 05:00 from pbs.example.com" || v.Sources[0].Copy.Fingerprint != fingerprint {
		t.Fatalf("set up: %s %+v", v.lines(), v.Sources[0].Copy)
	}
	name := v.Sources[0].Name

	// The script: text as it is, in every language, that no cache keeps. It
	// names no guest while everything goes along, and it holds no secret.
	status, header, script := c.get(scriptPath)
	if status != http.StatusOK || header.Get("Content-Type") != "text/x-shellscript; charset=utf-8" ||
		header.Get("Content-Disposition") != `attachment; filename="cf-offsite-pbs.sh"` || header.Get("Cache-Control") != "no-store" ||
		header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("script: %d %v", status, header)
	}
	for _, must := range []string{"#!/bin/bash\n", "\nremote='" + name + "'\n", "\nhost='pbs.example.com'\n", "\nfingerprint='" + fingerprint + "'\n",
		"\nauth_id='cf-offsite@pbs!pull'\n", "\nsource_store='backups'\n", "\nstore='offsite'\n", "\nns='clusterforge'\n", "\nschedule='05:00'\n",
		"\ngroups=()\n", "--encrypted-only true", "--remove-vanished false"} {
		if !strings.Contains(script, must) {
			t.Errorf("the script misses %q", must)
		}
	}
	if strings.Contains(script, "--password '") || strings.Contains(script, "secret='") && !strings.Contains(script, "secret=''\n") {
		t.Fatalf("a secret in the script:\n%s", script)
	}
	if s, _, english := c.get(scriptPath + "?lang=en"); s != http.StatusOK || english != script {
		t.Fatalf("the script in English differs: %d", s)
	}

	// The choice decides which guests the script names. The cluster stays
	// behind: its two nodes are named, and web02 with both kinds because no
	// backup on a backup server says which it is.
	if s := c.do("PUT", "/api/v1/drp/offsite/apps/cluster/"+web.ID, map[string]any{"included": false}, nil); s != http.StatusOK {
		t.Fatalf("leave the cluster out: %d", s)
	}
	if _, _, script = c.get(scriptPath); !strings.Contains(script, "\ngroups=('exclude:group:ct/102'\n    'exclude:group:ct/103'\n    'exclude:group:vm/103')\n") {
		t.Fatalf("the cluster stays behind:\n%s", script)
	}
	if s := c.do("GET", listPath, nil, &v); s != http.StatusOK || v.lines() != "home/pbs 2 -> offsite/clusterforge at 05:00 from pbs.example.com" {
		t.Fatalf("counted again: %d %s", s, v.lines())
	}
	// The guests outside the plan stay too: now the one that goes is named.
	if s := c.do("PUT", "/api/v1/drp/offsite/settings", map[string]any{"upload_kbit": 0, "others": false}, nil); s != http.StatusOK {
		t.Fatalf("others stay: %d", s)
	}
	if _, _, script = c.get(scriptPath); !strings.Contains(script, "\ngroups=('group:ct/104')\n") {
		t.Fatalf("only the apps:\n%s", script)
	}
	// And when the last app stays behind as well, there is nothing to fetch.
	if s := c.do("PUT", "/api/v1/drp/offsite/apps/node/"+loose.ID, map[string]any{"included": false}, nil); s != http.StatusOK {
		t.Fatalf("leave the node out: %d", s)
	}
	if s := c.do("GET", scriptPath, nil, &er); s != http.StatusBadRequest || er.Code != "invalid" {
		t.Fatalf("nothing goes along: %d %+v", s, er)
	}

	// A viewer reads how the copy is set up, and gets no script.
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var seen drpCopiesView
	if s := piet.do("GET", listPath, nil, &seen); s != http.StatusOK || seen.lines() != "home/pbs 0 -> offsite/clusterforge at 05:00 from pbs.example.com" {
		t.Fatalf("viewer reads: %d\n%s", s, seen.lines())
	}
	if s, _, body := piet.get(scriptPath); s != http.StatusForbidden || strings.Contains(body, "#!/bin/bash") {
		t.Fatalf("viewer asks the script: %d %s", s, body)
	}
	if s := piet.do("PUT", copyPath, good, nil); s != http.StatusForbidden {
		t.Fatalf("viewer sets up: %d", s)
	}
	if s := piet.do("DELETE", copyPath, nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer removes: %d", s)
	}

	// Changed and removed. Each is a line in the log, in both languages.
	if s := c.do("PUT", copyPath, with(func(c *drpCopy) { c.SyncAt, c.TargetNamespace = "02:30", "home" }), &v); s != http.StatusOK {
		t.Fatalf("change: %d", s)
	}
	if s := c.do("DELETE", copyPath, nil, &v); s != http.StatusOK || v.lines() != "home/pbs 0" {
		t.Fatalf("remove: %d %s", s, v.lines())
	}
	if s := c.do("DELETE", copyPath, nil, &er); s != http.StatusNotFound {
		t.Fatalf("remove again: %d", s)
	}
	for lang, want := range map[string]string{
		"nl": "Rampenplan: instellingen van de kopie buitenshuis van opslag pbs van home gewist | " +
			"Rampenplan: instellingen van de kopie buitenshuis van opslag pbs van home gewijzigd: elke dag om 02:30 naar datastore offsite, namespace home | " +
			"Rampenplan: kopie buitenshuis van opslag pbs van home ingesteld: elke dag om 05:00 naar datastore offsite, namespace clusterforge",
		"en": "Disaster recovery plan: settings of the copy off-site of storage pbs of home removed | " +
			"Disaster recovery plan: settings of the copy off-site of storage pbs of home changed: every day at 02:30 to datastore offsite, namespace home | " +
			"Disaster recovery plan: copy off-site of storage pbs of home set up: every day at 05:00 to datastore offsite, namespace clusterforge",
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
			if strings.HasPrefix(it.Action, "drp.offsite_copy_") {
				lines = append(lines, it.Summary)
			}
		}
		if got := strings.Join(lines, " | "); got != want {
			t.Fatalf("log (%s):\n got %s\nwant %s", lang, got, want)
		}
	}
}
