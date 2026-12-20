package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// De LDAP-outpost van Authentik alleen vanaf ldap_allow (pentest 13/12).
func TestAuthentikLDAPFirewall(t *testing.T) {
	// Zonder ldap_allow alleen de nodes zelf en het VIP.
	tpl, c := akContext(t, nil)
	if c.Params["ldap_allow"] != nil {
		t.Fatalf("standaard: %v", c.Params["ldap_allow"])
	}
	empty, _ := npmFiles(t, tpl, c)
	if s := empty["/usr/local/lib/clusterforge/ldapfw.sh"]; !strings.Contains(s, "ALLOW='127.0.0.0/8 192.0.2.51 192.0.2.50 192.0.2.52 192.0.2.53 '") {
		t.Fatalf("allowlist zonder ldap_allow:\n%s", s)
	}
	tpl, c = akContext(t, map[string]any{"ldap_allow": "192.168.10.0/24"})
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.50", "db_vip": "192.0.2.49", "ldap_allow": "10.0.0.0/8; rm -rf /"}); err == nil {
		t.Fatal("shell in ldap_allow aanvaard")
	}
	files, _ := npmFiles(t, tpl, c)
	script := files["/usr/local/lib/clusterforge/ldapfw.sh"]
	if !strings.Contains(script, "ALLOW='127.0.0.0/8 192.0.2.51 192.0.2.50 192.0.2.52 192.0.2.53 192.168.10.0/24'") {
		t.Fatalf("allowlist:\n%s", script)
	}
	if !strings.Contains(files["/etc/systemd/system/cf-authentik.service"], "ExecStartPre=-/usr/local/lib/clusterforge/ldapfw.sh apply") {
		t.Error("cf-authentik zet de regels niet bij de start")
	}

	dir := t.TempDir()
	bin, state := filepath.Join(dir, "bin"), filepath.Join(dir, "rules")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "iptables"), []byte(fakeIptables(state)), 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "ldapfw.sh")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(arg string) (string, error) {
		cmd := exec.Command("sh", p, arg)
		cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("apply"); err != nil || !strings.Contains(out, "DOCKER-USER nog niet") {
		t.Fatalf("zonder Docker: %v %s", err, out)
	}
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "DOCKER-USER"), []byte("-A DOCKER-USER -j RETURN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run("ok"); err == nil {
		t.Fatal("ok zonder regels")
	}
	for range 2 {
		if out, err := run("apply"); err != nil {
			t.Fatalf("apply: %v %s", err, out)
		}
	}
	if out, err := run("ok"); err != nil {
		t.Fatalf("ok na apply: %v %s", err, out)
	}
	du, _ := os.ReadFile(filepath.Join(state, "DOCKER-USER"))
	for _, port := range []string{"3389", "6636"} {
		if strings.Count(string(du), "--ctorigdstport "+port+" --ctdir ORIGINAL -j CF-AK-LDAP") != 1 {
			t.Fatalf("poort %s in DOCKER-USER:\n%s", port, du)
		}
	}
	chain, _ := os.ReadFile(filepath.Join(state, "CF-AK-LDAP"))
	lines := strings.Split(strings.TrimSpace(string(chain)), "\n")
	if len(lines) != 7 || lines[0] != "-A CF-AK-LDAP -s 127.0.0.0/8 -j RETURN" || lines[5] != "-A CF-AK-LDAP -s 192.168.10.0/24 -j RETURN" || lines[6] != "-A CF-AK-LDAP -j DROP" {
		t.Fatalf("keten:\n%s", chain)
	}
}
