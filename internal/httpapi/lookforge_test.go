package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/lookforge"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// lfBus plays an agent with one file.
type lfBus struct{}

func (lfBus) WebFiles(_ context.Context, _ uuid.UUID, req protocol.WebFilesRequest) (protocol.WebFilesResponse, error) {
	switch req.Op {
	case protocol.WebFilesOpList:
		return protocol.WebFilesResponse{Root: req.Path, Files: []protocol.WebFile{{Path: "index.html", Size: 6,
			SHA256: "b7d082ee12e91b756ea22e8513b8594eebcf5d39fab813da3cb55794dc888ad7"}}}, nil
	case protocol.WebFilesOpRead:
		return protocol.WebFilesResponse{Data: []byte("<html>"), EOF: true}, nil
	}
	return protocol.WebFilesResponse{}, nil
}

func TestLookForgeAPI(t *testing.T) {
	e, c := adminClient(t)
	log := slog.New(slog.DiscardHandler)
	e.api.lookforge = lookforge.NewService(e.pool, events.NewWriter(store.New(e.pool), log), log, lfBus{})
	ctx := context.Background()
	var node uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname, lifecycle) VALUES ('web-01', 'active') RETURNING id`).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, 'UNKEYLOOKFORGE', $2)`, node, protocol.WebFilesSince); err != nil {
		t.Fatal(err)
	}

	// Off by default.
	if s := c.do("GET", "/api/v1/lookforge", nil, nil); s != http.StatusNotFound {
		t.Fatalf("plugin off: %d", s)
	}
	if s := c.do("PUT", "/api/v1/plugins/lookforge", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	var v lookforge.View
	if s := c.do("POST", "/api/v1/lookforge/sources", map[string]any{"name": "Site", "node_id": node, "path": "/var/www/site"}, &v); s != http.StatusOK || len(v.Sources) != 1 {
		t.Fatalf("approve: %d %+v", s, v)
	}
	var bad apiErr
	if s := c.do("POST", "/api/v1/lookforge/sources", map[string]any{"name": "Root", "node_id": node, "path": "/"}, &bad); s != http.StatusBadRequest || bad.Code != "validation" {
		t.Fatalf("approve /: %d %+v", s, bad)
	}

	mint := func(scopes ...string) string {
		var tok struct {
			Token string `json:"token"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": "lf-" + uuid.NewString()[:6], "scopes": scopes}, &tok); s != http.StatusCreated {
			t.Fatalf("token %v: %d", scopes, s)
		}
		return tok.Token
	}
	key, other := mint("lookforge.fetch"), mint("dashboard")
	call := func(method, path, token string, out any) (int, string) {
		req, _ := http.NewRequest(method, c.base+"/api/v1"+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if out != nil {
			_ = json.Unmarshal(b, out)
		}
		var e apiErr
		_ = json.Unmarshal(b, &e)
		return resp.StatusCode, e.Code
	}
	// The fetch API has its own error codes for keys.
	if s, code := call("GET", "/lookforge/apps", "", nil); s != http.StatusUnauthorized || code != "invalid_key" {
		t.Errorf("no key: %d %s", s, code)
	}
	if s, code := call("GET", "/lookforge/apps", "cfa_wrong", nil); s != http.StatusUnauthorized || code != "invalid_key" {
		t.Errorf("wrong key: %d %s", s, code)
	}
	if s, code := call("GET", "/lookforge/apps", other, nil); s != http.StatusForbidden || code != "missing_scope" {
		t.Errorf("other scope: %d %s", s, code)
	}
	// And the key cannot do anything else.
	if s, _ := call("GET", "/nodes", key, nil); s != http.StatusUnauthorized && s != http.StatusForbidden {
		t.Errorf("key on another route: %d", s)
	}
	var apps struct {
		Apps []lookforge.App `json:"apps"`
	}
	if s, _ := call("GET", "/lookforge/apps", key, &apps); s != http.StatusOK || len(apps.Apps) != 1 || apps.Apps[0].NodeName != "web-01" {
		t.Fatalf("apps: %d %+v", s, apps)
	}
	var f lookforge.Fetch
	if s, _ := call("POST", "/lookforge/apps/"+apps.Apps[0].AppID.String()+"/fetch", key, &f); s != http.StatusAccepted || f.ID == uuid.Nil {
		t.Fatalf("fetch: %d %+v", s, f)
	}
	e.api.lookforge.Wait()
	if s, _ := call("GET", "/lookforge/fetches/"+f.ID.String(), key, &f); s != http.StatusOK || f.Status != "done" {
		t.Fatalf("status: %d %+v", s, f)
	}
	// Which key fetched it is for administrators.
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	reader := e.client()
	if s, _, _ := reader.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	for cl, want := range map[*client]bool{c: true, reader: false} {
		var v lookforge.View
		if s := cl.do("GET", "/api/v1/lookforge", nil, &v); s != http.StatusOK || len(v.Fetches) != 1 || (v.Fetches[0].TokenName != "") != want {
			t.Errorf("admin %v: %d %+v", want, s, v.Fetches)
		}
	}
	req, _ := http.NewRequest("GET", c.base+"/api/v1/lookforge/fetches/"+f.ID.String()+"/bundle", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/zip" || !bytes.HasPrefix(b, []byte("PK")) {
		t.Fatalf("bundle: %d %s %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(b))
	}
	if s, code := call("POST", "/lookforge/apps/"+uuid.NewString()+"/fetch", key, nil); s != http.StatusNotFound || code != "not_found" {
		t.Errorf("unknown app: %d %s", s, code)
	}
	if s, _ := call("DELETE", "/lookforge/fetches/"+f.ID.String(), key, nil); s != http.StatusNoContent {
		t.Errorf("delete: %d", s)
	}
	if s, _ := call("GET", "/lookforge/fetches/"+f.ID.String(), key, nil); s != http.StatusNotFound {
		t.Errorf("after delete: %d", s)
	}
	if s := c.do("PUT", "/api/v1/plugins/lookforge", map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin off: %d", s)
	}
	if s, _ := call("GET", "/lookforge/apps", key, nil); s != http.StatusNotFound {
		t.Errorf("fetch API with the plugin off: %d", s)
	}
}
