package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestNames(t *testing.T) {
	if got := strings.Join(Names("media, vaultx homepage,media"), "|"); got != "media|vaultx|homepage" {
		t.Fatal(got)
	}
	if Names(nil) != nil || Names("") != nil {
		t.Fatal("leeg")
	}
	if NtfyReadToken("x", "media") == NtfyAppToken("x", "media") || len(NtfyReadToken("x", "media")) != 32 {
		t.Error("leestoken moet anders zijn dan het schrijftoken")
	}
	if NtfyAppToken("x", "media") == NtfyAppToken("x", "vaultx") || !strings.HasPrefix(NtfyAppToken("x", "media"), "tk_") || len(NtfyAppToken("x", "media")) != 32 {
		t.Fatal("app-token")
	}
}

func TestNtfyToken(t *testing.T) {
	tok := NtfyToken("cf-geheim-123456")
	if !regexp.MustCompile(`^tk_[a-f0-9]{29}$`).MatchString(tok) {
		t.Fatalf("token %q past niet bij ntfy (tk_ en 29 tekens)", tok)
	}
	if NtfyToken("ander") == tok {
		t.Fatal("ander geheim, zelfde token")
	}
}

var ntfyIn = map[string]any{"ntfy": true, "ntfy_password": "App-wachtwoord-1", "ntfy_token": "cf-geheim-123456"}

func TestRenderPostfixNtfy(t *testing.T) {
	tpl, c := postfixContext(t, ntfyIn)
	if tpl.Version != "1.1.0" || c.Params["ntfy_topic"] != "clusterforge" || c.Params["ntfy_user"] != "beheer" || c.Params["ntfy_cache_hours"] != 72 {
		t.Fatalf("standaarden: %s %+v", tpl.Version, c.Params)
	}
	files := postfixFiles(t, tpl, c)
	for path, want := range map[string][]string{
		"/etc/cf-ntfy/ntfy.conf": {"NTFY_ON='true'", "ADMIN_PASSWORD='App-wachtwoord-1'", "ADMIN_USER='beheer'",
			"CF_TOKEN='" + NtfyToken("cf-geheim-123456") + "'", "TOPIC='clusterforge'"},
		"/etc/ntfy/cf-server.yml": {`listen-http: ":80"`, `base-url: "http://192.0.2.60"`, `cache-duration: "72h"`,
			`auth-default-access: "deny-all"`, "enable-signup: false", `auth-file: "/var/lib/ntfy/user.db"`},
		"/etc/systemd/system/cf-ntfy.service": {"ExecStartPre=+/usr/local/lib/clusterforge/ntfy-ctl.sh voorstart",
			"EnvironmentFile=-/etc/cf-ntfy/ntfy.env", "--config /etc/ntfy/cf-server.yml", "StateDirectory=ntfy"},
		"/usr/local/lib/clusterforge/ntfy-ctl.sh": {"(cluster mailrelay)", "status-json"},
		// Het VIP volgt alleen Postfix.
		"/etc/keepalived/keepalived.conf": {"chk_postfix"},
	} {
		got, ok := files[path]
		if !ok {
			t.Errorf("%s ontbreekt", path)
			continue
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s mist %q:\n%s", path, w, got)
			}
		}
	}
	if strings.Contains(files["/etc/keepalived/keepalived.conf"], "ntfy") {
		t.Error("keepalived mag ntfy niet volgen")
	}
	for _, secret := range []string{"App-wachtwoord-1", "cf-geheim"} {
		if strings.Contains(files["/etc/ntfy/cf-server.yml"], secret) {
			t.Errorf("geheim %s in cf-server.yml", secret)
		}
	}
	if strings.Contains(files["/etc/ntfy/cf-server.yml"], "upstream-base-url") || strings.Contains(files["/etc/ntfy/cf-server.yml"], "behind-proxy") {
		t.Error("zonder publieke URL geen upstream of proxy")
	}
	in := map[string]any{"ntfy_public_url": "https://ntfy.example.org", "ntfy_ios": true}
	for k, v := range ntfyIn {
		in[k] = v
	}
	tpl, c = postfixContext(t, in)
	files = postfixFiles(t, tpl, c)
	for _, w := range []string{`base-url: "https://ntfy.example.org"`, "behind-proxy: true", `upstream-base-url: "https://ntfy.sh"`} {
		if !strings.Contains(files["/etc/ntfy/cf-server.yml"], w) {
			t.Errorf("cf-server.yml mist %q", w)
		}
	}
	// Standaard staat ntfy uit.
	tpl, c = postfixContext(t, nil)
	files = postfixFiles(t, tpl, c)
	if !strings.Contains(files["/etc/cf-ntfy/ntfy.conf"], "NTFY_ON='false'") {
		t.Errorf("ntfy moet standaard uit staan:\n%s", files["/etc/cf-ntfy/ntfy.conf"])
	}
}

