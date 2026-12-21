package monproxy

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/ssh"
)

func testHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// TestSSHHostKeyPin: a pinned fingerprint (host_key) accepts only that key;
// otherwise the key the server trusts (known_host_key) is the only one, and
// without either the first key is accepted (CF-14).
func TestSSHHostKeyPin(t *testing.T) {
	a, b := testHostKey(t), testHostKey(t)
	fa := ssh.FingerprintSHA256(a)
	if err := checkHostKey("192.0.2.5:22", fa, "", a); err != nil {
		t.Fatalf("pinned key: %v", err)
	}
	if err := checkHostKey("192.0.2.5:22", fa[len("SHA256:"):], "", a); err != nil {
		t.Fatalf("pin without prefix: %v", err)
	}
	if err := checkHostKey("192.0.2.5:22", fa, "", b); err == nil {
		t.Fatal("other key accepted against the pin")
	}
	// The pin wins over the key the server knows.
	if err := checkHostKey("192.0.2.5:22", fa, ssh.FingerprintSHA256(b), a); err != nil {
		t.Fatalf("pin over known: %v", err)
	}
	if err := checkHostKey("192.0.2.6:22", "", "", a); err != nil {
		t.Fatalf("first contact: %v", err)
	}
	if err := checkHostKey("192.0.2.6:22", "", fa, a); err != nil {
		t.Fatalf("known key: %v", err)
	}
	if err := checkHostKey("192.0.2.6:22", "", fa, b); err == nil {
		t.Fatal("changed key accepted")
	}
}
