package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/lookforge"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/security"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/zfsops"
)

type onePVEHost struct{}

func (onePVEHost) Hosts(context.Context) ([]pvehost.Host, []pvehost.Missing, error) {
	return []pvehost.Host{{PVENode: "pve1", Online: true}}, nil, nil
}

// TestTokenClusterLimit: a key for some clusters sees and changes nothing
// outside them, whatever its purpose. A purpose that covers everything
// refuses such a key.
func TestTokenClusterLimit(t *testing.T) {
	e, c := adminClient(t)
	ctx := t.Context()
	cluster := func(slug, host, ip string) (id, node string) {
		if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (name, slug, environment, type) VALUES ($1, $1, 'test', 'docker') RETURNING id::text`, slug).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id, primary_ip) VALUES ($1, $2, $3::inet) RETURNING id::text`, host, id, ip).Scan(&node); err != nil {
			t.Fatal(err)
		}
		return id, node
	}
	own, ownNode := cluster("eigen", "eigen-01", "192.0.2.11")
	_, otherNode := cluster("ander", "ander-01", "192.0.2.12")
	exec := func(sql string, args ...any) {
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO nodes (hostname, primary_ip) VALUES ('los-01', '192.0.2.13')`)
	log := slog.New(slog.DiscardHandler)
	e.api.lookforge = lookforge.NewService(e.pool, events.NewWriter(store.New(e.pool), log), log, lfBus{})
	if s := c.do("PUT", "/api/v1/plugins/lookforge", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin: %d", s)
	}
	exec(`INSERT INTO lookforge_sources (name, node_id, path) VALUES ('Andere site', $1, '/var/www/site')`, otherNode)
	e.api.zfsOps = zfsops.NewService(nil, nil, nil, onePVEHost{})

	mint := func(scope string, clusters ...string) string {
		var tok struct {
			Token string `json:"token"`
		}
		if s := c.do("POST", "/api/v1/api-tokens", map[string]any{"name": scope + strings.Join(clusters, "-"), "scopes": []string{scope}, "cluster_ids": clusters}, &tok); s != http.StatusCreated {
			t.Fatalf("token %s: %d", scope, s)
		}
		return tok.Token
	}
	call := func(method, path, token string, body, out any) (int, string) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, c.base+"/api/v1"+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		text, _ := io.ReadAll(resp.Body)
		if out != nil {
			_ = json.Unmarshal(text, out)
		}
		return resp.StatusCode, string(text)
	}

	pentest := mint("pentest", own)
	var inv struct {
		Items []pentestNode `json:"items"`
	}
	if s, body := call("GET", "/pentest/nodes", pentest, nil, &inv); s != http.StatusOK || len(inv.Items) != 1 || inv.Items[0].ID.String() != ownNode {
		t.Errorf("inventory of one cluster: %d %s", s, body)
	}
	if s, body := call("GET", "/pentest/nodes", mint("pentest"), nil, &inv); s != http.StatusOK || len(inv.Items) != 3 {
		t.Errorf("inventory of every cluster: %d %s", s, body)
	}
	var res security.PentestResult
	findings := []map[string]any{}
	for _, host := range []string{"eigen-01", "ander-01", "192.0.2.12", "los-01", "198.51.100.9"} {
		findings = append(findings, map[string]any{"host": host, "port": 443, "title": "Test", "severity": "critical"})
	}
	if s, body := call("POST", "/pentest/findings", pentest, map[string]any{"full": true, "findings": findings}, &res); s != http.StatusOK || res.Accepted != 1 || len(res.Skipped) != 4 {
		t.Errorf("findings for other clusters: %d %s", s, body)
	}
	var kept []uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT coalesce(array_agg(node_id), '{}') FROM security_findings WHERE kind = 'pentest'`).Scan(&kept); err != nil || len(kept) != 1 || kept[0].String() != ownNode {
		t.Errorf("kept findings: %v %v", kept, err)
	}

	for scope, path := range map[string]string{"zfs": "/zfs/hosts", "lookforge.fetch": "/lookforge/apps"} {
		if s, body := call("GET", path, mint(scope, own), nil, nil); s != http.StatusForbidden || !strings.Contains(body, "alle clusters") {
			t.Errorf("%s with a key for one cluster: %d %s", path, s, body)
		}
		if s, body := call("GET", path, mint(scope), nil, nil); s != http.StatusOK {
			t.Errorf("%s with a key for every cluster: %d %s", path, s, body)
		}
	}
}
