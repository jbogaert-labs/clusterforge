package agentdist

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/minisign"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Security review CF-24: the Windows installer checks the signed manifest
// with the server's key (or CF_MON_PUBKEY) before it installs anything.
// Runs under PowerShell when pwsh is installed.
func TestMonAgentScriptVerifies(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "cf-monagent-windows-amd64.exe")
	write(t, bin, "MZ fake agent", 0o644)
	write(t, bin+".sha256", sum("MZ fake agent")+"  cf-monagent-windows-amd64.exe\n", 0o644)
	key, _ := minisign.GenerateKey()
	if _, err := SignManifest(dir, "0.9.0", key); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "monagent.ps1")
	if err := os.WriteFile(script, MonAgentPS1(dir, ""), 0o644); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(MonAgentPS1(dir, "")), "$CfPubkeyDefault = '"+key.Public().String()+"'") {
		t.Fatal("public key not filled in")
	}
	srv := httptest.NewServer(Downloads(dir))
	defer srv.Close()
	run := func(env ...string) (string, error) {
		cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script)
		cmd.Env = append(os.Environ(), append([]string{"CF_MON_SERVER=" + srv.URL, "CF_MON_TEST=1", "TMPDIR=" + t.TempDir()}, env...)...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(); err != nil || !strings.Contains(out, "Signature valid: cf-monagent 0.9.0") || !strings.Contains(out, "Plain HTTP") {
		t.Fatalf("signed: %v\n%s", err, out)
	}
	other, _ := minisign.GenerateKey()
	if out, err := run("CF_MON_PUBKEY=" + other.Public().String()); err == nil || !strings.Contains(out, "another key") {
		t.Fatalf("other key: %v\n%s", err, out)
	}
	// A tampered manifest (another sha256 for the binary) is refused.
	m, _ := os.ReadFile(filepath.Join(dir, ManifestName))
	write(t, filepath.Join(dir, ManifestName), strings.Replace(string(m), "0.9.0", "0.9.1", 1), 0o644)
	if out, err := run(); err == nil || !strings.Contains(out, "NOT valid") {
		t.Fatalf("tampered manifest: %v\n%s", err, out)
	}
	write(t, filepath.Join(dir, ManifestName), string(m), 0o644)
	// A replaced binary with a matching .sha256 is not in the manifest.
	write(t, bin, "MZ evil", 0o644)
	write(t, bin+".sha256", sum("MZ evil")+"  cf-monagent-windows-amd64.exe\n", 0o644)
	if out, err := run(); err == nil || !strings.Contains(out, "not (like this) in the signed manifest") {
		t.Fatalf("replaced binary: %v\n%s", err, out)
	}
	if out, err := run("CF_MON_FINGERPRINT=sha256//nope"); err == nil || !strings.Contains(out, "key pin") {
		t.Fatalf("bad pin: %v\n%s", err, out)
	}
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// With CF_MON_FINGERPRINT the downloads trust only the server key with that
// pin (the self-signed HTTPS listener of ClusterForge, a P-256 key).
func TestMonAgentScriptPin(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "cf-monagent-windows-amd64.exe")
	write(t, bin, "MZ fake agent", 0o644)
	write(t, bin+".sha256", sum("MZ fake agent")+"  cf-monagent-windows-amd64.exe\n", 0o644)
	key, _ := minisign.GenerateKey()
	if _, err := SignManifest(dir, "0.9.0", key); err != nil {
		t.Fatal(err)
	}
	pk, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "clusterforge"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &pk.PublicKey, pk)
	cert, _ := x509.ParseCertificate(der)
	srv := httptest.NewUnstartedServer(Downloads(dir))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: pk}}}
	srv.StartTLS()
	defer srv.Close()
	script := filepath.Join(t.TempDir(), "monagent.ps1")
	if err := os.WriteFile(script, MonAgentPS1(dir, ""), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(pin string) (string, error) {
		cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script)
		cmd.Env = append(os.Environ(), "CF_MON_SERVER="+srv.URL, "CF_MON_TEST=1", "CF_MON_FINGERPRINT="+pin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("sha256//" + protocol.PublicKeyPin(cert)); err != nil || !strings.Contains(out, "Signature valid") {
		t.Fatalf("right pin: %v\n%s", err, out)
	}
	if out, err := run("sha256//" + strings.Repeat("A", 43) + "="); err == nil {
		t.Fatalf("wrong pin accepted:\n%s", out)
	}
}
