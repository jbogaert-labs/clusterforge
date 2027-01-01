package monitor

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Proxy is a monitoring proxy as the server last heard from it.
type Proxy struct {
	Name      string     `json:"name"`
	Hostname  string     `json:"hostname"`
	Address   string     `json:"address"`
	Version   string     `json:"version"`
	StartedAt time.Time  `json:"started_at"`
	LastSeen  time.Time  `json:"last_seen"`
	Alive     bool       `json:"alive"`
	LogsOK    bool       `json:"logs_ok"`
	Stats     ProxyStats `json:"stats"`
	Hosts     int        `json:"hosts"`
	Networks  []string   `json:"networks"`
}

// proxyState is what the server keeps in memory for the proxies.
type proxyState struct {
	mu    sync.Mutex
	nc    *nats.Conn
	token []byte
	// alive are the proxies that were alive at the last assignment, to
	// report a proxy that stops once.
	alive map[string]bool
}

// SetConn gives the service the server's own NATS connection.
func (s *Service) SetConn(nc *nats.Conn) {
	s.px.mu.Lock()
	s.px.nc = nc
	s.px.mu.Unlock()
}

func (s *Service) conn() *nats.Conn {
	s.px.mu.Lock()
	defer s.px.mu.Unlock()
	return s.px.nc
}

// LoadProxyToken reads the shared token of the proxies, and makes it the
// first time. Proxies from before own keys read it from the database. With
// the shared token off there is no token: it is deleted.
func (s *Service) LoadProxyToken(ctx context.Context) error {
	st, err := s.ProxySecuritySettings(ctx)
	if err != nil {
		return err
	}
	if !st.SharedToken {
		if _, err := s.pool.Exec(ctx, `DELETE FROM server_secrets WHERE name = $1`, TokenSecret); err != nil {
			return err
		}
		s.px.mu.Lock()
		s.px.token = nil
		s.px.mu.Unlock()
		return nil
	}
	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO server_secrets (name, value) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING`,
		TokenSecret, []byte(hex.EncodeToString(tok))); err != nil {
		return err
	}
	var v []byte
	if err := s.pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1`, TokenSecret).Scan(&v); err != nil {
		return err
	}
	sum := sha256.Sum256(v)
	s.px.mu.Lock()
	s.px.token = sum[:]
	s.px.mu.Unlock()
	return nil
}

// ProxyAuth reports whether token is the token of the proxies. Off while
// the plugin is off: a proxy then cannot connect.
func (s *Service) ProxyAuth(token string) bool {
	if s.enabled != nil && !s.enabled() {
		return false
	}
	if !s.shared.on() {
		return false
	}
	s.px.mu.Lock()
	want := s.px.token
	s.px.mu.Unlock()
	if len(want) == 0 || token == "" {
		return false
	}
	got := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(got[:], want) == 1
}

// SetEnabled tells the service whether the plugin is on.
func (s *Service) SetEnabled(fn func() bool) { s.enabled = fn }

// SetZabbixInUse tells the service whether an existing Zabbix still does
// the monitoring (its plugin is on and its API is set up). New hosts then
// start in mode zabbix, next to it; on an installation without Zabbix they
// start in mode cf, so ClusterForge monitors them on its own.
func (s *Service) SetZabbixInUse(fn func() bool) { s.zabbixInUse = fn }

// DefaultMode is the mode of a new host: the one an administrator chose, or
// else the one that fits whether Zabbix is in use.
func (s *Service) DefaultMode(ctx context.Context) string {
	st, err := s.Settings(ctx)
	if err != nil {
		s.log.Warn("monitoring: reading the mode of new hosts failed", "err", err)
	} else if st.NewHostMode != "" {
		return st.NewHostMode
	}
	if s.zabbixInUse != nil && s.zabbixInUse() {
		return "zabbix"
	}
	return "cf"
}

