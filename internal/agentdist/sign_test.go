package agentdist

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/minisign"
)

func TestManifestSignVerify(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "cf-agent-linux-amd64"), "a", 0o644)
	write(t, filepath.Join(dir, "cf-agent-freebsd-amd64"), "b", 0o644)
	if _, err := VerifyDir(dir, ""); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("zonder handtekening: %v", err)
	}
	k, _ := minisign.GenerateKey()
	m, err := SignManifest(dir, "v1.2.3", k)
	if err != nil || len(m.SHA256) != 2 || m.Version != "v1.2.3" {
		t.Fatalf("SignManifest: %+v %v", m, err)
	}
	if _, err := VerifyDir(dir, ""); err != nil {
		t.Fatalf("VerifyDir: %v", err)
	}
	// Een andere vastgezette sleutel.
	other, _ := minisign.GenerateKey()
	if _, err := VerifyDir(dir, other.Public().String()); err == nil {
		t.Fatal("andere CF_AGENT_PUBKEY geaccepteerd")
	}
	// Een vervangen binary.
	write(t, filepath.Join(dir, "cf-agent-linux-amd64"), "kwaad", 0o644)
	if _, err := VerifyDir(dir, k.Public().String()); err == nil || !strings.Contains(err.Error(), "klopt niet") {
		t.Fatalf("vervangen binary: %v", err)
	}
	// Script: sleutel en versie ingevuld, alleen als ondertekend.
	s := string(Script(dir, ""))
	if !strings.Contains(s, "\nCF_PUBKEY_DEFAULT=\""+k.Public().String()+"\"\n") || !strings.Contains(s, "\nCF_PIN_DEFAULT=\"v1.2.3\"\n") {
		t.Fatal("standaardsleutel/-versie niet ingevuld")
	}
	if s := string(Script(t.TempDir(), "")); !strings.Contains(s, "\nCF_PUBKEY_DEFAULT=\"\"\n") || !strings.Contains(s, "\nCF_PIN_DEFAULT=\"\"\n") {
		t.Fatal("niet-ondertekend script heeft toch een sleutel")
	}
	if _, err := BuildManifest(dir, "v1;rm -rf /"); err == nil {
		t.Fatal("ongeldige versie geaccepteerd")
	}
}

// signedEnv is installEnv met ondertekende agents en het script zoals de
// server het serveert.
func signedEnv(t *testing.T, version string) (*installEnv, minisign.PrivateKey) {
	e := newInstallEnv(t)
	e.serve("#!/bin/sh\necho "+version+"\n", "")
	k, _ := minisign.GenerateKey()
	if _, err := SignManifest(e.downloads, version, k); err != nil {
		t.Fatal(err)
	}
	write(t, e.script, string(Script(e.downloads, "")), 0o755)
	return e, k
}

func TestInstallSigned(t *testing.T) {
	for _, tool := range []string{"openssl", "base64", "cmp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s ontbreekt", tool)
		}
	}
	// Met openssl (minisign verborgen) en, als het er is, met minisign.
	modes := []string{"openssl"}
	if _, err := exec.LookPath("minisign"); err == nil {
		modes = append(modes, "minisign")
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			e, k := signedEnv(t, "0.5.0")
			if mode == "openssl" {
				e.env = append(e.env, "CF_INSTALL_NO_MINISIGN=1")
			}
			bin := filepath.Join(e.root, "usr/local/bin/cf-agent")
			out, code := e.run("--server", e.srv, "--upgrade")
			if code != 0 || !strings.Contains(out, "handtekening klopt: cf-agent 0.5.0") || !strings.Contains(out, "naar 0.5.0") {
				t.Fatalf("ondertekend bijwerken: %d %s", code, out)
			}
			// Vastgezette versie die de server niet aanbiedt.
			if out, code := e.run("--server", e.srv, "--upgrade", "--version", "0.6.0"); code != 1 || !strings.Contains(out, "niet de vastgezette 0.6.0") {
				t.Fatalf("vastgezette versie: %d %s", code, out)
			}
			// Andere sleutel.
			other, _ := minisign.GenerateKey()
			if out, code := e.run("--server", e.srv, "--upgrade", "--pubkey", other.Public().String()); code != 1 || !strings.Contains(out, "klopt NIET") {
				t.Fatalf("andere sleutel: %d %s", code, out)
			}
			// Binary vervangen, .sha256 mee aangepast, manifest niet.
			e.serve("#!/bin/sh\necho kwaad\n", "")
			if out, code := e.run("--server", e.srv, "--upgrade"); code != 1 || !strings.Contains(out, "niet (zo) in het ondertekende manifest") {
				t.Fatalf("vervangen binary: %d %s", code, out)
			}
			if b, _ := os.ReadFile(bin); !strings.Contains(string(b), "0.5.0") {
				t.Fatalf("agent vervangen ondanks handtekening: %s", b)
			}
			// Vervalst manifest.
			e.serve("#!/bin/sh\necho 0.5.0\n", "")
			raw, _ := os.ReadFile(filepath.Join(e.downloads, ManifestName))
			write(t, filepath.Join(e.downloads, ManifestName), strings.Replace(string(raw), "0.5.0", "0.5.1", 1), 0o644)
			if out, code := e.run("--server", e.srv, "--upgrade"); code != 1 || !strings.Contains(out, "klopt NIET") {
				t.Fatalf("vervalst manifest: %d %s", code, out)
			}
			_ = k
		})
	}
}

func TestInstallUnsigned(t *testing.T) {
	e := newInstallEnv(t)
	out, code := e.run("--server", e.srv, "--upgrade")
	if code != 0 || !strings.Contains(out, "geen ondertekende agent") {
		t.Fatalf("niet ondertekend: %d %s", code, out)
	}
	k, _ := minisign.GenerateKey()
	if out, code := e.run("--server", e.srv, "--upgrade", "--pubkey", k.Public().String()); code != 1 || !strings.Contains(out, "--pubkey eist er een") {
		t.Fatalf("--pubkey zonder handtekening: %d %s", code, out)
	}
	if runtime.GOOS == "linux" {
		if out, code := e.run("--server", e.srv, "--upgrade", "--version", "9.9.9"); code != 1 || !strings.Contains(out, "niet de vastgezette 9.9.9") {
			t.Fatalf("vastgezet zonder handtekening: %d %s", code, out)
		}
	}
	if out, code := e.run("--server", e.srv, "--upgrade", "--version", "0.2.0;x"); code != 2 {
		t.Fatalf("ongeldige versie: %d %s", code, out)
	}
}
