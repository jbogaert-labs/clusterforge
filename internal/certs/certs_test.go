package certs

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/publish"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestBuild: alle bronnen in één lijst, eerst wat het eerst verloopt, met
// de juiste status en wat NPM-certificaten gebruikt.
func TestBuild(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	certs, _ := json.Marshal([]protocol.Certificate{
		{Path: "/etc/ssl/localcerts/web.pem", Subject: "web.lab", DNSNames: []string{"web.lab"}, Issuer: "web.lab", NotAfter: now.Add(200 * day)},
		{Path: "/etc/nginx/le.pem", Subject: "app.example.be", DNSNames: []string{"app.example.be", "www.example.be"}, Issuer: "R11", NotAfter: now.Add(3 * day)},
	})
	cid := uuid.New()
	pveAfter := now.Add(-2 * time.Hour)
	src := Sources{
		Nodes: []store.ListCertNodesRow{
			{ID: uuid.New(), Hostname: "web-01", ClusterID: &cid, ClusterName: "Web", ClusterSlug: "web", Environment: "prod", Certificates: certs, CollectedAt: now},
			{ID: uuid.New(), Hostname: "los", Certificates: []byte("[]"), CollectedAt: now},
		},
		NPM: []publish.NPMCertUse{
			{NPMCert: publish.NPMCert{ID: 4, Provider: "letsencrypt", DomainNames: []string{"*.example.be"}, ExpiresOn: now.Add(20 * day).Format("2006-01-02 15:04:05")}, Hosts: []string{"a.example.be", "b.example.be"}, Node: "npm-01"},
			{NPMCert: publish.NPMCert{ID: 5, Provider: "other", NiceName: "oud", ExpiresOn: "onzin"}, Node: "npm-01"},
		},
		NPMAt:   now,
		Proxmox: []store.ListRiskProxmoxRow{{ID: uuid.New(), Name: "pve", CertNotAfter: &pveAfter}},
	}
	ov := Build(src, now)
	if len(ov.Items) != 5 {
		t.Fatalf("items: %+v", ov.Items)
	}
	want := []struct{ name, status string }{
		{"pve", StatusExpired}, {"app.example.be", StatusUrgent}, {"*.example.be", StatusSoon}, {"web.lab", StatusOK}, {"oud", StatusUnknown},
	}
	for i, w := range want {
		if it := ov.Items[i]; it.Name != w.name || it.Status != w.status {
			t.Errorf("item %d: %s %s, wil %s %s", i, it.Name, it.Status, w.name, w.status)
		}
	}
	if it := ov.Items[1]; !it.LetsEncrypt || it.SelfSigned || it.Days != 3 || it.Cluster == nil || it.Cluster.Slug != "web" || it.Where != "web-01" {
		t.Errorf("node-certificaat: %+v", it)
	}
	if it := ov.Items[3]; !it.SelfSigned || it.LetsEncrypt {
		t.Errorf("zelfondertekend: %+v", it)
	}
	if it := ov.Items[2]; len(it.UsedBy) != 2 || !it.LetsEncrypt || it.Source != SourceNPM || it.Issuer != "Let's Encrypt" {
		t.Errorf("npm: %+v", it)
	}
	if ov.Items[0].Days != -1 {
		t.Errorf("verlopen vandaag: %d", ov.Items[0].Days)
	}
	if ov.Counts[StatusExpired] != 1 || ov.Counts[StatusOK] != 1 || ov.Counts[StatusUnknown] != 1 {
		t.Errorf("tellers: %v", ov.Counts)
	}
}
