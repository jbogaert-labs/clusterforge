package monitor

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Every monitoring proxy has its own key (security review CF-06): an NATS
// nkey whose private half never leaves the proxy. With it the proxy may only
// use its own subjects (cf.mon.proxy.<name>.>), so one proxy cannot take
// the checks, credentials or logs meant for another, and an administrator
// can revoke one proxy without touching the others.
//
// Existing proxies only had the shared token. While the shared token is
// still allowed (ProxySecurity.SharedToken), such a proxy registers its own
// key over its token connection on SubjectEnroll and switches to it; the key
// is then active at once. An unknown key that connects without that is kept
// as pending until an administrator approves it. Once every proxy has its
// own key, the administrator turns the shared token off.
//
// A proxy no longer needs the database (CF_DATABASE_URL) for this. The
// server on the same node keeps the NATS certificate and, until the local
// proxy has an active key, a one-time enrollment code in the proxy's state
// directory (RunBootstrap). The proxy connects with its new key on an
// enroll-only connection, hands in the code on SubjectEnrollCode and is
// active at once; the code is then used up. Without a code, the key waits
// for an administrator as before.

// ProxyKey is the key of one proxy as the server knows it.
type ProxyKey struct {
	Name       string     `json:"name"`
	NKey       string     `json:"nkey"`
	Status     string     `json:"status"`
	Source     string     `json:"source"`
	Remote     string     `json:"remote"`
	CreatedAt  time.Time  `json:"created_at"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	ApprovedBy string     `json:"approved_by"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastSeen   *time.Time `json:"last_seen,omitempty"`
}

// ProxySecurity are the sign-in settings of the proxies.
type ProxySecurity struct {
	// SharedToken lets proxies in with the token all proxies share. On for
	// installations that had proxies before own keys existed, so they keep
	// working and can move to their own key; off on a new installation,
	// where proxies enroll with a one-time code. Turn it off once every
	// proxy has its own key: the token is then deleted.
	SharedToken bool `json:"shared_token"`
	// WithoutKey are the alive proxies that still sign in with the shared
	// token (read only). Empty while the token is on: it can be turned off.
	WithoutKey []string `json:"without_key"`
}

const proxySecurityKey = "proxy_security"

// maxPendingKeys limits how many unknown keys the server keeps, so that
// connection attempts cannot fill the table.
const maxPendingKeys = 50

// maxPendingPerAddress is how many of those may come from one address, so
// that one machine cannot keep the others out.
const maxPendingPerAddress = 5

const keyRevoked = "de sleutel van deze proxy is ingetrokken"

// EnrollRequest is what a proxy sends on SubjectEnroll to register its key.
type EnrollRequest struct {
	Name string `json:"name"`
	NKey string `json:"nkey"`
	// Sig is the signature of EnrollMessage(Name, NKey) with the key,
	// base64 (raw URL encoding): proof that the proxy holds it.
	Sig string `json:"sig"`
	// Code is the one-time enrollment code (SubjectEnrollCode).
	Code string `json:"code,omitempty"`
}

// EnrollReply says whether the key is active.
type EnrollReply struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// EnrollMessage is what a proxy signs to register its key.
func EnrollMessage(name, nkey string) []byte {
	return []byte("cf-monproxy enroll\n" + name + "\n" + nkey)
}

// sharedTokenOn caches ProxySecurity.SharedToken; 1 is on, 2 is off, 0 is
// not read yet (on).
type sharedTokenFlag struct{ v atomic.Int32 }

func (f *sharedTokenFlag) on() bool { return f.v.Load() != 2 }
func (f *sharedTokenFlag) set(on bool) {
	if on {
		f.v.Store(1)
	} else {
		f.v.Store(2)
	}
}

// ProxySecuritySettings reads the sign-in settings of the proxies. The
// first time it decides the default once and keeps it: the shared token
// stays on only where proxies already existed.
func (s *Service) ProxySecuritySettings(ctx context.Context) (ProxySecurity, error) {
	st := ProxySecurity{WithoutKey: []string{}}
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, proxySecurityKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mon_proxies)`).Scan(&st.SharedToken); err != nil {
			return st, err
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
			proxySecurityKey, js(ProxySecurity{SharedToken: st.SharedToken})); err != nil {
			return st, err
		}
		err = s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, proxySecurityKey).Scan(&raw)
	}
	if err != nil {
		return st, err
	}
	unjs(raw, &st)
	s.shared.set(st.SharedToken)
	st.WithoutKey, err = s.proxiesWithoutKey(ctx)
	return st, err
}

// proxiesWithoutKey are the alive proxies without an active key of their
// own: they would stop when the shared token is turned off.
func (s *Service) proxiesWithoutKey(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.name FROM mon_proxies p
		WHERE p.last_seen > now() - $1::interval
		AND NOT EXISTS (SELECT 1 FROM mon_proxy_keys k WHERE k.name = p.name AND k.status = 'active')
		ORDER BY p.name`, ProxyDeadAfter.String())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SaveProxySecurity changes the sign-in settings. Turning the shared token
