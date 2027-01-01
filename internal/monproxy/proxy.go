// Package monproxy is the monitoring proxy (cf-monproxy) of the plugin
// monitoring. It runs as "clusterforge-server monproxy" in its own
// container on every ClusterForge node, next to a VictoriaLogs.
//
// The proxy signs in to the embedded NATS of the server with its own key
// (identity.go), pins the TLS certificate of NATS, says hello every 15
// seconds and runs the checks the server sends it on its own subjects
// (cf.mon.proxy.<name>.>): NATS lets it use nothing else. A proxy from
// before has only the token all proxies share, read from the database;
// it then registers its own key once and switches to it.
package monproxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// Options configure a proxy. FromEnv reads them from the environment.
type Options struct {
	// DatabaseURL is the ClusterForge database (CF_DATABASE_URL). Only
	// needed once, to move from the shared token to an own key: the proxy
	// then reads the shared token and the NATS certificate from it.
	DatabaseURL string
	// StateDir keeps the key of the proxy and the NATS certificate
	// (CF_MON_STATE_DIR, default /var/lib/cf-monproxy).
	StateDir string
	// NATSCertFile is the NATS certificate of the server (PEM), for a new
	// proxy without database access (CF_MON_NATS_CERT_FILE).
	NATSCertFile string
	// NATSURL is the NATS of the server (CF_MON_NATS_URL), e.g.
	// tls://server:4222 or tls://<VIP>:4222 on a ClusterForge cluster.
	NATSURL string
	// Name identifies the proxy (CF_MON_PROXY_NAME, default the hostname).
	Name string
	// Address is where the proxy can be reached (CF_MON_ADDRESS), shown in
	// the web interface.
	Address string
	// LogsURL is the VictoriaLogs next to the proxy (CF_MON_LOGS_URL).
	LogsURL string
	// SyslogAddr is where the proxy takes syslog over UDP and TCP
	// (CF_MON_SYSLOG_ADDR, default :5514; "off" turns it off).
	SyslogAddr string
	// SenderAddr is where the proxy takes values in the sender protocol of
	// Zabbix (CF_MON_SENDER_ADDR, for example :10051); empty is off.
	SenderAddr string
	// SNMPTrapAddr is where the proxy takes SNMP traps over UDP
	// (CF_MON_SNMPTRAP_ADDR, for example :10162); empty is off.
	SNMPTrapAddr string
	// SNMPTrapCommunities limit the traps heard to these communities
	// (CF_MON_SNMPTRAP_COMMUNITIES); empty hears all.
	SNMPTrapCommunities []string
	// VMURL is the VictoriaMetrics next to the proxy (CF_MON_VM_URL); the
	// proxy reports its disk use for the self-monitoring.
	VMURL string
	// Networks are the networks the proxy sits in (CF_MON_NETWORKS, CIDRs
	// separated by commas); empty reads them from the interfaces.
	Networks []string
	Version  string
}

// FromEnv reads the options from the environment.
func FromEnv(version string) Options {
	host, _ := os.Hostname()
	o := Options{
		DatabaseURL:         os.Getenv("CF_DATABASE_URL"),
		StateDir:            os.Getenv("CF_MON_STATE_DIR"),
		NATSCertFile:        os.Getenv("CF_MON_NATS_CERT_FILE"),
		NATSURL:             os.Getenv("CF_MON_NATS_URL"),
		Name:                os.Getenv("CF_MON_PROXY_NAME"),
		Address:             os.Getenv("CF_MON_ADDRESS"),
		LogsURL:             strings.TrimRight(os.Getenv("CF_MON_LOGS_URL"), "/"),
		SyslogAddr:          os.Getenv("CF_MON_SYSLOG_ADDR"),
		SenderAddr:          os.Getenv("CF_MON_SENDER_ADDR"),
		SNMPTrapAddr:        os.Getenv("CF_MON_SNMPTRAP_ADDR"),
		SNMPTrapCommunities: splitList(os.Getenv("CF_MON_SNMPTRAP_COMMUNITIES")),
		VMURL:               strings.TrimRight(os.Getenv("CF_MON_VM_URL"), "/"),
		Networks:            splitList(os.Getenv("CF_MON_NETWORKS")),
		Version:             version,
	}
	switch o.SyslogAddr {
	case "":
		o.SyslogAddr = ":5514"
	case "off", "0", "false":
		o.SyslogAddr = ""
	}
	switch o.SenderAddr {
	case "off", "0", "false":
		o.SenderAddr = ""
	}
	switch o.SNMPTrapAddr {
	case "off", "0", "false":
		o.SNMPTrapAddr = ""
	}
	if o.NATSURL == "" {
		o.NATSURL = "tls://server:4222"
	}
	switch o.StateDir {
	case "":
		o.StateDir = "/var/lib/cf-monproxy"
	case "off":
		o.StateDir = ""
	}
	if o.Name == "" {
		o.Name = host
	}
	o.Name = cleanName(o.Name)
	return o
}

