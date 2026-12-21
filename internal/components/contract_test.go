package components

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// The cluster contract (docs/cluster-contract.md) for the PostgreSQL
// component: changes through the Patroni REST API need the password and
// come only from localhost and the cluster members, and app containers do
// not reach etcd or Patroni on the other nodes.
func TestPatroniClusterContract(t *testing.T) {
	tpl, ok := registry.Latest("postgresql-patroni")
	if !ok {
		t.Fatal("postgresql-patroni ontbreekt")
	}
	params, err := tpl.Values(map[string]any{"shared_buffers": "128M", "max_connections": 50},
		map[string]string{"replication_password": "repl4Test", "rewind_password": "rewind4Test", "rest_password": "rest4Test"})
	if err != nil {
		t.Fatal(err)
	}
	params["vip"] = "192.0.2.20"
	c := templates.Context{Params: params, Cluster: templates.ClusterInfo{Name: "PG", Slug: "pg", Environment: "prod"}}
	for i, ip := range []string{"192.0.2.21", "192.0.2.22", "192.0.2.23"} {
		c.Nodes = append(c.Nodes, templates.NodeInfo{Hostname: "pg" + ip[len(ip)-1:], Role: RoleData, Index: i + 1, Address: ip, Prefix: 24, Interface: "eth0", OSVersion: "13"})
	}
	c.Node = &c.Nodes[0]
	for _, role := range []string{RoleData, "arbiter"} {
		steps, err := tpl.Steps(role, c)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{}
		var services, commands []string
		for _, s := range steps {
			if s.File != nil {
				files[s.File.Path] = s.File.Content
			}
			if s.Service != nil {
				services = append(services, s.Service.Name)
			}
			if s.Command != nil {
				commands = append(commands, s.Command.Run)
			}
		}
		fw := files["/usr/local/lib/clusterforge/intern-fw-db.sh"]
		for _, want := range []string{"CHAIN=CF-INTERN-DB", "PORTS=2379,2380,8008", "DESTS='192.0.2.21 192.0.2.22 192.0.2.23 192.0.2.20'", "BRIDGES='docker0 br-+'", "DOCKER-USER"} {
			if !strings.Contains(fw, want) {
				t.Errorf("%s: intern-fw-db.sh mist %q", role, want)
			}
		}
		if !slices.Contains(services, "cf-intern-fw-db") || !slices.Contains(commands, "/usr/local/lib/clusterforge/intern-fw-db.sh apply") {
			t.Errorf("%s: de afscherming wordt niet gezet of niet bij een herstart van Docker: %v %v", role, services, commands)
		}
		if !strings.Contains(files["/etc/systemd/system/cf-intern-fw-db.service"], "WantedBy=docker.service") {
			t.Errorf("%s: unit volgt Docker niet", role)
		}
		if role != RoleData {
			continue
		}
		var conf struct {
			RestAPI struct {
				Listen         string            `yaml:"listen"`
				Authentication map[string]string `yaml:"authentication"`
				Allowlist      []string          `yaml:"allowlist"`
				Members        bool              `yaml:"allowlist_include_members"`
			} `yaml:"restapi"`
		}
		if err := yaml.Unmarshal([]byte(files["/etc/patroni/clusterforge.yml"]), &conf); err != nil {
			t.Fatal(err)
		}
		r := conf.RestAPI
		if r.Authentication["username"] == "" || !r.Members || !slices.Equal(r.Allowlist, []string{"127.0.0.1/32", "::1/128"}) {
			t.Errorf("restapi: %+v", r)
		}
		if !strings.Contains(files["/etc/patroni/clusterforge.env"], "PATRONI_RESTAPI_PASSWORD=rest4Test\n") {
			t.Error("het wachtwoord van de REST-API ontbreekt")
		}
	}
}
