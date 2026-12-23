package httpapi

import (
	"strings"
	"testing"
)

// Plugin config-back-up (8/12): overzicht met de soort node, een te oude
// agent, terugzetten altijd met code of wachtwoord, en uit = 404 plugin_off.
func TestConfigBackupAPI(t *testing.T) {
	e, c := adminClient(t)
	var id string
	if err := e.pool.QueryRow(t.Context(), `INSERT INTO nodes (hostname) VALUES ('pve1') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"proxmox":{"node":"pve1"}}', now())`,
		`INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, 'UPVE1', 63)`,
	} {
		if _, err := e.pool.Exec(t.Context(), q, id); err != nil {
			t.Fatal(err)
		}
	}
	var v struct {
		HasKey bool `json:"has_key"`
		Nodes  []struct {
			ID    string   `json:"id"`
			Kind  string   `json:"kind"`
			Why   string   `json:"why"`
			Paths []string `json:"paths"`
		} `json:"nodes"`
		Settings struct {
			Keep int `json:"keep"`
		} `json:"settings"`
	}
	if s := c.do("GET", "/api/v1/config-backups", nil, &v); s != 200 {
		t.Fatalf("overzicht: %d", s)
	}
	if len(v.Nodes) != 1 || v.Nodes[0].Kind != "proxmox" || v.Nodes[0].Why == "" || v.Settings.Keep != 60 {
		t.Fatalf("overzicht: %+v", v)
	}
	// Agent te oud: niet nu nemen.
	if s := c.do("POST", "/api/v1/config-backups/nodes/"+id+"/run", nil, nil); s != 400 {
		t.Fatalf("te oude agent: %d", s)
	}
	// Ongeldig pad in de instellingen.
	if s := c.do("PUT", "/api/v1/config-backups/nodes/"+id, map[string]any{"enabled": true, "extra_paths": []string{"/var/lib/x"}}, nil); s != 400 {
		t.Fatalf("pad buiten /etc: %d", s)
	}
	if s := c.do("PUT", "/api/v1/config-backups/nodes/"+id, map[string]any{"enabled": false, "extra_paths": []string{"/etc/wireguard"}}, nil); s != 200 {
		t.Fatalf("node bewaren: %d", s)
	}
	// A config.xml or a config file is often larger than the normal 1 MB: it
	// must get past the size limit, to the check that follows.
	big := strings.Repeat("x", 2<<20)
	var tooBig apiErr
	if s := c.do("POST", "/api/v1/config-backups/opnsense/00000000-0000-0000-0000-000000000001/import", map[string]any{"data": big}, &tooBig); s < 400 || tooBig.Code == "bad_request" {
		t.Fatalf("import of 2 MB: %d %+v", s, tooBig)
	}
	tooBig = apiErr{}
	if s := c.do("POST", "/api/v1/config-files/nodes/"+id+"/write", map[string]any{"path": "/etc/hosts", "content": big, "expect_sha256": "none"}, &tooBig); s < 400 || tooBig.Code == "bad_request" {
		t.Fatalf("write of 2 MB: %d %+v", s, tooBig)
	}
	// Terugzetten zonder code: geweigerd.
	if s := c.do("POST", "/api/v1/config-backups/versions/00000000-0000-0000-0000-000000000001/restore", map[string]any{"paths": []string{"/etc/hosts"}}, nil); s < 400 || s == 404 {
		t.Fatalf("terugzetten zonder code: %d", s)
	}
	// Configbestanden: overzicht leeg, schrijven zonder code geweigerd.
	if s := c.do("GET", "/api/v1/config-files", nil, nil); s != 200 {
		t.Fatalf("configbestanden: %d", s)
	}
	if s := c.do("POST", "/api/v1/config-files/nodes/"+id+"/write", map[string]any{"path": "/etc/hosts", "content": "x", "expect_sha256": "none"}, nil); s < 400 || s == 404 {
		t.Fatalf("schrijven zonder code: %d", s)
	}
	// configbackup uit kan niet zolang configbestanden aan staat.
	if s := c.do("PUT", "/api/v1/plugins/configbackup", map[string]any{"enabled": false}, nil); s != 409 {
		t.Fatalf("configbackup uit met configbestanden aan: %d", s)
	}
	if s := c.do("PUT", "/api/v1/plugins/configbestanden", map[string]any{"enabled": false}, nil); s != 200 {
		t.Fatalf("configbestanden uit: %d", s)
	}
	if s := c.do("GET", "/api/v1/config-files", nil, nil); s != 404 {
		t.Fatalf("configbestanden uit: %d", s)
	}
	// Plugin uit: 404 plugin_off.
	if s := c.do("PUT", "/api/v1/plugins/configbackup", map[string]any{"enabled": false}, nil); s != 200 {
		t.Fatalf("plugin uit: %d", s)
	}
	var off struct {
		Error string `json:"error"`
	}
	if s := c.do("GET", "/api/v1/config-backups", nil, &off); s != 404 || off.Error != "plugin_off" {
		t.Fatalf("plugin uit: %d %+v", s, off)
	}
}