// cleanName keeps letters, digits, - and _ (a NATS subject token).
func cleanName(n string) string {
	var b strings.Builder
	for _, r := range n {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == '.':
			b.WriteRune('-')
		}
	}
	s := b.String()
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}

// Proxy is a running proxy.
type Proxy struct {
	opt     Options
	log     *slog.Logger
	started time.Time
	checks  atomic.Int64
	fails   atomic.Int64
	lines   atomic.Int64
	http    *http.Client
	// logsHTTP talks to VictoriaLogs; writes and queries take longer than
	// the health check.
	logsHTTP *http.Client
	syslog   *receiver
	sender   *senderStats
	traps    *trapStats
	// subs are the NATS subscriptions, for the backlog in the stats.
	subs []*nats.Subscription
}

// Run connects and serves until ctx ends. It retries the database and NATS
// until they are there.
func Run(ctx context.Context, opt Options, log *slog.Logger) error {
	if opt.Name == "" {
		return errors.New("geen naam voor de proxy (CF_MON_PROXY_NAME)")
	}
	p := &Proxy{opt: opt, log: log, started: time.Now().UTC(), http: &http.Client{Timeout: 3 * time.Second},
		logsHTTP: &http.Client{Timeout: 30 * time.Second}}
	auth, keyMode, tlsConf, err := p.signIn(ctx)
	if err != nil || auth == nil {
		return err
	}
	nc, err := nats.Connect(opt.NATSURL,
		auth,
		nats.Secure(tlsConf),
		nats.CustomInboxPrefix(monitor.ProxyInbox(opt.Name)),
		nats.Name("cf-monproxy "+opt.Name),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(5*time.Second),
		nats.RetryOnFailedConnect(true),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				log.Warn("monproxy: NATS verbroken", "err", err)
			}
		}),
		nats.ReconnectHandler(func(*nats.Conn) { log.Info("monproxy: NATS weer verbonden") }),
	)
	if err != nil {
		return fmt.Errorf("NATS: %w", err)
	}
	defer nc.Close()
	handle := p.checkHandler(ctx)
	sub, err := nc.Subscribe(monitor.SubjectCheck(opt.Name), handle)
	if err != nil {
		return err
	}
	p.subs = append(p.subs, sub)
	if !keyMode {
		// The queue of a server from before, that does not pick a proxy.
		if sub, err = nc.QueueSubscribe(monitor.SubjectCheckAny, monitor.QueueGroup, handle); err != nil {
			return err
		}
		p.subs = append(p.subs, sub)
	}
	if _, err := nc.Subscribe(monitor.SubjectLogs(opt.Name), func(m *nats.Msg) {
		var q monitor.LogQuery
		if err := json.Unmarshal(m.Data, &q); err != nil {
			return
		}
		data, _ := json.Marshal(p.queryLogs(ctx, q))
		_ = m.Respond(data)
	}); err != nil {
		return err
	}
	ingest := func(m *nats.Msg) {
		var in monitor.LogIngest
		res := monitor.LogIngestResult{Proxy: opt.Name}
		if err := json.Unmarshal(m.Data, &in); err != nil || len(in.Entries) > monitor.MaxIngestLines {
			res.Error = "ongeldige logregels"
		} else if err := p.insertLogs(ctx, toEntries(in.Entries)); err != nil {
			res.Error = err.Error()
		} else {
			res.Written = len(in.Entries)
			p.lines.Add(int64(res.Written))
		}
		data, _ := json.Marshal(res)
		_ = m.Respond(data)
	}
	if sub, err = nc.Subscribe(monitor.SubjectProxyIngest(opt.Name), ingest); err != nil {
		return err
	}
	p.subs = append(p.subs, sub)
	if !keyMode {
		if sub, err = nc.QueueSubscribe(monitor.SubjectLogsIngest, monitor.QueueGroup, ingest); err != nil {
			return err
		}
		p.subs = append(p.subs, sub)
	}
	if opt.SyslogAddr != "" {
		r := newReceiver(p)
		if err := r.listen(ctx, opt.SyslogAddr); err != nil {
			// Without syslog the checks still run.
			log.Warn("monproxy: syslog not started", "err", err)
		} else {
			p.syslog = r
		}
	}
	if opt.SenderAddr != "" {
		st := &senderStats{}
		// Only a proxy with its own key gets a certificate: the server
		// trusts it to name the client certificate of a sender.
		var tlsc *senderTLS
		if keyMode {
			tlsc = &senderTLS{}
			go maintainSenderTLS(ctx, nc, opt.Name, opt.StateDir, tlsc, log)
		}
		if _, err := listenSender(ctx, opt.SenderAddr, natsHandIn(nc, opt.Name), st, tlsc); err != nil {
			log.Warn("monproxy: sender receiver not started", "err", err)
		} else {
			p.sender = st
		}
	}
	if opt.SNMPTrapAddr != "" {
		st := &trapStats{}
		if _, err := listenSNMPTraps(ctx, opt.SNMPTrapAddr, opt.SNMPTrapCommunities, natsHandIn(nc, opt.Name), st); err != nil {
			log.Warn("monproxy: SNMP trap receiver not started", "err", err)
		} else {
			p.traps = st
		}
	}
	log.Info("monproxy started", "own_key", keyMode, "syslog", opt.SyslogAddr, "sender", opt.SenderAddr, "snmptrap", opt.SNMPTrapAddr, "name", opt.Name, "nats", opt.NATSURL, "logs", opt.LogsURL)
	t := time.NewTicker(monitor.HelloEvery)
	defer t.Stop()
	for {
		p.hello(ctx, nc)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (p *Proxy) hello(ctx context.Context, nc *nats.Conn) {
	host, _ := os.Hostname()
	h := monitor.Hello{
		Name: p.opt.Name, Hostname: host, Address: p.opt.Address, Version: p.opt.Version,
		StartedAt: p.started, LogsOK: p.logsOK(ctx), Networks: p.networks(),
		Stats: monitor.ProxyStats{Checks: p.checks.Load(), Failures: p.fails.Load(), LogLines: p.lines.Load()},
	}
	if p.syslog != nil {
		h.Stats.SyslogReceived = p.syslog.stats.received.Load()
		h.Stats.SyslogDropped = p.syslog.stats.dropped.Load() + p.syslog.stats.failed.Load()
		h.Stats.SyslogPort = portOf(p.opt.SyslogAddr)
	}
	if p.sender != nil {
		h.Stats.SenderReceived = p.sender.received.Load()
		h.Stats.SenderFailed = p.sender.failed.Load()
		h.Stats.SenderInvalid = p.sender.invalid.Load()
		h.Stats.SenderRefused = p.sender.refusals()
		h.Stats.SenderPort = portOf(p.opt.SenderAddr)
	}
	if p.traps != nil {
		h.Stats.SNMPTrapsReceived = p.traps.received.Load()
		h.Stats.SNMPTrapsRefused = p.traps.refused.Load()
		h.Stats.SNMPTrapPort = portOf(p.opt.SNMPTrapAddr)
	}
	for _, sub := range p.subs {
		if n, _, err := sub.Pending(); err == nil {
			h.Stats.NATSPending += int64(n)
		}
	}
	h.Stats.LogsDisk = p.diskStats(ctx, p.opt.LogsURL, "vl")
	h.Stats.MetricsDisk = p.diskStats(ctx, p.opt.VMURL, "vm")
	data, _ := json.Marshal(h)
	if err := nc.Publish(monitor.SubjectProxyHello(p.opt.Name), data); err != nil {
		p.log.Warn("monproxy: hello failed", "err", err)
	}
}

// logsOK asks the VictoriaLogs next to the proxy whether it is healthy.
func (p *Proxy) logsOK(ctx context.Context) bool {
	if p.opt.LogsURL == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.opt.LogsURL+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// readSecrets reads the proxy token and the NATS certificate.
func readSecrets(ctx context.Context, url string) (string, []byte, error) {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(c, url)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var tok, cert []byte
	if err := conn.QueryRow(c, `SELECT value FROM server_secrets WHERE name = $1`, monitor.NATSCertSecret).Scan(&cert); err != nil {
		return "", nil, fmt.Errorf("NATS-certificaat: %w (staat de plugin monitoring aan?)", err)
	}
	// No token once the shared token is turned off: the proxy then needs
	// its own key.
	err = conn.QueryRow(c, `SELECT value FROM server_secrets WHERE name = $1`, monitor.TokenSecret).Scan(&tok)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, fmt.Errorf("proxytoken: %w", err)
	}
	return strings.TrimSpace(string(tok)), cert, nil
}

// pinned trusts exactly the certificate of the server's NATS. The
// certificate is self-signed for the name clusterforge-nats, whatever address
// the server has, so it is the only root and that name is the one verified;
// the byte comparison then pins it.
func pinned(certPEM []byte) (*tls.Config, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, errors.New("NATS-certificaat onleesbaar")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	want := block.Bytes
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    roots,
		ServerName: natsServerName(cert),
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 || !bytes.Equal(raw[0], want) {
				return errors.New("NATS-certificaat klopt niet met dat in de database")
			}
			return nil
		},
	}, nil
}

