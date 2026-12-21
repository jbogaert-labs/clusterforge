package protocol

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "clusterforge"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"clusterforge"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestPinnedKeyTLSConfig: an agent with the pin of the server's key
// reaches the self-signed listener; any other key is refused (CF-03).
func TestPinnedKeyTLSConfig(t *testing.T) {
	good, other := selfSigned(t), selfSigned(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{good}}
	srv.StartTLS()
	defer srv.Close()

	leaf, _ := x509.ParseCertificate(good.Certificate[0])
	otherLeaf, _ := x509.ParseCertificate(other.Certificate[0])
	pin := PublicKeyPin(leaf)
	for name, tc := range map[string]struct {
		pin string
		ok  bool
	}{
		"right pin":         {pin, true},
		"curl form":         {"sha256//" + pin, true},
		"other key":         {PublicKeyPin(otherLeaf), false},
		"empty pin refuses": {"", false},
	} {
		c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: PinnedKeyTLSConfig(tc.pin)}}
		resp, err := c.Get(srv.URL)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok=%v", name, err, tc.ok)
		}
	}
	if NormalizePin(" sha256//abc= ") != "abc=" {
		t.Errorf("NormalizePin did not strip the prefix")
	}
}
