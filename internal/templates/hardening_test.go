package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHardeningScript(t *testing.T) {
	o := HardeningOptions{Template: "authentik", Keepalived: true, PostgreSQL: true, Docker: true}
	s := HardeningScript(o)
	for _, want := range []string{"ALLOWDEVFILE=/dev/shm/PostgreSQL.*", "ALLOWIPCPROC=/usr/bin/dockerd", "ALLOW_SSH_ROOT_USER=prohibit-password",
		"disable --now unattended-upgrades", "smtpd_banner = $myhostname ESMTP", "chmod 640"} {
		if !strings.Contains(s, want) {
			t.Errorf("script mist %q", want)
		}
	}
	// 19/12: de verharding zette /etc/patroni/clusterforge.yml op root:root
	// 640; Patroni draait als postgres en startte na een herstart niet
	// meer. Het script geeft hem groep postgres, en de controle ziet een
	// Patroni-config van root zonder groep postgres als werk, zodat een
	// bestaande node bij de volgende Toepassen hersteld wordt.
	if !strings.Contains(s, `chgrp postgres "$f"`) {
		t.Error("script geeft een Patroni-config van root geen groep postgres")
	}
	if !strings.Contains(HardeningCheck(o), `!= postgres:640 ] && exit 1`) {
		t.Error("controle ziet een Patroni-config van root:root niet als werk")
	}
	if strings.Contains(HardeningScript(HardeningOptions{Template: "docker"}), "unattended-upgrades") {
		t.Error("unattended-upgrades uit op een node zonder keepalived")
	}
	for _, sc := range []string{s, HardeningCheck(o)} {
		if out, err := exec.Command("sh", "-n", "-c", sc).CombinedOutput(); err != nil {
			t.Fatalf("sh -n: %v %s", err, out)
		}
	}

	// resolv.conf-deel echt draaien op een kopie.
	dir := t.TempDir()
	f := filepath.Join(dir, "resolv.conf")
	if err := os.WriteFile(f, []byte("search a.lan\nnameserver 192.168.10.1\nsearch b.lan a.lan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	part := s[:strings.Index(s, "# 2.")]
	part = strings.Replace(part, "f=/etc/resolv.conf", "f="+f, 1)
	if out, err := exec.Command("sh", "-c", part).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	b, _ := os.ReadFile(f)
	if string(b) != "search a.lan b.lan\nnameserver 192.168.10.1\n" {
		t.Fatalf("resolv.conf = %q", b)
	}
}

// Webcheck 14/12: nginx op de nodes kiest zelf de cipher, alleen TLS 1.2/1.3.
func TestHardeningNginxTLS(t *testing.T) {
	o := HardeningOptions{Template: "vaultx", Nginx: true}
	s, check := HardeningScript(o), HardeningCheck(o)
	if strings.Contains(HardeningScript(HardeningOptions{Template: "docker"}), "nginx_tls_want") {
		t.Error("nginx-deel zonder nginx")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	_ = os.MkdirAll(bin, 0o755)
	for name, body := range map[string]string{
		"nginx":     `[ -f "` + dir + `/nginx-fout" ] && exit 1; exit 0`,
		"systemctl": `echo "systemctl $*" >> "` + dir + `/log"; exit 0`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	conf := filepath.Join(dir, "nginx.conf")
	// Zoals Debian 12 het levert, met een server in http.
	debian := "user www-data;\nevents {\n\tworker_connections 768;\n}\n\nhttp {\n\tsendfile on;\n\t##\n\t# SSL Settings\n\t##\n\n" +
		"\tssl_protocols TLSv1 TLSv1.1 TLSv1.2 TLSv1.3; # Dropping SSLv3, ref: POODLE\n\tssl_prefer_server_ciphers on;\n\n" +
		"\tserver {\n\t\tlisten 8443 ssl;\n\t\tssl_protocols TLSv1.3;\n\t}\n\tinclude /etc/nginx/sites-enabled/*;\n}\n"
	if err := os.WriteFile(conf, []byte(debian), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(sc string) (string, error) {
		sc = strings.ReplaceAll(sc, "f=/etc/nginx/nginx.conf", "f="+conf)
		cmd := exec.Command("sh", "-c", sc)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	nginxPart := func(sc string) string { return sc[strings.Index(sc, "nginx_tls_want() {"):] }
	if _, err := run(nginxPart(check)); err == nil {
		t.Fatal("check ok vóór de wijziging")
	}
	if out, err := run(nginxPart(s)); err != nil || !strings.Contains(out, "ssl_prefer_server_ciphers on") {
		t.Fatalf("%v %s", err, out)
	}
	b, _ := os.ReadFile(conf)
	got := string(b)
	for _, w := range []string{"http {\n\t# ClusterForge TLS", "\tssl_protocols TLSv1.2 TLSv1.3; # ClusterForge TLS\n", "\tssl_ciphers " + NginxCiphers + "; # ClusterForge TLS\n",
		"\t\tssl_protocols TLSv1.3;\n", "worker_connections 768"} {
		if !strings.Contains(got, w) {
			t.Errorf("nginx.conf mist %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "TLSv1.1") || strings.Count(got, "ssl_prefer_server_ciphers") != 1 {
		t.Errorf("oude regels staan er nog:\n%s", got)
	}
	if out, err := run(nginxPart(check)); err != nil {
		t.Fatalf("check na de wijziging: %v %s", err, out)
	}
	if out, _ := run(nginxPart(s)); out != "" {
		t.Errorf("tweede keer: %q", out)
	}
	// nginx -t weigert: alles terug, en de check vraagt het niet elke keer opnieuw.
	_ = os.WriteFile(conf, []byte(debian), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "nginx-fout"), nil, 0o644)
	if out, _ := run(nginxPart(s)); !strings.Contains(out, "staat terug") {
		t.Errorf("geen terugzetten: %s", out)
	}
	if b, _ := os.ReadFile(conf); string(b) != debian {
		t.Errorf("niet teruggezet:\n%s", b)
	}
	if out, err := run(nginxPart(check)); err != nil {
		t.Errorf("check na terugzetten: %v %s", err, out)
	}
}

// Het Patroni-deel van de verharding echt draaien, met nep-stat/id/chgrp:
// root:root 640 wordt root:postgres 640, en de controle ziet dat als werk.
func TestHardeningPatroniGroup(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "clusterforge.yml")
	state := filepath.Join(dir, "state")
	if err := os.WriteFile(conf, []byte("scope: x\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// state bevat "groep modus"; stat -c leest daaruit, chgrp en chmod schrijven erin.
	fake := map[string]string{
		"id": "#!/bin/sh\nexit 0\n",
		"stat": `#!/bin/sh
read g m < "` + state + `"
case "$2" in
%U) echo root ;; %G) echo "$g" ;; %a) echo "$m" ;; %G:%a) echo "$g:$m" ;;
esac
`,
		"chgrp": "#!/bin/sh\nread g m < \"" + state + "\"\necho \"$1 $m\" > \"" + state + "\"\n",
		"chmod": "#!/bin/sh\nread g m < \"" + state + "\"\necho \"$g $1\" > \"" + state + "\"\n",
	}
	for name, body := range fake {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	glob := "/etc/postgresql/*/*/*.conf /etc/patroni/*.yml /etc/patroni.yml"
	o := HardeningOptions{Template: "postgresql-patroni", PostgreSQL: true}

	s := HardeningScript(o)
	part := s[strings.Index(s, "# 3."):strings.Index(s, "# 4.")]
	part = strings.Replace(part, glob, conf, 1)
	check := HardeningCheck(o)
	loop := check[strings.Index(check, "for f in "+glob):]
	loop = loop[:strings.Index(loop, "done\n")+5]
	loop = strings.Replace(loop, glob, conf, 1) + "exit 0\n"

	run := func(sc string) (string, error) {
		cmd := exec.Command("sh", "-c", sc)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, tc := range []struct{ before, after string }{
		{"root 640", "postgres 640"},
		{"root 600", "postgres 640"},
		{"postgres 600", "postgres 640"},
		{"postgres 640", "postgres 640"},
	} {
		if err := os.WriteFile(state, []byte(tc.before+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, checkErr := run(loop)
		if want := tc.before != "postgres 640"; (checkErr != nil) != want {
			t.Errorf("%s: controle ziet werk = %v, verwacht %v", tc.before, checkErr != nil, want)
		}
		if out, err := run(part); err != nil {
			t.Fatalf("%s: %v %s", tc.before, err, out)
		}
		b, _ := os.ReadFile(state)
		if got := strings.TrimSpace(string(b)); got != tc.after {
			t.Errorf("%s: na de verharding %q, verwacht %q", tc.before, got, tc.after)
		}
	}
}
