package certs

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

// Probe-uitkomsten.
const (
	ProbeOK       = "ok"
	ProbeExpired  = "expired"
	ProbeUrgent   = "urgent"
	ProbeSoon     = "soon"
	ProbeWrong    = "wrong_name"
	ProbeUntrust  = "untrusted"
	ProbeNoAnswer = "error"
)

// ProbeResult is wat NPM echt toont voor één domeinnaam.
type ProbeResult struct {
	Name     string
	Status   string
	Subject  string
	Issuer   string
	NotAfter *time.Time
	Days     int
	// Error zegt wat er misging (geen verbinding, verkeerde naam,
	// niet vertrouwd); leeg als het in orde is.
	Error string
}

// probePort is de poort van NPM; tests zetten hem anders.
var probePort = "443"

// maxProbes is hoeveel namen één controle hoogstens bekijkt.
const maxProbes = 200

// Probe maakt voor elke naam een TLS-verbinding met addr:443, met die naam
// als SNI, en leest het certificaat dat terugkomt. Zo zie je wat een
// bezoeker echt krijgt, ook als NPM een ander of verlopen certificaat
// toont dan je denkt. Het stuurt geen HTTP-verzoek.
func Probe(ctx context.Context, addr string, names []string, now time.Time, roots *x509.CertPool) []ProbeResult {
	if len(names) > maxProbes {
		names = names[:maxProbes]
	}
	out := make([]ProbeResult, len(names))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = probeOne(ctx, addr, name, now, roots)
		}()
	}
	wg.Wait()
	return out
}

func probeOne(ctx context.Context, addr, name string, now time.Time, roots *x509.CertPool) ProbeResult {
	r := ProbeResult{Name: name, Status: ProbeNoAnswer}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{ServerName: name, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}} //nolint:gosec // we lezen het certificaat en controleren het zelf hieronder
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(addr, probePort))
	if err != nil {
		r.Error = shortErr(err)
		return r
	}
	defer func() { _ = conn.Close() }()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		r.Error = "geen certificaat ontvangen"
		return r
	}
	leaf := certs[0]
	na := leaf.NotAfter
	r.NotAfter, r.Subject, r.Issuer = &na, leaf.Subject.CommonName, leaf.Issuer.CommonName
	left := na.Sub(now)
	r.Days = int(left / (24 * time.Hour))
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	switch {
	case left <= 0:
		r.Status, r.Error = ProbeExpired, "verlopen"
		if r.Days == 0 {
			r.Days = -1
		}
	case leaf.VerifyHostname(name) != nil:
		r.Status, r.Error = ProbeWrong, "het certificaat is voor "+strings.Join(namesOf(leaf), ", ")+", niet voor "+name
	default:
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots, Intermediates: inter, CurrentTime: now}); err != nil {
			r.Status, r.Error = ProbeUntrust, "niet vertrouwd: "+shortErr(err)
			break
		}
		switch {
		case left < Urgent:
			r.Status = ProbeUrgent
		case left < Soon:
			r.Status = ProbeSoon
		default:
			r.Status = ProbeOK
		}
	}
	return r
}

func namesOf(c *x509.Certificate) []string {
	if len(c.DNSNames) > 0 {
		if len(c.DNSNames) > 3 {
			return append(c.DNSNames[:3:3], "…")
		}
		return c.DNSNames
	}
	return []string{c.Subject.CommonName}
}

func shortErr(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "geen antwoord binnen 6 seconden"
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 && len(msg) > 120 {
		msg = msg[i+2:]
	}
	return msg
}
