// Package agentbus draait de ingebedde NATS-server waarmee agents verbinden.
//
// Elke agent logt in met zijn eigen nkey. De server controleert de handtekening
// en zoekt de sleutel op in de tabel agents; een ingetrokken of onbekende sleutel
// komt er niet in. Na het inloggen mag een agent alleen publiceren onder
// cf.node.<eigen node-id>, alleen luisteren op zijn eigen inbox en commando's,
// en alleen antwoorden op een commando dat hij kreeg.
package agentbus

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/sealing"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

type Bus struct {
	log         *slog.Logger
	pool        *pgxpool.Pool
	q           *store.Queries
	ev          *events.Writer
	hooks       Hooks
	ns          *server.Server
	nc          *nats.Conn
	fingerprint string
	cert        tls.Certificate
	// internalToken is het wachtwoord van de eigen verbinding van de server.
	// Het bestaat alleen in het geheugen van dit proces.
	internalToken string
	// fpKey maakt de vingerafdrukken van bestanden in agent.command.
	fpKey []byte

	// refusedMu en refused houden bij wanneer het laatste event over een
	// geweigerde tweede verbinding per node geschreven werd.
	refusedMu sync.Mutex
	ufw       ufwSeen
	refused   map[uuid.UUID]time.Time

	// authed houdt per sleutel de adressen bij van verbindingen die door
	// Check kwamen. Connz toont ook een verbinding die nog inlogt of net
	// geweigerd wordt; Connections telt die niet mee.
	authedMu sync.Mutex
	authed   map[string]map[string]struct{}

	// started is wanneer deze server begon; een onderbreking van daarvoor
	// komt door de server zelf.
	started time.Time
	// noLogins laat SSH-logins uit het journaal van de agents weg.
	noLogins bool
	// cronRuns verwerkt de runs van beheerde cronjobs; zie SetCronRuns.
	cronRuns atomic.Pointer[CronRunsFunc]
	// compat weigert te oude agents (zie compat.go).
	compat compat
	// proxyAuth checks the token of a monitoring proxy (cf-monproxy); nil
	// refuses every proxy.
	proxyAuth atomic.Pointer[ProxyAuthFunc]
	// proxyKeyAuth checks the own key of a monitoring proxy; nil refuses.
	proxyKeyAuth atomic.Pointer[ProxyKeyAuthFunc]
	// proxyKeyed lists the proxies with an active own key; their subjects
	// are closed to the shared token.
	proxyKeyed atomic.Pointer[func() []string]
	// proxyEnrollAuth lets a new proxy key in to hand in an enrollment
	// code, and nothing else; nil refuses.
	proxyEnrollAuth atomic.Pointer[ProxyEnrollAuthFunc]
}

// ProxyAuthFunc reports whether token belongs to a monitoring proxy.
type ProxyAuthFunc func(token string) bool

// SetProxyAuth sets who checks the token of a monitoring proxy.
func (b *Bus) SetProxyAuth(fn ProxyAuthFunc) { b.proxyAuth.Store(&fn) }

// ProxyKeyAuthFunc gives the name of the monitoring proxy that owns nkey,
// whose signature is already verified; connName is the name the client
// gave, remote its address.
type ProxyKeyAuthFunc func(nkey, connName, remote string) (string, bool)

// SetProxyKeyAuth sets who checks the key of a monitoring proxy that has
// its own key (security review CF-06).
func (b *Bus) SetProxyKeyAuth(fn ProxyKeyAuthFunc) { b.proxyKeyAuth.Store(&fn) }

// SetProxyKeyed sets who lists the proxies with an active own key.
func (b *Bus) SetProxyKeyed(fn func() []string) { b.proxyKeyed.Store(&fn) }

// ProxyEnrollAuthFunc gives the proxy name for an enroll-only connection of
// an unknown key (connection name "cf-monproxy-enroll <name>").
type ProxyEnrollAuthFunc func(nkey, connName string) (string, bool)

