package zoneopt

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DNS record types as numbers in DNS-over-HTTPS JSON answers.
const (
	TypeA     = 1
	TypeCNAME = 5
	TypeMX    = 15
	TypeTXT   = 16
	TypeDS    = 43
	TypeCAA   = 257
)

var typeNames = map[int]string{TypeA: "A", TypeCNAME: "CNAME", TypeMX: "MX", TypeTXT: "TXT", TypeDS: "DS", TypeCAA: "CAA"}

// DefaultDoH are public resolvers with a JSON API. The first is independent
// of Cloudflare, so a check never relies only on the provider it checks.
var DefaultDoH = []string{"https://dns.google/resolve", "https://cloudflare-dns.com/dns-query"}

// MinCertLife is how long an origin certificate must still be valid before
// strict mode is proposed.
const MinCertLife = 7 * 24 * time.Hour

// Net does the public checks: DNS over HTTPS, TLS handshakes and HTTPS
// requests to the public address of a name, and the certificate check on the
// origin. Tests replace the resolvers, Dial and Roots.
type Net struct {
	HTTP *http.Client
	DoH  []string
	// Dial connects to an address; nil uses a plain dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Roots verifies certificates; nil uses the system roots.
	Roots *x509.CertPool
	Now   func() time.Time
}

// NewNet returns a Net with the public resolvers.
func NewNet() *Net {
	return &Net{HTTP: &http.Client{Timeout: 15 * time.Second}, DoH: DefaultDoH, Now: time.Now}
}

func (n *Net) now() time.Time {
	if n.Now == nil {
		return time.Now()
	}
	return n.Now()
}

