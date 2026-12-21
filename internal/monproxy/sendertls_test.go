package monproxy

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCA(t *testing.T) testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return testCA{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// issue makes a certificate and key (PEM) signed by the CA.
func (ca testCA) issue(t *testing.T, cn string, serial int64, usage x509.ExtKeyUsage) ([]byte, []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})
}

// TestSenderTLSClientCertificate: a sender with a certificate of the sender
// CA is handed in with its serial and host; a certificate of another CA, a
// server certificate used as client certificate, or no certificate gets no
// answer; a plain sender keeps working on the same port.
func TestSenderTLSClientCertificate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ca := newTestCA(t)
	srvCert, srvKey := ca.issue(t, "proxy-1", 10, x509.ExtKeyUsageServerAuth)
	tlsc := &senderTLS{}
	if tlsc.ready() {
		t.Fatal("ready without a certificate")
	}
	if err := tlsc.set(srvCert, srvKey, ca.pem); err != nil {
		t.Fatal(err)
	}
	got := make(chan monitor.TrapBatch, 4)
	handIn := func(_ context.Context, b monitor.TrapBatch) (monitor.TrapResult, error) {
		got <- b
		return monitor.TrapResult{Processed: len(b.Values), Total: len(b.Values)}, nil
	}
	st := &senderStats{}
	addr, err := listenSender(ctx, "127.0.0.1:0", handIn, st, tlsc)
	if err != nil {
		t.Fatal(err)
	}
	req := frame(t, []byte(`{"request":"sender data","data":[{"host":"nas-1","key":"backup.status","value":"1"}]}`), false)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.pem)

	send := func(conf *tls.Config) (senderResponse, error) {
		var c net.Conn
		var err error
		if conf == nil {
			c, err = net.Dial("tcp", addr.String())
		} else {
			c, err = tls.Dial("tcp", addr.String(), conf)
		}
		if err != nil {
			return senderResponse{}, err
		}
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Write(req); err != nil {
			return senderResponse{}, err
		}
		data, err := readSenderFrame(c)
		if err != nil {
			return senderResponse{}, err
		}
		var resp senderResponse
		err = json.Unmarshal(data, &resp)
		return resp, err
	}
	withCert := func(certPEM, keyPEM []byte) *tls.Config {
		conf := &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12}
		if certPEM != nil {
			kp, err := tls.X509KeyPair(certPEM, keyPEM)
			if err != nil {
				t.Fatal(err)
			}
			conf.Certificates = []tls.Certificate{kp}
		}
		return conf
	}

	// A host certificate of the sender CA.
	hostCert, hostKey := ca.issue(t, "nas-1", 0x2a, x509.ExtKeyUsageClientAuth)
	resp, err := send(withCert(hostCert, hostKey))
	if err != nil || resp.Response != "success" {
		t.Fatalf("TLS sender: %+v %v", resp, err)
	}
	b := <-got
	if b.CertSerial != "2a" || b.CertHost != "nas-1" || b.Source != "127.0.0.1" {
		t.Fatalf("batch %+v", b)
	}

	// Plain sender on the same port: no certificate in the batch.
	if resp, err := send(nil); err != nil || resp.Response != "success" {
		t.Fatalf("plain sender: %+v %v", resp, err)
	}
	if b := <-got; b.CertSerial != "" || b.CertHost != "" {
		t.Fatalf("plain batch with a certificate: %+v", b)
	}

	// Refused: another CA, a server certificate, no certificate.
	other := newTestCA(t)
	otherCert, otherKey := other.issue(t, "nas-1", 0x2b, x509.ExtKeyUsageClientAuth)
	proxyCert, proxyKey := ca.issue(t, "nas-1", 0x2c, x509.ExtKeyUsageServerAuth)
	for name, conf := range map[string]*tls.Config{
		"other CA":           withCert(otherCert, otherKey),
		"server certificate": withCert(proxyCert, proxyKey),
		"no certificate":     withCert(nil, nil),
	} {
		if resp, err := send(conf); err == nil {
			t.Fatalf("%s: answered %+v", name, resp)
		}
	}
	select {
	case b := <-got:
		t.Fatalf("refused sender handed in: %+v", b)
	default:
	}

	// A proxy without a certificate yet refuses TLS but serves plain.
	addr2, err := listenSender(ctx, "127.0.0.1:0", handIn, st, &senderTLS{})
	if err != nil {
		t.Fatal(err)
	}
	addr = addr2
	if _, err := send(withCert(hostCert, hostKey)); err == nil {
		t.Fatal("TLS served without a certificate")
	}
	if resp, err := send(nil); err != nil || resp.Response != "success" {
		t.Fatalf("plain sender without TLS: %+v %v", resp, err)
	}
	<-got
}

// TestSenderKeyKept: the key of the proxy is made once and kept private.
func TestSenderKeyKept(t *testing.T) {
	dir := t.TempDir()
	k1, p1, err := senderKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	k2, p2, err := senderKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !k1.Equal(k2) || string(p1) != string(p2) {
		t.Fatal("key not kept")
	}
	if fi, err := statFile(dir, senderKeyFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file %v %v", fi, err)
	}
}

func statFile(dir, name string) (os.FileInfo, error) { return os.Stat(filepath.Join(dir, name)) }