// SetProxyEnrollAuth sets who checks an enroll-only connection of a new
// monitoring proxy.
func (b *Bus) SetProxyEnrollAuth(fn ProxyEnrollAuthFunc) { b.proxyEnrollAuth.Store(&fn) }

// ProxyEnrollSubject is the only subject an enroll-only connection may
// publish to (monitor.SubjectEnrollCode).
const ProxyEnrollSubject = "cf.mon.enrollcode"

// proxyEnrollPermissions: hand in an enrollment code and read the answer.
func proxyEnrollPermissions(name string) *server.Permissions {
	return &server.Permissions{
		Publish:   &server.SubjectPermission{Allow: []string{ProxyEnrollSubject}},
		Subscribe: &server.SubjectPermission{Allow: []string{ProxyInbox + "." + name + ".>"}},
	}
}

// DisconnectSharedProxies closes the connections of monitoring proxies that
// came in with the shared token.
func (b *Bus) DisconnectSharedProxies() {
	conns, err := b.ns.Connz(&server.ConnzOptions{User: ProxyUser, Limit: 1000})
	if err != nil {
		b.log.Warn("looking up NATS connections failed", "err", err)
		return
	}
	for _, c := range conns.Conns {
		_ = b.ns.DisconnectClientByID(c.Cid)
	}
}

// Conn is the server's own NATS connection, for packages that talk to
// something other than an agent (the monitoring proxies).
func (b *Bus) Conn() *nats.Conn { return b.nc }

// ProxyPrefix is the subject prefix of the monitoring proxies. A proxy may
// only publish and subscribe below it (and to its own inbox).
const ProxyPrefix = "cf.mon"

// ProxyUser is the NATS user name of a monitoring proxy.
const ProxyUser = "cf-monproxy"

// ProxyInbox is the inbox prefix of a monitoring proxy; it cannot read the
// inboxes of agents.
const ProxyInbox = "_INBOX.cfmon"

// proxyKeyPermissions are the rights of a proxy with its own key: only its
// own subjects and its own inbox, so it cannot read what is meant for
// another proxy nor speak for it.
func proxyKeyPermissions(name string) *server.Permissions {
	own := ProxyPrefix + ".proxy." + name + ".>"
	return &server.Permissions{
		Publish:   &server.SubjectPermission{Allow: []string{own}},
		Subscribe: &server.SubjectPermission{Allow: []string{own, ProxyInbox + "." + name + ".>"}},
		Response:  &server.ResponsePermission{MaxMsgs: 1, Expires: time.Minute},
	}
}

// proxyPermissions are the rights of a proxy with the shared token. The
// subjects of proxies that have their own active key are denied, so the
// shared token cannot speak for them nor read what is meant for them.
// The list is taken when the connection is made.
func proxyPermissions(keyed []string) *server.Permissions {
	var deny []string
	for _, name := range keyed {
		deny = append(deny, ProxyPrefix+".proxy."+name+".>", ProxyInbox+"."+name+".>")
	}
	return &server.Permissions{
		Publish:   &server.SubjectPermission{Allow: []string{ProxyPrefix + ".>"}, Deny: deny},
		Subscribe: &server.SubjectPermission{Allow: []string{ProxyPrefix + ".>", ProxyInbox + ".>"}, Deny: deny},
		Response:  &server.ResponsePermission{MaxMsgs: 1, Expires: time.Minute},
	}
}

// CronRunsFunc bewaart de runs van beheerde cronjobs van een node.
type CronRunsFunc func(ctx context.Context, nodeID uuid.UUID, runs protocol.CronRuns) error

// SetCronRuns zet wie de runs van beheerde cronjobs bewaart. Zonder krijgt
// de agent geen Ack en houdt hij ze bij.
func (b *Bus) SetCronRuns(fn CronRunsFunc) { b.cronRuns.Store(&fn) }