// Run is the loop of the plugin: it listens to the proxies and spreads the
// hosts over them.
func (s *Service) Run(ctx context.Context) {
	nc := s.conn()
	if nc == nil {
		s.log.Warn("monitoring: no NATS connection")
		return
	}
	if _, err := s.ProxySecuritySettings(ctx); err != nil {
		s.log.Warn("monitoring: reading proxy enrollment settings failed", "err", err)
	}
	onHello := func(m *nats.Msg) {
		var h Hello
		if err := json.Unmarshal(m.Data, &h); err != nil || h.Name == "" {
			return
		}
		// On its own subject a proxy can only speak for itself.
		if n := proxyFromSubject(m.Subject); n != "" && n != h.Name {
			return
		}
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		fresh, err := s.hello(c, h)
		if err != nil {
			s.log.Warn("monitoring: saving a proxy hello failed", "proxy", h.Name, "err", err)
			return
		}
		if fresh {
			// A new proxy takes its share at once.
			if _, err := s.Assign(c); err != nil {
				s.log.Warn("monitoring: distributing hosts failed", "err", err)
			}
		}
	}
	for _, subject := range []string{SubjectHello, SubjectProxyHello("*")} {
		sub, err := nc.Subscribe(subject, onHello)
		if err != nil {
			s.log.Warn("monitoring: listening for proxies failed", "err", err)
			return
		}
		defer func() { _ = sub.Unsubscribe() }()
	}
	esub, err := nc.QueueSubscribe(SubjectEnroll, serverQueue, func(m *nats.Msg) {
		var req EnrollRequest
		res := EnrollReply{Error: "ongeldige aanvraag"}
		if err := json.Unmarshal(m.Data, &req); err == nil {
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			res = s.Enroll(c, req, "")
			cancel()
		}
		data, _ := json.Marshal(res)
		_ = m.Respond(data)
	})
	if err != nil {
		s.log.Warn("monitoring: listening for proxy keys failed", "err", err)
		return
	}
	defer func() { _ = esub.Unsubscribe() }()
	csub, err := nc.QueueSubscribe(SubjectEnrollCode, serverQueue, func(m *nats.Msg) {
		var req EnrollRequest
		res := EnrollReply{Error: "ongeldige aanvraag"}
		if err := json.Unmarshal(m.Data, &req); err == nil {
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			res = s.EnrollWithCode(c, req, "")
			cancel()
		}
		data, _ := json.Marshal(res)
		_ = m.Respond(data)
	})
	if err != nil {
		s.log.Warn("monitoring: listening for proxy enrollment codes failed", "err", err)
		return
	}
	defer func() { _ = csub.Unsubscribe() }()
	if psub, err := s.listenProxyCerts(ctx, nc); err != nil {
		s.log.Warn("monitoring: listening for proxy certificate requests failed", "err", err)
	} else {
		defer func() { _ = psub.Unsubscribe() }()
	}
	if tsub, err := s.listenTraps(ctx, nc); err != nil {
		s.log.Warn("monitoring: listening for sent values failed", "err", err)
	} else {
		defer func() { _ = tsub.Unsubscribe() }()
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if _, err := s.ProxySecuritySettings(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("monitoring: reading proxy enrollment settings failed", "err", err)
		}
		if _, err := s.Assign(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("monitoring: distributing hosts failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// hello stores what a proxy said; fresh is true for a proxy that was not
// alive before.
func (s *Service) hello(ctx context.Context, h Hello) (bool, error) {
	if !validProxyName(h.Name) {
		return false, errors.New("ongeldige proxynaam")
	}
	var wasAlive bool
	err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT last_seen > now() - $2::interval FROM mon_proxies WHERE name = $1), false)`,
		h.Name, ProxyDeadAfter.String()).Scan(&wasAlive)
	if err != nil {
		return false, err
	}
	nets := cleanNetworks(h.Networks)
	_, err = s.pool.Exec(ctx, `INSERT INTO mon_proxies (name, hostname, address, version, started_at, last_seen, stats, logs_ok, networks)
		VALUES ($1, $2, $3, $4, $5, now(), $6, $7, $8)
		ON CONFLICT (name) DO UPDATE SET hostname = EXCLUDED.hostname, address = EXCLUDED.address, version = EXCLUDED.version,
			started_at = EXCLUDED.started_at, last_seen = now(), stats = EXCLUDED.stats, logs_ok = EXCLUDED.logs_ok, networks = EXCLUDED.networks`,
		h.Name, h.Hostname, h.Address, h.Version, h.StartedAt, js(h.Stats), h.LogsOK, nets)
	if err != nil {
		return false, err
	}
	return !wasAlive, nil
}

func validProxyName(n string) bool {
	if n == "" || len(n) > 63 {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// ListProxies gives all proxies with how many hosts each checks.
func (s *Service) ListProxies(ctx context.Context) ([]Proxy, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.name, p.hostname, p.address, p.version, p.started_at, p.last_seen,
		p.last_seen > now() - $1::interval, p.logs_ok, p.stats,
		(SELECT count(*) FROM mon_hosts h WHERE h.proxy = p.name), p.networks
		FROM mon_proxies p ORDER BY p.name`, ProxyDeadAfter.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Proxy{}
	for rows.Next() {
		var p Proxy
		var stats []byte
		if err := rows.Scan(&p.Name, &p.Hostname, &p.Address, &p.Version, &p.StartedAt, &p.LastSeen, &p.Alive, &p.LogsOK, &stats, &p.Hosts, &p.Networks); err != nil {
			return nil, err
		}
		unjs(stats, &p.Stats)
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteProxy forgets a proxy that is no longer alive (a removed node).
func (s *Service) DeleteProxy(ctx context.Context, actor events.Actor, name string) error {
	var alive bool
	err := s.pool.QueryRow(ctx, `SELECT last_seen > now() - $2::interval FROM mon_proxies WHERE name = $1`, name, ProxyDeadAfter.String()).Scan(&alive)
	if err != nil {
		return dbErr(err)
	}
	if alive {
		return invalid("proxy %s is nog actief; stop hem eerst", name)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_proxies WHERE name = $1`, name); err != nil {
		return err
	}
	s.auditName(ctx, actor, "mon_proxy", name, EventProxyDeleted, nil)
	_, err = s.Assign(ctx)
	return err
}

// setProxy fixes the proxy of a host, or ("") lets ClusterForge choose.
func (s *Service) setProxy(ctx context.Context, id uuid.UUID, name string) error {
	if name == "" {
		_, err := s.pool.Exec(ctx, `UPDATE mon_hosts SET proxy_fixed = false WHERE id = $1`, id)
		if err != nil {
			return err
		}
		_, err = s.Assign(ctx)
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE mon_hosts SET proxy = $2, proxy_fixed = true, proxy_network = '' WHERE id = $1 AND EXISTS (SELECT 1 FROM mon_proxies WHERE name = $2)`, id, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return invalid("onbekende proxy %q", name)
	}
	return nil
}

// Assign gives every host that ClusterForge checks itself (mode both or
// cf) a proxy that is alive. A host whose address lies in a network of one
// or more proxies goes to one of those (the most specific network wins),
// so its checks stay inside that network; the others are spread over all
// proxies. Rendezvous hashing keeps a host on the same proxy as long as
// that one lives, and moves only the hosts of a proxy that stops. A proxy
// fixed by hand stays, alive or not. It returns how many hosts moved.
func (s *Service) Assign(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, networks FROM mon_proxies WHERE last_seen > now() - $1::interval ORDER BY name`, ProxyDeadAfter.String())
	if err != nil {
		return 0, err
	}
	var live []liveProxy
	var names []string
	for rows.Next() {
		var p liveProxy
		var nets []string
		if err := rows.Scan(&p.name, &nets); err != nil {
			rows.Close()
			return 0, err
		}
		for _, n := range nets {
			if pfx, err := netip.ParsePrefix(n); err == nil {
				p.nets = append(p.nets, pfx)
			}
		}
		live = append(live, p)
		names = append(names, p.name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	s.noteAlive(ctx, names)

	type hostRow struct {
		id            uuid.UUID
		mode, address string
		proxy, net    string
	}
	rows, err = s.pool.Query(ctx, `SELECT h.id, h.mode, coalesce(nullif(h.address, ''), host(n.primary_ip), ''), coalesce(h.proxy, ''), h.proxy_network
		FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id WHERE NOT h.proxy_fixed`)
	if err != nil {
		return 0, err
	}
	var hosts []hostRow
	for rows.Next() {
		var h hostRow
		if err := rows.Scan(&h.id, &h.mode, &h.address, &h.proxy, &h.net); err != nil {
			rows.Close()
			return 0, err
		}
		hosts = append(hosts, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	moved := 0
	for _, h := range hosts {
		want, network := "", ""
		if h.mode != "zabbix" {
			want, network = chooseProxy(h.id, h.address, live)
		}
		if want == h.proxy && network == h.net {
			continue
		}
		var p any
		if want != "" {
			p = want
		}
		if _, err := s.pool.Exec(ctx, `UPDATE mon_hosts SET proxy = $2, proxy_network = $3 WHERE id = $1 AND NOT proxy_fixed`, h.id, p, network); err != nil {
			return moved, err
		}
		if want != h.proxy {
			moved++
		}
	}
	return moved, nil
}

// liveProxy is a proxy that is alive, with its networks.
type liveProxy struct {
	name string
	nets []netip.Prefix
}

// chooseProxy picks the proxy for a host: among the proxies in the most
// specific network that holds the address, else among all. network is
// that network, "" when none decided.
func chooseProxy(host uuid.UUID, address string, live []liveProxy) (proxy, network string) {
	var names []string
	for _, p := range live {
		names = append(names, p.name)
	}
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return pickProxy(host, names), ""
	}
	ip = ip.Unmap()
	best := -1
	var in []string
	for _, p := range live {
		for _, n := range p.nets {
			if !n.Contains(ip) {
				continue
			}
			switch {
			case n.Bits() > best:
				best, in, network = n.Bits(), []string{p.name}, n.Masked().String()
			case n.Bits() == best && !slices.Contains(in, p.name):
				in = append(in, p.name)
			}
		}
	}
	if len(in) == 0 {
		return pickProxy(host, names), ""
	}
	return pickProxy(host, in), network
}

// cleanNetworks keeps the valid networks a proxy reports, masked and
// without duplicates, at most 32.
func cleanNetworks(in []string) []string {
	out := []string{}
	for _, n := range in {
		p, err := netip.ParsePrefix(strings.TrimSpace(n))
		if err != nil {
			continue
		}
		m := p.Masked().String()
		if !slices.Contains(out, m) && len(out) < 32 {
			out = append(out, m)
		}
	}
	return out
}

// pickProxy is rendezvous hashing: the proxy with the highest hash of
// (host, proxy) wins.
func pickProxy(host uuid.UUID, live []string) string {
	best, bestScore := "", ""
	for _, p := range live {
		sum := sha256.Sum256(append(host[:], p...))
		score := hex.EncodeToString(sum[:8])
		if best == "" || score > bestScore {
			best, bestScore = p, score
		}
	}
	return best
}

// noteAlive writes an event when a proxy stops or comes back.
func (s *Service) noteAlive(ctx context.Context, live []string) {
	now := map[string]bool{}
	for _, n := range live {
		now[n] = true
	}
	s.px.mu.Lock()
	before := s.px.alive
	s.px.alive = now
	s.px.mu.Unlock()
	if before == nil {
		return
	}
	var lost, back []string
	for n := range before {
		if !now[n] {
			lost = append(lost, n)
		}
	}
	for n := range now {
		if !before[n] {
			back = append(back, n)
		}
	}
	sort.Strings(lost)
	sort.Strings(back)
	for _, n := range lost {
		s.auditName(ctx, events.System(), "mon_proxy", n, EventProxyLost, nil)
	}
	for _, n := range back {
		s.auditName(ctx, events.System(), "mon_proxy", n, EventProxyBack, nil)
	}
}

// Check asks the proxy of a host to read one item key now. A host without
// a proxy goes to any proxy.
func (s *Service) Check(ctx context.Context, hostID uuid.UUID, key string) (CheckResult, error) {
	if err := validKey(key); err != nil {
		return CheckResult{}, err
	}
	h, err := s.host(ctx, hostID)
	if err != nil {
		return CheckResult{}, err
	}
	nc := s.conn()
	if nc == nil {
		return CheckResult{}, invalid("geen proxy bereikbaar")
	}
	data, _ := json.Marshal(CheckRequest{Key: key, Address: h.Address, Timeout: 5})
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	subject := SubjectCheck(h.Proxy)
	if h.Proxy == "" {
		subject = s.anyProxy(c, SubjectCheck, SubjectCheckAny)
	}
	msg, err := nc.RequestWithContext(c, subject, data)
	if err != nil {
		if errors.Is(err, nats.ErrNoResponders) || errors.Is(err, context.DeadlineExceeded) {
			return CheckResult{}, invalid("geen proxy bereikbaar")
		}
		return CheckResult{}, err
	}
	var res CheckResult
	if err := json.Unmarshal(msg.Data, &res); err != nil {
		return CheckResult{}, err
	}
	return res, nil
}
