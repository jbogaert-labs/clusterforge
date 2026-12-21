package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestMonitorOData covers the BI feed: the token (Bearer and Basic), the
// scope, the service document, $metadata, a filtered table, $count and
// the errors a client gets.
func TestMonitorOData(t *testing.T) {
	e, c := adminClient(t)
	if s := c.do("PUT", "/api/v1/plugins/monitoring", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	mint := func(scopes ...string) string {
		var tok struct {
			Token string `json:"token"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "powerbi", "scopes": scopes}, &tok); s != http.StatusCreated {
			t.Fatalf("token %v: %d", scopes, s)
		}
		return tok.Token
	}
	bi, other := mint("monitor.bi"), mint("monitor.api")
	for _, name := range []string{"ups", "switch"} {
		if s := c.do("POST", "/api/v1/monitor/hosts", map[string]any{"name": name, "address": "192.0.2.9", "mode": "cf",
			"tags": []map[string]string{{"tag": "site", "value": "lab"}}}, nil); s != http.StatusCreated {
			t.Fatalf("host %s: %d", name, s)
		}
	}

	get := func(path string, auth func(*http.Request)) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest("GET", c.base+path, nil)
		if auth != nil {
			auth(req)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp, buf.Bytes()
	}
	basic := func(r *http.Request) { r.SetBasicAuth("anything", bi) }
	bearer := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+bi) }

	// Without a token the feed asks for Basic authentication.
	resp, _ := get("/api/v1/monitor/odata/", nil)
	if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("no token: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	if resp, _ := get("/api/v1/monitor/odata/", func(r *http.Request) { r.SetBasicAuth("x", other) }); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("other scope: %d", resp.StatusCode)
	}

	resp, body := get("/api/v1/monitor/odata/", basic)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("OData-Version") != "4.0" || !strings.Contains(string(body), `"name":"HourlyTrends"`) {
		t.Fatalf("service document: %d %s", resp.StatusCode, body)
	}
	resp, body = get("/api/v1/monitor/odata/$metadata", bearer)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/xml") ||
		!strings.Contains(string(body), `<EntitySet Name="Problems" EntityType="ClusterForge.Monitoring.Problem"/>`) {
		t.Fatalf("metadata: %d %s", resp.StatusCode, body)
	}

	q := url.Values{"$filter": {"Name eq 'ups' and Kind ne 'node'"}, "$select": {"Name,Tags"}, "$count": {"true"}}
	resp, body = get("/api/v1/monitor/odata/Hosts?"+q.Encode(), basic)
	var doc struct {
		Context string           `json:"@odata.context"`
		Count   int              `json:"@odata.count"`
		Value   []map[string]any `json:"value"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &doc) != nil {
		t.Fatalf("hosts: %d %s", resp.StatusCode, body)
	}
	if doc.Count != 1 || len(doc.Value) != 1 || doc.Value[0]["Name"] != "ups" || doc.Value[0]["Tags"] != "site=lab" ||
		!strings.HasSuffix(doc.Context, "/api/v1/monitor/odata/$metadata#Hosts(Name,Tags)") {
		t.Fatalf("hosts: %s", body)
	}
	if _, ok := doc.Value[0]["Id"]; ok {
		t.Fatal("Id was not selected")
	}
	// Paging follows the client's page size.
	resp, body = get("/api/v1/monitor/odata/Hosts?$orderby=Name", func(r *http.Request) {
		basic(r)
		r.Header.Set("Prefer", "odata.maxpagesize=1")
	})
	var page struct {
		Next  string           `json:"@odata.nextLink"`
		Value []map[string]any `json:"value"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &page) != nil || len(page.Value) != 1 || page.Value[0]["Name"] != "switch" ||
		!strings.Contains(page.Next, "$skiptoken=1") && !strings.Contains(page.Next, "%24skiptoken=1") {
		t.Fatalf("page: %d %s", resp.StatusCode, body)
	}

	if resp, body := get("/api/v1/monitor/odata/Hosts/$count", basic); resp.StatusCode != http.StatusOK || string(body) != "2" {
		t.Fatalf("count: %d %s", resp.StatusCode, body)
	}
	if resp, body := get("/api/v1/monitor/odata/Problems?$filter=Severity%20ge%204", basic); resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"value":[]`) {
		t.Fatalf("problems: %d %s", resp.StatusCode, body)
	}
	if resp, body := get("/api/v1/monitor/odata/Items?$filter=Host%20eq%20'ups'", basic); resp.StatusCode != http.StatusOK {
		t.Fatalf("items: %d %s", resp.StatusCode, body)
	}
	for path, status := range map[string]int{
		"/api/v1/monitor/odata/Nope":                                       http.StatusNotFound,
		"/api/v1/monitor/odata/Hosts?$expand=Items":                        http.StatusNotImplemented,
		"/api/v1/monitor/odata/Hosts?$filter=Nope%20eq%201":                http.StatusBadRequest,
		"/api/v1/monitor/odata/HourlyTrends":                               http.StatusBadRequest, // no VictoriaMetrics in tests
		"/api/v1/monitor/odata/DailyTrends?$filter=Time%20ge%202020-01-01": http.StatusBadRequest,
	} {
		resp, body := get(path, basic)
		if resp.StatusCode != status || !strings.Contains(string(body), `"error"`) {
			t.Errorf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
}

// TestMonitorBIExports covers the scheduled exports through the API: add,
// run, download as admin, the newest file with a monitor.bi token, and
// that a viewer cannot reach them.
func TestMonitorBIExports(t *testing.T) {
	e, c := adminClient(t)
	if s := c.do("PUT", "/api/v1/plugins/monitoring", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := c.do("POST", "/api/v1/monitor/hosts", map[string]any{"name": "ups", "address": "192.0.2.9", "mode": "cf"}, nil); s != http.StatusCreated {
		t.Fatalf("host: %d", s)
	}
	type file struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Rows int    `json:"rows"`
	}
	type export struct {
		ID        string `json:"id"`
		LastError string `json:"last_error"`
		Files     []file `json:"files"`
	}
	if s := c.do("POST", "/api/v1/monitor/bi-exports", map[string]any{"name": "x", "table": "Hosts", "format": "xlsx", "schedule": "daily"}, nil); s != http.StatusBadRequest {
		t.Fatalf("bad format: %d", s)
	}
	var ex export
	if s := c.do("POST", "/api/v1/monitor/bi-exports", map[string]any{"name": "Hosts", "table": "Hosts", "format": "csv", "schedule": "daily", "enabled": true}, &ex); s != http.StatusCreated {
		t.Fatalf("create: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/bi-exports/"+ex.ID+"/run", nil, &ex); s != http.StatusOK || ex.LastError != "" || len(ex.Files) != 1 || ex.Files[0].Rows != 1 {
		t.Fatalf("run: %d %+v", s, ex)
	}
	var list []export
	if s := c.do("GET", "/api/v1/monitor/bi-exports", nil, &list); s != http.StatusOK || len(list) != 1 {
		t.Fatalf("list: %d %v", s, list)
	}

	get := func(path string, auth func(*http.Request)) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", c.base+path, nil)
		if auth != nil {
			auth(req)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp, buf.String()
	}
	var tok struct {
		Token string `json:"token"`
	}
	if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "powerbi", "scopes": []string{"monitor.bi"}}, &tok); s != http.StatusCreated {
		t.Fatalf("token: %d", s)
	}
	resp, body := get("/api/v1/monitor/bi-files/"+ex.ID, func(r *http.Request) { r.SetBasicAuth("x", tok.Token) })
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), ex.Files[0].Name) || !strings.Contains(body, "ups") {
		t.Fatalf("bi file: %d %q", resp.StatusCode, body)
	}
	if resp, _ := get("/api/v1/monitor/bi-files/"+ex.ID, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bi file without token: %d", resp.StatusCode)
	}

	// A viewer cannot list or download the exports.
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatal("login viewer")
	}
	if s := viewer.do("GET", "/api/v1/monitor/bi-exports", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer list: %d", s)
	}
	if s := viewer.do("GET", "/api/v1/monitor/bi-exports/"+ex.ID+"/files/"+ex.Files[0].ID, nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer download: %d", s)
	}
	if s := c.do("DELETE", "/api/v1/monitor/bi-exports/"+ex.ID, nil, nil); s != http.StatusNoContent {
		t.Fatalf("delete: %d", s)
	}
}
