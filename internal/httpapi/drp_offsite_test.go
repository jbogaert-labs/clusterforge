package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/drp"
	"github.com/Jonasz1996/clusterforge/internal/proxmox/pvefake"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type drpOffsiteView struct {
	Apps []struct {
		Key      string `json:"key"`
		Kind     string `json:"kind"`
		ID       string `json:"id"`
		Name     string `json:"name"`
		Tier     string `json:"tier"`
		RPOHours int    `json:"rpo_hours"`
		Included bool   `json:"included"`
		Nodes    []struct {
			ID       string     `json:"id"`
			Hostname string     `json:"hostname"`
			Source   string     `json:"source"`
			Storage  string     `json:"storage"`
			BackupAt *time.Time `json:"backup_at"`
			Bytes    int64      `json:"bytes"`
			// Encrypted is read as raw JSON: null, true or false.
			Encrypted *bool `json:"encrypted"`
		} `json:"nodes"`
		Bytes   int64 `json:"bytes"`
		Minutes int   `json:"minutes"`
		Plain   int   `json:"plain"`
	} `json:"apps"`
	Others struct {
		Guests   int   `json:"guests"`
		Bytes    int64 `json:"bytes"`
		Minutes  int   `json:"minutes"`
		Included bool  `json:"included"`
		Plain    int   `json:"plain"`
		Unknown  int   `json:"encryption_unknown"`
	} `json:"others"`
	UploadKbit    int   `json:"upload_kbit"`
	MinUploadKbit int   `json:"min_upload_kbit"`
	MaxUploadKbit int   `json:"max_upload_kbit"`
	Included      int   `json:"included"`
	Bytes         int64 `json:"bytes"`
	Minutes       int   `json:"minutes"`
	Backups       int   `json:"backups"`
	Plain         int   `json:"plain"`
	Unknown       int   `json:"encryption_unknown"`
}

// encryption says per node whether the backup that would go along is
// encrypted, and then the totals.
func (v drpOffsiteView) encryption() string {
	var out []string
	for _, a := range v.Apps {
		l := fmt.Sprintf("%s (%d plain)", a.Name, a.Plain)
		for _, n := range a.Nodes {
			state := "none"
			switch {
			case n.Source == drp.SourceOK && n.Encrypted == nil:
				state = "unknown"
			case n.Source == drp.SourceOK && *n.Encrypted:
				state = "encrypted"
			case n.Source == drp.SourceOK:
				state = "plain"
			case n.Encrypted != nil:
				state = "encrypted without a backup"
			}
			l += " " + n.Hostname + ":" + state
		}
		out = append(out, l)
	}
	out = append(out, fmt.Sprintf("others: %d guests, %d plain, %d unknown", v.Others.Guests, v.Others.Plain, v.Others.Unknown))
	out = append(out, fmt.Sprintf("total: %d backups, %d plain, %d unknown", v.Backups, v.Plain, v.Unknown))
	return strings.Join(out, "\n")
}

// lines says what goes along in one line per app: a minus before an app that
// was left out, the size in GiB, the minutes, and per node where its backup
// stands or why it has none to send. Then the guests outside the plan and the
// total.
func (v drpOffsiteView) lines() string {
	g := func(bytes int64) string { return fmt.Sprintf("%gG", float64(bytes)/float64(1<<30)) }
	var out []string
	for _, a := range v.Apps {
		l := a.Name
		if !a.Included {
			l = "-" + l
		}
		l += fmt.Sprintf(" %s %dm", g(a.Bytes), a.Minutes)
		for _, n := range a.Nodes {
			if n.Source == drp.SourceOK {
				l += fmt.Sprintf(" %s@%s", n.Hostname, n.Storage)
			} else {
				l += fmt.Sprintf(" %s:%s", n.Hostname, n.Source)
			}
		}
		out = append(out, l)
	}
	others := "go along"
	if !v.Others.Included {
		others = "stay"
	}
	out = append(out, fmt.Sprintf("others: %d guests %s %dm %s", v.Others.Guests, g(v.Others.Bytes), v.Others.Minutes, others))
	out = append(out, fmt.Sprintf("total: %d apps %s %dm at %d kbit/s", v.Included, g(v.Bytes), v.Minutes, v.UploadKbit))
	return strings.Join(out, "\n")
}

