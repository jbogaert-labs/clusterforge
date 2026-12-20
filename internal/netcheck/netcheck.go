// Package netcheck holds the network checks that both the monitoring proxy
// and the agent run (monitoring plan step 18), with the Zabbix keys:
//
//	net.dns[<server>,name,<type>,<timeout>,<count>,<protocol>]   1 or 0
//	net.dns.record[<server>,name,<type>,...]   the records, one per line
//	net.dns.perf[<server>,name,<type>,...]     seconds, 0 when it fails
//	net.udp.service[ntp,<ip>,<port>]           1 or 0; .perf in seconds
package netcheck

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrUnsupported is the answer to a service this package does not check.
var ErrUnsupported = errors.New("item-sleutel niet ondersteund")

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

func portParam(v, def string) (string, error) {
	v = orDefault(v, def)
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("ongeldige poort %q", v)
	}
	return v, nil
}

// shortNetErr keeps the last part of a long Go network error.
func shortNetErr(err error) error {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i > 0 && len(s) > 120 {
		s = s[i+2:]
	}
	return errors.New(s)
}

func DNS(ctx context.Context, name string, param func(int) string, to time.Duration) (string, error) {
	server := param(0)
	qname := param(1)
	if qname == "" {
		return "", errors.New("geef een naam: net.dns[,voorbeeld.be]")
	}
	typ := strings.ToUpper(orDefault(param(2), "SOA"))
	if t, err := strconv.Atoi(param(3)); err == nil && t > 0 && t <= 30 {
		to = time.Duration(t) * time.Second
	}
	proto := orDefault(param(5), "udp")
	if proto != "udp" && proto != "tcp" {
		return "", fmt.Errorf("ongeldig protocol %q: udp of tcp", proto)
	}
	r := net.DefaultResolver
	if server != "" {
		if net.ParseIP(server) == nil {
			return "", fmt.Errorf("ongeldige DNS-server %q: geef een IP-adres", server)
		}
		target := net.JoinHostPort(server, "53")
		r = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: to}
			return d.DialContext(ctx, proto, target)
		}}
	}
	c, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	start := time.Now()
	recs, err := lookup(c, r, qname, typ)
	took := time.Since(start)
	switch name {
	case "net.dns":
		return boolValue(err == nil && len(recs) > 0), nil
	case "net.dns.perf":
		if err != nil || len(recs) == 0 {
			return "0", nil
		}
		return strconv.FormatFloat(took.Seconds(), 'f', 6, 64), nil
	}
	if err != nil {
		return "", err
	}
	return strings.Join(recs, "\n"), nil
}

// lookup asks one record type; SOA is answered with the NS records, which
// the Go resolver can ask and which a zone always has.
func lookup(ctx context.Context, r *net.Resolver, name, typ string) ([]string, error) {
	var out []string
	switch typ {
	case "A", "AAAA", "ANY":
		ips, err := r.LookupIP(ctx, "ip", name)
		if err != nil {
			return nil, dnsErr(err)
		}
		for _, ip := range ips {
			switch {
			case typ == "A" && ip.To4() != nil:
				out = append(out, name+" A "+ip.String())
			case typ == "AAAA" && ip.To4() == nil:
				out = append(out, name+" AAAA "+ip.String())
			case typ == "ANY":
				out = append(out, name+" IP "+ip.String())
			}
		}
	case "MX":
		mx, err := r.LookupMX(ctx, name)
		if err != nil {
			return nil, dnsErr(err)
		}
		for _, m := range mx {
			out = append(out, fmt.Sprintf("%s MX %d %s", name, m.Pref, m.Host))
		}
	case "NS", "SOA":
		ns, err := r.LookupNS(ctx, name)
		if err != nil {
			return nil, dnsErr(err)
		}
		for _, n := range ns {
			out = append(out, name+" NS "+n.Host)
		}
	case "TXT":
		txt, err := r.LookupTXT(ctx, name)
		if err != nil {
			return nil, dnsErr(err)
		}
		for _, t := range txt {
			out = append(out, name+" TXT \""+t+"\"")
		}
	case "CNAME":
		c, err := r.LookupCNAME(ctx, name)
		if err != nil {
			return nil, dnsErr(err)
		}
		out = append(out, name+" CNAME "+c)
	case "PTR":
		names, err := r.LookupAddr(ctx, name)
		if err != nil {
			return nil, dnsErr(err)
		}
		for _, n := range names {
			out = append(out, name+" PTR "+n)
		}
	case "SRV":
		_, srv, err := r.LookupSRV(ctx, "", "", name)
		if err != nil {
			return nil, dnsErr(err)
		}
		for _, s := range srv {
			out = append(out, fmt.Sprintf("%s SRV %d %d %d %s", name, s.Priority, s.Weight, s.Port, s.Target))
		}
	default:
		return nil, fmt.Errorf("recordtype %s niet ondersteund", typ)
	}
	sort.Strings(out)
	return out, nil
}

func dnsErr(err error) error {
	var de *net.DNSError
	if errors.As(err, &de) {
		if de.IsNotFound {
			return errors.New("naam niet gevonden")
		}
		if de.IsTimeout {
			return errors.New("DNS-server antwoordt niet")
		}
	}
	return shortNetErr(err)
}

func UDPService(ctx context.Context, name string, param func(int) string, address string, to time.Duration) (string, error) {
	if svc := strings.ToLower(param(0)); svc != "ntp" {
		return "", fmt.Errorf("%w: dienst %q (alleen ntp)", ErrUnsupported, svc)
	}
	host := orDefault(param(1), address)
	port, err := portParam(param(2), "123")
	if err != nil {
		return "", err
	}
	start := time.Now()
	ok := ntpAnswers(ctx, host, port, to)
	if name == "net.udp.service" {
		return boolValue(ok), nil
	}
	if !ok {
		return "0", nil
	}
	return strconv.FormatFloat(time.Since(start).Seconds(), 'f', 6, 64), nil
}

// ntpAnswers sends an SNTP client request and checks the answer is a
// server reply with a time in it.
func ntpAnswers(ctx context.Context, host, port string, to time.Duration) bool {
	if host == "" {
		return false
	}
	d := net.Dialer{Timeout: to}
	conn, err := d.DialContext(ctx, "udp", net.JoinHostPort(host, port))
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(to))
	req := make([]byte, 48)
	req[0] = 0x1b // LI 0, version 3, mode 3 (client)
	if _, err := conn.Write(req); err != nil {
		return false
	}
	resp := make([]byte, 48)
	n, err := conn.Read(resp)
	if err != nil || n < 48 {
		return false
	}
	mode := resp[0] & 0x07
	stratum := resp[1]
	transmit := binary.BigEndian.Uint32(resp[40:44])
	return mode == 4 && stratum > 0 && stratum < 16 && transmit != 0
}