// Hooks geven berichten van agents door aan de rest van de server. Elk veld
// mag nil zijn.
type Hooks struct {
	// Metrics verwerkt een batch metrics van een node.
	Metrics func(ctx context.Context, nodeID uuid.UUID, m protocol.Metrics) error
	// Changed wordt aangeroepen na elke heartbeat en nieuwe facts.
	Changed func()
	// Sealer keeps the key of the NATS certificate sealed; nil keeps it plain.
	Sealer *sealing.Sealer
}

// Start start NATS op listen (host:poort; poort 0 kiest een vrije poort) en
// verbindt de server er zelf mee.
func Start(ctx context.Context, listen string, pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, hooks Hooks) (*Bus, error) {
	host, portStr, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, fmt.Errorf("NATS-adres %q: %w", listen, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("NATS-poort %q: %w", portStr, err)
	}
	if port == 0 {
		port = server.RANDOM_PORT
	}
	q := store.New(pool)
	if hooks.Sealer != nil {
		hooks.Sealer.AddSweep("server_secrets NATS", hooks.Sealer.SweepServerSecrets(pool, secretKey))
	}
	cert, fingerprint, err := loadOrCreateCert(ctx, q, hooks.Sealer)
	if err != nil {
		return nil, fmt.Errorf("NATS-certificaat: %w", err)
	}
	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		return nil, err
	}
	b := &Bus{
		log: log, pool: pool, q: q, ev: ev, hooks: hooks, fingerprint: fingerprint, cert: cert,
		internalToken: hex.EncodeToString(tok), refused: map[uuid.UUID]time.Time{},
		authed: map[string]map[string]struct{}{}, started: time.Now(),
	}

	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	opts := &server.Options{
		ServerName:                 "clusterforge",
		Host:                       host,
		Port:                       port,
		TLSConfig:                  tlsConfig,
		TLSTimeout:                 5,
		AlwaysEnableNonce:          true,
		CustomClientAuthentication: b,
		NoSigs:                     true,
		MaxPayload:                 1 << 20,
		MaxControlLine:             4096,
		WriteDeadline:              10 * time.Second,
		PingInterval:               30 * time.Second,
		MaxPingsOut:                3,
		// Geen monitoringpoort, geen clustering, geen JetStream (nog niet nodig).
		HTTPPort: 0,
	}
	ns, err := server.NewServer(opts)
	if err != nil {
		return nil, err
	}
	ns.SetLoggerV2(natsLogger{log}, false, false, false)
	go ns.Start()
	if !ns.ReadyForConnections(10 * time.Second) {
		ns.Shutdown()
		return nil, errors.New("NATS-server start niet")
	}
	b.ns = ns

	nc, err := nats.Connect("",
		nats.InProcessServer(ns),
		nats.Token(b.internalToken),
		nats.Name("clusterforge-server"),
		nats.MaxReconnects(-1),
	)
	if err != nil {
		ns.Shutdown()
		return nil, fmt.Errorf("interne NATS-verbinding: %w", err)
	}
	b.nc = nc
	if err := b.subscribe(); err != nil {
		b.Close()
		return nil, err
	}
	log.Info("NATS started", "listen", ns.Addr().String(), "fingerprint", fingerprint)
	return b, nil
}

// Fingerprint is de sha256 van het TLS-certificaat; agents pinnen die.
func (b *Bus) Fingerprint() string { return b.fingerprint }

// Certificate is the TLS certificate of NATS. The server's HTTPS listener
// (CF_TLS_LISTEN) uses it too, so an agent pins one identity.
func (b *Bus) Certificate() tls.Certificate { return b.cert }

// WebPin is the public key pin of that certificate, as an agent and curl
// take it (--fingerprint, --pinnedpubkey sha256//...).
func (b *Bus) WebPin() string {
	if len(b.cert.Certificate) == 0 {
		return ""
	}
	c, err := x509.ParseCertificate(b.cert.Certificate[0])
	if err != nil {
		return ""
	}
	return protocol.PublicKeyPin(c)
}

