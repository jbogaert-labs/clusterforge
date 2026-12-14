package crowdsec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// De lokale API mag niet blind op 8080 blijven: daar luistert vaak de
// ClusterForge-server of een container (storing 2026-11-17).
func TestScriptMovesLAPIOffTakenPort(t *testing.T) {
	s := Script(Plan{Hash: "h", Bouncer: true, Files: map[string]string{bouncerLocal: "x"}})
	for _, want := range []string{"== Poort van de lokale API", "HostPort", "seq 8081 8099", "BOUNCER_PORT_CHANGED", "INSTALL_RETRY=1", "dpkg --configure -a", "CF_LAPI_FORBIDDEN=8080", "== Poortcontrole vooraf", "cf_norestart_on"} {
		if !strings.Contains(s, want) {
			t.Errorf("script mist %q", want)
		}
	}
	if strings.Index(s, "Poort van de lokale API") > strings.Index(s, "Configuratie testen") {
		t.Error("de poort moet vóór de configuratietest en de herstart goed staan")
	}
	if strings.Index(s, "Poortcontrole vooraf") > strings.Index(s, "apt-get install -y -q crowdsec") {
		t.Error("de poortcontrole moet vóór de installatie")
	}
	if strings.Index(s, "cf_norestart_on") > strings.Index(s, "apt-get install -y -q crowdsec ") {
		t.Error("de installatie mag CrowdSec niet starten")
	}
}

// De nginx-bouncer zonder lua-modules breekt nginx en daarmee elke apt-run
// (testronde 2026-11-22): het script zet zijn config opzij en werkt dpkg af.
func TestScriptNginxGuard(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	conf := filepath.Join(root, "etc/nginx/conf.d")
	log := filepath.Join(root, "calls.log")
	for _, d := range []string{bin, conf} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fake := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/bash\necho \""+name+" $*\" >> "+log+"\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// nginx -t faalt zolang crowdsec_nginx.conf er staat, of als "kapot" bestaat.
	fake("nginx", `[ -e "`+conf+`/crowdsec_nginx.conf" ] && { echo 'unknown directive "access_by_lua_block"' >&2; exit 1; }; [ -e "`+root+`/kapot" ] && exit 1; exit 0`)
	fake("systemctl", "exit 0")
	fake("dpkg", "exit 0")
	run := func() string {
		script := "set -euo pipefail\n" + strings.ReplaceAll(nginxGuardScript, "/etc/nginx", root+"/etc/nginx") + "cf_nginx_guard\n"
		cmd := exec.Command("bash", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	if err := os.WriteFile(filepath.Join(conf, "crowdsec_nginx.conf"), []byte("access_by_lua_block {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := run()
	if !strings.Contains(out, "lua-modules ontbreken") {
		t.Errorf("uitvoer: %s", out)
	}
	if _, err := os.Stat(filepath.Join(conf, "crowdsec_nginx.conf.cf-uit")); err != nil {
		t.Error("config niet opzij gezet")
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "dpkg --configure -a") || !strings.Contains(string(calls), "systemctl reload nginx") {
		t.Errorf("aanroepen: %s", calls)
	}

	// nginx breekt om iets anders: niets aanraken.
	if err := os.Rename(filepath.Join(conf, "crowdsec_nginx.conf.cf-uit"), filepath.Join(conf, "crowdsec_nginx.conf")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "kapot"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out := run(); !strings.Contains(out, "niets gewijzigd") {
		t.Errorf("uitvoer: %s", out)
	}
	if _, err := os.Stat(filepath.Join(conf, "crowdsec_nginx.conf")); err != nil {
		t.Error("config moest terug op zijn plaats")
	}
	s := Script(Plan{Hash: "h"})
	if strings.Count(s, "\ncf_nginx_guard\n") != 2 || strings.Index(s, "cf_nginx_guard\n") > strings.Index(s, "apt-get") {
		t.Error("de nginx-controle moet vóór apt en na het toepassen lopen")
	}
}

// Nooit 8080: ook niet als CrowdSec er zelf al op zit of de poort even vrij
// is (de CF-server herstart). Voorkeur 8079; bezette poorten worden
// overgeslagen; geen vrije poort = stoppen vóór de installatie (HA punt 7).
func TestLAPIPortNever8080(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("geen bash")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	etc := filepath.Join(root, "etc/crowdsec")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(etc, "bouncers"), 0o755); err != nil {
		t.Fatal(err)
	}
	// ss toont de poorten uit $TAKEN als bezet door "java", 8080 door crowdsec zelf.
	ss := `p=$(echo "$*" | sed -n 's/.*sport = :\([0-9]*\).*/\1/p')
for t in $TAKEN; do [ "$t" = "$p" ] && { echo "LISTEN 0 4096 127.0.0.1:$p users:((\"java\",pid=1))"; exit 0; }; done
[ "$p" = 8080 ] && echo "LISTEN 0 4096 127.0.0.1:8080 users:((\"crowdsec\",pid=2))"
exit 0`
	for name, body := range map[string]string{"ss": ss, "systemctl": "exit 1"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/bash\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(taken, cfg string) (string, string, error) {
		if cfg == "" {
			_ = os.Remove(filepath.Join(etc, "config.yaml"))
		} else if err := os.WriteFile(filepath.Join(etc, "config.yaml"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		script := "set -euo pipefail\nBACKUP=" + root + "\n" + strings.ReplaceAll(portPreflightScript+lapiPortScript, "/etc/crowdsec", etc)
		script = strings.ReplaceAll(script, "/usr/sbin/policy-rc.d", filepath.Join(root, "policy-rc.d"))
		cmd := exec.Command("bash", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin", "TAKEN="+taken)
		out, err := cmd.CombinedOutput()
		b, _ := os.ReadFile(filepath.Join(etc, "config.yaml"))
		return string(out), string(b), err
	}
	// Nieuwe installatie: 8079.
	if out, _, err := run("", ""); err != nil || !strings.Contains(out, "127.0.0.1:8079") {
		t.Fatalf("nieuw: %v %s", err, out)
	}
	// CrowdSec zit al op 8080: weg naar 8079.
	if out, cfg, err := run("", "api:\n  server:\n    listen_uri: 127.0.0.1:8080\n"); err != nil || !strings.Contains(cfg, "listen_uri: 127.0.0.1:8079") {
		t.Fatalf("8080: %v %s %s", err, out, cfg)
	}
	// 8079 bezet: volgende vrije.
	if out, cfg, err := run("8079 8081", "api:\n  server:\n    listen_uri: 127.0.0.1:8080\n"); err != nil || !strings.Contains(cfg, "listen_uri: 127.0.0.1:8082") {
		t.Fatalf("8079 bezet: %v %s %s", err, out, cfg)
	}
	// Een eerder gekozen vrije poort blijft.
	if out, cfg, err := run("", "api:\n  server:\n    listen_uri: 127.0.0.1:8090\n"); err != nil || !strings.Contains(cfg, "listen_uri: 127.0.0.1:8090") {
		t.Fatalf("eigen poort: %v %s %s", err, out, cfg)
	}
	// Alles bezet: stoppen vóór de installatie.
	all := "8079"
	for p := 8081; p <= 8099; p++ {
		all += " " + strconv.Itoa(p)
	}
	if out, _, err := run(all, ""); err == nil || !strings.Contains(out, "niets geïnstalleerd") {
		t.Fatalf("alles bezet: %v %s", err, out)
	}
}