// off is refused while a proxy that is alive has no active key of its own:
// it would stop at once.
func (s *Service) SaveProxySecurity(ctx context.Context, actor events.Actor, st ProxySecurity) (ProxySecurity, error) {
	if !st.SharedToken {
		missing, err := s.proxiesWithoutKey(ctx)
		if err != nil {
			return ProxySecurity{}, err
		}
		if len(missing) > 0 {
			return ProxySecurity{}, invalid("deze proxy's hebben nog geen eigen sleutel: %s; werk ze eerst bij", strings.Join(missing, ", "))
		}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		proxySecurityKey, js(ProxySecurity{SharedToken: st.SharedToken})); err != nil {
		return ProxySecurity{}, err
	}
	s.shared.set(st.SharedToken)
	// Off deletes the token, so a copy of it is worth nothing even when it
	// is turned on again; on makes a new one.
	if err := s.LoadProxyToken(ctx); err != nil {
		return ProxySecurity{}, err
	}
	s.auditName(ctx, actor, "mon_settings", proxySecurityKey, EventProxySecuritySaved, map[string]any{"shared_token": st.SharedToken})
	if !st.SharedToken && s.disconnectShared != nil {
		s.disconnectShared()
	}
	return s.ProxySecuritySettings(ctx)
}

// SetDisconnectShared tells the service how to close the connections that
// came in with the shared token (when it is turned off).
func (s *Service) SetDisconnectShared(fn func()) { s.disconnectShared = fn }

// SetDisconnectKey tells the service how to close the connections of one
// key (after revoking it).
func (s *Service) SetDisconnectKey(fn func(nkey string)) { s.disconnectKey = fn }

// ProxyKeyAuth is the NATS check of a proxy that connects with its own key;
// the signature of the connection nonce is already verified. It gives the
// proxy name for an active key. An unknown key is kept as pending under the
// name the proxy gave (connection name "cf-monproxy <name>"), so an
// administrator can approve it.
func (s *Service) ProxyKeyAuth(nkey, connName, remote string) (string, bool) {
	if s.enabled != nil && !s.enabled() {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var name, status string
	err := s.pool.QueryRow(ctx, `SELECT name, status FROM mon_proxy_keys WHERE nkey = $1`, nkey).Scan(&name, &status)
	if err == nil {
		if status != "active" {
			return "", false
		}
		_, _ = s.pool.Exec(ctx, `UPDATE mon_proxy_keys SET last_seen = now(), remote = $2 WHERE name = $1`, name, remote)
		return name, true
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		s.log.Warn("monitoring: looking up the proxy key failed", "err", err)
		return "", false
	}
	name, ok := strings.CutPrefix(connName, "cf-monproxy ")
	if !ok || !validProxyName(name) {
		return "", false
	}
	if revoked, err := s.proxyKeyRevoked(ctx, nkey); err != nil || revoked {
		return "", false
	}
	s.notePending(ctx, name, nkey, remote)
	return "", false
}

// KeyedProxies lists the proxies with an active own key. The NATS check
// closes their subjects to the shared token.
func (s *Service) KeyedProxies() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := s.pool.Query(ctx, `SELECT name FROM mon_proxy_keys WHERE status = 'active' ORDER BY name`)
	if err != nil {
		s.log.Warn("monitoring: listing proxy keys failed", "err", err)
		return nil
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		s.log.Warn("monitoring: listing proxy keys failed", "err", err)
		return nil
	}
	return names
}

// notePending keeps an unknown key under a name that has no key yet. A key
// that already waits is never replaced: the administrator compares it with
// the log of the proxy, and refuses it when it is the wrong one.
func (s *Service) notePending(ctx context.Context, name, nkey, remote string) {
	host := addressOf(remote)
	// One statement: the counts and the insert see the same rows, and two
	// servers that note a key at once go over the limit by one at most.
	tag, err := s.pool.Exec(ctx, `INSERT INTO mon_proxy_keys (name, nkey, status, source, remote, last_seen)
		SELECT $1, $2, 'pending', 'connect', $3, now()
		FROM (SELECT count(*) AS total, count(*) FILTER (WHERE remote = $3) AS here FROM mon_proxy_keys WHERE status = 'pending') p
		WHERE p.total < $4 AND p.here < $5
		ON CONFLICT DO NOTHING`, name, nkey, host, maxPendingKeys, maxPendingPerAddress)
	if err != nil {
		s.log.Warn("monitoring: saving the proxy key failed", "proxy", name, "err", err)
		return
	}
	if tag.RowsAffected() > 0 {
		s.auditName(ctx, events.System(), "mon_proxy", name, EventProxyKeyPending, map[string]any{"nkey": nkey, "remote": host})
	}
}