// TestNtfyCtl draait ntfy-ctl.sh met nagemaakte systemctl, htpasswd, curl
// en ip.
func TestNtfyCtl(t *testing.T) {
	for _, tool := range []string{"sh", "sha256sum", "sed", "cut"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " ontbreekt")
		}
	}
	tpl, c := postfixContext(t, ntfyIn)
	files := postfixFiles(t, tpl, c)
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	etc := filepath.Join(dir, "etc")
	for _, d := range []string{bin, etc} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(etc, "ntfy.conf"), files["/etc/cf-ntfy/ntfy.conf"], 0o600)
	write(filepath.Join(dir, "cf-server.yml"), files["/etc/ntfy/cf-server.yml"], 0o644)
	write(filepath.Join(dir, "cf-ntfy.service"), files["/etc/systemd/system/cf-ntfy.service"], 0o644)
	write(filepath.Join(dir, "ntfy.list"), "deb x\n", 0o644)
	ctl := filepath.Join(dir, "ntfy-ctl.sh")
	write(ctl, files["/usr/local/lib/clusterforge/ntfy-ctl.sh"], 0o755)
	// htpasswd telt hoe vaak het draait: één keer per wachtwoord.
	write(filepath.Join(bin, "htpasswd"), "#!/bin/sh\necho x >> "+filepath.Join(dir, "htpasswd.calls")+"\necho \"x:\\$2y\\$10\\$hash-$(echo \"$4\" | cut -c1-3)\"\n", 0o755)
	// systemctl: ntfy is gemaskeerd, cf-ntfy draait; acties komen in een log.
	write(filepath.Join(bin, "systemctl"), "#!/bin/sh\necho \"$*\" >> "+filepath.Join(dir, "systemctl.log")+
		"\ncase \"$1 $2\" in \"is-enabled ntfy\") echo masked ;; esac\nexit 0\n", 0o755)
	write(filepath.Join(bin, "curl"), "#!/bin/sh\necho '{\"healthy\":true}'\n", 0o755)
	write(filepath.Join(bin, "ip"), "#!/bin/sh\necho '2: eth0    inet 192.0.2.60/24 scope global eth0'\n", 0o755)
	// Nooit echt installeren in een test.
	for _, tool := range []string{"id", "apt-get", "dpkg", "useradd"} {
		write(filepath.Join(bin, tool), "#!/bin/sh\necho "+tool+" \"$*\" >> "+filepath.Join(dir, "install.log")+"\nexit 0\n", 0o755)
	}
	write(filepath.Join(bin, "ntfy"), "#!/bin/sh\necho 'ntfy 2.38.3 (abc), runtime go1.26'\n", 0o755)
	run := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{ctl}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CF_NT_ETC="+etc, "CF_NT_STATE="+filepath.Join(dir, "state"),
			"CF_NT_YML="+filepath.Join(dir, "cf-server.yml"), "CF_NT_UNIT="+filepath.Join(dir, "cf-ntfy.service"),
			"CF_NT_BIN="+filepath.Join(bin, "ntfy"), "CF_NT_SYSTEMCTL="+filepath.Join(bin, "systemctl"), "CF_NT_LIST="+filepath.Join(dir, "ntfy.list"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// Vóór de eerste start: nog niet toegepast (geen vingerafdruk).
	if _, err := run("applied"); err == nil {
		t.Error("applied zonder start")
	}
	for i := 0; i < 2; i++ {
		if out, err := run("voorstart"); err != nil {
			t.Fatalf("voorstart: %v\n%s", err, out)
		}
	}
	env, err := os.ReadFile(filepath.Join(etc, "ntfy.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"NTFY_AUTH_USERS='beheer:$2y$10$hash-App:admin,clusterforge:$2y$10$hash-tk_:user,", "NTFY_AUTH_ACCESS='clusterforge:*:wo,",
		"NTFY_AUTH_TOKENS='clusterforge:" + NtfyToken("cf-geheim-123456") + ":ClusterForge,",
		// Elke app een eigen gebruiker en token, alleen sturen op <naam> en <naam>-*.
		",app-media:$2y$10$hash-tk_:user,", ",app-media:media:wo,app-media:media-*:wo,", ",app-media:" + NtfyAppToken("cf-geheim-123456", "media") + ":media,",
		",app-zabbix:" + NtfyAppToken("cf-geheim-123456", "zabbix") + ":zabbix,",
		// Lezer media (ntfy_readers): alle app-topics alleen lezen, het topic
		// van ClusterForge één keer.
		",read-media:$2y$10$hash-tk_:user'", ",read-media:clusterforge:ro,read-media:clusterforge-*:ro,read-media:media:ro,read-media:media-*:ro,",
		",read-media:zabbix-*:ro'", ",read-media:" + NtfyReadToken("cf-geheim-123456", "media") + ":lezen-media'"} {
		if !strings.Contains(string(env), w) {
			t.Errorf("ntfy.env mist %q:\n%s", w, env)
		}
	}
	if fi, _ := os.Stat(filepath.Join(etc, "ntfy.env")); fi == nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("ntfy.env moet 0600 zijn: %v", fi)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "htpasswd.calls"))
	// beheer, clusterforge, 8 apps en 1 lezer: één keer per wachtwoord, ook na twee starts.
	if n := strings.Count(string(calls), "x"); n != 11 {
		t.Errorf("htpasswd %d keer, verwacht 11 (één keer per wachtwoord)", n)
	}
	if out, err := run("applied"); err != nil {
		t.Errorf("applied na de start: %v %s", err, out)
	}
	out, err := run("status-json")
	if err != nil || !strings.Contains(out, `CFNT {"on":true,"active":true,"healthy":true,"version":"2.38.3"}`) {
		t.Errorf("status-json: %v %s", err, out)
	}
	out, _ = run("status")
	for _, secret := range []string{"App-wachtwoord-1", NtfyToken("cf-geheim-123456"), NtfyReadToken("cf-geheim-123456", "media")} {
		if strings.Contains(out, secret) {
			t.Errorf("geheim in status:\n%s", out)
		}
	}
	// Een andere instelling: apply herstart ntfy.
	write(filepath.Join(dir, "cf-server.yml"), files["/etc/ntfy/cf-server.yml"]+"# anders\n", 0o644)
	if _, err := run("applied"); err == nil {
		t.Error("applied na een wijziging")
	}
	if out, err := run("apply"); err != nil || !strings.Contains(out, "herstart") {
		t.Errorf("apply: %v %s", err, out)
	}
	// Uit: apply zet cf-ntfy stil.
	write(filepath.Join(etc, "ntfy.conf"), strings.Replace(files["/etc/cf-ntfy/ntfy.conf"], "NTFY_ON='true'", "NTFY_ON='false'", 1), 0o600)
	if out, err := run("apply"); err != nil || !strings.Contains(out, "uit") {
		t.Errorf("apply uit: %v %s", err, out)
	}
	if inst, _ := os.ReadFile(filepath.Join(dir, "install.log")); strings.Contains(string(inst), "apt-get") {
		t.Errorf("apply installeerde opnieuw:\n%s", inst)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "systemctl.log"))
	if !strings.Contains(string(log), "restart cf-ntfy") || !strings.Contains(string(log), "disable --now cf-ntfy") {
		t.Errorf("systemctl:\n%s", log)
	}
}
