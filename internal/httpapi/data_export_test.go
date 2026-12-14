package httpapi

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Jonas 1/12, punt 1: de tabellen voor Power BI.
func TestDataExport(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'healthy') RETURNING id::text`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, action, cluster_id, subject_type, subject_id, payload)
		VALUES (now() - interval '2 hours', 'system', 'zabbix.problem_started', $1::uuid, 'node', $1::text, '{"eventid":"77","name":"Schijf vol","host":"media1","severity":4,"severity_label":"high","tags":"scope:capacity"}')`, cid); err != nil {
		t.Fatal(err)
	}
	var tok, dash struct {
		Token string `json:"token"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "powerbi", "scopes": []string{"metrics"}, "rate": "high"}, &tok); s != http.StatusCreated {
		t.Fatalf("token: %d", s)
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "dash", "scopes": []string{"dashboard"}}, &dash); s != http.StatusCreated {
		t.Fatalf("dashboardtoken: %d", s)
	}
	if s, _ := getBody(t, c.base+"/api/v1/data", dash.Token); s != http.StatusForbidden {
		t.Fatalf("dashboardtoken mag geen data: %d", s)
	}
	s, body := getBody(t, c.base+"/api/v1/data", tok.Token)
	var idx struct {
		Sets []struct {
			Name    string   `json:"name"`
			Columns []string `json:"columns"`
		} `json:"sets"`
	}
	if s != http.StatusOK || json.Unmarshal([]byte(body), &idx) != nil || len(idx.Sets) != len(dataSets) {
		t.Fatalf("index: %d %s", s, body)
	}
	for _, set := range idx.Sets {
		s, body := getBody(t, c.base+"/api/v1/data/"+set.Name, tok.Token)
		var rows []map[string]any
		if s != http.StatusOK || json.Unmarshal([]byte(body), &rows) != nil {
			t.Fatalf("%s json: %d %s", set.Name, s, body)
		}
		for _, r := range rows {
			if len(r) != len(set.Columns) {
				t.Errorf("%s: rij met %d kolommen, %d verwacht: %v", set.Name, len(r), len(set.Columns), r)
			}
		}
		s, body = getBody(t, c.base+"/api/v1/data/"+set.Name+"?format=csv", tok.Token)
		recs, err := csv.NewReader(strings.NewReader(body)).ReadAll()
		if s != http.StatusOK || err != nil || len(recs) != len(rows)+1 || strings.Join(recs[0], ",") != strings.Join(set.Columns, ",") {
			t.Errorf("%s csv: %d %v %d rijen voor %d", set.Name, s, err, len(recs), len(rows))
		}
	}
	// Inhoud: het cluster, zijn uptime per dag en het Zabbix-probleem.
	_, body = getBody(t, c.base+"/api/v1/data/clusters", tok.Token)
	if !strings.Contains(body, `"name":"Media"`) || !strings.Contains(body, `"nodes":0`) {
		t.Errorf("clusters: %s", body)
	}
	_, body = getBody(t, c.base+"/api/v1/data/uptime_daily?from="+time.Now().AddDate(0, 0, -2).Format("2006-01-02"), tok.Token)
	if !strings.Contains(body, `"day":"`+time.Now().Format("2006-01-02")+`"`) || !strings.Contains(body, `"uptime_percent":100`) {
		t.Errorf("uptime_daily: %s", body)
	}
	_, body = getBody(t, c.base+"/api/v1/data/zabbix_problems", tok.Token)
	if !strings.Contains(body, `"name":"Schijf vol"`) || !strings.Contains(body, `"severity":4`) || !strings.Contains(body, `"resolved_at":null`) || !strings.Contains(body, `"tags":"scope:capacity"`) {
		t.Errorf("zabbix_problems: %s", body)
	}
	// Backlog 202: meldingen per dag en uitkomst.
	if _, err := e.pool.Exec(ctx, `INSERT INTO notify_log (event, level, title, key, outcome) VALUES
		('job.failed', 'warning', 't', 'k', 'repeat'), ('job.failed', 'warning', 't', 'k', 'repeat'), ('job.failed', 'warning', 't', 'k', 'sent')`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/notify_daily", tok.Token)
	if !strings.Contains(body, `{"count":2,"day":"`) || !strings.Contains(body, `"event":"job.failed","level":"warning","outcome":"repeat"}`) {
		t.Errorf("notify_daily: %s", body)
	}
	// Backlog 226: één rij per taak, met duur.
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, started_at, finished_at, error)
		VALUES ('test.slow', 'Trage taak', 'failed', now() - interval '90 seconds', now(), repeat('x', 400))`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/jobs?columns=kind,status,duration_seconds,error", tok.Token)
	if !strings.Contains(body, `["test.slow","failed",90,"`+strings.Repeat("x", 300)+`"]`) && !strings.Contains(body, `"duration_seconds":90,"error":"`+strings.Repeat("x", 300)+`","kind":"test.slow","status":"failed"}`) {
		t.Errorf("jobs: %s", body)
	}
	// Backlog 225: logins per dag; een mislukte zonder gebruiker heeft geen naam.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, subject_type, subject_id, action, payload) VALUES
		('system', 'user', 'onbekend', 'auth.login_failed', '{"reason": "bad_password", "ip": "10.9.9.9"}')`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/logins_daily", tok.Token)
	if !strings.Contains(body, `"outcome":"ok"`) || !strings.Contains(body, `"outcome":"failed","reason":"bad_password","user":""}`) || strings.Contains(body, "10.9.9.9") {
		t.Errorf("logins_daily: %s", body)
	}
	// Backlog 354: wijzigingen en logins per account, met wie het deed.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, actor_id, subject_type, subject_id, action, payload)
		SELECT 'user', u.id::text, 'user', u.id::text, 'auth.password_changed', '{"ip": "10.8.8.8"}' FROM users u ORDER BY u.created_at LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/account_events?columns=account,action,by", tok.Token)
	if !strings.Contains(body, `"action":"auth.password_changed"`) || strings.Contains(body, "10.8.8.8") || strings.Contains(body, `"account":"onbekend"`) {
		t.Errorf("account_events: %s", body)
	}
	if !strings.Contains(body, `"action":"auth.login","by":"`) {
		t.Errorf("account_events zonder login: %s", body)
	}
	// Backlog 360: een episode van een vastgelopen MariaDB, met wat hielp.
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, action, payload) VALUES
		(now() - interval '30 minutes', 'system', 'node', 'zdb9', 'cluster.database_stuck', '{"hostname": "zdb9", "reason": "Joined"}'),
		(now() - interval '20 minutes', 'system', 'node', 'zdb9', 'cluster.database_stuck_killed', '{"hostname": "zdb9"}'),
		(now() - interval '18 minutes', 'system', 'node', 'zdb9', 'cluster.database_stuck_resolved', '{"hostname": "zdb9", "did": "query afgebroken"}')`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/db_stuck?columns=node,reason,duration_seconds,killed,restarted,alarm,did", tok.Token)
	if !strings.Contains(body, `{"alarm":false,"did":"query afgebroken","duration_seconds":720,"killed":1,"node":"zdb9","reason":"Joined","restarted":0}`) {
		t.Errorf("db_stuck: %s", body)
	}
	// Backlog 235: de notitie bij een incident en wie ze schreef.
	var incID string
	if err := e.pool.QueryRow(ctx, `INSERT INTO incidents (title, severity, status, started_at, detected_at, note)
		VALUES ('Media plat', 'high', 'open', now() - interval '5 minutes', now(), 'Schijf vol op node 2') RETURNING id::text`).Scan(&incID); err != nil {
		t.Fatal(err)
	}
	var uid, uname string
	if err := e.pool.QueryRow(ctx, `SELECT id::text, username FROM users ORDER BY created_at LIMIT 1`).Scan(&uid, &uname); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (actor_type, actor_id, subject_type, subject_id, action) VALUES ('user', $1, 'incident', $2, 'incident.note_updated')`, uid, incID); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/incidents?columns=title,note,note_by&format=csv", tok.Token)
	if !strings.Contains(body, "Media plat,Schijf vol op node 2,"+uname) {
		t.Errorf("incidents met notitie: %q", body)
	}
	// Backlog 234: back-ups per dag en VM, met grootte en verificatie.
	if _, err := e.pool.Exec(ctx, `INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id)
		VALUES ('11111111-1111-1111-1111-111111111111', 'I9', 'https://i9:8006', 't', 'x', 'k')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, ctime, size_bytes, verify_state, synced_at) VALUES
		('11111111-1111-1111-1111-111111111111', 'pbs:backup/vm/101/a', 'pbs', 'i9', 101, now() - interval '1 minute', 1000, 'ok', now()),
		('11111111-1111-1111-1111-111111111111', 'pbs:backup/vm/101/b', 'pbs', 'i9', 101, now() - interval '2 minutes', 500, 'failed', now())`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/backups_daily?columns=proxmox,vmid,backups,size_bytes,verify_failed&format=csv", tok.Token)
	if !strings.Contains(body, "I9,101,2,1500,1") {
		t.Errorf("backups_daily: %s", body)
	}
	// Backlog 257: een VIP met twee wissels in 24 uur en één van gisteren.
	var vid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO vips (cluster_id, address, interface, vrid) VALUES ($1, '10.9.9.9', 'eth0', 51) RETURNING id::text`, cid).Scan(&vid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		VALUES (now() - interval '1 hour', 'system', 'vip', $1, $2, 'vip.owner_changed', '{}'),
		       (now() - interval '2 hours', 'system', 'vip', $1, $2, 'vip.owner_changed', '{}'),
		       (now() - interval '30 hours', 'system', 'vip', $1, $2, 'vip.owner_changed', '{}')`, vid, cid); err != nil {
		t.Fatal(err)
	}
	if st, body := getBody(t, c.base+"/api/v1/data/vips?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "vip_id,address,cluster,environment,interface,vrid,description,owner,owner_since,changes_24h") ||
		!strings.Contains(body, ",10.9.9.9,Media,prod,eth0,51,,,,2") {
		t.Errorf("vips: %d %s", st, body)
	}
	// Backlog 258: updates per node.
	for _, q := range []string{
		`INSERT INTO nodes (hostname, cluster_id) VALUES ('db1', $1::uuid)`,
		`INSERT INTO agents (id, node_id, nkey_public, protocol_version) SELECT gen_random_uuid(), id, 'Udb1', 29 FROM nodes WHERE hostname = 'db1'`,
		`INSERT INTO node_facts (node_id, hash, facts, collected_at)
			SELECT id, 'h', '{"upgrades": {"total": 7, "security": 2, "packages": []}, "reboot_required": true}', now() FROM nodes WHERE hostname = 'db1'`,
	} {
		args := []any{}
		if strings.Contains(q, "$1") {
			args = append(args, cid)
		}
		if _, err := e.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if st, body := getBody(t, c.base+"/api/v1/data/updates?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "node,cluster,environment,online,pending,security,reboot_required,apt_updated_at,facts_at,proxmox_host") ||
		!strings.Contains(body, "db1,Media,prod,false,7,2,true,") {
		t.Errorf("updates: %d %s", st, body)
	}
	// Backlog 259: open bevindingen; een opgeloste staat er niet in.
	if _, err := e.pool.Exec(ctx, `INSERT INTO security_findings (kind, subject, key, severity, title, status, first_seen)
		VALUES ('port', 'web', 'a', 'hoog', 'Poort 23 open', 'open', now() - interval '3 days'),
		       ('port', 'web', 'b', 'laag', 'Al dicht', 'opgelost', now())`); err != nil {
		t.Fatal(err)
	}
	if st, body := getBody(t, c.base+"/api/v1/data/findings?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "finding_id,kind,subject,node,cluster,environment,severity,title,status,first_seen,last_seen,days_open,accepted_until") ||
		!strings.Contains(body, ",port,web,,,,hoog,Poort 23 open,open,") || strings.Contains(body, "Al dicht") {
		t.Errorf("findings: %d %s", st, body)
	}
	// Backlog 267: Wat moet ik doen per dag; de lijst is hierboven al
	// berekend (rood: het incident, oranje: de mislukte taak).
	if st, body := getBody(t, c.base+"/api/v1/data/attention_daily?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "day,tone,max_count,last_count") || !strings.Contains(body, time.Now().Format("2006-01-02")+",red,") {
		t.Errorf("attention_daily: %d %s", st, body)
	}
	// Backlog 280: update-snapshots, een open en een verwijderde.
	if _, err := e.pool.Exec(ctx, `INSERT INTO nodes (hostname) VALUES ('i9')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO update_snapshots (node_id, host_node_id, guest_type, vmid, name, taken_at, deleted_at)
		SELECT d.id, h.id, 'lxc', 120, x.name, now() - interval '3 days', x.del FROM nodes d, nodes h,
		(VALUES ('cfupd-open', NULL::timestamptz), ('cfupd-weg', now() - interval '1 day')) x(name, del)
		WHERE d.hostname = 'db1' AND h.hostname = 'i9'`); err != nil {
		t.Fatal(err)
	}
	if st, body := getBody(t, c.base+"/api/v1/data/update_snapshots?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "snapshot_id,node,cluster,environment,proxmox_host,guest_type,vmid,name,job_id,job_kind,taken_at,rolled_back_at,deleted_at,deleted_by,age_days") ||
		!strings.Contains(body, ",db1,Media,prod,i9,lxc,120,cfupd-open,,,") || !strings.Contains(body, "cfupd-weg") {
		t.Errorf("update_snapshots: %d %s", st, body)
	}
	// Backlog 285: een Toepassen; een andere taak telt niet.
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, cluster_id, params, started_at, finished_at) VALUES
		('cluster.apply', 'Toepassen', 'succeeded', $1, '{"mode": "change", "template": "vaultx", "version": "1.0.0", "revision": 7, "nodes": [{}, {}]}', now() - interval '90 seconds', now()),
		('command.run', 'Iets anders', 'succeeded', $1, '{}', now(), now())`, cid); err != nil {
		t.Fatal(err)
	}
	// Backlog 307: een mislukte Toepassen met de stap en de node waar ze stopte.
	var failedJob string
	if err := e.pool.QueryRow(ctx, `INSERT INTO jobs (kind, title, status, cluster_id, error, created_at) VALUES
		('cluster.apply', 'Toepassen', 'failed', $1, 'stuk', now() - interval '1 hour') RETURNING id::text`, cid).Scan(&failedJob); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO job_steps (job_id, seq, name, status) VALUES
		($1, 1, 'Snapshot van web-01 vooraf', 'succeeded'), ($1, 2, 'Toepassen op web-01', 'succeeded'),
		($1, 3, 'Toepassen op web-02 (VIP-eigenaar)', 'failed')`, failedJob); err != nil {
		t.Fatal(err)
	}
	if st, body := getBody(t, c.base+"/api/v1/data/rollouts?format=csv&columns=status,failed_step,failed_node", tok.Token); st != http.StatusOK ||
		!strings.Contains(body, "failed,Toepassen op web-02 (VIP-eigenaar),web-02") {
		t.Errorf("rollouts failed_node: %d %q", st, body)
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM jobs WHERE id = $1`, failedJob); err != nil {
		t.Fatal(err)
	}
	if st, body := getBody(t, c.base+"/api/v1/data/rollouts?format=csv&columns=cluster,environment,template,version,revision,mode,all_steps,status,nodes,snapshots,duration_seconds", tok.Token); st != http.StatusOK ||
		strings.TrimSpace(body) != "cluster,environment,template,version,revision,mode,all_steps,status,nodes,snapshots,duration_seconds\nMedia,prod,vaultx,1.0.0,7,change,false,succeeded,2,0,90" {
		t.Errorf("rollouts: %d %q", st, body)
	}
	// Backlog 295: de accounts, zonder geheimen.
	if st, body := getBody(t, c.base+"/api/v1/data/users?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "username,role,totp_enabled,authentik_linked,disabled,created_at,last_login_at,last_login_method,logins_30d,break_glass,temp_password_until\n") ||
		len(strings.Split(strings.TrimSpace(body), "\n")) < 2 || strings.Contains(body, "argon2") {
		t.Errorf("users: %d %s", st, body)
	}
	// Backlog 248: de agents (hier geen, dus alleen de kopregel).
	if st, body := getBody(t, c.base+"/api/v1/data/agents?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "node,cluster,environment,version,arch,online,last_seen_at,state,why,auto") {
		t.Errorf("agents: %d %s", st, body)
	}
	// Backlog 249: certificaten (hier geen, dus alleen de kopregel).
	if st, body := getBody(t, c.base+"/api/v1/data/certificates?format=csv", tok.Token); st != http.StatusOK ||
		!strings.HasPrefix(body, "name,where,cluster,source,issuer,not_after,days_left,status,lets_encrypt,self_signed") {
		t.Errorf("certificates: %d %s", st, body)
	}
	// Backlog 247: wat gedempt is.
	if err := e.api.notify.SetMuted(ctx, events.System(), "backup.failed", true, 24); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/muted?columns=key,until&format=csv", tok.Token)
	if !strings.Contains(body, "key,until") || !strings.Contains(body, "backup.failed,20") {
		t.Errorf("muted: %s", body)
	}
	// Backlog 233: afleveringen per kanaal.
	if _, err := e.pool.Exec(ctx, `INSERT INTO notify_deliveries (channel_id, channel, kind, event, ok, test) VALUES
		('c1', 'gsm', 'ntfy', 'job.failed', true, false), ('c1', 'gsm', 'ntfy', 'job.failed', false, false), ('c1', 'gsm', 'ntfy', 'test', true, true)`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/notify_channels", tok.Token)
	if !strings.Contains(body, `"channel":"gsm"`) || !strings.Contains(body, `"failed":1,"kind":"ntfy","sent":2,"tests":1}`) {
		t.Errorf("notify_channels: %s", body)
	}
	// Backlog 224: per titel, met los en tegengehouden.
	_, body = getBody(t, c.base+"/api/v1/data/notify_titles", tok.Token)
	if !strings.Contains(body, `"bundled":0,"count":3,"day":"`) || !strings.Contains(body, `"event":"job.failed","held":2,"sent":1,"title":"t"}`) {
		t.Errorf("notify_titles: %s", body)
	}
	// Backlog 212: Wat moet ik doen, met sinds wanneer (de luide meldingen
	// van backlog 200 geven een regel).
	if _, err := e.pool.Exec(ctx, `INSERT INTO notify_log (event, level, title, key, outcome)
		SELECT 'vip.flapping', 'warning', 't', 'k', 'repeat' FROM generate_series(1, 51)`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/attention", tok.Token)
	if !strings.Contains(body, `"id":"notify-noise"`) || !strings.Contains(body, `"tone":"amber"`) || !strings.Contains(body, `"since":"`) {
		t.Errorf("attention: %s", body)
	}
	// Backlog 213: capaciteit per dag.
	if _, err := e.pool.Exec(ctx, `INSERT INTO capacity_history (kind, key, day, label, location, used_bytes, size_bytes)
		VALUES ('node', 'x:/', current_date, '/', 'db-01', 90, 100)`); err != nil {
		t.Fatal(err)
	}
	_, body = getBody(t, c.base+"/api/v1/data/capacity_daily", tok.Token)
	if !strings.Contains(body, `"location":"db-01","name":"/","size_bytes":100,"used_bytes":90`) {
		t.Errorf("capacity_daily: %s", body)
	}
	// Backlog 214: kolommen kiezen.
	_, body = getBody(t, c.base+"/api/v1/data/capacity_daily?format=csv&columns=used_bytes,+location,used_bytes", tok.Token)
	if !strings.HasPrefix(body, "used_bytes,location\n90,db-01\n") {
		t.Errorf("columns: %q", body)
	}
	if s, body := getBody(t, c.base+"/api/v1/data/clusters?columns=name,geheim", tok.Token); s != http.StatusBadRequest || !strings.Contains(body, "geheim") {
		t.Errorf("onbekende kolom: %d %s", s, body)
	}
	for _, q := range []string{"/data/clusters?format=xml", "/data/incidents?from=gisteren", "/data/incidents?from=2026-01-02&to=2026-01-01", "/data/incidents?from=2020-01-01&to=2026-01-01"} {
		if s, _ := getBody(t, c.base+"/api/v1"+q, tok.Token); s != http.StatusBadRequest {
			t.Errorf("%s: %d, 400 verwacht", q, s)
		}
	}
	if s, _ := getBody(t, c.base+"/api/v1/data/geheim", tok.Token); s != http.StatusNotFound {
		t.Errorf("onbekende tabel: %d", s)
	}
}

func TestDataCSVFormulas(t *testing.T) {
	out := string(dataCSV([]string{"a", "b", "c"}, [][]any{{"=1+1", 1.5, nil}}))
	if out != "a,b,c\n'=1+1,1.5,\n" {
		t.Errorf("csv: %q", out)
	}
}

// Elke tabel staat in de API-gids (Instellingen → API → Data).
func TestDataSetsInGuide(t *testing.T) {
	b, err := os.ReadFile("../../web/src/app/(app)/instellingen/api/page.tsx")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dataSets {
		if !regexp.MustCompile(`\[\s*"` + d.Name + `",`).Match(b) {
			t.Errorf("tabel %s staat niet in dataSetGuide", d.Name)
		}
	}
}