// Healthy zegt of de ingebouwde NATS-server draait en de eigen verbinding
// van de server open is (backlog 84). Zonder die twee horen de agents niets.
func (b *Bus) Healthy() bool {
	return b != nil && b.ns != nil && b.ns.Running() && b.nc != nil && b.nc.IsConnected()
}

// Port is de poort waarop NATS werkelijk luistert.
func (b *Bus) Port() int {
	if a, ok := b.ns.Addr().(*net.TCPAddr); ok {
		return a.Port
	}
	return 0
}

// Disconnect sluit alle open verbindingen van een agent, bijvoorbeeld na het
// intrekken. Hij komt niet meer binnen omdat de sleutel niet meer geldig is.
func (b *Bus) Disconnect(nkeyPublic string) {
	conns, err := b.ns.Connz(&server.ConnzOptions{User: nkeyPublic, Limit: 100})
	if err != nil {
		b.log.Warn("looking up NATS connections failed", "err", err)
		return
	}
	for _, c := range conns.Conns {
		_ = b.ns.DisconnectClientByID(c.Cid)
	}
}

// Connections telt de open, ingelogde verbindingen met de sleutel van een
// agent. Een verbinding die nog inlogt of geweigerd wordt, telt niet mee.
func (b *Bus) Connections(nkeyPublic string) (int, error) {
	return b.authedConnections(nkeyPublic, "")
}

// authedConnections telt de ingelogde verbindingen van een sleutel, voegt
// add toe als die niet leeg is en vergeet adressen die niet meer open zijn.
func (b *Bus) authedConnections(nkeyPublic, add string) (int, error) {
	conns, err := b.ns.Connz(&server.ConnzOptions{User: nkeyPublic, Limit: 100})
	if err != nil {
		return 0, err
	}
	b.authedMu.Lock()
	defer b.authedMu.Unlock()
	known := b.authed[nkeyPublic]
	live := map[string]struct{}{}
	for _, ci := range conns.Conns {
		addr := net.JoinHostPort(ci.IP, strconv.Itoa(ci.Port))
		if _, ok := known[addr]; ok || addr == add {
			live[addr] = struct{}{}
		}
	}
	if len(live) == 0 {
		delete(b.authed, nkeyPublic)
	} else {
		b.authed[nkeyPublic] = live
	}
	return len(live), nil
}

func (b *Bus) Close() {
	if b.nc != nil {
		_ = b.nc.Drain()
	}
	if b.ns != nil {
		b.ns.Shutdown()
		b.ns.WaitForShutdown()
	}
}

