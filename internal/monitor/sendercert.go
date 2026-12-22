package monitor

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/sealing"
)

// TLS for the sender protocol (security review CF-07). The binary sender
// protocol has no login: anyone who can reach the port can send values for
// any host whose items allow the address. With TLS each host gets its own
// client certificate, issued by a CA that only the monitoring uses; the
// proxy requires it on a TLS connection, and the server only accepts values
// for the host the certificate names. zabbix_sender works unchanged with
// --tls-connect cert --tls-ca-file --tls-cert-file --tls-key-file.
//
// The proxy gets its own server certificate from the same CA: it sends a
// certificate request (its own key never leaves it) on
// SubjectProxySenderCert and keeps the answer in its state directory.

const (
	senderCACertSecret = "mon_sender_ca_cert"
	senderCAKeySecret  = "mon_sender_ca_key"

	// SenderCertValidity is how long a host certificate is valid.
	SenderCertValidity = 365 * 24 * time.Hour
	// ProxySenderCertValidity is how long the server certificate of a
	// proxy is valid; the proxy renews it well before.
	ProxySenderCertValidity = 90 * 24 * time.Hour
)

// SubjectProxySenderCert is where a proxy asks for its server certificate
// for the sender protocol.
func SubjectProxySenderCert(proxy string) string { return "cf.mon.proxy." + proxy + ".sendercert" }

// ProxyCertRequest is a certificate request of a proxy (PEM).
type ProxyCertRequest struct {
	CSR string `json:"csr"`
}

// ProxyCertReply is the signed certificate and the CA (PEM).
type ProxyCertReply struct {
	Cert  string `json:"cert,omitempty"`
	CA    string `json:"ca,omitempty"`
	Error string `json:"error,omitempty"`
}

// SenderCert is a certificate issued for a host, without its key.
type SenderCert struct {
	Serial    string     `json:"serial"`
	HostID    uuid.UUID  `json:"host_id"`
	IssuedAt  time.Time  `json:"issued_at"`
	NotAfter  time.Time  `json:"not_after"`
	IssuedBy  string     `json:"issued_by"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// SenderCertBundle is a new host certificate with its key and the CA, all
// PEM. The key is shown once and not kept.
type SenderCertBundle struct {
	Serial   string    `json:"serial"`
	NotAfter time.Time `json:"not_after"`
	Cert     string    `json:"cert"`
	Key      string    `json:"key"`
	CA       string    `json:"ca"`
}

// SenderTLS is the sender setting of a host.
type SenderTLS struct {
	TLSOnly bool         `json:"tls_only"`
	Certs   []SenderCert `json:"certs"`
}

type senderCA struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
}

// senderCA reads the CA of the sender protocol, or makes it the first time.
func (s *Service) senderCA(ctx context.Context) (*senderCA, error) {
	read := func() (*senderCA, error) {
		var certPEM, keyPEM []byte
		if err := s.pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1`, senderCACertSecret).Scan(&certPEM); err != nil {
			return nil, err
		}
		if err := s.pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1`, senderCAKeySecret).Scan(&keyPEM); err != nil {
			return nil, err
		}
		plain, err := sealer.Load().Open(string(keyPEM), sealing.ServerSecretAAD(senderCAKeySecret))
		if err != nil {
			return nil, fmt.Errorf("CA voor het sender-protocol: %w", err)
		}
		cb, _ := pem.Decode(certPEM)
		kb, _ := pem.Decode([]byte(plain))
		if cb == nil || kb == nil {
			return nil, errors.New("CA voor het sender-protocol onleesbaar")
		}
		cert, err := x509.ParseCertificate(cb.Bytes)
		if err != nil {
			return nil, err
		}
		key, err := x509.ParseECPrivateKey(kb.Bytes)
		if err != nil {
			return nil, err
		}
		return &senderCA{cert: cert, key: key, certPEM: certPEM}, nil
	}
	ca, err := read()
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return ca, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber:          newSerial(),
		Subject:               pkix.Name{CommonName: "ClusterForge monitoring sender CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	// Two servers may start at once: the first insert wins, both read it.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO server_secrets (name, value) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING`,
			senderCACertSecret, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO server_secrets (name, value) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING`,
			senderCAKeySecret, []byte(sealValue(string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})), sealing.ServerSecretAAD(senderCAKeySecret))))
		return err
	})
	if err != nil {
		return nil, err
	}
	return read()
}

func newSerial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	return n.Add(n, big.NewInt(1))
}

// SerialString is how a serial is written in the database and the batch.
func SerialString(n *big.Int) string { return strings.ToLower(n.Text(16)) }

// IssueSenderCert makes a client certificate for a host. The key is in the
// answer only.
func (s *Service) IssueSenderCert(ctx context.Context, actor events.Actor, hostID uuid.UUID) (SenderCertBundle, error) {
	var name string
	if err := s.pool.QueryRow(ctx, `SELECT name FROM mon_hosts WHERE id = $1`, hostID).Scan(&name); err != nil {
		return SenderCertBundle{}, dbErr(err)
	}
	ca, err := s.senderCA(ctx)
	if err != nil {
		return SenderCertBundle{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return SenderCertBundle{}, err
	}
	serial := newSerial()
	now := time.Now()
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name, OrganizationalUnit: []string{"clusterforge-sender"}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(SenderCertValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		return SenderCertBundle{}, err
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return SenderCertBundle{}, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_sender_certs (serial, host_id, not_after, issued_by) VALUES ($1, $2, $3, $4)`,
		SerialString(serial), hostID, tpl.NotAfter, actor.ID); err != nil {
		return SenderCertBundle{}, err
	}
	s.auditName(ctx, actor, "mon_host", name, EventSenderCertIssued, map[string]any{"serial": SerialString(serial)})
	return SenderCertBundle{
		Serial:   SerialString(serial),
		NotAfter: tpl.NotAfter,
		Cert:     string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		Key:      string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})),
		CA:       string(ca.certPEM),
	}, nil
}

