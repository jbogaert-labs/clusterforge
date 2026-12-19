package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// TestDiagScript: per app-dienst die niet draait de laatste foutregel
// (test 19/12: cssthema meldde "PUBLIC_BASE_URL ontbreekt" alleen in de log).
func TestDiagScript(t *testing.T) {
	units := appUnits([]templateService{{"cf-cssthema-api", "app"}, {"keepalived", "vip"}, {"cf-cssthema-worker", "app"}, {"", "app"}})
	if !slices.Equal(units, []string{"cf-cssthema-api", "cf-cssthema-worker"}) {
		t.Fatalf("units: %v", units)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		// De worker draait, de api niet.
		"systemctl":  `for a; do :; done; [ "$a" = cf-cssthema-worker ]`,
		"journalctl": `printf 'start\nFOUT: nieuw cluster: DASHBOARD_HOST ontbreekt\nFOUT: nieuw cluster: PUBLIC_BASE_URL ontbreekt (Wijzigen → parameters)\nwacht 15 s\n'`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := filepath.Join(dir, "diag.sh")
	if err := os.WriteFile(f, []byte(diagScript(units)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", f)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "cf-cssthema-api: FOUT: nieuw cluster: PUBLIC_BASE_URL ontbreekt (Wijzigen → parameters)\n" {
		t.Fatalf("%v: %q", err, out)
	}
}
