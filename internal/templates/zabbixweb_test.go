package templates

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Pentest 13/12 ronde 3: de webinterface van Zabbix schermt composer.json
// en andere bestanden af en stuurt met web_url de browser naar https.
func zabbixNginx(t *testing.T, extra map[string]any) string {
	t.Helper()
	tpl, _ := Latest("zabbix")
	in := map[string]any{"vip": "10.0.30.100", "vrid": 63, "auth_pass": "geheim12", "db_password": "Abcdefgh23456789Abcdefgh23456789"}
	for k, v := range extra {
		in[k] = v
	}
	params, err := tpl.Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "Zabbix", Slug: "zabbix", Environment: "prod"}}
	for i := 1; i <= 3; i++ {
		c.Nodes = append(c.Nodes, NodeInfo{Hostname: fmt.Sprintf("zabbix-server-%02d", i), Role: "server", Index: i,
			Address: fmt.Sprintf("10.0.30.%d", 10+i), Prefix: 24, Interface: "eth0"})
	}
	c.Node = &c.Nodes[0]
	steps, err := tpl.Steps("server", c)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		if s.File != nil && s.File.Path == "/etc/nginx/sites-enabled/default" {
			return s.File.Content
		}
	}
	t.Fatal("geen nginx-config")
	return ""
}

func TestZabbixWebHardening(t *testing.T) {
	conf := zabbixNginx(t, nil)
	if strings.Contains(conf, "return 301") {
		t.Errorf("zonder web_url geen doorsturen:\n%s", conf)
	}
	for _, want := range []string{`composer\.(json|lock)`, `location ~ /\. {`, "(api|app|conf|include|local|locale|tests|vendor)"} {
		if !strings.Contains(conf, want) {
			t.Errorf("geen %q in\n%s", want, conf)
		}
	}
	conf = zabbixNginx(t, map[string]any{"web_url": "https://zabbix.example.be", "web_toegang": "192.168.102.0/24, 192.168.113.0/24"})
	for _, want := range []string{"return 301 https://zabbix.example.be$request_uri;", "$http_x_forwarded_proto = https", `api_jsonrpc\.php`} {
		if !strings.Contains(conf, want) {
			t.Errorf("geen %q in\n%s", want, conf)
		}
	}
	tpl, _ := Latest("zabbix")
	for _, bad := range []map[string]any{{"web_url": "http://zabbix.example.be"}, {"web_url": "https://x.be/pad"}, {"web_toegang": "0.0.0.0/0"}} {
		in := map[string]any{"vip": "10.0.30.100", "vrid": 63, "auth_pass": "geheim12", "db_password": "Abcdefgh23456789Abcdefgh23456789"}
		for k, v := range bad {
			in[k] = v
		}
		if _, err := tpl.Validate(in); err == nil {
			t.Errorf("%v hoort geweigerd te worden", bad)
		}
	}
	// Met nginx op de machine: de config moet laden.
	nginx, err := exec.LookPath("nginx")
	if err != nil {
		t.Skip("geen nginx")
	}
	dir := t.TempDir()
	conf = strings.ReplaceAll(conf, "unix:/run/php/php-fpm.sock", "127.0.0.1:9000")
	conf = strings.ReplaceAll(conf, "listen [::]:80 default_server;", "")
	conf = strings.ReplaceAll(conf, "listen 80 default_server;", "listen 127.0.0.1:18089 default_server;")
	main := "pid " + filepath.Join(dir, "pid") + ";\nerror_log stderr;\nevents {}\nhttp {\naccess_log off;\n" + strings.ReplaceAll(conf, "include fastcgi_params;", "") + "\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "nginx.conf"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(nginx, "-t", "-p", dir, "-c", filepath.Join(dir, "nginx.conf")).CombinedOutput(); err != nil {
		t.Fatalf("nginx -t: %v\n%s", err, out)
	}
}