// GetSenderTLS gives the sender setting and the certificates of a host.
func (s *Service) GetSenderTLS(ctx context.Context, hostID uuid.UUID) (SenderTLS, error) {
	var out SenderTLS
	if err := s.pool.QueryRow(ctx, `SELECT sender_tls_only FROM mon_hosts WHERE id = $1`, hostID).Scan(&out.TLSOnly); err != nil {
		return out, dbErr(err)
	}
	rows, err := s.pool.Query(ctx, `SELECT serial, host_id, issued_at, not_after, issued_by, revoked_at FROM mon_sender_certs
		WHERE host_id = $1 ORDER BY issued_at DESC`, hostID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Certs = []SenderCert{}
	for rows.Next() {
		var c SenderCert
		if err := rows.Scan(&c.Serial, &c.HostID, &c.IssuedAt, &c.NotAfter, &c.IssuedBy, &c.RevokedAt); err != nil {
			return out, err
		}
		out.Certs = append(out.Certs, c)
	}
	return out, rows.Err()
}

// SaveSenderTLSOnly sets whether a host only takes values over TLS with its
// own certificate.
func (s *Service) SaveSenderTLSOnly(ctx context.Context, actor events.Actor, hostID uuid.UUID, only bool) (SenderTLS, error) {
	var name string
	if err := s.pool.QueryRow(ctx, `UPDATE mon_hosts SET sender_tls_only = $2 WHERE id = $1 RETURNING name`, hostID, only).Scan(&name); err != nil {
		return SenderTLS{}, dbErr(err)
	}
	s.auditName(ctx, actor, "mon_host", name, EventSenderTLSSaved, map[string]any{"tls_only": only})
	return s.GetSenderTLS(ctx, hostID)
}

// RevokeSenderCert revokes a host certificate; values signed with it are
// refused from then on.
func (s *Service) RevokeSenderCert(ctx context.Context, actor events.Actor, hostID uuid.UUID, serial string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE mon_sender_certs SET revoked_at = now() WHERE serial = $1 AND host_id = $2 AND revoked_at IS NULL`,
		strings.ToLower(serial), hostID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.auditName(ctx, actor, "mon_host", hostID.String(), EventSenderCertRevoked, map[string]any{"serial": serial})
	return nil
}

// senderCertHost gives the host of a valid, not revoked certificate.
func (s *Service) senderCertHost(ctx context.Context, serial string) (uuid.UUID, bool) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT host_id FROM mon_sender_certs WHERE serial = $1 AND revoked_at IS NULL AND not_after > now()`,
		strings.ToLower(serial)).Scan(&id)
	return id, err == nil
}