// natsServerName is the name the NATS certificate is issued for.
func natsServerName(cert *x509.Certificate) string {
	if len(cert.DNSNames) > 0 {
		return cert.DNSNames[0]
	}
	return cert.Subject.CommonName
}

// timeout is the timeout of a check request.
func timeout(req monitor.CheckRequest) time.Duration {
	if name, _ := monitor.ParseKey(req.Key); name == monitor.SubnetKeyName {
		return discoverMax * time.Second
	}
	if req.Timeout <= 0 || req.Timeout > 30 {
		return 3 * time.Second
	}
	return time.Duration(req.Timeout) * time.Second
}

// tryConnect connects once with token, for tests and diagnosis.
func tryConnect(url, token string, conf *tls.Config) error {
	nc, err := nats.Connect(url, nats.Token(token), nats.Secure(conf), nats.CustomInboxPrefix(agentbus.ProxyInbox), nats.Timeout(3*time.Second))
	if err != nil {
		return err
	}
	nc.Close()
	return nil
}

// portOf is the port of a listen address such as :5514.
func portOf(addr string) int {
	i := strings.LastIndexByte(addr, ':')
	if i < 0 {
		return 0
	}
	n, _ := strconv.Atoi(addr[i+1:])
	return n
}

func toEntries(in []map[string]string) []LogEntry {
	out := make([]LogEntry, len(in))
	for i, e := range in {
		out[i] = e
	}
	return out
}

