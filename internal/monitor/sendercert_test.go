package monitor

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// TestSenderCertificates (security review CF-07): values with a host
// certificate count only for that host; a revoked certificate is refused;
// a host set to TLS only refuses plain senders, even from its own address.
func TestSenderCertificates(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Backups"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateItem(ctx, admin, tpl.ID, ItemInput{Key: "backup.status", Type: "trap", ValueType: "unsigned"}); err != nil {
		t.Fatal(err)
	}
	nas, err := s.CreateHost(ctx, admin, HostInput{Name: "nas-1", Address: "192.0.2.20", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateHost(ctx, admin, HostInput{Name: "nas-2", Address: "192.0.2.21", Mode: "cf"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []uuid.UUID{nas.ID, other.ID} {
		if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{HostID: &h}); err != nil {
			t.Fatal(err)
		}
	}
	reset := func() {
		s.eng.mu.Lock()
		s.eng.trapCfg = nil
		s.eng.mu.Unlock()
	}

	b, err := s.IssueSenderCert(ctx, admin, nas.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The certificate is a client certificate for the host, signed by the CA.
	blk, _ := pem.Decode([]byte(b.Cert))
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(b.CA))
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatalf("certificate does not verify: %v", err)
	}
	if cert.Subject.CommonName != "nas-1" || SerialString(cert.SerialNumber) != b.Serial || b.Key == "" {
		t.Fatalf("certificate %v %s", cert.Subject, b.Serial)
	}
	// A second certificate comes from the same CA.
	if b2, err := s.IssueSenderCert(ctx, admin, other.ID); err != nil || b2.CA != b.CA {
		t.Fatalf("second certificate: %v", err)
	}

	// From an address that is not allowed, but with the host's certificate.
	vals := []TrapValue{{Host: "nas-1", Key: "backup.status", Value: "1"}, {Host: "nas-2", Key: "backup.status", Value: "1"}}
	res, err := s.IngestTrap(ctx, TrapBatch{Source: "203.0.113.5", CertSerial: b.Serial, CertHost: "nas-1", Values: vals})
	if err != nil || res.Processed != 1 || res.Failed != 1 {
		t.Fatalf("with certificate: %+v %v", res, err)
	}
	// An unknown serial refuses all.
	res, _ = s.IngestTrap(ctx, TrapBatch{Source: "192.0.2.20", CertSerial: "abc", Values: vals[:1]})
	if res.Processed != 0 {
		t.Fatalf("unknown certificate accepted: %+v", res)
	}

	// TLS only: the host's own address is no longer enough.
	if st, err := s.SaveSenderTLSOnly(ctx, admin, nas.ID, true); err != nil || !st.TLSOnly || len(st.Certs) != 1 {
		t.Fatalf("tls only: %+v %v", st, err)
	}
	reset()
	res, _ = s.IngestTrap(ctx, TrapBatch{Source: "192.0.2.20", Values: vals[:1]})
	if res.Processed != 0 {
		t.Fatalf("plain sender on a TLS-only host: %+v", res)
	}
	// Other hosts are not affected.
	res, _ = s.IngestTrap(ctx, TrapBatch{Source: "192.0.2.21", Values: vals[1:]})
	if res.Processed != 1 {
		t.Fatalf("plain sender on another host: %+v", res)
	}
	// An API token still works.
	res, _ = s.IngestTrap(ctx, TrapBatch{Authenticated: true, Values: vals[:1]})
	if res.Processed != 1 {
		t.Fatalf("API token on a TLS-only host: %+v", res)
	}

	// Revoked: refused from then on.
	if err := s.RevokeSenderCert(ctx, admin, nas.ID, b.Serial); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeSenderCert(ctx, admin, nas.ID, b.Serial); err == nil {
		t.Fatal("revoked twice")
	}
	res, _ = s.IngestTrap(ctx, TrapBatch{Source: "192.0.2.20", CertSerial: b.Serial, Values: vals[:1]})
	if res.Processed != 0 {
		t.Fatalf("revoked certificate accepted: %+v", res)
	}

	// A proxy gets a server certificate from the same CA.
	rep := s.SignProxySenderCert(ctx, "proxy-1", "not a request")
	if rep.Error == "" {
		t.Fatal("signed garbage")
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{"localhost"}}, key)
	rep = s.SignProxySenderCert(ctx, "proxy-1", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})))
	if rep.Error != "" || rep.CA != b.CA {
		t.Fatalf("proxy certificate: %+v", rep)
	}
	blk, _ = pem.Decode([]byte(rep.Cert))
	pc, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pc.Verify(x509.VerifyOptions{Roots: roots, DNSName: "localhost"}); err != nil || pc.Subject.CommonName != "proxy-1" {
		t.Fatalf("proxy certificate does not verify: %v", err)
	}
	// A proxy certificate is no client certificate.
	if _, err := pc.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
		t.Fatal("proxy certificate usable as client certificate")
	}
}

// TestProxyCertNames checks that a proxy certificate only carries the names
// and addresses the server knows for that proxy.
func TestProxyCertNames(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, events.NewWriter(nil, nil), nil)
	s.ev = nil
	if _, err := pool.Exec(ctx, `INSERT INTO nodes (hostname, role, primary_ip) VALUES ('mon-01', 'monitor', '198.51.100.7')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO mon_proxies (name, hostname, address, networks)
		VALUES ('mon-01', 'mon-01.example.com', 'http://203.0.113.9:9428', '{192.0.2.0/24}')`); err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		DNSNames: []string{"mon-01", "localhost", "MON-01.example.com", "bank.example.net", "clusterforge"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("198.51.100.7"), net.ParseIP("203.0.113.9"),
			net.ParseIP("192.0.2.44"), net.ParseIP("198.51.100.8"), net.ParseIP("10.42.0.1")},
	}, key)
	rep := s.SignProxySenderCert(ctx, "mon-01", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})))
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	blk, _ := pem.Decode([]byte(rep.Cert))
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"mon-01", "localhost", "MON-01.example.com"}; !slices.Equal(c.DNSNames, want) {
		t.Fatalf("names: %v", c.DNSNames)
	}
	var got []string
	for _, ip := range c.IPAddresses {
		got = append(got, ip.String())
	}
	if want := []string{"127.0.0.1", "198.51.100.7", "203.0.113.9", "192.0.2.44"}; !slices.Equal(got, want) {
		t.Fatalf("addresses: %v", got)
	}

	// An unknown proxy only keeps its own name, localhost and loopback.
	names, ips := s.proxyCertNames(ctx, "mon-09", []string{"mon-09", "mon-01", "localhost"}, []net.IP{net.ParseIP("::1"), net.ParseIP("198.51.100.7")})
	if !slices.Equal(names, []string{"mon-09", "localhost"}) || len(ips) != 1 || !ips[0].IsLoopback() {
		t.Fatalf("unknown proxy: %v %v", names, ips)
	}
}

func TestAddressHost(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "203.0.113.9": "203.0.113.9", "203.0.113.9:9428": "203.0.113.9", "http://mon.example.com:9428/x": "mon.example.com",
		"[2001:db8::1]:80": "2001:db8::1", "mon.example.com": "mon.example.com",
	} {
		if got := addressHost(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
