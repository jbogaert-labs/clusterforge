package monitor

import (
	"strings"
	"time"
)

// The messages between the server and the monitoring proxies (cf-monproxy).
// They travel over the embedded NATS of the server, below cf.mon, which is
// the only part of NATS a proxy may use.
const (
	// SubjectHello: every proxy says hello every HelloEvery.
	SubjectHello = "cf.mon.hello"
	// SubjectCheckAny: a check any proxy may run (queue group QueueGroup).
	SubjectCheckAny = "cf.mon.check"
	// QueueGroup spreads SubjectCheckAny over the proxies.
	QueueGroup = "cfmon"
	// HelloEvery is how often a proxy says hello; after ProxyDeadAfter
	// without one the server moves its hosts to the other proxies.
	HelloEvery     = 15 * time.Second
	ProxyDeadAfter = 90 * time.Second
	// TokenSecret is the name of the proxy token in server_secrets.
	TokenSecret = "monproxy_token"
	// NATSCertSecret is the TLS certificate of NATS; a proxy pins it.
	NATSCertSecret = "nats_tls_cert"
)

// SubjectCheck is where one proxy takes the checks meant for it.
func SubjectCheck(proxy string) string { return "cf.mon.proxy." + proxy + ".check" }

// Hello is what a proxy reports about itself.
type Hello struct {
	Name      string     `json:"name"`
	Hostname  string     `json:"hostname"`
	Address   string     `json:"address"`
	Version   string     `json:"version"`
	StartedAt time.Time  `json:"started_at"`
	LogsOK    bool       `json:"logs_ok"`
	Stats     ProxyStats `json:"stats"`
}

// ProxyStats are the counters of a proxy since it started.
type ProxyStats struct {
	Checks   int64 `json:"checks"`
	Failures int64 `json:"failures"`
	LogLines int64 `json:"log_lines"`
}

// CheckRequest asks a proxy to read one item key for an address.
type CheckRequest struct {
	Key     string `json:"key"`
	Address string `json:"address"`
	// Timeout in seconds; 0 means 3.
	Timeout int `json:"timeout,omitempty"`
}

// CheckResult is the answer of a proxy. Error is set when the item is not
// supported or could not be read; Value is then empty.
type CheckResult struct {
	Value  string  `json:"value"`
	Error  string  `json:"error,omitempty"`
	Proxy  string  `json:"proxy"`
	TookMS float64 `json:"took_ms"`
}

// ParseKey splits an item key in its name and parameters, the way Zabbix
// does: net.tcp.service[http,"10.0.0.1",80] gives net.tcp.service and
// [http 10.0.0.1 80]. Quoted parameters lose their quotes; an array
// parameter ([a,b]) stays as written.
func ParseKey(key string) (string, []string) {
	name, rest, ok := strings.Cut(key, "[")
	if !ok {
		return key, nil
	}
	rest = strings.TrimSuffix(rest, "]")
	var params []string
	var cur strings.Builder
	quoted, depth, wasQuoted := false, 0, false
	flush := func() {
		p := cur.String()
		if !wasQuoted {
			p = strings.TrimSpace(p)
		}
		params = append(params, p)
		cur.Reset()
		wasQuoted = false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case quoted && c == '\\' && i+1 < len(rest) && rest[i+1] == '"':
			cur.WriteByte('"')
			i++
		case c == '"' && depth == 0:
			quoted = !quoted
			wasQuoted = true
		case quoted:
			cur.WriteByte(c)
		case c == '[':
			depth++
			cur.WriteByte(c)
		case c == ']':
			depth--
			cur.WriteByte(c)
		case c == ',' && depth == 0:
			flush()
		case c == ' ' && cur.Len() == 0:
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return name, params
}
