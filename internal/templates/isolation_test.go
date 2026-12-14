package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func checkIsolation(t *testing.T, name string, steps []Step, db string) string {
	t.Helper()
	i := slices.IndexFunc(steps, func(s Step) bool { return s.File != nil && s.File.Path == KeepalivedConf })
	if i < 1 {
		t.Fatalf("%s: geen keepalived.conf", name)
	}
	conf := steps[i].File.Content
	if !strings.Contains(conf, "vrrp_script "+isolationPeers) || strings.Count(conf, "        "+isolationPeers) != strings.Count(conf, "vrrp_instance") {
		t.Errorf("%s: isolatiecheck ontbreekt:\n%s", name, conf)
	}
	if steps[i-1].File == nil || steps[i-1].File.Path != IsolationScript || steps[i-1].File.Mode != "0755" {
		t.Errorf("%s: script niet vóór keepalived.conf", name)
	}
	if db != "" && (!strings.Contains(conf, "db "+db+`"`) || !strings.Contains(conf, "        "+isolationDB)) {
		t.Errorf("%s: geen databasecheck:\n%s", name, conf)
	}
	if db == "" && strings.Contains(conf, isolationDB) {
		t.Errorf("%s: databasecheck zonder eigen DB-VIP", name)
	}
	if strings.Count(conf, "{") != strings.Count(conf, "}") {
		t.Errorf("%s: accolades kloppen niet:\n%s", name, conf)
	}
	// Idempotent.
	if again := withIsolationCheck(steps, nil, ""); len(again) != len(steps) {
		t.Errorf("%s: tweede keer een extra stap", name)
	}
	return conf
}

// TestIsolationCheckTemplates (incident 9/12): de keepalived.conf van een
// template krijgt de isolatiecheck; clusterforge ook die van de database.
func TestIsolationCheckTemplates(t *testing.T) {
	tpl, c := cfContext(t, nil, 1)
	steps, err := tpl.Steps("node", c)
	if err != nil {
		t.Fatal(err)
	}
	conf := checkIsolation(t, "clusterforge", steps, "192.0.2.61:5432")
	if !strings.Contains(conf, "peers 192.0.2.63 192.0.2.64\"") {
		t.Errorf("peers:\n%s", conf)
	}

	kn := keepalivedNginx(t)
	params, err := kn.Validate(map[string]any{"vip": "10.0.20.100", "vrid": 42, "auth_pass": "geheim12"})
	if err != nil {
		t.Fatal(err)
	}
	kc := Context{Params: params, Cluster: ClusterInfo{Name: "Web", Slug: "web", Environment: "prod"}, Nodes: []NodeInfo{
		{Hostname: "web-01", Role: "web", Index: 1, Address: "10.0.20.11", Prefix: 24, Interface: "eth0"},
		{Hostname: "web-02", Role: "web", Index: 2, Address: "10.0.20.12", Prefix: 24, Interface: "eth0"},
	}}
	kc.Node = &kc.Nodes[0]
	steps, err = kn.Steps("web", kc)
	if err != nil {
		t.Fatal(err)
	}
	conf = checkIsolation(t, "keepalived-nginx", steps, "")
	if !strings.Contains(conf, "peers 10.0.20.12\"") {
		t.Errorf("peers:\n%s", conf)
	}
}

func TestAddIsolationCheck(t *testing.T) {
	in := "global_defs {\n    router_id a\n}\n\nvrrp_instance VI_1 {\n    state BACKUP\n    virtual_ipaddress {\n        10.0.0.5/24 dev eth0\n    }\n    track_script {\n        chk_app\n    }\n}\n"
	got := AddIsolationCheck(in, []string{"10.0.0.2", "10.0.0.3"}, "")
	if !strings.Contains(got, "    track_script {\n        chk_cf_isolatie\n        chk_app\n    }") {
		t.Fatalf("track_script:\n%s", got)
	}
	if strings.Index(got, "vrrp_script chk_cf_isolatie") > strings.Index(got, "vrrp_instance") || !strings.Contains(got, `peers 10.0.0.2 10.0.0.3"`) {
		t.Fatalf("vrrp_script:\n%s", got)
	}
	// Zonder track_script komt er een blok, binnen de instance.
	no := "vrrp_instance VI_1 {\n    virtual_ipaddress {\n        10.0.0.5/24\n    }\n}\n"
	got = AddIsolationCheck(no, nil, "10.0.0.9:5432")
	if !strings.Contains(got, "    track_script {\n        chk_cf_isolatie\n        chk_cf_database\n    }\n}") {
		t.Fatalf("nieuw blok:\n%s", got)
	}
}

// TestIsolationScript draait het script met bash.
func TestIsolationScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	p := filepath.Join(t.TempDir(), "iso.sh")
	if err := os.WriteFile(p, []byte(isolationScriptContent), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-n", p).CombinedOutput(); err != nil {
		t.Fatalf("syntax: %v %s", err, out)
	}
	if err := exec.Command(p, "peers").Run(); err != nil {
		t.Fatalf("zonder peers moet het slagen: %v", err)
	}
	if err := exec.Command(p, "peers", "127.0.0.1").Run(); err != nil {
		t.Fatalf("localhost is bereikbaar: %v", err)
	}
	if err := exec.Command(p, "db", "127.0.0.1:1").Run(); err == nil {
		t.Fatal("een dichte poort is geen database")
	}
}