// Check is de authenticatie van NATS; zie de packagebeschrijving.
func (b *Bus) Check(c server.ClientAuthentication) bool {
	if c.Kind() != server.CLIENT {
		return false
	}
	o := c.GetOpts()
	if o.Token != "" {
		if subtle.ConstantTimeCompare([]byte(o.Token), []byte(b.internalToken)) == 1 {
			c.RegisterUser(&server.User{Username: "clusterforge-server"})
			return true
		}
		if fn := b.proxyAuth.Load(); fn != nil && (*fn)(o.Token) {
			var keyed []string
			if kf := b.proxyKeyed.Load(); kf != nil {
				keyed = (*kf)()
			}
			c.RegisterUser(&server.User{Username: ProxyUser, Permissions: proxyPermissions(keyed)})
			return true
		}
		return false
	}
	if o.Nkey == "" || o.Sig == "" || !nkeys.IsValidPublicUserKey(o.Nkey) {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(o.Sig)
	if err != nil {
		if sig, err = base64.StdEncoding.DecodeString(o.Sig); err != nil {
			return false
		}
	}
	pub, err := nkeys.FromPublicKey(o.Nkey)
	if err != nil || pub.Verify(c.GetNonce(), sig) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	agent, err := b.q.GetActiveAgentByNkey(ctx, o.Nkey)
	if err != nil {
		remote := ""
		if ra := c.RemoteAddress(); ra != nil {
			remote = ra.String()
		}
		if fn := b.proxyEnrollAuth.Load(); fn != nil && strings.HasPrefix(o.Name, "cf-monproxy-enroll ") {
			if name, ok := (*fn)(o.Nkey, o.Name); ok {
				c.RegisterUser(&server.User{Username: "cfmon-enroll:" + name, Permissions: proxyEnrollPermissions(name)})
				return true
			}
			b.log.Warn("monitoring proxy refused for enrollment", "nkey", o.Nkey, "remote", remote)
			return false
		}
		if fn := b.proxyKeyAuth.Load(); fn != nil && strings.HasPrefix(o.Name, "cf-monproxy ") {
			if name, ok := (*fn)(o.Nkey, o.Name, remote); ok {
				c.RegisterUser(&server.User{Username: "cfmon:" + name, Permissions: proxyKeyPermissions(name)})
				return true
			}
			b.log.Warn("monitoring proxy refused: unknown, pending or revoked key", "nkey", o.Nkey, "remote", remote)
			return false
		}
		b.log.Warn("agent refused: unknown or revoked key", "nkey", o.Nkey, "remote", remote)
		return false
	}
	if b.secondDuringSandbox(ctx, agent.NodeID, o.Nkey, c.RemoteAddress()) {
		return false
	}
	if ra := c.RemoteAddress(); ra != nil {
		if _, err := b.authedConnections(o.Nkey, ra.String()); err != nil {
			b.log.Warn("looking up NATS connections failed", "err", err)
		}
	}
	last := b.lastHeartbeat(ctx, agent.NodeID)
	c.RegisterUser(&server.User{Username: agent.NodeID.String(), Permissions: agentPermissions(agent.NodeID)})
	go b.noteReconnect(agent.NodeID, last)
	return true
}

// secondDuringSandbox is true als dit een tweede gelijktijdige verbinding
// met de sleutel van een node is terwijl er een sandbox van zijn VM bestaat.
// Die teruggezette kopie draagt dezelfde agent.json; kwam ze binnen, dan
// kreeg ze de commando's van de echte node.
func (b *Bus) secondDuringSandbox(ctx context.Context, nodeID uuid.UUID, nkey string, self net.Addr) bool {
	conns, err := b.ns.Connz(&server.ConnzOptions{User: nkey, Limit: 100})
	if err != nil {
		b.log.Warn("looking up NATS connections failed", "err", err)
		return false
	}
	others := 0
	for _, ci := range conns.Conns {
		// De verbinding die nu inlogt, staat zelf ook in de lijst.
		if self != nil && net.JoinHostPort(ci.IP, strconv.Itoa(ci.Port)) == self.String() {
			continue
		}
		others++
	}
	if others == 0 {
		return false
	}
	active, err := b.q.SandboxActiveForNode(ctx, &nodeID)
	if err != nil {
		// Bij twijfel weigeren: de agent probeert het straks opnieuw.
		b.log.Warn("reading the sandbox register failed; second connection refused", "node", nodeID, "err", err)
		return true
	}
	if !active {
		return false
	}
	remote := ""
	if self != nil {
		remote = self.String()
	}
	b.log.Warn("second agent connection refused during a backup check", "node", nodeID, "remote", remote)
	b.refusedEvent(nodeID, remote)
	return true
}

// refusedEvent schrijft hoogstens één event per node per tien minuten, los
// van de NATS-goroutine.
func (b *Bus) refusedEvent(nodeID uuid.UUID, remote string) {
	b.refusedMu.Lock()
	last, seen := b.refused[nodeID]
	now := time.Now()
	if seen && now.Sub(last) < 10*time.Minute {
		b.refusedMu.Unlock()
		return
	}
	b.refused[nodeID] = now
	b.refusedMu.Unlock()
	if b.ev == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e := events.Event{
			Actor: events.System(), SubjectType: "node", SubjectID: nodeID.String(),
			Action: "backup.sandbox_connection_refused", Payload: map[string]any{"remote": remote},
		}
		if n, err := b.q.GetNode(ctx, nodeID); err == nil {
			e.ClusterID = n.Node.ClusterID
			e.Payload["hostname"] = n.Node.Hostname
		}
		if err := b.ev.Write(ctx, nil, e); err != nil {
			b.log.Warn("writing an event failed", "err", err)
		}
	}()
}

