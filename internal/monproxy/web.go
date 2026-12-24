package monproxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Web checks (step 9 of the monitoring plan): reachability of a site the
// way a visitor sees it, and the certificate it presents.
//
//	http.status[<url>]          HTTP status code (redirects followed)
//	http.time[<url>]            seconds until the answer
//	http.find[<url>,<regexp>]   1 when the body (first MB) matches
//	tls.cert.days[<host>,<port>,<sni>]  whole days until the certificate
//	                            expires; negative when expired. An https
//	                            address as <host> gives host and port

const maxBody = 1 << 20

func webURL(raw, address string) (string, error) {
	if raw == "" {
		if address == "" {
			return "", errors.New("geef een URL: http.status[https://voorbeeld.be/]")
		}
		raw = "https://" + address + "/"
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errURL
	}
	return u.String(), nil
}

func webGet(ctx context.Context, raw string, to time.Duration) (*http.Response, []byte, time.Duration, error) {
	c := &http.Client{Timeout: to, CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("te veel omleidingen")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, nil, 0, shortNetErr(err)
	}
	req.Header.Set("User-Agent", "ClusterForge-monitor")
	start := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, 0, shortNetErr(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return resp, body, time.Since(start), nil
}

// errURL is the error of an address that cannot be asked. Like shortNetErr
// it never holds the address: a secret macro can be part of it.
var errURL = errors.New("ongeldige URL")

// shortNetErr keeps the last part of a long Go network error, without the
// address.
func shortNetErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i > 0 && len(s) > 120 {
		s = s[i+2:]
	}
	return errors.New(s)
}

func webCheck(ctx context.Context, name string, param func(int) string, address string, to time.Duration) (string, error) {
	switch name {
	case "http.status", "http.time", "http.find":
		u, err := webURL(param(0), address)
		if err != nil {
			return "", err
		}
		var re *regexp.Regexp
		if name == "http.find" {
			if re, err = regexp.Compile(param(1)); err != nil || param(1) == "" {
				return "", errors.New("geef een geldige reguliere expressie: http.find[url,tekst]")
			}
		}
		resp, body, took, err := webGet(ctx, u, to)
		if err != nil {
			return "", err
		}
		switch name {
		case "http.status":
			return strconv.Itoa(resp.StatusCode), nil
		case "http.time":
			return strconv.FormatFloat(took.Seconds(), 'f', 6, 64), nil
		}
		return boolValue(re.Match(body)), nil
	case "tls.cert.days":
		host := orDefault(param(0), address)
		defPort := "443"
		if strings.Contains(host, "://") {
			u, err := url.Parse(host)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" {
				return "", errURL
			}
			host, defPort = u.Hostname(), orDefault(u.Port(), "443")
		}
		port, err := portParam(param(1), defPort)
		if err != nil {
			return "", err
		}
		sni := orDefault(param(2), host)
		d := net.Dialer{Timeout: to}
		leaf, err := peerCertificate(ctx, &d, net.JoinHostPort(host, port), sni)
		if err != nil {
			return "", err
		}
		left := time.Until(leaf.NotAfter)
		days := int(left.Hours() / 24)
		if left < 0 && days == 0 {
			days = -1
		}
		return strconv.Itoa(days), nil
	}
	return "", errUnsupported
}

// peerCertificate returns the certificate a TLS server presents. Verification
// stays on; a certificate that fails it (expired, self-signed, wrong name) is
// still returned, because the expiry date is exactly what the check reports.
func peerCertificate(ctx context.Context, d *net.Dialer, addr, sni string) (*x509.Certificate, error) {
	td := tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: sni, MinVersion: tls.VersionTLS12}}
	conn, err := td.DialContext(ctx, "tcp", addr)
	if err != nil {
		var verr *tls.CertificateVerificationError
		if errors.As(err, &verr) && len(verr.UnverifiedCertificates) > 0 {
			return verr.UnverifiedCertificates[0], nil
		}
		return nil, shortNetErr(err)
	}
	defer func() { _ = conn.Close() }()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil, errors.New("geen certificaat")
	}
	return certs[0], nil
}