// TestDisasterRecoveryOffsiteAPI: what goes along to the copy off-site is
// part of the plan. It is off with the plugin, everyone who is signed in
// reads it, only an administrator chooses, and the gaps follow the choice.
func TestDisasterRecoveryOffsiteAPI(t *testing.T) {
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
	// web01 has two backups on the backup server and a newer file on its
	// host; web02 only has a file. los01 has one on the backup server. The
	// VM 140 is no node of the plan.
	conn := uuid.New()
	for _, q := range []string{
		`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id, last_sync_at, backup_checked_at)
			VALUES ($1, 'home', 'https://pve.example.com:8006', 't', 'x', 'k', now(), now())`,
		`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES
			($1, 'node/pve1', 'node', 'pve1', NULL, 'pve1', 'online', '{}', now()),
			($1, 'lxc/102', 'lxc', 'pve1', 102, 'web01', 'running', '{}', now()),
			($1, 'lxc/103', 'lxc', 'pve1', 103, 'web02', 'running', '{}', now()),
			($1, 'lxc/104', 'lxc', 'pve1', 104, 'los01', 'running', '{}', now()),
			($1, 'qemu/140', 'qemu', 'pve1', 140, 'windows', 'running', '{}', now()),
			($1, 'storage/pve1/pbs', 'storage', 'pve1', NULL, 'pbs', 'available', '{"shared": 1, "plugintype": "pbs"}', now())`,
		`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, guest_type, ctime, size_bytes, verify_state, synced_at) VALUES
			($1, 'pbs:backup/ct/102/a', 'pbs', 'pve1', 102, 'lxc', now() - interval '10 hours', 3221225472, 'ok', now()),
			($1, 'pbs:backup/ct/102/b', 'pbs', 'pve1', 102, 'lxc', now() - interval '34 hours', 5368709120, 'ok', now()),
			($1, 'local:backup/vzdump-lxc-102-a.tar.zst', 'local', 'pve1', 102, 'lxc', now() - interval '2 hours', 9663676416, '', now()),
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
	webPath := "/api/v1/drp/offsite/apps/cluster/" + web.ID
	loosePath := "/api/v1/drp/offsite/apps/node/" + loose.ID
	const settingsPath = "/api/v1/drp/offsite/settings"
	out := map[string]any{"included": false}
	speed := func(kbit int, others bool) map[string]any {
		return map[string]any{"upload_kbit": kbit, "others": others}
	}

	// Off by default: the API is not there.
	for what, call := range map[string]func(out any) int{
		"read":     func(out any) int { return c.do("GET", "/api/v1/drp/offsite", nil, out) },
		"choose":   func(v any) int { return c.do("PUT", webPath, out, v) },
		"settings": func(out any) int { return c.do("PUT", settingsPath, speed(20000, true), out) },
	} {
		var off aiErr
		if s := call(&off); s != http.StatusNotFound || off.Error != "plugin_off" {
			t.Fatalf("%s with the plugin off: %d %+v", what, s, off)
		}
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}

	// Everything goes along, and nobody gave a speed yet: sizes without
	// times. Only what stands on the backup server counts.
	var v drpOffsiteView
	if s := c.do("GET", "/api/v1/drp/offsite", nil, &v); s != http.StatusOK {
		t.Fatalf("offsite: %d", s)
	}
	if got, want := v.lines(), `web-prod 3G 0m web01@pbs web02:files
los01 1G 0m los01@pbs
others: 1 guests 32G 0m go along
total: 2 apps 36G 0m at 0 kbit/s`; got != want {
		t.Fatalf("offsite:\n got %s\nwant %s", got, want)
	}
	if a := v.Apps[0]; v.MinUploadKbit != drp.MinUploadKbit || v.MaxUploadKbit != drp.MaxUploadKbit || a.Key != "cluster:"+web.ID || a.Kind != "cluster" ||
		a.ID != web.ID || a.Tier != drp.Important || a.RPOHours != 26 || a.Nodes[0].ID != web01.ID || a.Nodes[0].BackupAt == nil || a.Nodes[1].BackupAt != nil {
		t.Fatalf("offsite: %+v", v)
	}

	// What cannot be chosen says why.
	for what, c2 := range map[string]struct {
		path   string
		body   any
		status int
		code   string
	}{
		"an app that is not there":    {"/api/v1/drp/offsite/apps/cluster/" + uuid.NewString(), out, http.StatusNotFound, "not_found"},
		"a node of a cluster":         {"/api/v1/drp/offsite/apps/node/" + web01.ID, out, http.StatusNotFound, "not_found"},
		"a kind that is none":         {"/api/v1/drp/offsite/apps/host/" + web.ID, out, http.StatusNotFound, "not_found"},
		"an id that is none":          {"/api/v1/drp/offsite/apps/cluster/web-prod", out, http.StatusBadRequest, "bad_request"},
		"no answer":                   {webPath, map[string]any{}, http.StatusBadRequest, "invalid"},
		"a word for a no":             {webPath, map[string]any{"included": "no"}, http.StatusBadRequest, "bad_request"},
		"no body":                     {webPath, nil, http.StatusBadRequest, "bad_request"},
		"a field that does not exist": {webPath, map[string]any{"included": false, "why": "too big"}, http.StatusBadRequest, "bad_request"},
		"half the settings":           {settingsPath, map[string]any{"upload_kbit": 20000}, http.StatusBadRequest, "invalid"},
		"the other half":              {settingsPath, map[string]any{"others": false}, http.StatusBadRequest, "invalid"},
		"too slow to be a line":       {settingsPath, speed(drp.MinUploadKbit-1, true), http.StatusBadRequest, "invalid"},
		"less than nothing":           {settingsPath, speed(-20000, true), http.StatusBadRequest, "invalid"},
		"faster than any line":        {settingsPath, speed(drp.MaxUploadKbit+1, true), http.StatusBadRequest, "invalid"},
		"half a kilobit":              {settingsPath, map[string]any{"upload_kbit": 20000.5, "others": true}, http.StatusBadRequest, "bad_request"},
		"a word for a speed":          {settingsPath, map[string]any{"upload_kbit": "fast", "others": true}, http.StatusBadRequest, "bad_request"},
		"settings without a body":     {settingsPath, nil, http.StatusBadRequest, "bad_request"},
	} {
		var er apiErr
		if s := c.do("PUT", c2.path, c2.body, &er); s != c2.status || er.Code != c2.code || er.Message == "" {
			t.Errorf("%s: %d %+v", what, s, er)
		}
	}
	var er apiErr
	if s := c.do("PUT", settingsPath+"?lang=en", speed(5, true), &er); s != http.StatusBadRequest ||
		er.Message != "the upload speed lies between 0.1 Mbit/s and 100 Gbit/s; 0 is not given" {
		t.Errorf("a speed that is none in English: %d %+v", s, er)
	}
	if s := c.do("PUT", webPath+"?lang=en", map[string]any{}, &er); s != http.StatusBadRequest || er.Message != "say whether the app goes along to the copy off-site" {
		t.Errorf("no answer in English: %d %+v", s, er)
	}
	if s := c.do("PUT", settingsPath+"?lang=en", map[string]any{"others": true}, &er); s != http.StatusBadRequest ||
		er.Message != "give the upload speed and say whether guests outside the plan go along" {
		t.Errorf("half the settings in English: %d %+v", s, er)
	}

	// Without a session there is nothing; a viewer reads and does not
	// choose.
	if s := e.client().do("GET", "/api/v1/drp/offsite", nil, nil); s != http.StatusUnauthorized {
		t.Errorf("without a session: %d", s)
	}
	for _, path := range []string{webPath, settingsPath} {
		if s := e.client().do("PUT", path, out, nil); s != http.StatusUnauthorized && s != http.StatusForbidden {
			t.Errorf("%s without a session: %d", path, s)
		}
	}
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	var seen drpOffsiteView
	if s := piet.do("GET", "/api/v1/drp/offsite", nil, &seen); s != http.StatusOK || seen.lines() != v.lines() {
		t.Fatalf("viewer reads: %d\n%s", s, seen.lines())
	}
	if s := piet.do("PUT", webPath, out, nil); s != http.StatusForbidden {
		t.Fatalf("viewer chooses: %d", s)
	}
	if s := piet.do("PUT", settingsPath, speed(20000, false), nil); s != http.StatusForbidden {
		t.Fatalf("viewer gives a speed: %d", s)
	}
	var rows, logged int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM drp_offsite_excluded) + (SELECT count(*) FROM drp_offsite_settings WHERE upload_kbit <> 0 OR NOT others),
		(SELECT count(*) FROM events WHERE action LIKE 'drp.%')`).Scan(&rows, &logged); err != nil || rows != 0 || logged != 0 {
		t.Fatalf("reading and refusals wrote %d rows and %d events: %v", rows, logged, err)
	}

	// Before anything is left out the gaps ask a copy of both apps.
	var gaps drpGapsView
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &gaps); s != http.StatusOK || gaps.Offsite != 2 || !strings.Contains(gaps.lines(), "los01: test/test_never[los01] offsite/copy_none[los01]") {
		t.Fatalf("gaps: %d\n%s", s, gaps.lines())
	}

	// 20 Mbit/s: now the times are there.
	if s := c.do("PUT", settingsPath, speed(20000, true), &v); s != http.StatusOK {
		t.Fatalf("a speed: %d", s)
	}
	if got, want := v.lines(), `web-prod 3G 22m web01@pbs web02:files
los01 1G 8m los01@pbs
others: 1 guests 32G 230m go along
total: 2 apps 36G 258m at 20000 kbit/s`; got != want {
		t.Fatalf("a speed:\n got %s\nwant %s", got, want)
	}
	// The loose node stays behind, and so do the guests outside the plan.
	if s := c.do("PUT", loosePath, out, &v); s != http.StatusOK {
		t.Fatalf("leave out: %d", s)
	}
	if s := c.do("PUT", settingsPath, speed(20000, false), &v); s != http.StatusOK {
		t.Fatalf("others stay: %d", s)
	}
	if got, want := v.lines(), `web-prod 3G 22m web01@pbs web02:files
-los01 1G 8m los01@pbs
others: 1 guests 32G 230m stay
total: 1 apps 3G 22m at 20000 kbit/s`; got != want {
		t.Fatalf("left out:\n got %s\nwant %s", got, want)
	}
	// Saying it again changes nothing and is no line in the log.
	if s := c.do("PUT", loosePath, out, &v); s != http.StatusOK || v.Included != 1 {
		t.Fatalf("leave out again: %d %+v", s, v)
	}

	// The gaps no longer ask a copy of the node that was left out, and say
	// that it was; the tab counts the apps that go along.
	if s := c.do("GET", "/api/v1/drp/gaps", nil, &gaps); s != http.StatusOK || gaps.Offsite != 1 ||
		!slices.Contains(strings.Split(gaps.lines(), "\n"), "los01: test/test_never[los01]") {
		t.Fatalf("gaps after leaving out: %d\n%s", s, gaps.lines())
	}
	for _, a := range gaps.Apps {
		if a.LeftOut != (a.Name == "los01") {
			t.Errorf("gaps: %s left out %v", a.Name, a.LeftOut)
		}
	}
	var st drpStoragesView
	if s := c.do("GET", "/api/v1/drp/storages", nil, &st); s != http.StatusOK || st.Apps != 1 || st.AppsLeftOut != 1 {
		t.Fatalf("storages: %d %+v", s, st)
	}
	// A fire still takes it: the scenario says what is lost.
	if site := drpScenario(t, c, drp.ScenarioSite, "", "en"); !strings.Contains(site.steps(), "{los01 rebuild no:here ?}") {
		t.Fatalf("site:\n%s", site.steps())
	}

	// It goes along again, and the speed is taken away.
	if s := c.do("PUT", loosePath, map[string]any{"included": true}, &v); s != http.StatusOK || v.Included != 2 {
		t.Fatalf("back in: %d %+v", s, v)
	}
	if s := c.do("PUT", settingsPath, speed(0, true), &v); s != http.StatusOK || v.UploadKbit != 0 || v.Minutes != 0 || !v.Others.Included {
		t.Fatalf("no speed: %d %+v", s, v)
	}

	// Each change is a line in the log, with a sentence in both languages.
	for lang, want := range map[string]string{
		"nl": "Rampenplan: back-ups van gasten buiten het plan gaan weer mee naar de kopie buitenshuis | " +
			"Rampenplan: uploadsnelheid voor de kopie buitenshuis is niet meer opgegeven (was 20 Mbit/s) | " +
			"Rampenplan: los01 gaat weer mee naar de kopie buitenshuis | " +
			"Rampenplan: back-ups van gasten buiten het plan gaan niet mee naar de kopie buitenshuis | " +
			"Rampenplan: los01 gaat niet mee naar de kopie buitenshuis | " +
			"Rampenplan: uploadsnelheid voor de kopie buitenshuis is nu 20 Mbit/s",
		"en": "Disaster recovery plan: backups of guests outside the plan go along to the copy off-site again | " +
			"Disaster recovery plan: the upload speed for the copy off-site is no longer given (was 20 Mbit/s) | " +
			"Disaster recovery plan: los01 goes along to the copy off-site again | " +
			"Disaster recovery plan: backups of guests outside the plan do not go along to the copy off-site | " +
			"Disaster recovery plan: los01 does not go along to the copy off-site | " +
			"Disaster recovery plan: the upload speed for the copy off-site is now 20 Mbit/s",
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
			if strings.HasPrefix(it.Action, "drp.offsite_") {
				lines = append(lines, it.Summary)
			}
		}
		if got := strings.Join(lines, " | "); got != want {
			t.Fatalf("log (%s):\n got %s\nwant %s", lang, got, want)
		}
	}

	// With the plugin off again it is gone; what was chosen stays.
	if s := c.do("PUT", webPath, out, &v); s != http.StatusOK || v.Included != 1 {
		t.Fatalf("leave the cluster out: %d %+v", s, v)
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin off: %d", s)
	}
	var off aiErr
	if s := c.do("GET", "/api/v1/drp/offsite", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("offsite with the plugin off again: %d %+v", s, off)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM drp_offsite_excluded WHERE cluster_id = $1`, web.ID).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("after the plugin went off: %d rows, %v", rows, err)
	}
}

// TestDisasterRecoveryOffsiteEncrypted: only an encrypted backup goes
// off-site, so the plan has to know which ones are. Proxmox says it per
// backup on a Proxmox Backup Server; ClusterForge reads it with the backups
// and the plan shows it per node.
func TestDisasterRecoveryOffsiteEncrypted(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	pve, srv, fp := newPVE(t)
	now := time.Now().Truncate(time.Second)
	const key = "44:9c:0a:7f:1e:d2:5b:90:3c:e1:77:08:aa:12:f4:6d:21:c3:be:59:0d:84:e6:3a:fb:70:15:9e:c8:42:b7:06"
	pve.AddStorage(pvefake.Storage{Name: "pbs", Node: "pve1", Shared: true, Content: "backup"})
	pve.AddStorage(pvefake.Storage{Name: "dump2", Node: "pve2", Content: "backup"})
	// web01 (101): the storage got a key after its first backup, so the
	// newest one is encrypted and the older one is not. web02 (102): not
	// encrypted. dns01 (200) is no node of the plan: encrypted, and
	// Proxmox names no fingerprint. A file on another storage never says.
	pve.AddBackup(pvefake.Backup{Storage: "pbs", VMID: 101, Time: now.Add(-50 * time.Hour), Size: 1 << 30})
	pve.AddBackup(pvefake.Backup{Storage: "pbs", VMID: 101, Time: now.Add(-2 * time.Hour), Size: 2 << 30, Encrypted: key})
	pve.AddBackup(pvefake.Backup{Storage: "pbs", VMID: 102, Time: now.Add(-3 * time.Hour), Size: 3 << 30})
	pve.AddBackup(pvefake.Backup{Storage: "pbs", VMID: 200, Type: "lxc", Time: now.Add(-3 * time.Hour), Size: 1 << 30, Encrypted: "1"})
	pve.AddBackup(pvefake.Backup{Storage: "dump2", VMID: 102, Time: now.Add(-1 * time.Hour), Size: 4 << 30, Encrypted: key})
	pve.SetBackupJobs(101, 102, 200)

	var conn pveConn
	if s := c.do("POST", "/api/v1/proxmox", map[string]any{
		"name": "home", "api_url": srv.URL, "token_id": "clusterforge@pve!cf", "token_secret": "geheim-secret",
		"tls_fingerprint": fp,
	}, &conn); s != http.StatusCreated {
		t.Fatalf("connect: %d", s)
	}
	var web cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "web", "name": "web", "type": "nginx", "environment": "prod"}, &web)
	var web01, web02 pveNode
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web01", "cluster_id": web.ID, "proxmox": map[string]any{"connection_id": conn.ID, "vmid": 101}}, &web01)
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web02", "cluster_id": web.ID, "proxmox": map[string]any{"connection_id": conn.ID, "vmid": 102}}, &web02)
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET lifecycle = 'active' WHERE id = ANY($1::uuid[])`, []string{web01.ID, web02.ID}); err != nil {
		t.Fatal(err)
	}
	if s := c.do("PUT", "/api/v1/plugins/"+drp.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	sync := func() {
		t.Helper()
		if s := c.do("POST", "/api/v1/proxmox/"+conn.ID+"/sync", nil, nil); s != http.StatusOK {
			t.Fatalf("sync: %d", s)
		}
	}
	sync()

	var v drpOffsiteView
	if s := c.do("GET", "/api/v1/drp/offsite", nil, &v); s != http.StatusOK {
		t.Fatalf("offsite: %d", s)
	}
	if got, want := v.encryption(), `web (1 plain) web01:encrypted web02:plain
others: 1 guests, 0 plain, 0 unknown
total: 3 backups, 1 plain, 0 unknown`; got != want {
		t.Fatalf("read from Proxmox:\n got %s\nwant %s", got, want)
	}
	// What ClusterForge keeps is what Proxmox said: the fingerprint of the
	// key, a bare 1, or nothing. A file is not on a backup server and has
	// no such field, whatever a storage claims.
	rows, err := e.pool.Query(ctx, `SELECT storage || '/' || vmid || '/' || coalesce(encrypted, 'null') FROM proxmox_backups ORDER BY storage, vmid, ctime`)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(kept, " "), "dump2/102/ pbs/101/ pbs/101/"+key+" pbs/102/ pbs/200/1"; got != want {
		t.Fatalf("kept:\n got %s\nwant %s", got, want)
	}

	// A backup that was read before ClusterForge kept this is unknown, not
	// plain, until the next read fills it in.
	if _, err := e.pool.Exec(ctx, `UPDATE proxmox_backups SET encrypted = NULL`); err != nil {
		t.Fatal(err)
	}
	c.do("GET", "/api/v1/drp/offsite", nil, &v)
	if got, want := v.encryption(), `web (0 plain) web01:unknown web02:unknown
others: 1 guests, 0 plain, 1 unknown
total: 3 backups, 0 plain, 3 unknown`; got != want {
		t.Fatalf("before the first read:\n got %s\nwant %s", got, want)
	}
	sync()
	c.do("GET", "/api/v1/drp/offsite", nil, &v)
	if got := v.encryption(); !strings.HasSuffix(got, "total: 3 backups, 1 plain, 0 unknown") {
		t.Fatalf("after the next read:\n%s", got)
	}

	// A viewer reads the same.
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("viewer login: %d", s)
	}
	var seen drpOffsiteView
	if s := viewer.do("GET", "/api/v1/drp/offsite", nil, &seen); s != http.StatusOK || seen.encryption() != v.encryption() {
		t.Fatalf("viewer: %d\n%s", s, seen.encryption())
	}
}
