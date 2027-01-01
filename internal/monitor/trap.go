package monitor

import (
	"context"
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

// Trapper items: values that are sent in instead of read. A script, a cron
// job or a device sends host, key and value; ClusterForge keeps the value
// when the host has an item of type trap with that key. Values come in
// through the API (POST /api/v1/monitor/sender) or through a proxy that
// speaks the sender protocol of Zabbix (zabbix_sender keeps working).
//
// An item can limit who may send: params.allowed_hosts holds addresses and
// networks separated by commas (as "Allowed hosts" in Zabbix). Empty means
// the host's own address, or anyone with an API token.

// SubjectTrap is where a proxy hands in values it received (request-reply,
// answered by one server of the queue group serverQueue).
const SubjectTrap = "cf.mon.trap"

// serverQueue spreads proxy requests over the servers.
const serverQueue = "cfmon-server"

// Limits of a batch of sent values.
const (
	MaxTrapValues = 1000
	maxTrapValue  = 64 << 10
	// trapFuture is how far a sent clock may lie ahead of ours.
	trapFuture = 10 * time.Minute
	// trapCfgAge is how old the cached configuration may be.
	trapCfgAge = 30 * time.Second
)

// TrapValue is one sent value, as in the sender protocol.
type TrapValue struct {
	Host  string `json:"host"`
	Key   string `json:"key"`
	Value string `json:"value"`
	// Clock and NS are the time of the value; 0 is now.
	Clock int64 `json:"clock,omitempty"`
	NS    int64 `json:"ns,omitempty"`
}

// TrapBatch is what a proxy hands in: the values and who sent them.
type TrapBatch struct {
	Source string      `json:"source"`
	Values []TrapValue `json:"data"`
	// SNMP are SNMP traps as text, all from the device at Source
	// (snmptrap.go).
	SNMP []string `json:"snmp,omitempty"`
	// Authenticated: the values came in with an API token that has the
	// scope monitor.send (POST /api/v1/monitor/sender). Never set from what
	// a proxy hands in; the binary sender protocol has no login.
	Authenticated bool `json:"-"`
	// Scope limits the hosts the caller may send values for; nil is every
	// host.
	Scope *Scope `json:"-"`
	// CertSerial and CertHost name the client certificate the values came
	// with over TLS (sendercert.go): the proxy checked it against the
	// sender CA, the server checks that it is not revoked and that it
	// belongs to the host of each value. Only a proxy with its own key may
	// hand these in.
	CertSerial string `json:"cert_serial,omitempty"`
	CertHost   string `json:"cert_host,omitempty"`
}

// TrapResult says how a batch went, as the sender protocol reports it.
type TrapResult struct {
	Processed int     `json:"processed"`
	Failed    int     `json:"failed"`
	Total     int     `json:"total"`
	Seconds   float64 `json:"seconds_spent"`
	// Errors explain the first failures (at most 20).
	Errors []string `json:"errors,omitempty"`
	// Refused are the same failures for the proxy, which keeps them for the
	// page: one line per host, key and reason (at most maxRefused).
	Refused []TrapRefusal `json:"refused,omitempty"`
}

// maxRefused is how many different refusals a result names.
const maxRefused = 20

// Why a sent value was refused. The web interface has the texts.
const (
	RefusedHost     = "host"      // no host with that name
	RefusedKey      = "key"       // the host has no trapper item with that key
	RefusedCert     = "cert"      // certificate revoked, expired or unknown
	RefusedCertHost = "cert_host" // certificate of another host
	RefusedTLS      = "tls"       // the host only takes values over TLS
	RefusedSender   = "sender"    // this address may not send for the host
	RefusedLong     = "long"      // value too long
	RefusedFuture   = "future"    // the time lies ahead
	RefusedServer   = "server"    // the server did not answer the proxy
	RefusedMany     = "many"      // too many values at once
	// RefusedNoData is a connection without a message: a port scan or a
	// check that the port is open. No value was lost.
	RefusedNoData = "no_data"
	// RefusedFormat is a connection that spoke something else.
	RefusedFormat = "format"
)

// TrapRefusal counts the values refused for one reason.
type TrapRefusal struct {
	Host   string `json:"host"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

func (r *TrapResult) refuse(v TrapValue, reason string) {
	// The names come from whoever connects: keep them short.
	n := TrapRefusal{Host: clip(v.Host, 128), Key: clip(v.Key, 255), Reason: reason, Count: 1}
	for i, have := range r.Refused {
		if have.Host == n.Host && have.Key == n.Key && have.Reason == reason {
			r.Refused[i].Count++
			return
		}
	}
	if len(r.Refused) < maxRefused {
		r.Refused = append(r.Refused, n)
	}
}

// Info is the info line of the sender protocol.
func (r TrapResult) Info() string {
	return "processed: " + strconv.Itoa(r.Processed) + "; failed: " + strconv.Itoa(r.Failed) + "; total: " + strconv.Itoa(r.Total) +
		"; seconds spent: " + strconv.FormatFloat(r.Seconds, 'f', 6, 64)
}

// trapConfig gives the engine configuration, cached for a short while: a
// busy sender should not load it for every value.
func (s *Service) trapConfig(ctx context.Context) (*engConfig, error) {
	s.eng.mu.Lock()
	cfg, at := s.eng.trapCfg, s.eng.trapCfgAt
	s.eng.mu.Unlock()
	if cfg != nil && time.Since(at) < trapCfgAge {
		return cfg, nil
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	s.eng.mu.Lock()
	s.eng.trapCfg, s.eng.trapCfgAt = cfg, time.Now()
	s.eng.mu.Unlock()
	return cfg, nil
}

// IngestTrap keeps the values of a batch that match a trap item.
func (s *Service) IngestTrap(ctx context.Context, b TrapBatch) (TrapResult, error) {
	start := time.Now()
	res := TrapResult{Total: len(b.Values) + len(b.SNMP)}
	if len(b.Values) > MaxTrapValues || len(b.SNMP) > maxSNMPTraps {
		return res, invalid("hoogstens %d waarden per keer", MaxTrapValues)
	}
	cfg, err := s.trapConfig(ctx)
	if err != nil {
		return res, err
	}
	byName := map[string]*engHost{}
	for _, h := range cfg.hosts {
		if b.Scope.allowsEngine(h) {
			byName[strings.ToLower(h.name)] = h
		}
	}
	src, _ := netip.ParseAddr(strings.TrimSpace(b.Source))
	// A batch with a certificate counts only for the host it was issued
	// to; a revoked or unknown certificate refuses the whole batch.
	var certHost uuid.UUID
	certOK := false
	if b.CertSerial != "" {
		certHost, certOK = s.senderCertHost(ctx, b.CertSerial)
	}
	fail := func(v TrapValue, reason, why string) {
		res.Failed++
		res.refuse(v, reason)
		if len(res.Errors) < 20 {
			res.Errors = append(res.Errors, v.Host+" "+v.Key+": "+why)
		}
	}
	ctx, save := s.batchValues(ctx)
	defer save()
	for _, v := range b.Values {
		h := byName[strings.ToLower(strings.TrimSpace(v.Host))]
		if h == nil {
			fail(v, RefusedHost, "onbekende host")
			continue
		}
		it := cfg.hostItems(h).byKey[v.Key]
		if it == nil || it.typ != "trap" {
			fail(v, RefusedKey, "geen trapper-item met die sleutel")
			continue
		}
		switch {
		case b.CertSerial != "" && !certOK:
			fail(v, RefusedCert, "certificaat ingetrokken, verlopen of onbekend")
			continue
		case b.CertSerial != "" && certHost != h.id:
			fail(v, RefusedCertHost, "certificaat hoort bij een andere host")
			continue
		case b.CertSerial != "":
			// The certificate of this host: stronger than an address.
		case h.senderTLSOnly && !b.Authenticated:
			fail(v, RefusedTLS, "deze host neemt alleen waarden aan via TLS met zijn certificaat")
			continue
		case !trapAllowed(it, h, src, b.Authenticated):
			fail(v, RefusedSender, "afzender niet toegelaten")
			continue
		}
		if len(v.Value) > maxTrapValue {
			fail(v, RefusedLong, "waarde te lang")
			continue
		}
		at := time.Now()
		if v.Clock > 0 {
			at = time.Unix(v.Clock, v.NS)
			if at.After(time.Now().Add(trapFuture)) {
				fail(v, RefusedFuture, "tijd ligt in de toekomst")
				continue
			}
		}
		s.ingestValue(ctx, cfg, h, v.Key, v.Value, "", at)
		res.Processed++
	}
	if len(b.SNMP) > 0 {
		s.ingestSNMPTraps(ctx, cfg, src, b.SNMP, &res)
	}
	res.Seconds = time.Since(start).Seconds()
	return res, nil
}

// ingestSNMPTraps keeps SNMP traps on the items of the host at src.
func (s *Service) ingestSNMPTraps(ctx context.Context, cfg *engConfig, src netip.Addr, traps []string, res *TrapResult) {
	var h *engHost
	if src.IsValid() {
		for _, c := range cfg.hosts {
			if a, err := netip.ParseAddr(c.address); err == nil && a.Unmap() == src.Unmap() {
				h = c
				break
			}
		}
	}
	for _, text := range traps {
		if h == nil {
			res.Failed++
			if len(res.Errors) < 20 {
				res.Errors = append(res.Errors, "SNMP-trap van "+src.String()+": geen host met dat adres")
			}
			continue
		}
		if len(text) > maxTrapValue {
			text = text[:maxTrapValue]
		}
		keys := snmpTrapKeys(cfg.hostItems(h), text)
		if len(keys) == 0 {
			res.Failed++
			if len(res.Errors) < 20 {
				res.Errors = append(res.Errors, "SNMP-trap van "+h.name+": geen snmptrap-item dat past")
			}
			continue
		}
		now := time.Now()
		for _, k := range keys {
			s.ingestValue(ctx, cfg, h, k, text, "", now)
		}
		res.Processed++
	}
}

// trapAllowed checks params.allowed_hosts of the item against the sender.
// An empty list lets in values sent with an API token (authenticated) and,
// without a token, only values from the address of the host itself: the
// sender protocol has no login, so "anyone" has to be asked for with
// 0.0.0.0/0 (and ::/0) in allowed_hosts (security review CF-07).
func trapAllowed(it *engItem, h *engHost, src netip.Addr, authenticated bool) bool {
	raw, _ := it.params["allowed_hosts"].(string)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if authenticated {
			return true
		}
		if h == nil || !src.IsValid() {
			return false
		}
		a, err := netip.ParseAddr(strings.TrimSpace(h.address))
		return err == nil && a.Unmap() == src.Unmap()
	}
	if !src.IsValid() {
		return false
	}
	src = src.Unmap()
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil && p.Contains(src) {
			return true
		}
		if a, err := netip.ParseAddr(part); err == nil && a.Unmap() == src {
			return true
		}
	}
	return false
}

// listenTraps answers the batches that proxies hand in.
func (s *Service) listenTraps(ctx context.Context, nc *nats.Conn) (*nats.Subscription, error) {
	handle := func(m *nats.Msg) {
		var b TrapBatch
		var res TrapResult
		if err := json.Unmarshal(m.Data, &b); err != nil {
			res.Errors = []string{"ongeldige waarden"}
		} else {
			// Proxies on the shared token cannot vouch for a certificate.
			if m.Subject == SubjectTrap {
				b.CertSerial, b.CertHost = "", ""
			}
			c, cancel := context.WithTimeout(ctx, 20*time.Second)
			r, err := s.IngestTrap(c, b)
			cancel()
			res = r
			if err != nil {
				res.Failed, res.Processed = res.Total, 0
				res.Refused = []TrapRefusal{{Reason: RefusedServer, Count: res.Total}}
				res.Errors = append(res.Errors, err.Error())
			}
		}
		data, _ := json.Marshal(res)
		_ = m.Respond(data)
	}
	// Proxies with their own key hand in on their own subject; proxies on
	// the shared token still on SubjectTrap.
	if _, err := nc.QueueSubscribe(SubjectProxyTrap("*"), serverQueue, handle); err != nil {
		return nil, err
	}
	return nc.QueueSubscribe(SubjectTrap, serverQueue, handle)
}
