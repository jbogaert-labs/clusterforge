package templates

import (
	"slices"
	"strings"
	"testing"
)

// The cluster contract (docs/cluster-contract.md) for media-platform:
// SeaweedFS asks tokens on its HTTP APIs and guards the admin API, every
// weed process reads the same keys, and app containers do not reach
// SeaweedFS on the other nodes.
func TestMediaPlatformClusterContract(t *testing.T) {
	tpl, c := mpContext(t, nil)
	files, services := npmFiles(t, tpl, c)
	sec := files["/etc/seaweedfs/security.toml"]
	// The node addresses and the VIP of the test cluster (mpContext).
	nodes := []string{c.Nodes[0].Address, c.Nodes[1].Address, c.Nodes[2].Address}
	vip, _ := c.Params["vip"].(string)
	for _, want := range []string{"[jwt.signing]", "[jwt.signing.read]", "[jwt.filer_signing]", "[jwt.filer_signing.read]",
		`white_list = "127.0.0.1,::1,` + strings.Join(nodes, ",") + `"`} {
		if !strings.Contains(sec, want) {
			t.Errorf("security.toml mist %q", want)
		}
	}
	// Four different keys, none empty, the same on every node.
	var keys []string
	for line := range strings.SplitSeq(sec, "\n") {
		if k, ok := strings.CutPrefix(line, "key = "); ok {
			keys = append(keys, strings.Trim(k, `"`))
		}
	}
	slices.Sort(keys)
	if len(keys) != 4 || len(slices.Compact(slices.Clone(keys))) != 4 || keys[0] == "" {
		t.Fatalf("sleutels: %v", keys)
	}
	c.Node = &c.Nodes[0]
	other, _ := npmFiles(t, tpl, c)
	if other["/etc/seaweedfs/security.toml"] != sec {
		t.Error("security.toml verschilt tussen de nodes")
	}
	_, c2 := mpContext(t, map[string]any{"media_worker_key": "anderesleutel"})
	c2.Node = &c2.Nodes[1]
	if f, _ := npmFiles(t, tpl, c2); f["/etc/seaweedfs/security.toml"] == sec {
		t.Error("een ander cluster geheim geeft dezelfde sleutels")
	}

	yml := files["/etc/clusterforge/seaweedfs.yaml"]
	if n := strings.Count(yml, "/etc/seaweedfs/security.toml:/etc/seaweedfs/security.toml:ro"); n != 3 {
		t.Errorf("security.toml in %d van de 3 containers", n)
	}
	if !strings.Contains(files["/usr/local/lib/clusterforge/platform-ctl.sh"], `-w '%{http_code}'`) {
		t.Error("de mount wacht nog op een 200 van de filer, die nu een token vraagt")
	}
	fw := files["/usr/local/lib/clusterforge/intern-fw-seaweedfs.sh"]
	for _, want := range []string{"CHAIN=CF-INTERN-SWFS", "PORTS=9333,19333,8080,18080,8081,18081,8888,18888",
		"DESTS='" + strings.Join(append(nodes, vip), " ") + "'"} {
		if !strings.Contains(fw, want) {
			t.Errorf("intern-fw-seaweedfs.sh mist %q", want)
		}
	}
	if !slices.Contains(services, "cf-intern-fw-seaweedfs") {
		t.Errorf("services: %v", services)
	}
}
