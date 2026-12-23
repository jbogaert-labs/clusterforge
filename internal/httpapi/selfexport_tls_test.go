package httpapi

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

// Security review CF-08: the move export only goes over TLS.
func TestExportOverTLS(t *testing.T) {
	plain := httptest.NewRequest("GET", "/selfexport/meta", nil)
	if overTLS(plain, false) || overTLS(plain, true) {
		t.Fatal("plain HTTP accepted")
	}
	proxied := httptest.NewRequest("GET", "/selfexport/meta", nil)
	proxied.Header.Set("X-Forwarded-Proto", "https")
	if overTLS(proxied, false) {
		t.Fatal("untrusted X-Forwarded-Proto accepted")
	}
	if !overTLS(proxied, true) {
		t.Fatal("trusted reverse proxy refused")
	}
	direct := httptest.NewRequest("GET", "/selfexport/meta", nil)
	direct.TLS = &tls.ConnectionState{}
	if !overTLS(direct, false) {
		t.Fatal("own HTTPS listener refused")
	}
}