// SignProxySenderCert signs the server certificate of a proxy for the
// sender protocol. The proxy is known by its own key; of the names and
// addresses in the request only those the server knows for that proxy are
// kept (see proxyCertNames).
func (s *Service) SignProxySenderCert(ctx context.Context, proxy string, csrPEM string) ProxyCertReply {
	b, _ := pem.Decode([]byte(csrPEM))
	if b == nil || b.Type != "CERTIFICATE REQUEST" {
		return ProxyCertReply{Error: "geen certificaataanvraag"}
	}
	csr, err := x509.ParseCertificateRequest(b.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		return ProxyCertReply{Error: "certificaataanvraag ongeldig"}
	}
	if len(csr.DNSNames) > 20 || len(csr.IPAddresses) > 20 {
		return ProxyCertReply{Error: "te veel namen in de aanvraag"}
	}
	ca, err := s.senderCA(ctx)
	if err != nil {
		return ProxyCertReply{Error: "CA niet beschikbaar"}
	}
	dnsNames, ips := s.proxyCertNames(ctx, proxy, csr.DNSNames, csr.IPAddresses)
	now := time.Now()
	tpl := &x509.Certificate{
		SerialNumber: newSerial(),
		Subject:      pkix.Name{CommonName: proxy, OrganizationalUnit: []string{"clusterforge-monproxy"}},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(ProxySenderCertValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, csr.PublicKey, ca.key)
	if err != nil {
		return ProxyCertReply{Error: "ondertekenen mislukt"}
	}
	return ProxyCertReply{Cert: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), CA: string(ca.certPEM)}
}

// listenProxyCerts answers the certificate requests of the proxies.
func (s *Service) listenProxyCerts(ctx context.Context, nc *nats.Conn) (*nats.Subscription, error) {
	return nc.QueueSubscribe(SubjectProxySenderCert("*"), serverQueue, func(m *nats.Msg) {
		res := ProxyCertReply{Error: "ongeldige aanvraag"}
		var req ProxyCertRequest
		if name := proxyFromSubject(m.Subject); name != "" && json.Unmarshal(m.Data, &req) == nil {
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			res = s.SignProxySenderCert(c, name, req.CSR)
			cancel()
		}
		data, _ := json.Marshal(res)
		_ = m.Respond(data)
	})
}

// proxyCertNames keeps the names and addresses of a certificate request
// that the server knows for this proxy: its own name, localhost, the host
// name it reports and the name of the ClusterForge node it runs on; as
// addresses loopback, the node's address, the address the proxy reports,
// and addresses inside the networks the proxy reports it sits in. The
// rest is dropped, so a proxy cannot get a certificate for another server.
func (s *Service) proxyCertNames(ctx context.Context, proxy string, dnsNames []string, ips []net.IP) ([]string, []net.IP) {
	names := map[string]bool{strings.ToLower(proxy): true, "localhost": true}
	var known []netip.Addr
	var nets []netip.Prefix
	var hostname, address string
	var networks []string
	var nodeName *string
	var nodeIP *netip.Addr
	err := s.pool.QueryRow(ctx, `SELECT p.hostname, p.address, p.networks, n.hostname, n.primary_ip
		FROM mon_proxies p LEFT JOIN nodes n ON lower(n.hostname) IN (lower(p.name), lower(nullif(p.hostname, '')))
		WHERE p.name = $1 LIMIT 1`, proxy).Scan(&hostname, &address, &networks, &nodeName, &nodeIP)
	if err == nil {
		if hostname != "" {
			names[strings.ToLower(hostname)] = true
		}
		if nodeName != nil {
			names[strings.ToLower(*nodeName)] = true
		}
		if nodeIP != nil {
			known = append(known, nodeIP.Unmap())
		}
		if a := addressHost(address); a != "" {
			if ip, err := netip.ParseAddr(a); err == nil {
				known = append(known, ip.Unmap())
			} else {
				names[strings.ToLower(a)] = true
			}
		}
		for _, n := range networks {
			if pfx, err := netip.ParsePrefix(n); err == nil {
				nets = append(nets, pfx.Masked())
			}
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		s.log.Warn("monitor: proxy certificate names", "proxy", proxy, "err", err)
	}
	var outNames []string
	for _, n := range dnsNames {
		if names[strings.ToLower(n)] && !slices.Contains(outNames, n) {
			outNames = append(outNames, n)
		}
	}
	var outIPs []net.IP
	for _, raw := range ips {
		ip, ok := netip.AddrFromSlice(raw)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		keep := ip.IsLoopback() || slices.Contains(known, ip)
		for _, n := range nets {
			if n.Contains(ip) {
				keep = true
			}
		}
		if keep {
			outIPs = append(outIPs, raw)
		}
	}
	return outNames, outIPs
}

// addressHost takes the host out of an address such as host, host:port or
// a URL.
func addressHost(a string) string {
	a = strings.TrimSpace(a)
	if a == "" {
		return ""
	}
	if u, err := url.Parse(a); err == nil && u.Host != "" {
		return u.Hostname()
	}
	if h, _, err := net.SplitHostPort(a); err == nil {
		return h
	}
	return strings.Trim(a, "[]")
}