// addressOf is the address of a connection without its port.
func addressOf(remote string) string {
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return remote
}

// proxyKeyRevoked says whether a key was revoked before, also when an
// administrator removed it from the list since.
func (s *Service) proxyKeyRevoked(ctx context.Context, nkey string) (bool, error) {
	var revoked bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mon_proxy_revoked_keys WHERE nkey = $1)`, nkey).Scan(&revoked)
	return revoked, err
}

// Enroll registers the key of a proxy that connected with the shared token.
// It is active at once while the shared token is allowed and the name has
// no other active key; otherwise it waits for an administrator.
func (s *Service) Enroll(ctx context.Context, req EnrollRequest, remote string) EnrollReply {
	if !validProxyName(req.Name) || !nkeys.IsValidPublicUserKey(req.NKey) {
		return EnrollReply{Error: "ongeldige naam of sleutel"}
	}
	pub, err := nkeys.FromPublicKey(req.NKey)
	if err != nil {
		return EnrollReply{Error: "ongeldige sleutel"}
	}
	sig, err := base64.RawURLEncoding.DecodeString(req.Sig)
	if err != nil || pub.Verify(EnrollMessage(req.Name, req.NKey), sig) != nil {
		return EnrollReply{Error: "handtekening klopt niet"}
	}
	if !s.shared.on() {
		return EnrollReply{Error: "het gedeelde token is uitgeschakeld"}
	}
	if revoked, err := s.proxyKeyRevoked(ctx, req.NKey); err != nil || revoked {
		return EnrollReply{Error: keyRevoked}
	}
	var cur, status string
	err = s.pool.QueryRow(ctx, `SELECT nkey, status FROM mon_proxy_keys WHERE name = $1`, req.Name).Scan(&cur, &status)
	switch {
	case err == nil && cur == req.NKey && status == "active":
		return EnrollReply{Status: "active"}
	case err == nil && status == "active":
		// Another key holds the name: a reinstalled proxy, or someone with
		// the shared token who wants its checks. That takes an enrollment
		// code, or an administrator who removes the old key first.
		return EnrollReply{Error: "deze naam heeft al een andere sleutel; trek die eerst in en verwijder hem onder Monitoring → Proxy's"}
	case err == nil && status == "revoked":
		return EnrollReply{Error: keyRevoked}
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return EnrollReply{Error: err.Error()}
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO mon_proxy_keys (name, nkey, status, source, remote, approved_at, approved_by)
		VALUES ($1, $2, 'active', 'shared-token', $3, now(), 'shared token')
		ON CONFLICT (name) DO UPDATE SET nkey = EXCLUDED.nkey, status = 'active', source = 'shared-token', remote = EXCLUDED.remote,
			approved_at = now(), approved_by = 'shared token', revoked_at = NULL
		WHERE mon_proxy_keys.status = 'pending'`, req.Name, req.NKey, remote)
	if err != nil {
		return EnrollReply{Error: "sleutel bewaren mislukt"}
	}
	if tag.RowsAffected() == 0 {
		// Another key came in for this name just now.
		return EnrollReply{Error: "deze naam heeft al een andere sleutel; trek die eerst in en verwijder hem onder Monitoring → Proxy's"}
	}
	s.auditName(ctx, events.System(), "mon_proxy", req.Name, EventProxyKeyEnrolled, map[string]any{"nkey": req.NKey, "remote": remote})
	return EnrollReply{Status: "active"}
}

