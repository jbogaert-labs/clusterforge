package monproxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// An untrusted certificate is still read for its expiry date and still
// counts as a TLS answer.
func TestUntrustedCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	ctx := context.Background()
	d := net.Dialer{Timeout: 2 * time.Second}
	leaf, err := peerCertificate(ctx, &d, srv.Listener.Addr().String(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !leaf.Equal(srv.Certificate()) {
		t.Fatal("wrong certificate")
	}
	ok, err := service(ctx, "https", host, port, 2*time.Second)
	if err != nil || !ok {
		t.Fatalf("https service = %v, %v", ok, err)
	}
}