// ResponseExpires is hoe lang een agent mag antwoorden op een verzoek van de
// server. Bug 19/12: dit was 5 minuten, terwijl een deploystap tot 15 minuten
// mag duren (deploy.applyOne). NATS weigerde dan het antwoord ("permissions
// violation for publish to _INBOX") en de server meldde "de agent antwoordde
// niet op tijd" in plaats van de echte fout van de stap. Het moet dus ruim
// langer zijn dan de langste wachttijd van een verzoek.
const ResponseExpires = time.Hour

func agentPermissions(nodeID uuid.UUID) *server.Permissions {
	id := nodeID.String()
	return &server.Permissions{
		Publish: &server.SubjectPermission{Allow: []string{protocol.NodePrefix(id) + ".>"}},
		Subscribe: &server.SubjectPermission{Allow: []string{
			protocol.Subject(id, protocol.SubjectCommands),
			protocol.Subject(id, protocol.SubjectKube),
			protocol.Subject(id, protocol.SubjectDB),
			protocol.Subject(id, protocol.SubjectCron),
			protocol.Subject(id, protocol.SubjectRun),
			protocol.Subject(id, protocol.SubjectCrowdSec),
			protocol.Subject(id, protocol.SubjectFirewall),
			protocol.Subject(id, protocol.SubjectStacks),
			protocol.Subject(id, protocol.SubjectPVE),
			protocol.Subject(id, protocol.SubjectDocker),
			protocol.Subject(id, protocol.SubjectWeb),
			protocol.Subject(id, protocol.SubjectLogs),
			protocol.Subject(id, protocol.SubjectItems),
			protocol.Subject(id, protocol.SubjectWatch),
			protocol.Subject(id, protocol.SubjectConfigBackup),
			protocol.Subject(id, protocol.SubjectWebFiles),
			protocol.Subject(id, protocol.SubjectSecurity),
			protocol.Subject(id, protocol.SubjectConsole),
			protocol.Subject(id, protocol.SubjectConsole) + ".*.in",
			protocol.InboxPrefix(id) + ".>",
		}},
		// Eén antwoord op elk commando, kube-, database- en cronverzoek van de server, naar
		// diens inbox.
		Response: &server.ResponsePermission{MaxMsgs: 1, Expires: ResponseExpires},
	}
}

// natsLogger stuurt de logregels van NATS naar slog.
type natsLogger struct{ log *slog.Logger }

func (l natsLogger) Noticef(format string, v ...any) {
	l.log.Debug("nats: " + fmt.Sprintf(format, v...))
}
func (l natsLogger) Warnf(format string, v ...any) { l.log.Warn("nats: " + fmt.Sprintf(format, v...)) }
func (l natsLogger) Fatalf(format string, v ...any) {
	l.log.Error("nats: " + fmt.Sprintf(format, v...))
}
func (l natsLogger) Errorf(format string, v ...any) { l.log.Warn("nats: " + fmt.Sprintf(format, v...)) }
func (l natsLogger) Debugf(format string, v ...any) {
	l.log.Debug("nats: " + fmt.Sprintf(format, v...))
}
func (l natsLogger) Tracef(string, ...any) {}
