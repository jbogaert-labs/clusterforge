package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// TestAICVE: de AI-CVE-check. De pentest stuurt bevindingen met een
// cfa_-token (scope pentest); de AI weegt ze samen met de CVE's van apt
// (KEV minstens hoog, een melding per nieuwe kritieke); Oplossen maakt een
// rolling update per cluster met alleen de getroffen pakketten, nooit op
// een Proxmox-host.
func TestAICVE(t *testing.T) {
	e, c, f := aiSetup(t)
	ctx := context.Background()
	var ae apiErr
	if s := c.do("GET", "/api/v1/ai/cve", nil, &ae); s != http.StatusNotFound {
		t.Fatalf("plugin uit: %d %+v", s, ae)
	}
	if s := c.do("PUT", "/api/v1/plugins/ai-diagnose", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin ai-diagnose aanzetten: %d", s)
	}
	var cl uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('db', 'DB', 'generic', 'lab', 'healthy') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	ids := map[string]uuid.UUID{}
	for h, ip := range map[string]string{"db1": "192.168.77.41", "db2": "192.168.77.42", "pve1": "192.168.77.5"} {
		var n struct {
			ID uuid.UUID `json:"id"`
		}
		if s := c.do("POST", "/api/v1/nodes", map[string]any{"hostname": h, "primary_ip": ip}, &n); s != http.StatusCreated {
			t.Fatalf("node %s: %d", h, s)
		}
		ids[h] = n.ID
	}
	if _, err := e.pool.Exec(ctx, `UPDATE nodes SET cluster_id = $1, status = 'healthy' WHERE hostname IN ('db1', 'db2')`, cl); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"proxmox":{"node":"pve1"}}', now())`, ids["pve1"]); err != nil {
		t.Fatal(err)
	}
	openssl := func(host string, bins ...string) string {
		b, _ := json.Marshal(bins)
		return `{"package":"openssl","version":"3.0.15-1","release":"bookworm","binaries":` + string(b) + `,"fix_version":"3.0.16-1","kev":1,` +
			`"cves":[{"cve":"CVE-2026-0001","urgency":"high","fixed_version":"3.0.16-1","kev":true,"description":"remote"}]}`
	}
	for h, bins := range map[string][]string{"db1": {"openssl", "libssl3"}, "db2": {"libssl3", "openssl-provider-legacy"}, "pve1": {"libssl3"}} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO security_findings (kind, subject, key, node_id, severity, title, summary, fix, detail)
			VALUES ('cve', $1, 'openssl', $2, 'kritiek', 'openssl: 1 CVE', 'CVE-2026-0001', 'apt upgrade', $3)`,
			ids[h].String(), ids[h], openssl(h, bins...)); err != nil {
			t.Fatal(err)
		}
	}

	// De pentest stuurt zijn bevindingen: alleen met de scope pentest.
	other, _ := aiMint(t, c, "metrics", []string{"metrics"})
	body := map[string]any{"source": "pentest-ronde-2", "full": true, "findings": []map[string]any{
		{"host": "192.168.77.41", "port": 22, "title": "Zwakke SSH-MAC's", "severity": "medium", "description": "hmac-sha1, umac-64", "id": "ssh-mac"},
		{"host": "db1.lan.example", "port": 5432, "title": "PostgreSQL bereikbaar vanaf VLAN 10", "severity": "high"},
		{"host": "10.9.9.9", "port": 9000, "title": "Portainer-UI open", "severity": "high"},
		{"host": "10.9.9.9", "title": "Onzin", "severity": "heel erg"},
	}}
	if s, _ := aiCall(t, c, "POST", "/api/v1/pentest/findings", other, body, nil); s != http.StatusForbidden {
		t.Fatalf("token zonder scope pentest: %d", s)
	}
	pt, _ := aiMint(t, c, "pentest", []string{"pentest"})
	var res struct {
		Accepted  int      `json:"accepted"`
		Nodes     int      `json:"nodes"`
		Unmatched []string `json:"unmatched"`
		Skipped   []string `json:"skipped"`
	}
	if s, _ := aiCall(t, c, "POST", "/api/v1/pentest/findings", pt, body, &res); s != http.StatusOK || res.Accepted != 3 || res.Nodes != 1 ||
		!slices.Equal(res.Unmatched, []string{"10.9.9.9"}) || len(res.Skipped) != 1 {
		t.Fatalf("pentest inlezen: %d %+v", s, res)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM security_findings WHERE kind = 'pentest' AND node_id = $1`, ids["db1"]).Scan(&n); err != nil || n != 2 {
		t.Fatalf("pentest bij db1: %d %v", n, err)
	}
	// Een nieuwe volledige ronde zonder de SSH-bevinding: die is opgelost.
	body["findings"] = []map[string]any{{"host": "192.168.77.41", "port": 5432, "title": "PostgreSQL bereikbaar vanaf VLAN 10", "severity": "high"}}
	if s, _ := aiCall(t, c, "POST", "/api/v1/pentest/findings", pt, body, &res); s != http.StatusOK || res.Accepted != 1 {
		t.Fatalf("tweede ronde: %d %+v", s, res)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM security_findings WHERE kind = 'pentest' AND status = 'open'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("open pentest na de tweede ronde: %d %v", n, err)
	}

	// De AI weegt: 3 CVE's en 2 pentestbevindingen in één vraag.
	items := []string{}
	for i := 1; i <= 5; i++ {
		prio := "laag"
		if i == 1 {
			prio = "kritiek"
		}
		items = append(items, `{"nr":`+string(rune('0'+i))+`,"uitbuitbaar":"ja","prioriteit":"`+prio+`","waarom":"bereikbaar","fix_soort":"apt","fix":"openssl naar 3.0.16-1","commando":"# op db1\napt-get install --only-upgrade openssl"}`)
	}
	f.script(`{"items":[` + strings.Join(items, ",") + `]}`)
	var job gen.AiJob
	if s := c.do("POST", "/api/v1/ai/cve", nil, &job); s != http.StatusAccepted || job.Kind != gen.AiJobKindCve {
		t.Fatalf("CVE-check starten: %d %+v", s, job)
	}
	e.aiTick(t)
	var ov struct {
		Items []struct {
			FindingID uuid.UUID  `json:"finding_id"`
			Kind      string     `json:"kind"`
			Hostname  string     `json:"hostname"`
			HostKind  string     `json:"host_kind"`
			KEV       bool       `json:"kev"`
			Priority  string     `json:"priority"`
			Fixable   bool       `json:"fixable"`
			ActionID  *uuid.UUID `json:"action_id"`
			Command   string     `json:"command"`
		} `json:"items"`
		Stale int `json:"stale"`
	}
	if s := c.do("GET", "/api/v1/ai/cve", nil, &ov); s != http.StatusOK || len(ov.Items) != 5 || ov.Stale != 0 {
		t.Fatalf("advies: %d %+v", s, ov)
	}
	if ov.Items[0].Priority != "kritiek" || !ov.Items[0].KEV {
		t.Fatalf("KEV en kritiek eerst: %+v", ov.Items)
	}
	var db1CVE, pveCVE, pentest uuid.UUID
	for _, it := range ov.Items {
		if it.KEV && it.Priority != "kritiek" && it.Priority != "hoog" {
			t.Fatalf("KEV onder hoog: %+v", it)
		}
		switch {
		case it.Kind == "cve" && it.Hostname == "db1":
			db1CVE = it.FindingID
			if !it.Fixable {
				t.Fatalf("db1 zonder knop: %+v", it)
			}
		case it.Kind == "cve" && it.Hostname == "pve1":
			pveCVE = it.FindingID
			if it.Fixable || it.HostKind != "proxmox" {
				t.Fatalf("Proxmox-host met knop: %+v", it)
			}
		case it.Kind == "pentest" && it.Hostname == "db1":
			pentest = it.FindingID
		}
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'security.cve_critical'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("melding kritiek: %d %v", n, err)
	}
	// De AI las alleen: geen enkele tool, geen pull of ander model.
	f.checkOnlyAllowed(t)
	_, chats := f.requests()
	if last := chats[len(chats)-1]; !strings.Contains(last.Messages[1].Content, "KEV=ja") || !strings.Contains(last.Messages[1].Content, "pve1 (proxmox)") {
		t.Fatalf("de vraag aan het model: %s", last.Messages[1].Content)
	}

	// Oplossen: een rolling update over het cluster met alleen de
	// getroffen pakketten (van db1 en db2 samen), met snapshot.
	var act gen.AiAction
	if s := c.do("POST", "/api/v1/ai/cve/"+db1CVE.String()+"/fix", nil, &act); s != http.StatusOK || act.Status != gen.AiActionStatusPending ||
		act.Source != gen.AiActionSourceCve || act.Path != "/updates" {
		t.Fatalf("oplossen: %d %+v", s, act)
	}
	b, _ := json.Marshal(act.Body)
	if !strings.Contains(string(b), `"cluster_id":"`+cl.String()+`"`) || !strings.Contains(string(b), `"only":["libssl3","openssl","openssl-provider-legacy"]`) ||
		!strings.Contains(string(b), `"snapshot":true`) {
		t.Fatalf("body: %s", b)
	}
	// Nog eens: hetzelfde voorstel.
	var again gen.AiAction
	if s := c.do("POST", "/api/v1/ai/cve/"+db1CVE.String()+"/fix", nil, &again); s != http.StatusOK || again.Id != act.Id {
		t.Fatalf("tweede klik: %d %+v", s, again)
	}
	// Proxmox-host: alleen advies.
	if s := c.do("POST", "/api/v1/ai/cve/"+pveCVE.String()+"/fix", nil, &ae); s != http.StatusConflict || ae.Code != "host_only" {
		t.Fatalf("Proxmox-host oplossen: %d %+v", s, ae)
	}
	// Een pentestbevinding (apt-advies zonder pakketlijst): geen knop.
	if s := c.do("POST", "/api/v1/ai/cve/"+pentest.String()+"/fix", nil, &ae); s != http.StatusBadRequest {
		t.Fatalf("pentest oplossen: %d %+v", s, ae)
	}
	// Ook een andere AI-fix op de Proxmox-host houdt de vangrail tegen.
	if _, err := e.pool.Exec(ctx, `INSERT INTO ai_actions (source, tool, title, risk, method, path, body, expires_at)
		VALUES ('diagnose', 'node_herstarten', 'pve1 herstarten', 'hoog', 'POST', '/nodes/'||$1::text||'/actions', '{"action":"reboot"}', now() + interval '1 hour')`,
		ids["pve1"]); err != nil {
		t.Fatal(err)
	}
	var hostAct uuid.UUID
	_ = e.pool.QueryRow(ctx, `SELECT id FROM ai_actions WHERE title = 'pve1 herstarten'`).Scan(&hostAct)
	if s := c.do("POST", "/api/v1/ai/actions/"+hostAct.String()+"/execute", map[string]any{"password": "een-lang-wachtwoord"}, &ae); s != http.StatusConflict || ae.Code != "host_only" {
		t.Fatalf("herstart Proxmox-host: %d %+v", s, ae)
	}

	// Een veranderde bevinding is verouderd en komt in de volgende ronde.
	if _, err := e.pool.Exec(ctx, `UPDATE security_findings SET summary = 'CVE-2026-0001, CVE-2026-0002' WHERE id = $1`, db1CVE); err != nil {
		t.Fatal(err)
	}
	if c.do("GET", "/api/v1/ai/cve", nil, &ov); ov.Stale != 1 {
		t.Fatalf("verouderd: %+v", ov.Stale)
	}

	// De nacht: na het uur één ronde per dag, zonder gebruiker.
	if _, err := e.pool.Exec(ctx, `DELETE FROM ai_jobs WHERE kind = 'cve'; UPDATE ai_settings SET cve_hour = 0`); err != nil {
		t.Fatal(err)
	}
	e.ai.Now = func() time.Time { return time.Now().Add(5 * time.Minute) }
	f.script(`{"items":[{"nr":1,"uitbuitbaar":"nee","prioriteit":"middel","waarom":"x","fix_soort":"apt","fix":"y","commando":""}]}`)
	e.aiTick(t)
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM ai_jobs WHERE kind = 'cve' AND user_id IS NULL AND status = 'done'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("nachtelijke ronde: %d %v", n, err)
	}
	if c.do("GET", "/api/v1/ai/cve", nil, &ov); ov.Stale != 0 {
		t.Fatalf("na de nacht verouderd: %+v", ov.Stale)
	}
	// Met de kill-switch geen nachtelijke ronde meer.
	if s := c.do("POST", "/api/v1/ai/kill-switch", map[string]any{"on": true}, nil); s != http.StatusOK {
		t.Fatalf("kill-switch: %d", s)
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM ai_jobs WHERE kind = 'cve'`); err != nil {
		t.Fatal(err)
	}
	e.ai.Now = func() time.Time { return time.Now().Add(10 * time.Minute) }
	e.ai.Tick(ctx)
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM ai_jobs WHERE kind = 'cve'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("ronde met kill-switch: %d %v", n, err)
	}
}