// checkSlots is how many checks a proxy runs at the same time.
const checkSlots = 64

// checkHandler answers check requests, each in its own goroutine. NATS
// calls the handler of a subscription one message at a time; run inline,
// one slow website or a ping sweep held up every other check of the proxy
// until the server gave up on them, and their items got no value (a false
// "site unreachable" on hosts that answered fine).
func (p *Proxy) checkHandler(ctx context.Context) nats.MsgHandler {
	slots := make(chan struct{}, checkSlots)
	return func(m *nats.Msg) {
		var req monitor.CheckRequest
		if err := json.Unmarshal(m.Data, &req); err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		go func() {
			defer func() { <-slots }()
			_ = m.Respond(reply(p.check(ctx, req)))
		}()
	}
}

// maxReply is the largest answer the bus carries (MaxPayload in package
// agentbus).
const maxReply = 1 << 20

// reply is the answer to a check as it goes over the bus. A value too
// large for one message is an error the item shows: without it the answer
// would be dropped and the server would wait for a proxy that seems silent.
func reply(res monitor.CheckResult) []byte {
	data, _ := json.Marshal(res)
	if len(data) > maxReply {
		res.Value, res.Error = "", fmt.Sprintf("het antwoord is te groot om door te sturen: meer dan %d MiB", maxReply>>20)
		data, _ = json.Marshal(res)
	}
	return data
}
