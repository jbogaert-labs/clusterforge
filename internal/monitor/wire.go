package monitor

import (
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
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

// A proxy with its own key may only use cf.mon.proxy.<name>.> (and its own
// inbox), so everything it sends goes below that: hello, values received
// with the sender protocol or as SNMP traps, and log lines it takes in.

// SubjectProxyHello is where a proxy says hello.
func SubjectProxyHello(proxy string) string { return "cf.mon.proxy." + proxy + ".hello" }

// SubjectProxyTrap is where a proxy hands in received values.
func SubjectProxyTrap(proxy string) string { return "cf.mon.proxy." + proxy + ".trap" }

// SubjectProxyIngest is where one proxy takes log lines to write.
func SubjectProxyIngest(proxy string) string { return "cf.mon.proxy." + proxy + ".ingest" }

// SubjectEnroll is where a proxy that still uses the shared token registers
// its own key. A proxy with a key cannot publish there.
const SubjectEnroll = "cf.mon.enroll"

// SubjectEnrollCode is where a new proxy without the shared token registers
// its own key with a one-time enrollment code. Its connection (an unknown key
// with the connection name "cf-monproxy-enroll <name>") may publish nowhere
// else.
const SubjectEnrollCode = "cf.mon.enrollcode"

// ProxyInbox is the inbox prefix of a proxy: replies to its requests.
func ProxyInbox(proxy string) string { return "_INBOX.cfmon." + proxy }

// proxyFromSubject is the proxy name in cf.mon.proxy.<name>.<what>.
func proxyFromSubject(subject string) string {
	parts := strings.Split(subject, ".")
	if len(parts) != 5 || parts[0] != "cf" || parts[1] != "mon" || parts[2] != "proxy" {
		return ""
	}
	return parts[3]
}

// Hello is what a proxy reports about itself.
type Hello struct {
	Name      string     `json:"name"`
	Hostname  string     `json:"hostname"`
	Address   string     `json:"address"`
	Version   string     `json:"version"`
	StartedAt time.Time  `json:"started_at"`
	LogsOK    bool       `json:"logs_ok"`
	Stats     ProxyStats `json:"stats"`
	// Networks are the networks (CIDR) the proxy sits in; hosts in one of
	// them go to this proxy first.
	Networks []string `json:"networks,omitempty"`
}

// ProxyStats are the counters of a proxy since it started.
type ProxyStats struct {
	Checks   int64 `json:"checks"`
	Failures int64 `json:"failures"`
	LogLines int64 `json:"log_lines"`
	// SyslogReceived and SyslogDropped count the syslog lines the proxy
	// took and the ones it had to drop (VictoriaLogs too slow or away).
	SyslogReceived int64 `json:"syslog_received,omitempty"`
	SyslogDropped  int64 `json:"syslog_dropped,omitempty"`
	// SyslogPort is the port the proxy takes syslog on (UDP and TCP); 0
	// when the receiver is off.
	SyslogPort int `json:"syslog_port,omitempty"`
	// SenderReceived and SenderFailed count the values sent to the proxy
	// with the sender protocol; SenderPort is its port (0 when off).
	SenderReceived int64 `json:"sender_received,omitempty"`
	SenderFailed   int64 `json:"sender_failed,omitempty"`
	SenderPort     int   `json:"sender_port,omitempty"`
	// SenderInvalid counts the connections to that port without a usable
	// message, such as a port scan: no value was lost there.
	SenderInvalid int64 `json:"sender_invalid,omitempty"`
	// SenderRefused are the latest refusals, newest first: who sent what
	// and why it was not kept.
	SenderRefused []SenderRefusal `json:"sender_refused,omitempty"`
	// SNMPTrapsReceived and SNMPTrapsRefused count the SNMP traps the proxy
	// took and the ones refused (community, unknown host, no item);
	// SNMPTrapPort is its UDP port (0 when off).
	SNMPTrapsReceived int64 `json:"snmptraps_received,omitempty"`
	SNMPTrapsRefused  int64 `json:"snmptraps_refused,omitempty"`
	SNMPTrapPort      int   `json:"snmptrap_port,omitempty"`
	// NATSPending are the messages waiting in the proxy's subscriptions:
	// a growing number means the proxy cannot keep up.
	NATSPending int64 `json:"nats_pending,omitempty"`
	// LogsDisk and MetricsDisk are the disk use of the VictoriaLogs and
	// VictoriaMetrics next to the proxy; nil when unknown.
	LogsDisk    *DiskStats `json:"logs_disk,omitempty"`
	MetricsDisk *DiskStats `json:"metrics_disk,omitempty"`
}

// SenderRefusal is what a proxy refused from one address for one reason.
type SenderRefusal struct {
	Source string    `json:"source"`
	Host   string    `json:"host"`
	Key    string    `json:"key"`
	Reason string    `json:"reason"`
	Count  int64     `json:"count"`
	LastAt time.Time `json:"last_at"`
}

// DiskStats is the data size and the free space of a store, in bytes.
type DiskStats struct {
	Data int64 `json:"data"`
	Free int64 `json:"free"`
}

// CheckRequest asks a proxy to read one item key for an address.
type CheckRequest struct {
	Key     string `json:"key"`
	Address string `json:"address"`
	// Timeout in seconds; 0 means 3.
	Timeout int `json:"timeout,omitempty"`
	// Params are the item parameters the check needs: the request of an
	// HTTP agent item, or the steps of a web scenario (step 18).
	Params map[string]any `json:"params,omitempty"`
}

// CheckResult is the answer of a proxy. Error is set when the item is not
// supported or could not be read; Value is then empty.
type CheckResult struct {
	Value  string  `json:"value"`
	Error  string  `json:"error,omitempty"`
	Proxy  string  `json:"proxy"`
	TookMS float64 `json:"took_ms"`
	// HostKey is the SHA256 fingerprint of the SSH host key the proxy saw
	// (ssh.run), so the server can keep it centrally (sshkeys.go).
	HostKey string `json:"host_key,omitempty"`
}

// ParseKey splits an item key in its name and parameters, the way Zabbix
// does: net.tcp.service[http,"10.0.0.1",80] gives net.tcp.service and
// [http 10.0.0.1 80]. Quoted parameters lose their quotes; an array
// parameter ([a,b]) stays as written.
func ParseKey(key string) (string, []string) { return protocol.ParseItemKey(key) }

// SubjectLogs is where one proxy answers LogsQL queries on its
// VictoriaLogs (plugin firewall-logs and the stored logs).
func SubjectLogs(proxy string) string { return "cf.mon.proxy." + proxy + ".logs" }

// LogQuery asks a proxy to run a LogsQL query on its VictoriaLogs.
type LogQuery struct {
	Query string    `json:"query"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	// Limit is the most rows; at most MaxLogRows.
	Limit int `json:"limit"`
}

// MaxLogRows is the most rows one proxy returns for a LogQuery.
const MaxLogRows = 5000

// LogResult is the answer of a proxy to a LogQuery: the rows as
// VictoriaLogs returned them (field → value).
type LogResult struct {
	Rows      []map[string]string `json:"rows"`
	Truncated bool                `json:"truncated,omitempty"`
	Error     string              `json:"error,omitempty"`
	Proxy     string              `json:"proxy"`
}

// SubjectLogsIngest: the server hands collected log lines to any proxy
// (queue group QueueGroup), which writes them to its VictoriaLogs.
const SubjectLogsIngest = "cf.mon.logs.ingest"

// LogIngest is a batch of lines for VictoriaLogs (_msg, _time, host, app
// and the other fields), at most MaxIngestLines.
type LogIngest struct {
	Entries []map[string]string `json:"entries"`
}

// MaxIngestLines is the most lines in one LogIngest.
const MaxIngestLines = 2000

// LogIngestResult is the answer of the proxy.
type LogIngestResult struct {
	Written int    `json:"written"`
	Error   string `json:"error,omitempty"`
	Proxy   string `json:"proxy"`
}
