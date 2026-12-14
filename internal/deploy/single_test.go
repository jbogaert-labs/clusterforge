package deploy

import (
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// TestCheckSingleDatabase (wens 14/12): homepage en cssthema met één node
// alleen in lab en test.
func TestCheckSingleDatabase(t *testing.T) {
	for _, name := range []string{"homepage", "cssthema", "vaultx"} {
		tpl, ok := templates.Latest(name)
		if !ok {
			t.Fatalf("geen template %s", name)
		}
		in := map[string]any{"vip": "192.0.2.160", "db_vip": "192.0.2.161", "nodes": 1}
		if name == "cssthema" {
			in["trusted_proxies"] = "192.0.2.10"
		}
		if name == "vaultx" {
			in["public_url"] = "https://vaultx.example.be"
			in["trusted_proxies"] = "192.0.2.10"
		}
		values, err := tpl.Validate(in)
		if err != nil {
			t.Fatalf("%s: 1 node: %v", name, err)
		}
		for env, want := range map[string]bool{"lab": true, "test": true, "prod": false} {
			p := &params{Params: values, Cluster: templates.ClusterInfo{Name: "x", Slug: "x", Environment: env}}
			err := checkSingleDatabase(tpl, p)
			if (err == nil) != want || (err != nil && !strings.Contains(err.Error(), "lab of test")) {
				t.Errorf("%s %s: %v", name, env, err)
			}
		}
		values["nodes"] = 3
		if err := checkSingleDatabase(tpl, &params{Params: values, Cluster: templates.ClusterInfo{Environment: "prod"}}); err != nil {
			t.Errorf("%s 3 nodes prod: %v", name, err)
		}
	}
}
