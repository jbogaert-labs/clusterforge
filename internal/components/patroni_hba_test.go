package components

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Patroni opent op elke node een replicatieverbinding naar localhost, en
// dat is op veel systemen eerst ::1. "all" in pg_hba geldt niet voor
// replicatie, dus zonder eigen regel staat elke tien seconden "no
// pg_hba.conf entry for replication connection" in de log.
func TestPatroniLocalReplicationHBA(t *testing.T) {
	tpl, ok := registry.Latest("postgresql-patroni")
	if !ok {
		t.Fatal("postgresql-patroni ontbreekt")
	}
	params, err := tpl.Values(map[string]any{"shared_buffers": "128M", "max_connections": 50},
		map[string]string{"replication_password": "repl4Test", "rewind_password": "rewind4Test", "rest_password": "rest4Test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, osv := range []string{"12", "13"} {
		c := templates.Context{Params: params, Cluster: templates.ClusterInfo{Name: "PG", Slug: "pg", Environment: "test"}}
		for i, a := range []string{"192.0.2.11", "192.0.2.12", "192.0.2.13"} {
			c.Nodes = append(c.Nodes, templates.NodeInfo{Hostname: "pg" + a[len(a)-1:], Role: RoleData, Index: i + 1, Address: a, Prefix: 24, Interface: "eth0", OSVersion: osv})
		}
		for i := range c.Nodes {
			c.Node = &c.Nodes[i]
			steps, err := tpl.Steps(RoleData, c)
			if err != nil {
				t.Fatal(err)
			}
			var conf struct {
				PostgreSQL struct {
					HBA            []string `yaml:"pg_hba"`
					Authentication struct {
						Replication struct {
							Username string `yaml:"username"`
						} `yaml:"replication"`
					} `yaml:"authentication"`
				} `yaml:"postgresql"`
			}
			reload := false
			for _, s := range steps {
				if s.File != nil && s.File.Path == "/etc/patroni/clusterforge.yml" {
					if err := yaml.Unmarshal([]byte(s.File.Content), &conf); err != nil {
						t.Fatal(err)
					}
					reload = slices.ContainsFunc(s.Notify, func(n protocol.ServiceStep) bool { return n.Name == "patroni" })
				}
			}
			user := conf.PostgreSQL.Authentication.Replication.Username
			for _, addr := range []string{"127.0.0.1/32", "::1/128"} {
				if want := "host replication " + user + " " + addr + " scram-sha-256"; user == "" || !slices.Contains(conf.PostgreSQL.HBA, want) {
					t.Errorf("Debian %s, %s: %q ontbreekt in %v", osv, c.Node.Hostname, want, conf.PostgreSQL.HBA)
				}
			}
			if !reload {
				t.Error("een nieuwe pg_hba bereikt Patroni niet")
			}
		}
	}
}
