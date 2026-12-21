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
// without a pin the first key is kept and another one refused (CF-14).
func TestSSHHostKeyPin(t *testing.T) {
	a, b := testHostKey(t), testHostKey(t)
	m := newKeyMemory()
	if err := m.check("192.0.2.5:22", ssh.FingerprintSHA256(a), a); err != nil {
		t.Fatalf("pinned key: %v", err)
	}
	if err := m.check("192.0.2.5:22", ssh.FingerprintSHA256(a)[len("SHA256:"):], a); err != nil {
		t.Fatalf("pin without prefix: %v", err)
	}
	if err := m.check("192.0.2.5:22", ssh.FingerprintSHA256(a), b); err == nil {
		t.Fatal("other key accepted against the pin")
	}
	if err := m.check("192.0.2.6:22", "", a); err != nil {
		t.Fatalf("first key: %v", err)
	}
	if err := m.check("192.0.2.6:22", "", b); err == nil {
		t.Fatal("changed key accepted")
	}
}