// ListProxyKeys gives the keys of all proxies, pending first.
func (s *Service) ListProxyKeys(ctx context.Context) ([]ProxyKey, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, nkey, status, source, remote, created_at, approved_at, approved_by, revoked_at, last_seen
		FROM mon_proxy_keys ORDER BY status <> 'pending', name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProxyKey{}
	for rows.Next() {
		var k ProxyKey
		if err := rows.Scan(&k.Name, &k.NKey, &k.Status, &k.Source, &k.Remote, &k.CreatedAt, &k.ApprovedAt, &k.ApprovedBy, &k.RevokedAt, &k.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ApproveProxyKey makes the pending key of a proxy active. nkey is the key
// the administrator saw: when another key waits by now, nothing is approved.
func (s *Service) ApproveProxyKey(ctx context.Context, actor events.Actor, name, nkey string) error {
	if nkey == "" {
		return invalid("geef de sleutel die je goedkeurt")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE mon_proxy_keys SET status = 'active', approved_at = now(), approved_by = $2, revoked_at = NULL
		WHERE name = $1 AND status = 'pending' AND nkey = $3`, name, actor.ID, nkey)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return stale("de sleutel van %s die je zag wacht niet meer op goedkeuring; bekijk de lijst opnieuw", name)
	}
	s.auditName(ctx, actor, "mon_proxy", name, EventProxyKeyApproved, map[string]any{"nkey": nkey})
	return nil
}

// RevokeProxyKey revokes the key of a proxy and closes its connections. The
// proxy cannot come back with it; a new key needs approval again. A pending
// key is simply dropped.
func (s *Service) RevokeProxyKey(ctx context.Context, actor events.Actor, name string) error {
	var nkey, status string
	if err := s.pool.QueryRow(ctx, `SELECT nkey, status FROM mon_proxy_keys WHERE name = $1`, name).Scan(&nkey, &status); err != nil {
		return dbErr(err)
	}
	if status == "pending" {
		if _, err := s.pool.Exec(ctx, `DELETE FROM mon_proxy_keys WHERE name = $1 AND status = 'pending'`, name); err != nil {
			return err
		}
	} else if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The key that is there now, in case it changed since.
		if err := tx.QueryRow(ctx, `UPDATE mon_proxy_keys SET status = 'revoked', revoked_at = now() WHERE name = $1 RETURNING nkey`, name).Scan(&nkey); err != nil {
			return dbErr(err)
		}
		return revokeKey(ctx, tx, name, nkey)
	}); err != nil {
		return err
	}
	if s.disconnectKey != nil {
		s.disconnectKey(nkey)
	}
	s.auditName(ctx, actor, "mon_proxy", name, EventProxyKeyRevoked, map[string]any{"nkey": nkey})
	return nil
}

// revokeKey keeps a key as revoked for good.
func revokeKey(ctx context.Context, tx pgx.Tx, name, nkey string) error {
	_, err := tx.Exec(ctx, `INSERT INTO mon_proxy_revoked_keys (nkey, name) VALUES ($1, $2) ON CONFLICT (nkey) DO NOTHING`, nkey, name)
	return err
}

// ForgetProxyKey removes a revoked key from the list, so the name can enrol
// again with a new key. The revoked key itself stays refused.
func (s *Service) ForgetProxyKey(ctx context.Context, actor events.Actor, name string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM mon_proxy_keys WHERE name = $1 AND status = 'revoked'`, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return invalid("alleen een ingetrokken sleutel kan weg")
	}
	s.auditName(ctx, actor, "mon_proxy", name, EventProxyKeyRevoked, map[string]any{"forgotten": true})
	return nil
}

// anyProxy is the subject of one alive proxy for a request any proxy may
// answer (a network sweep, a check of a host without a proxy, log lines to
// write). Proxies with their own key only listen on their own subjects, so
// the server picks one; without a known alive proxy it falls back to the
// queue subject that proxies on the shared token still listen on.
func (s *Service) anyProxy(ctx context.Context, own func(string) string, queue string) string {
	var name string
	err := s.pool.QueryRow(ctx, `SELECT name FROM mon_proxies WHERE last_seen > now() - $1::interval ORDER BY random() LIMIT 1`,
		ProxyDeadAfter.String()).Scan(&name)
	if err != nil || name == "" {
		return queue
	}
	return own(name)
}

// otherProxy is an alive proxy that may take over a check of a host whose
// proxy does not answer, or "". A check can carry credentials of the host,
// so it never leaves a proxy that was chosen by hand, and a host in the
// network of a proxy only goes to another proxy in that same network.
func (s *Service) otherProxy(ctx context.Context, h *engHost) string {
	if h.proxyFixed {
		return ""
	}
	var name string
	_ = s.pool.QueryRow(ctx, `SELECT name FROM mon_proxies WHERE last_seen > now() - $1::interval AND name <> $2
		AND ($3 = '' OR $3 = ANY (networks)) ORDER BY random() LIMIT 1`,
		ProxyDeadAfter.String(), h.proxy, h.proxyNetwork).Scan(&name)
	return name
}
