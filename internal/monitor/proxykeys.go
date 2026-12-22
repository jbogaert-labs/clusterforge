package monitor

import (
	"context"
	"encoding/base64"
	"errors"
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
		s.log.Warn("monitoring: proxysleutel opzoeken mislukt", "err", err)
		return "", false
	}
	name, ok := strings.CutPrefix(connName, "cf-monproxy ")
	if !ok || !validProxyName(name) {
		return "", false
	}
	s.notePending(ctx, name, nkey, remote)
	return "", false
}

// notePending keeps an unknown key under a name that has no key yet. A key
// that already waits is never replaced: the administrator compares it with
// the log of the proxy, and refuses it when it is the wrong one.
func (s *Service) notePending(ctx context.Context, name, nkey, remote string) {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM mon_proxy_keys WHERE status = 'pending'`).Scan(&n); err != nil || n >= maxPendingKeys {
		return
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO mon_proxy_keys (name, nkey, status, source, remote, last_seen)
		VALUES ($1, $2, 'pending', 'connect', $3, now())
		ON CONFLICT DO NOTHING`, name, nkey, remote)
	if err != nil {
		s.log.Warn("monitoring: proxysleutel bewaren mislukt", "proxy", name, "err", err)
		return
	}
	if tag.RowsAffected() > 0 {
		s.auditName(ctx, events.System(), "mon_proxy", name, EventProxyKeyPending, map[string]any{"nkey": nkey, "remote": remote})
	}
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
	var cur, status string
	err = s.pool.QueryRow(ctx, `SELECT nkey, status FROM mon_proxy_keys WHERE name = $1`, req.Name).Scan(&cur, &status)
	switch {
	case err == nil && cur == req.NKey && status == "active":
		return EnrollReply{Status: "active"}
	case err == nil && status == "active":
		// Another key holds the name: a reinstalled proxy, or someone with
		// the shared token who wants its checks. The administrator revokes
		// and removes the old key first.
		return EnrollReply{Error: "deze naam heeft al een andere sleutel; trek die eerst in en verwijder hem onder Monitoring → Proxy's"}
	case err == nil && status == "revoked":
		return EnrollReply{Error: "de sleutel van deze proxy is ingetrokken"}
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return EnrollReply{Error: err.Error()}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_proxy_keys (name, nkey, status, source, remote, approved_at, approved_by)
		VALUES ($1, $2, 'active', 'shared-token', $3, now(), 'shared token')
		ON CONFLICT (name) DO UPDATE SET nkey = EXCLUDED.nkey, status = 'active', source = 'shared-token', remote = EXCLUDED.remote,
			approved_at = now(), approved_by = 'shared token', revoked_at = NULL`, req.Name, req.NKey, remote); err != nil {
		return EnrollReply{Error: "sleutel bewaren mislukt"}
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
	} else if _, err := s.pool.Exec(ctx, `UPDATE mon_proxy_keys SET status = 'revoked', revoked_at = now() WHERE name = $1`, name); err != nil {
		return err
	}
	if s.disconnectKey != nil {
		s.disconnectKey(nkey)
	}
	s.auditName(ctx, actor, "mon_proxy", name, EventProxyKeyRevoked, map[string]any{"nkey": nkey})
	return nil
}

// ForgetProxyKey removes a revoked key, so the name can enrol again.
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

// otherProxy is an alive proxy other than not, or "".
func (s *Service) otherProxy(ctx context.Context, not string) string {
	var name string
	_ = s.pool.QueryRow(ctx, `SELECT name FROM mon_proxies WHERE last_seen > now() - $1::interval AND name <> $2 ORDER BY random() LIMIT 1`,
		ProxyDeadAfter.String(), not).Scan(&name)
	return name
}
