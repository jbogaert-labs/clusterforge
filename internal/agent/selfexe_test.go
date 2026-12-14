package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// De andere tests verwachten het vaste pad, ook waar het niet bestaat.
func init() { selfExe = func() string { return protocol.VerifyPath } }

// TestSelfExeTrueNAS (8/12): zonder /usr/local/bin/cf-agent start de agent
// zichzelf met het pad van de draaiende binary.
func TestSelfExeTrueNAS(t *testing.T) {
	dir := t.TempDir()
	std := filepath.Join(dir, "usr/local/bin/cf-agent")
	real := filepath.Join(dir, "var/lib/clusterforge/bin/cf-agent")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	running := func() (string, error) { return real, nil }
	if got := selfExeFrom(std, running); got != real {
		t.Fatalf("zonder vast pad: %s", got)
	}
	// Bestaat het vaste pad wel, dan blijft het (units en sshd verwachten het).
	if err := os.MkdirAll(filepath.Dir(std), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(std, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := selfExeFrom(std, running); got != std {
		t.Fatalf("met vast pad: %s", got)
	}
	// Geen van beide: het vaste pad (zoals vroeger).
	if got := selfExeFrom(filepath.Join(dir, "nergens"), func() (string, error) { return "", errors.New("weg") }); got != filepath.Join(dir, "nergens") {
		t.Fatalf("terugval: %s", got)
	}
}
