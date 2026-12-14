package httpapi

import (
	"strings"
	"testing"
)

// Plugin firewall-vereisten (7/12): de vereisten van een cluster uit de
// template met de parameters ingevuld, extra vereisten in YAML, instellingen
// en uit = 404 plugin_off.
func TestFirewallRequirements(t *testing.T) {
	e, c := adminClient(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var id string
	if err := e.pool.QueryRow(t.Context(), `INSERT INTO clusters (slug, name, type, environment, template_name, template_version, spec)
		VALUES ('media', 'media', 'generic', 'prod', 'media-platform', '1.0.0', '{"params": {"arr": true, "turn": true}}') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO nodes (cluster_id, hostname, role, primary_ip) VALUES ($1, 'media1', 'node', '192.168.10.146'), ($1, 'media2', 'node', '192.168.10.147')`, id)
	exec(`INSERT INTO vips (cluster_id, address) VALUES ($1, '192.168.10.145')`, id)

	type rule struct {
		Proto string `json:"proto"`
		Port  string `json:"port"`
	}
	type view struct {
		Extra string `json:"extra"`
		App   struct {
			VIPs  []string `json:"vips"`
			Roles []struct {
				Name  string `json:"name"`
				Hosts []struct {
					IP string `json:"ip"`
				} `json:"hosts"`
				Network struct {
					WANForward []rule   `json:"wan_forward"`
					EgressFQDN []string `json:"egress_fqdn"`
				} `json:"network"`
				Source string `json:"source"`
			} `json:"roles"`
		} `json:"app"`
	}
	var v view
	if s := c.do("GET", "/api/v1/firewall-requirements/clusters/"+id, nil, &v); s != 200 {
		t.Fatalf("lezen: %d", s)
	}
	if len(v.App.Roles) == 0 || v.App.Roles[0].Name != "node" || len(v.App.Roles[0].Hosts) != 2 {
		t.Fatalf("rollen: %+v", v.App.Roles)
	}
	var fw []string
	for _, r := range v.App.Roles[0].Network.WANForward {
		fw = append(fw, r.Proto+":"+r.Port)
	}
	if got := strings.Join(fw, ","); got != "tcp/udp:6881,tcp/udp:3478,udp:49160-49200" {
		t.Fatalf("media wan_forward met arr: %s", got)
	}
	// Extra vereisten: fout geweigerd, goed bewaard en samengevoegd.
	if s := c.do("PUT", "/api/v1/firewall-requirements/clusters/"+id, map[string]any{"extra": "node: {wan_forward: [{proto: any}]}"}, nil); s != 400 {
		t.Fatalf("foute YAML: %d", s)
	}
	if s := c.do("PUT", "/api/v1/firewall-requirements/clusters/"+id, map[string]any{"extra": "\"*\": {egress_fqdn: [example.org]}"}, &v); s != 200 {
		t.Fatalf("bewaren: %d", s)
	}
	if v.App.Roles[0].Source != "template+extra" || !strings.Contains(strings.Join(v.App.Roles[0].Network.EgressFQDN, ","), "example.org") {
		t.Fatalf("samenvoegen: %+v", v.App.Roles[0])
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM events WHERE action = 'netreqs.extra_changed'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditlog: %d %v", n, err)
	}
	// Instellingen.
	var st map[string]any
	if s := c.do("GET", "/api/v1/firewall-requirements/settings", nil, &st); s != 200 || st["lan_source"] != "Prive_netten" {
		t.Fatalf("instellingen: %d %+v", s, st)
	}
	st["protected"] = []string{"niet-geldig"}
	if s := c.do("PUT", "/api/v1/firewall-requirements/settings", st, nil); s != 400 {
		t.Fatalf("ongeldig beschermd net: %d", s)
	}
	st["protected"] = []string{"192.168.90.0/24", "192.168.10.50"}
	if s := c.do("PUT", "/api/v1/firewall-requirements/settings", st, &st); s != 200 || len(st["protected"].([]any)) != 2 {
		t.Fatalf("bewaren: %d %+v", s, st)
	}
	if s := c.do("POST", "/api/v1/firewall-requirements/ignore", map[string]any{"key": "wan:media/node/udp-49160-49200", "ignore": true}, nil); s != 200 {
		t.Fatalf("negeren: %d", s)
	}
	c.do("GET", "/api/v1/firewall-requirements/settings", nil, &st)
	if ig, _ := st["ignored"].([]any); len(ig) != 1 {
		t.Fatalf("genegeerd: %+v", st["ignored"])
	}
	// Plugin uit: 404 plugin_off.
	if s := c.do("PUT", "/api/v1/plugins/firewallvereisten", map[string]any{"enabled": false}, nil); s != 200 {
		t.Fatalf("uitzetten: %d", s)
	}
	var errBody struct {
		Error string `json:"error"`
	}
	if s := c.do("GET", "/api/v1/firewall-requirements/clusters/"+id, nil, &errBody); s != 404 || errBody.Error != "plugin_off" {
		t.Fatalf("uit: %d %+v", s, errBody)
	}
}
