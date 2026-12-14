package httpapi

import (
	"context"
	"strings"
	"testing"
)

// Backlog 149: open bevindingen per ernst.
func TestPromSecurity(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO security_findings (kind, subject, key, severity, title, status) VALUES
		('port', 'ip:10.0.0.1', 'a', 'kritiek', 'Telnet open', 'open'),
		('port', 'ip:10.0.0.1', 'b', 'hoog', 'SMB open', 'open'),
		('port', 'ip:10.0.0.1', 'c', 'hoog', 'RDP open', 'aanvaard'),
		('port', 'ip:10.0.0.1', 'd', 'kritiek', 'Oud', 'opgelost')`); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promSecurity(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_security_findings_open{severity="kritiek"} 1`,
		`clusterforge_security_findings_open{severity="hoog"} 1`,
		`clusterforge_security_findings_open{severity="laag"} 0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}

// Backlog 150: openstaande updates per node.
func TestPromUpdates(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'DB', 'generic', 'prod')`,
		`INSERT INTO nodes (hostname, cluster_id) VALUES ('db1', (SELECT id FROM clusters WHERE slug = 'db')), ('stil', NULL)`,
		`INSERT INTO agents (id, node_id, nkey_public, protocol_version) SELECT gen_random_uuid(), id, 'U' || hostname, 29 FROM nodes`,
		`INSERT INTO node_facts (node_id, hash, facts, collected_at)
			SELECT id, 'h', '{"upgrades": {"total": 7, "security": 2, "packages": []}, "reboot_required": true}', now() FROM nodes WHERE hostname = 'db1'`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	m := &promWriter{}
	e.api.promUpdates(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_updates_pending{cluster="db",kind="total",node="db1"} 7`,
		`clusterforge_updates_pending{cluster="db",kind="security",node="db1"} 2`,
		`clusterforge_node_reboot_required{cluster="db",node="db1"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "stil") {
		t.Errorf("node zonder gegevens:\n%s", out)
	}
}
