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
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// TLS on the sender receiver (security review CF-07). A sender that starts
// a TLS handshake must show a client certificate that ClusterForge issued
// for a host; the proxy checks it against the sender CA and hands the
// serial and the host name to the server, which checks revocation and that
// the values are for that host. Plain senders keep working for hosts that
// do not require TLS.
//
// The proxy keeps its own key in the state directory and asks the server
// to sign a server certificate for it; the key never leaves the proxy.

const (
	senderKeyFile  = "sender.key"
	senderCertFile = "sender.crt"
	senderCAFile   = "sender-ca.pem"
	// senderRenewBefore is when the proxy asks for a new certificate.
	senderRenewBefore = 30 * 24 * time.Hour
	// tlsHandshakeByte is the first byte of a TLS handshake record.
	tlsHandshakeByte = 0x16
)

// senderTLS holds the current server certificate and the CA the client
// certificates are checked against.
type senderTLS struct {
	mu       sync.RWMutex
	cert     *tls.Certificate
	pool     *x509.CertPool
	notAfter time.Time
}

// ready says whether TLS connections can be served.
func (t *senderTLS) ready() bool {
	if t == nil {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cert != nil && t.pool != nil
}

// set takes a certificate, its key and the CA (PEM).
func (t *senderTLS) set(certPEM, keyPEM, caPEM []byte) error {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return errors.New("CA onleesbaar")
	}
	cert.Leaf = leaf
	t.mu.Lock()
	t.cert, t.pool, t.notAfter = &cert, pool, leaf.NotAfter
	t.mu.Unlock()
	return nil
}

// expiresAt is when the current certificate ends; zero without one.
func (t *senderTLS) expiresAt() time.Time {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.notAfter
}

// config is the TLS configuration for one connection: client certificate
// required and checked against the sender CA.
func (t *senderTLS) config() *tls.Config {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{*t.cert},
		ClientCAs:    t.pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}
}

// senderKey reads the key of the proxy for the sender protocol, or makes
// one. Without a state directory the key lives in memory only.
func senderKey(dir string) (*ecdsa.PrivateKey, []byte, error) {
	if dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, senderKeyFile)); err == nil {
			if blk, _ := pem.Decode(b); blk != nil {
				if k, err := x509.ParseECPrivateKey(blk.Bytes); err == nil {
					return k, b, nil
				}
			}
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, nil, err
	}
	b := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	if dir != "" {
		if err := writePrivate(filepath.Join(dir, senderKeyFile), b); err != nil {
			return nil, nil, err
		}
	}
	return k, b, nil
}

// loadSenderTLS takes the certificate kept in the state directory.
func loadSenderTLS(dir string, t *senderTLS, keyPEM []byte) {
	if dir == "" {
		return
	}
	cert, err1 := os.ReadFile(filepath.Join(dir, senderCertFile))
	ca, err2 := os.ReadFile(filepath.Join(dir, senderCAFile))
	if err1 == nil && err2 == nil {
		_ = t.set(cert, keyPEM, ca)
	}
}

// requestSenderCert asks the server to sign a server certificate.
func requestSenderCert(ctx context.Context, nc *nats.Conn, name string, key *ecdsa.PrivateKey) (monitor.ProxyCertReply, error) {
	tpl := &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}, DNSNames: []string{name, "localhost"}}
	if h, err := os.Hostname(); err == nil && h != "" && h != name {
		tpl.DNSNames = append(tpl.DNSNames, h)
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && len(tpl.IPAddresses) < 16 {
				tpl.IPAddresses = append(tpl.IPAddresses, n.IP)
			}
		}
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, tpl, key)
	if err != nil {
		return monitor.ProxyCertReply{}, err
	}
	data, _ := json.Marshal(monitor.ProxyCertRequest{CSR: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))})
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	msg, err := nc.RequestWithContext(c, monitor.SubjectProxySenderCert(name), data)
	if err != nil {
		return monitor.ProxyCertReply{}, err
	}
	var rep monitor.ProxyCertReply
	if err := json.Unmarshal(msg.Data, &rep); err != nil {
		return rep, err
	}
	if rep.Error != "" {
		return rep, errors.New(rep.Error)
	}
	return rep, nil
}

// maintainSenderTLS keeps a valid server certificate: it asks for one at
// the start and again a month before it ends.
func maintainSenderTLS(ctx context.Context, nc *nats.Conn, name, dir string, t *senderTLS, log *slog.Logger) {
	key, keyPEM, err := senderKey(dir)
	if err != nil {
		log.Warn("monproxy: geen sleutel voor sender-TLS", "err", err)
		return
	}
	loadSenderTLS(dir, t, keyPEM)
	for {
		wait := 12 * time.Hour
		if exp := t.expiresAt(); exp.IsZero() || time.Until(exp) < senderRenewBefore {
			rep, err := requestSenderCert(ctx, nc, name, key)
			if err == nil {
				err = t.set([]byte(rep.Cert), keyPEM, []byte(rep.CA))
			}
			if err == nil && dir != "" {
				err = errors.Join(writePrivate(filepath.Join(dir, senderCertFile), []byte(rep.Cert)),
					writePrivate(filepath.Join(dir, senderCAFile), []byte(rep.CA)))
			}
			if err != nil {
				log.Warn("monproxy: certificaat voor sender-TLS niet gekregen", "err", err)
				wait = 10 * time.Minute
			} else {
				log.Info("monproxy: certificaat voor sender-TLS vernieuwd", "until", t.expiresAt())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// prefixConn gives back a byte that was read to see what a connection
// speaks, then reads on.
type prefixConn struct {
	net.Conn
	first []byte
}

func (c *prefixConn) Read(p []byte) (int, error) {
	if len(c.first) > 0 {
		n := copy(p, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

// senderPeer is who sent over TLS: the serial and name of the client
// certificate. Empty for a plain connection.
type senderPeer struct {
	serial string
	host   string
}

// acceptSender reads the first byte of a connection: a TLS handshake is
// answered with TLS and a checked client certificate, anything else is
// read as plain sender protocol. A TLS connection while the proxy has no
// certificate yet is refused.
func acceptSender(c net.Conn, t *senderTLS) (net.Conn, senderPeer, error) {
	first := make([]byte, 1)
	if _, err := c.Read(first); err != nil {
		return nil, senderPeer{}, err
	}
	pc := &prefixConn{Conn: c, first: first}
	if first[0] != tlsHandshakeByte {
		return pc, senderPeer{}, nil
	}
	if !t.ready() {
		return nil, senderPeer{}, errors.New("TLS nog niet klaar")
	}
	tc := tls.Server(pc, t.config())
	if err := tc.Handshake(); err != nil {
		return nil, senderPeer{}, err
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil, senderPeer{}, errors.New("geen clientcertificaat")
	}
	return tc, senderPeer{serial: monitor.SerialString(certs[0].SerialNumber), host: certs[0].Subject.CommonName}, nil
}
