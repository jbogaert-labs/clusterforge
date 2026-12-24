package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestPublishViewer: a read-only user sees which sites are published and
// what changed, without the own nginx text of a host, which can hold a
// password or a key, and without the account and mail address that
// ClusterForge uses for NPM.
func TestPublishViewer(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	var node string
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('npm1') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if s := c.do("PUT", "/api/v1/publish/settings", map[string]any{
		"domain": "example.org", "npm_node_id": node, "npm_identity": "npm-login@example.org", "npm_secret": "npm-geheim",
		"defaults": map[string]any{"letsencrypt_email": "mail@example.org"},
	}, nil); s != http.StatusOK {
		t.Fatalf("instellingen: %d", s)
	}
	const own = `proxy_set_header Authorization "Basic bmVwOmdlaGVpbQ==";`
	if _, err := e.pool.Exec(ctx, `INSERT INTO publish_reads (kind, data) VALUES ('npm', jsonb_build_object('hostname', 'npm1', 'hosts', jsonb_build_array(
		jsonb_build_object('id', 7, 'domain_names', jsonb_build_array('wiki.example.org'), 'forward_scheme', 'http', 'forward_host', '192.0.2.10',
			'forward_port', 8080, 'enabled', true, 'advanced_config', $1::text))))`, own); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO publish_changes (npm_host_id, domain, action, old, new)
		VALUES (7, 'wiki.example.org', 'update', jsonb_build_object('advanced_config', $1::text), jsonb_build_object('advanced_config', $1::text || ' # nieuw'))`, own); err != nil {
		t.Fatal(err)
	}
	if s := c.do("PUT", "/api/v1/publish/theme", map[string]any{"template_auth": "", "template_plain": own + "\n{css}", "css_default": ""}, nil); s != http.StatusOK {
		t.Fatalf("sjabloon: %d", s)
	}
	e.createUser("lezer", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("lezer", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login kijker: %d", s)
	}

	type overview struct {
		Settings struct {
			Domain   string `json:"domain"`
			Identity string `json:"npm_identity"`
			Defaults struct {
				Email string `json:"letsencrypt_email"`
			} `json:"defaults"`
		} `json:"settings"`
		Hosts []struct {
			Domains     []string `json:"domains"`
			HasAdvanced bool     `json:"has_advanced"`
			Advanced    string   `json:"advanced"`
		} `json:"hosts"`
	}
	type change struct {
		Old     map[string]any `json:"old"`
		New     map[string]any `json:"new"`
		Summary []string       `json:"summary"`
	}
	const ovPath, changesPath, settingsPath, themePath = "/api/v1/publish/overview", "/api/v1/publish/changes", "/api/v1/publish/settings", "/api/v1/publish/theme"

	// The administrator sees it all, to edit it.
	var ov overview
	if s := c.do("GET", ovPath, nil, &ov); s != http.StatusOK || len(ov.Hosts) != 1 || ov.Hosts[0].Advanced != own ||
		ov.Settings.Identity != "npm-login@example.org" || ov.Settings.Defaults.Email != "mail@example.org" {
		t.Fatalf("overzicht beheerder: %d %+v", s, ov)
	}
	var ch []change
	if s := c.do("GET", changesPath, nil, &ch); s != http.StatusOK || len(ch) != 1 || ch[0].Old["advanced_config"] != own {
		t.Fatalf("wijzigingen beheerder: %d %+v", s, ch)
	}
	if s := c.do("GET", themePath, nil, nil); s != http.StatusOK {
		t.Fatalf("sjabloon beheerder: %d", s)
	}

	ov, ch = overview{}, nil
	if s := v.do("GET", ovPath, nil, &ov); s != http.StatusOK || len(ov.Hosts) != 1 || ov.Hosts[0].Domains[0] != "wiki.example.org" ||
		!ov.Hosts[0].HasAdvanced || ov.Settings.Domain != "example.org" {
		t.Fatalf("overzicht kijker: %d %+v", s, ov)
	}
	if s := v.do("GET", changesPath, nil, &ch); s != http.StatusOK || len(ch) != 1 || strings.Join(ch[0].Summary, ",") != "Advanced aangepast" {
		t.Fatalf("wijzigingen kijker: %d %+v", s, ch)
	}
	for _, p := range []string{ovPath, changesPath, settingsPath, themePath} {
		_, _, body := v.get(p)
		for _, secret := range []string{"bmVwOmdlaGVpbQ", "npm-login@example.org", "mail@example.org"} {
			if strings.Contains(body, secret) {
				t.Errorf("kijker leest %q in %s", secret, p)
			}
		}
	}
	if s := v.do("GET", themePath, nil, nil); s != http.StatusForbidden {
		t.Errorf("sjabloon kijker: %d", s)
	}
}
