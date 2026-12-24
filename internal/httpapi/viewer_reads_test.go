package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestViewerSensitiveReads: routes that return the content of node files,
// read live as root, answer 403 to a read-only user and to an AI token
// with ai.read (security review CF-01). The version diff answers, but
// without diff text.
func TestViewerSensitiveReads(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	var node string
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('web1') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if s := c.do("PUT", "/api/v1/plugins/configbestanden", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin configbestanden aan: %d", s)
	}
	e.createUser("lezer", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("lezer", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login kijker: %d", s)
	}
	for _, p := range []string{
		"/api/v1/config-files/nodes/" + node + "/diff?path=/etc/postfix/sasl_passwd&from=live&to=live",
		"/api/v1/config-files/compare?path=/etc/hosts&a=" + node + "&b=" + node,
		// Who signs in to the published apps, and from which address.
		"/api/v1/publish/logins",
	} {
		if s := v.do("GET", p, nil, nil); s != http.StatusForbidden {
			t.Fatalf("kijker %s: %d", p, s)
		}
		if s := c.do("GET", p, nil, nil); s == http.StatusForbidden {
			t.Fatalf("beheerder %s: %d", p, s)
		}
	}

	// Users: a viewer sees only the own account.
	var users struct {
		Items []struct {
			Username string `json:"username"`
		} `json:"items"`
	}
	if s := v.do("GET", "/api/v1/users", nil, &users); s != http.StatusOK || len(users.Items) != 1 || users.Items[0].Username != "lezer" {
		t.Fatalf("gebruikers voor kijker: %d %+v", s, users)
	}
	if s := c.do("GET", "/api/v1/users", nil, &users); s != http.StatusOK || len(users.Items) != 2 {
		t.Fatalf("gebruikers voor beheerder: %d %+v", s, users)
	}

	// Node facts: machine_id only for an administrator.
	if _, err := e.pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"hostname":"web1","machine_id":"0123456789abcdef"}', now())`, node); err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Facts map[string]any `json:"facts"`
	}
	if s := v.do("GET", "/api/v1/nodes/"+node+"/facts", nil, &facts); s != http.StatusOK || facts.Facts["machine_id"] != nil || facts.Facts["hostname"] != "web1" {
		t.Fatalf("facts voor kijker: %d %+v", s, facts)
	}
	facts.Facts = nil
	if s := c.do("GET", "/api/v1/nodes/"+node+"/facts", nil, &facts); s != http.StatusOK || facts.Facts["machine_id"] != "0123456789abcdef" {
		t.Fatalf("facts voor beheerder: %d %+v", s, facts)
	}
}

// TestAIReadDecisions: every GET route of the API is either readable for
// an AI token or denied, by an explicit decision (security review CF-19).
// A new top-level part of the API fails here until it is added to
// aiReadAllow or aiReadDeny.
func TestAIReadDecisions(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	denied := func(first string) bool {
		return slices.ContainsFunc(aiReadDeny, func(d string) bool { return d == "/"+first })
	}
	var missing []string
	for p, ops := range spec.Paths {
		if _, ok := ops["get"]; !ok {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
		if slices.Contains(aiReadAllow, first) || denied(first) || aiReadDenied(p) {
			continue
		}
		if !slices.Contains(missing, first) {
			missing = append(missing, first)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		t.Fatalf("GET-routes zonder AI-leesbeslissing (zet ze in aiReadAllow of aiReadDeny): %v", missing)
	}
	for _, a := range aiReadAllow {
		if denied(a) {
			t.Fatalf("%s staat in aiReadAllow en aiReadDeny", a)
		}
	}
	// The content routes of CF-01 stay closed, whatever the allow list says.
	for _, p := range []string{"/config-files/compare", "/config-files/nodes/x/diff", "/config-backups/versions/x/diff", "/commands/x", "/self/export"} {
		if !aiReadDenied(p) {
			t.Fatalf("%s is leesbaar voor de AI", p)
		}
	}
}

// TestDiscoveryRuleCredentials: the credentials of a discovery rule and of
// the items it makes stay on the server, like those of an item. Saving the
// rule as the browser got it keeps them.
func TestDiscoveryRuleCredentials(t *testing.T) {
	e, c := adminClient(t)
	if s := c.do("PUT", "/api/v1/plugins/"+monitor.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin monitoring: %d", s)
	}
	var tpl struct {
		ID string `json:"id"`
	}
	if s := c.do("POST", "/api/v1/monitor/templates", map[string]any{"name": "Databases"}, &tpl); s != http.StatusCreated {
		t.Fatalf("template: %d", s)
	}
	params := func(pw string) map[string]any {
		return map[string]any{"url": "https://app.example/{#DB}", "username": "cf", "password": pw}
	}
	item := func(name, pw string) map[string]any {
		return map[string]any{"key": name + "[{#DB}]", "name": name, "type": "http", "value_type": "text", "params": params(pw)}
	}
	rule := map[string]any{"key": "app.discovery", "name": "Apps", "type": "http", "params": params("geheim-regel"),
		"item_prototypes": []any{item("a", "geheim-a"), item("b", "geheim-b")}}
	base := "/api/v1/monitor/templates/" + tpl.ID + "/discovery"
	var saved map[string]any
	if s := c.do("POST", base, rule, &saved); s != http.StatusCreated {
		t.Fatalf("discovery rule: %d", s)
	}
	e.createUser("lezer", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("lezer", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	for who, cl := range map[string]*client{"viewer": v, "administrator": c} {
		s, _, body := cl.get(base)
		if s != http.StatusOK || strings.Contains(body, "geheim") || strings.Count(body, monitor.SecretMask) != 3 {
			t.Errorf("%s: %d %s", who, s, body)
		}
	}

	// The browser sends back what it got, with one item renamed and one new.
	id := saved["id"].(string)
	for _, k := range []string{"id", "template_id", "host_id"} {
		delete(saved, k)
	}
	items := saved["item_prototypes"].([]any)
	items[0].(map[string]any)["key"] = "c[{#DB}]"
	saved["item_prototypes"] = append(items, item("d", "geheim-d"))
	if s := c.do("PUT", "/api/v1/monitor/discovery/"+id, saved, &saved); s != http.StatusOK {
		t.Fatalf("save: %d", s)
	}
	if b, _ := json.Marshal(saved); strings.Contains(string(b), "geheim") {
		t.Errorf("answer to saving: %s", b)
	}
	rules, err := e.api.monitor.ListDiscoveryRules(t.Context(), uuid.MustParse(tpl.ID))
	if err != nil || len(rules) != 1 || len(rules[0].ItemPrototypes) != 3 {
		t.Fatalf("rules: %+v %v", rules, err)
	}
	got := []any{rules[0].Params["password"]}
	for _, p := range rules[0].ItemPrototypes {
		got = append(got, p.Params["password"])
	}
	if !slices.Equal(got, []any{"geheim-regel", "geheim-a", "geheim-b", "geheim-d"}) {
		t.Errorf("stored: %v", got)
	}
}
