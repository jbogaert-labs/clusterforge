package mailrelay

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestEnvScript draait het script dat ntfy.env en de drop-ins zet, met
// /etc in een tijdelijke map en een nagemaakte systemctl.
func TestEnvScript(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// cf-vaultx bestaat, cf-geen niet.
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho \"$*\" >> "+filepath.Join(dir, "log")+
		"\n[ \"$1\" = cat ] && [ \"$2\" != cf-vaultx.service ] && exit 1\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(EnvScript("http://192.0.2.10", "tk_geheim", "vaultx", "", []string{"cf-vaultx", "cf-geen"}), "/etc/", dir+"/etc/")
	run := func() string {
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	if out := run(); !strings.Contains(out, "CFNTENV nieuw cf-vaultx") || strings.Contains(out, "tk_geheim") {
		t.Fatalf("eerste keer: %s", out)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "etc/clusterforge/ntfy.env"))
	if string(env) != "NTFY_URL=http://192.0.2.10\nNTFY_TOKEN=tk_geheim\nNTFY_TOPIC=vaultx\n" {
		t.Fatalf("ntfy.env: %q", env)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "etc/clusterforge/ntfy.env")); fi.Mode().Perm() != 0o600 {
		t.Errorf("rechten %v", fi.Mode())
	}
	drop, _ := os.ReadFile(filepath.Join(dir, "etc/systemd/system/cf-vaultx.service.d/cf-ntfy.conf"))
	if !strings.Contains(string(drop), "EnvironmentFile=-"+dir+"/etc/clusterforge/ntfy.env") || !strings.Contains(string(drop), "[Service]") {
		t.Fatalf("drop-in: %q", drop)
	}
	if _, err := os.Stat(filepath.Join(dir, "etc/systemd/system/cf-geen.service.d")); err == nil {
		t.Error("drop-in voor een unit die er niet is")
	}
	if out := run(); !strings.Contains(out, "CFNTENV gelijk cf-vaultx") {
		t.Fatalf("tweede keer: %s", out)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	if strings.Count(string(log), "daemon-reload") != 1 {
		t.Errorf("daemon-reload alleen na een wijziging:\n%s", log)
	}
}

// Een lezer (media) krijgt er NTFY_READ_TOKEN bij; het token komt niet in
// de uitvoer.
func TestEnvScriptReader(t *testing.T) {
	dir := t.TempDir()
	script := strings.ReplaceAll(EnvScript("http://192.0.2.10", "tk_schrijf", "media", "tk_lees", nil), "/etc/", dir+"/etc/")
	out, err := exec.Command("sh", "-c", script).CombinedOutput()
	if err != nil || strings.Contains(string(out), "tk_") {
		t.Fatalf("%v %s", err, out)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "etc/clusterforge/ntfy.env"))
	if string(env) != "NTFY_URL=http://192.0.2.10\nNTFY_TOKEN=tk_schrijf\nNTFY_TOPIC=media\nNTFY_READ_TOKEN=tk_lees\n" {
		t.Fatalf("ntfy.env: %q", env)
	}
}
