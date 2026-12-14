package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// TestCertificates: het certificaat dat de agent op een node vond, staat in
// de lijst met cluster, status en dagen.
func TestCertificates(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var clusterID, nodeID string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'prod') RETURNING id`).Scan(&clusterID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (cluster_id, hostname, role) VALUES ($1, 'web-01', 'node') RETURNING id`, clusterID).Scan(&nodeID); err != nil {
		t.Fatal(err)
	}
	after := time.Now().Add(5*24*time.Hour + time.Hour).UTC().Format(time.RFC3339)
	facts := `{"certificates":[{"path":"/etc/nginx/ssl/web.pem","subject":"web.example.be","dns_names":["web.example.be"],"issuer":"R11","not_after":"` + after + `"}]}`
	if _, err := e.pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, nodeID, facts); err != nil {
		t.Fatal(err)
	}
	var ov struct {
		Items []struct {
			Source, Name, Where, Status, Path string
			Days                              int
			LetsEncrypt                       bool `json:"lets_encrypt"`
			Cluster                           *struct{ Slug string }
			Link                              string
		} `json:"items"`
		Counts map[string]int `json:"counts"`
	}
	if s := c.do("GET", "/api/v1/certificates", nil, &ov); s != http.StatusOK || len(ov.Items) != 1 {
		t.Fatalf("certificaten: %d %+v", s, ov)
	}
	it := ov.Items[0]
	if it.Source != "node" || it.Name != "web.example.be" || it.Where != "web-01" || it.Status != "urgent" || it.Days != 5 ||
		!it.LetsEncrypt || it.Cluster == nil || it.Cluster.Slug != "web" || it.Link != "/nodes/detail?id="+nodeID || ov.Counts["urgent"] != 1 {
		t.Fatalf("item: %+v %v", it, ov.Counts)
	}

	// In "Wat moet ik doen": Let's Encrypt binnen een week als eigen regel
	// (vernieuwen loopt vast, backlog 53), een eigen certificaat als
	// "verloopt", een verlopen altijd.
	attn := func() map[string]string {
		var a struct {
			Items []struct{ ID, Detail string } `json:"items"`
		}
		c.do("GET", "/api/v1/attention", nil, &a)
		out := map[string]string{}
		for _, i := range a.Items {
			out[i.ID] = i.Detail
		}
		return out
	}
	if got := attn(); got["certs-urgent"] != "" || got["certs-expired"] != "" || got["certs-renew-stuck"] != "web.example.be (web-01)" {
		t.Fatalf("Let's Encrypt binnen een week: %v", got)
	}
	past := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	facts = `{"certificates":[{"path":"/a.pem","subject":"eigen.example.be","dns_names":["eigen.example.be"],"issuer":"Eigen CA","not_after":"` + after + `"},` +
		`{"path":"/b.pem","subject":"oud.example.be","dns_names":["oud.example.be"],"issuer":"R11","not_after":"` + past + `"}]}`
	if _, err := e.pool.Exec(ctx, `UPDATE node_facts SET facts = $2 WHERE node_id = $1`, nodeID, facts); err != nil {
		t.Fatal(err)
	}
	got := attn()
	if got["certs-urgent"] != "eigen.example.be (web-01)" || got["certs-expired"] != "oud.example.be (web-01)" || got["certs-renew-stuck"] != "" {
		t.Fatalf("aandacht: %v", got)
	}
}

// TestProbeCertificates: zonder gekoppelde NPM zegt de controle waarom ze
// niet kan; een kijker mag ze niet starten.
func TestProbeCertificates(t *testing.T) {
	e, c := adminClient(t)
	e.createUser("kijker", "een-lang-wachtwoord", "viewer")
	viewer := e.client()
	viewer.login("kijker", "een-lang-wachtwoord", "")
	if s := viewer.do("POST", "/api/v1/certificates/probe", nil, nil); s != http.StatusForbidden {
		t.Fatalf("kijker: %d", s)
	}
	var ae apiErr
	if s := c.do("POST", "/api/v1/certificates/probe", nil, &ae); s != http.StatusBadRequest {
		t.Fatalf("zonder NPM: %d %+v", s, ae)
	}
}
