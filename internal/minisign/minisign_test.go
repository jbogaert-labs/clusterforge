package minisign

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignVerify(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("version v1\n")
	sig := Sign(k, msg, "version:v1")
	tc, err := Verify(k.Public(), msg, sig)
	if err != nil || tc != "version:v1" {
		t.Fatalf("Verify = %q, %v", tc, err)
	}
	if _, err := Verify(k.Public(), []byte("version v2\n"), sig); err == nil {
		t.Fatal("ander bericht geaccepteerd")
	}
	other, _ := GenerateKey()
	if _, err := Verify(other.Public(), msg, sig); err == nil {
		t.Fatal("andere sleutel geaccepteerd")
	}
	// Een vervalst trusted comment.
	bad := strings.Replace(string(sig), "version:v1", "version:v9", 1)
	if _, err := Verify(k.Public(), msg, []byte(bad)); err == nil {
		t.Fatal("vervalst trusted comment geaccepteerd")
	}
	// Sleutels heen en terug.
	pk, err := ParsePublicKey(string(k.Public().File()))
	if err != nil || pk.String() != k.Public().String() {
		t.Fatalf("ParsePublicKey: %v", err)
	}
	sk, err := ParsePrivateKey(string(k.File()), "")
	if err != nil || !sk.Key.Equal(k.Key) || sk.KeyID != k.KeyID {
		t.Fatalf("ParsePrivateKey: %v", err)
	}
}

// TestMinisignInterop kijkt met het echte minisign na dat de formaten
// kloppen, als minisign geïnstalleerd is.
func TestMinisignInterop(t *testing.T) {
	bin, err := exec.LookPath("minisign")
	if err != nil {
		t.Skip("minisign niet geïnstalleerd")
	}
	dir := t.TempDir()
	k, _ := GenerateKey()
	file := filepath.Join(dir, "m")
	msg := []byte("hallo\n")
	must(t, os.WriteFile(file, msg, 0o644))
	must(t, os.WriteFile(file+".minisig", Sign(k, msg, "x:y"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "k.pub"), k.Public().File(), 0o644))
	if out, err := exec.Command(bin, "-Vm", file, "-p", filepath.Join(dir, "k.pub")).CombinedOutput(); err != nil {
		t.Fatalf("minisign -V op onze handtekening: %v\n%s", err, out)
	}
	// Onze geheime sleutel tekent ook met minisign zelf.
	must(t, os.WriteFile(filepath.Join(dir, "k.key"), k.File(), 0o600))
	must(t, os.Remove(file+".minisig"))
	if out, err := exec.Command(bin, "-S", "-s", filepath.Join(dir, "k.key"), "-m", file).CombinedOutput(); err != nil {
		t.Fatalf("minisign -S met onze sleutel: %v\n%s", err, out)
	}
	sig, _ := os.ReadFile(file + ".minisig")
	if _, err := Verify(k.Public(), msg, sig); err != nil {
		t.Fatalf("handtekening van minisign: %v", err)
	}
	// Een sleutel van minisign -G met wachtwoord.
	cmd := exec.Command(bin, "-G", "-p", filepath.Join(dir, "g.pub"), "-s", filepath.Join(dir, "g.key"))
	cmd.Stdin = strings.NewReader("geheim\ngeheim\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("minisign -G zonder tty: %v\n%s", err, out)
	}
	gk, _ := os.ReadFile(filepath.Join(dir, "g.key"))
	gp, _ := os.ReadFile(filepath.Join(dir, "g.pub"))
	sk, err := ParsePrivateKey(string(gk), "geheim")
	if err != nil {
		t.Fatalf("sleutel van minisign -G: %v", err)
	}
	if _, err := ParsePrivateKey(string(gk), "fout"); err == nil {
		t.Fatal("verkeerd wachtwoord geaccepteerd")
	}
	pk, err := ParsePublicKey(string(gp))
	if err != nil || pk.String() != sk.Public().String() {
		t.Fatalf("publieke sleutel van minisign -G past niet: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