func (n *Net) dial(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if n.Dial != nil {
		return n.Dial(ctx, "tcp", addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// DNSResult is the answer of a public resolver.
type DNSResult struct {
	// AD: the resolver validated the answer with DNSSEC.
	AD      bool
	Answers []string
}

// Lookup asks the public resolvers in turn for name and type; the first
// that answers wins. NXDOMAIN is an empty answer, not an error.
func (n *Net) Lookup(ctx context.Context, name string, typ int) (DNSResult, error) {
	var errs []error
	for _, base := range n.DoH {
		r, err := n.lookupOne(ctx, base, name, typ)
		if err == nil {
			return r, nil
		}
		errs = append(errs, err)
	}
	return DNSResult{}, errors.Join(errs...)
}

func (n *Net) lookupOne(ctx context.Context, base, name string, typ int) (DNSResult, error) {
	q := url.Values{"name": {name}, "type": {typeNames[typ]}, "do": {"1"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?"+q.Encode(), nil)
	if err != nil {
		return DNSResult{}, err
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := n.HTTP.Do(req)
	if err != nil {
		return DNSResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return DNSResult{}, fmt.Errorf("%s: HTTP %d", base, resp.StatusCode)
	}
	var out struct {
		Status int  `json:"Status"`
		AD     bool `json:"AD"`
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return DNSResult{}, fmt.Errorf("%s: %w", base, err)
	}
	// 0 = NOERROR, 3 = NXDOMAIN; anything else (SERVFAIL after a broken
	// DNSSEC chain, for one) is a failure of this resolver.
	if out.Status != 0 && out.Status != 3 {
		return DNSResult{}, fmt.Errorf("%s: DNS rcode %d", base, out.Status)
	}
	r := DNSResult{AD: out.AD}
	for _, a := range out.Answer {
		if a.Type == typ {
			r.Answers = append(r.Answers, a.Data)
		}
	}
	return r, nil
}

// TXTValue joins the quoted strings of a TXT answer.
func TXTValue(data string) string {
	data = strings.TrimSpace(data)
	if !strings.HasPrefix(data, `"`) {
		return data
	}
	var b strings.Builder
	for _, part := range strings.Split(data, `" "`) {
		b.WriteString(strings.Trim(part, `"`))
	}
	return b.String()
}

// CAA is one CAA record.
type CAA struct {
	Flags int    `json:"flags"`
	Tag   string `json:"tag"`
	Value string `json:"value"`
}

func (c CAA) String() string { return fmt.Sprintf("%d %s %q", c.Flags, c.Tag, c.Value) }

// ParseCAA reads a CAA answer in presentation form (0 issue "ca.example")
// or in the generic form of RFC 3597 (\# 19 00 05 69 73 73 75 65 ...).
func ParseCAA(data string) (CAA, error) {
	data = strings.TrimSpace(data)
	if strings.HasPrefix(data, `\#`) {
		f := strings.Fields(data)
		if len(f) < 3 {
			return CAA{}, fmt.Errorf("CAA %q: too short", data)
		}
		raw, err := hex.DecodeString(strings.Join(f[2:], ""))
		if err != nil || len(raw) < 2 || len(raw) < 2+int(raw[1]) {
			return CAA{}, fmt.Errorf("CAA %q: not readable", data)
		}
		tl := int(raw[1])
		return CAA{Flags: int(raw[0]), Tag: strings.ToLower(string(raw[2 : 2+tl])), Value: string(raw[2+tl:])}, nil
	}
	f := strings.SplitN(data, " ", 3)
	if len(f) != 3 {
		return CAA{}, fmt.Errorf("CAA %q: not readable", data)
	}
	flags, err := strconv.Atoi(f[0])
	if err != nil {
		return CAA{}, fmt.Errorf("CAA %q: %w", data, err)
	}
	return CAA{Flags: flags, Tag: strings.ToLower(f[1]), Value: strings.Trim(f[2], `"`)}, nil
}

// PublicAddr is the public IPv4 address of name, as the world sees it. A
// resolver inside the network may answer with an internal address (split
// DNS); the public checks must reach the provider's edge instead.
func (n *Net) PublicAddr(ctx context.Context, name string) (string, error) {
	r, err := n.Lookup(ctx, name, TypeA)
	if err != nil {
		return "", err
	}
	for _, a := range r.Answers {
		if ip := net.ParseIP(a); ip != nil {
			return ip.String(), nil
		}
	}
	return "", fmt.Errorf("%s has no public A record", name)
}

// Handshake makes a TLS handshake with name on its public address, with
// exactly this TLS version.
func (n *Net) Handshake(ctx context.Context, name string, version uint16) error {
	ip, err := n.PublicAddr(ctx, name)
	if err != nil {
		return err
	}
	c, err := n.dial(ctx, net.JoinHostPort(ip, "443"))
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(n.now().Add(10 * time.Second))
	// Old versions are allowed here on purpose: the check proves that the
	// edge refuses them.
	tc := tls.Client(c, &tls.Config{ServerName: name, MinVersion: version, MaxVersion: version, RootCAs: n.Roots}) //nolint:gosec // probing for old versions is the point
	return tc.HandshakeContext(ctx)
}

// Status requests https://name/ on its public address without following
// redirects and returns the status code.
func (n *Net) Status(ctx context.Context, name string) (int, error) {
	ip, err := n.PublicAddr(ctx, name)
	if err != nil {
		return 0, err
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return n.dial(ctx, net.JoinHostPort(ip, "443"))
		},
		TLSClientConfig:   &tls.Config{ServerName: name, RootCAs: n.Roots, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+name+"/", nil)
	if err != nil {
		return 0, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// OriginCert checks the certificate the origin serves for name: a chain to a
// trusted root, valid for name and for at least MinCertLife. This is what
// the provider's strict mode will demand.
func (n *Net) OriginCert(ctx context.Context, o Origin, name string) error {
	c, err := n.dial(ctx, net.JoinHostPort(o.Addr, "443"))
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(n.now().Add(10 * time.Second))
	tc := tls.Client(c, &tls.Config{ServerName: name, RootCAs: n.Roots, MinVersion: tls.VersionTLS12,
		Time: n.now})
	if err := tc.HandshakeContext(ctx); err != nil {
		var ve *tls.CertificateVerificationError
		if errors.As(err, &ve) && len(ve.UnverifiedCertificates) > 0 {
			return fmt.Errorf("certificaat niet geldig: %v", ve.Err)
		}
		return err
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return errors.New("geen certificaat")
	}
	if left := certs[0].NotAfter.Sub(n.now()); left < MinCertLife {
		return fmt.Errorf("certificaat verloopt op %s", certs[0].NotAfter.UTC().Format("2006-01-02"))
	}
	return nil
}
