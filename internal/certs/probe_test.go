package certs

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestProbe: de naam van het certificaat telt; een vertrouwd certificaat
// met de juiste naam is in orde, een andere naam niet, en zonder server
// is er een fout.
func TestProbe(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	probePort = port
	defer func() { probePort = "443" }()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())

	now := time.Now()
	res := Probe(context.Background(), host, []string{"example.com", "andere.be"}, now, roots)
	if res[0].Status != ProbeOK || res[0].NotAfter == nil || res[0].Error != "" {
		t.Errorf("example.com: %+v", res[0])
	}
	if res[1].Status != ProbeWrong || res[1].Error == "" {
		t.Errorf("andere naam: %+v", res[1])
	}
	// Zonder de root is het niet vertrouwd.
	if r := Probe(context.Background(), host, []string{"example.com"}, now, x509.NewCertPool())[0]; r.Status != ProbeUntrust {
		t.Errorf("onvertrouwd: %+v", r)
	}
	// Na de vervaldatum: verlopen.
	if r := Probe(context.Background(), host, []string{"example.com"}, srv.Certificate().NotAfter.Add(time.Hour), roots)[0]; r.Status != ProbeExpired || r.Days >= 0 {
		t.Errorf("verlopen: %+v", r)
	}
	srv.Close()
	if r := Probe(context.Background(), host, []string{"example.com"}, now, roots)[0]; r.Status != ProbeNoAnswer || r.Error == "" {
		t.Errorf("geen server: %+v", r)
	}
}
