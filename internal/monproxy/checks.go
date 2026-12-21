package monproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// check runs one check and counts it.
func (p *Proxy) check(ctx context.Context, req monitor.CheckRequest) monitor.CheckResult {
	start := time.Now()
	c, cancel := context.WithTimeout(ctx, timeout(req)+time.Second)
	defer cancel()
	seen := &hostKeySeen{}
	v, err := runCheck(context.WithValue(c, hostKeySeenKey{}, seen), req)
	res := monitor.CheckResult{Proxy: p.opt.Name, TookMS: float64(time.Since(start).Microseconds()) / 1000, HostKey: seen.fp}
	p.checks.Add(1)
	if err != nil {
		p.fails.Add(1)
		res.Error = err.Error()
		return res
	}
	res.Value = v
	return res
}

// errUnsupported is the answer to a key this proxy does not know (yet).
var errUnsupported = errors.New("item-sleutel niet ondersteund door de proxy")

// runCheck reads the simple checks that Zabbix runs without an agent:
// net.tcp.port, net.tcp.service(.perf) and icmpping(loss|sec), plus
// agent.ping and agent.version for the proxy itself.
func runCheck(ctx context.Context, req monitor.CheckRequest) (string, error) {
	name, params := monitor.ParseKey(req.Key)
	param := func(i int) string {
		if i < len(params) {
			return params[i]
		}
		return ""
	}
	to := timeout(req)
	// IPMI items have any key; the sensor says what to read.
	if _, ok := req.Params["ipmi"]; ok {
		return ipmiCheck(ctx, name, req, to)
	}
	// SNMP items have any key; the OID says what to read.
	if oid, ok := req.Params["snmp_oid"].(string); ok && oid != "" {
		return snmpCheck(ctx, req, to)
	}
	switch name {
	case "agent.ping":
		return "1", nil
	case "net.tcp.port":
		host := orDefault(param(0), req.Address)
		port, err := portParam(param(1), "")
		if err != nil {
			return "", err
		}
		if tcpUp(ctx, host, port, to) {
			return "1", nil
		}
		return "0", nil
	case "net.tcp.service", "net.tcp.service.perf":
		svc := strings.ToLower(param(0))
		host := orDefault(param(1), req.Address)
		port, err := portParam(param(2), defaultPort(svc))
		if err != nil {
			return "", err
		}
		start := time.Now()
		ok, err := service(ctx, svc, host, port, to)
		if err != nil {
			return "", err
		}
		if name == "net.tcp.service" {
			return boolValue(ok), nil
		}
		if !ok {
			return "0", nil
		}
		return strconv.FormatFloat(time.Since(start).Seconds(), 'f', 6, 64), nil
	case "net.sweep":
		return sweep(ctx, param(0))
	case monitor.SubnetKeyName:
		return discover(ctx, param(0), req.Params)
	case "icmpping", "icmppingloss", "icmppingsec":
		host := orDefault(param(0), req.Address)
		count := intParam(param(1), 3, 1, 20)
		res, err := ping(ctx, host, count, to)
		if err != nil {
			return "", err
		}
		switch name {
		case "icmpping":
			return boolValue(res.received > 0), nil
		case "icmppingloss":
			return strconv.FormatFloat(100*float64(count-res.received)/float64(count), 'f', 2, 64), nil
		default:
			if res.received == 0 {
				return "0", nil
			}
			return strconv.FormatFloat(res.avg.Seconds(), 'f', 6, 64), nil
		}
	case "http.status", "http.time", "http.find", "tls.cert.days":
		return webCheck(ctx, name, param, req.Address, to)
	case "net.dns", "net.dns.record", "net.dns.perf":
		return dnsCheck(ctx, name, param, req.Address, to)
	case "net.udp.service", "net.udp.service.perf":
		return udpService(ctx, name, param, req.Address, to)
	case "jmx", "jmx.discovery", "jmx.get":
		return jmxCheck(ctx, name, param, req, to)
	case "db.odbc.select", "db.odbc.get", "db.odbc.discovery":
		return dbQuery(ctx, name, param, req, to)
	case "ssh.run":
		return sshRun(ctx, param, req, to)
	case "telnet.run":
		return telnetRun(ctx, param, req, to)
	case monitor.ScenarioKeyName:
		return runScenario(ctx, req.Params, req.Address, to)
	}
	if strings.HasPrefix(name, "vmware.") {
		return vmwareCheck(ctx, name, param, req.Params, to)
	}
	if u, ok := req.Params["url"].(string); ok && u != "" {
		return httpAgent(ctx, req.Params, req.Address, to)
	}
	return "", fmt.Errorf("%w: %s", errUnsupported, name)
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func boolValue(ok bool) string {
	if ok {
		return "1"
	}
	return "0"
}

func intParam(v string, def, lo, hi int) int {
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return def
	}
	return n
}

func portParam(v, def string) (string, error) {
	v = orDefault(v, def)
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("ongeldige poort %q", v)
	}
	return v, nil
}

func defaultPort(svc string) string {
	switch svc {
	case "ssh":
		return "22"
	case "smtp":
		return "25"
	case "http":
		return "80"
	case "https":
		return "443"
	case "ldap":
		return "389"
	case "ftp":
		return "21"
	case "imap":
		return "143"
	case "pop":
		return "110"
	}
	return ""
}

func tcpUp(ctx context.Context, host, port string, to time.Duration) bool {
	if host == "" {
		return false
	}
	d := net.Dialer{Timeout: to}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// service checks that a service answers as it should, like Zabbix's
// net.tcp.service: a banner for ssh/smtp/ftp/imap/pop, an HTTP answer for
// http and https, a connection for tcp and ldap.
func service(ctx context.Context, svc, host, port string, to time.Duration) (bool, error) {
	if host == "" {
		return false, errors.New("geen adres")
	}
	switch svc {
	case "tcp", "ldap", "ssh", "smtp", "ftp", "imap", "pop", "http", "https":
	default:
		return false, fmt.Errorf("%w: dienst %q", errUnsupported, svc)
	}
	d := net.Dialer{Timeout: to}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return false, nil
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(to))
	switch svc {
	case "tcp", "ldap":
		return true, nil
	case "https":
		// Certificates are verified as usual. A server whose certificate
		// fails verification still answered TLS, which is what this
		// reachability check asks; tls.cert.days reports the certificate.
		tc := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err := tc.HandshakeContext(ctx); err != nil {
			var verr *tls.CertificateVerificationError
			return errors.As(err, &verr), nil
		}
		return httpAnswers(tc, host), nil
	case "http":
		return httpAnswers(conn, host), nil
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return false, nil
	}
	want := map[string]string{"ssh": "SSH-", "smtp": "220", "ftp": "220", "imap": "* OK", "pop": "+OK"}[svc]
	return strings.HasPrefix(line, want), nil
}

func httpAnswers(conn net.Conn, host string) bool {
	if _, err := fmt.Fprintf(conn, "HEAD / HTTP/1.0\r\nHost: %s\r\nUser-Agent: cf-monproxy\r\n\r\n", host); err != nil {
		return false
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	return err == nil && strings.HasPrefix(line, "HTTP/")
}
