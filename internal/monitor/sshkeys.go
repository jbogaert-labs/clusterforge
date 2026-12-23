package monitor

import (
	"context"
	"errors"
	"maps"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// SSH host keys of ssh.run targets are kept by the server (security review
// CF-14), not in the memory of each proxy: with every ssh.run check the
// server sends the trusted fingerprint of host:port as params.known_host_key,
// and the proxy refuses any other key. The first key seen is trusted (as
// ssh does on first contact); a different key later raises an event and
// keeps the item in error until an administrator trusts the new key under
// Monitoring → Proxies → SSH host keys. An item can still pin its key with
// params.host_key; then that key is the only one accepted.

// KnownHostKeyParam is the parameter that carries the trusted fingerprint
// to the proxy.
const KnownHostKeyParam = "known_host_key"

// SSHHostKey is the trusted key of one target.
type SSHHostKey struct {
	Target             string     `json:"target"`
	Fingerprint        string     `json:"fingerprint"`
	FirstSeen          time.Time  `json:"first_seen"`
	LastSeen           time.Time  `json:"last_seen"`
	SeenBy             string     `json:"seen_by"`
	ChangedFingerprint string     `json:"changed_fingerprint"`
	ChangedAt          *time.Time `json:"changed_at,omitempty"`
	TrustedBy          string     `json:"trusted_by"`
}

// sshTarget is host:port of an ssh.run check, or "" for another key.
func sshTarget(req CheckRequest) string {
	name, params := ParseKey(req.Key)
	if name != "ssh.run" {
		return ""
	}
	host, port := req.Address, "22"
	if len(params) > 1 && strings.TrimSpace(params[1]) != "" {
		host = strings.TrimSpace(params[1])
	}
	if len(params) > 2 && strings.TrimSpace(params[2]) != "" {
		port = strings.TrimSpace(params[2])
	}
	if host == "" {
		return ""
	}
	return net.JoinHostPort(host, port)
}

// withKnownHostKey adds the trusted key of the target to a copy of the
// parameters, unless the item pins its own key.
func (s *Service) withKnownHostKey(ctx context.Context, req CheckRequest, target string) CheckRequest {
	if target == "" {
		return req
	}
	if pinned, _ := req.Params["host_key"].(string); strings.TrimSpace(pinned) != "" {
		return req
	}
	var fp string
	if err := s.pool.QueryRow(ctx, `SELECT fingerprint FROM mon_ssh_host_keys WHERE target = $1`, target).Scan(&fp); err != nil {
		return req
	}
	params := make(map[string]any, len(req.Params)+1)
	maps.Copy(params, req.Params)
	params[KnownHostKeyParam] = fp
	req.Params = params
	return req
}

// noteHostKey keeps the key a proxy saw: the first one is trusted; a
// different one is noted once as changed, with an event.
func (s *Service) noteHostKey(ctx context.Context, target, fp, proxy string) {
	if target == "" || fp == "" {
		return
	}
	var cur, changed string
	err := s.pool.QueryRow(ctx, `SELECT fingerprint, changed_fingerprint FROM mon_ssh_host_keys WHERE target = $1`, target).Scan(&cur, &changed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, _ = s.pool.Exec(ctx, `INSERT INTO mon_ssh_host_keys (target, fingerprint, seen_by, trusted_by)
			VALUES ($1, $2, $3, 'first contact') ON CONFLICT (target) DO NOTHING`, target, fp, proxy)
	case err != nil:
		s.log.Warn("monitoring: looking up the SSH key failed", "target", target, "err", err)
	case cur == fp:
		_, _ = s.pool.Exec(ctx, `UPDATE mon_ssh_host_keys SET last_seen = now(), seen_by = $2 WHERE target = $1`, target, proxy)
	case changed != fp:
		_, _ = s.pool.Exec(ctx, `UPDATE mon_ssh_host_keys SET changed_fingerprint = $2, changed_at = now() WHERE target = $1`, target, fp)
		s.auditName(ctx, events.System(), "mon_ssh_host_key", target, EventSSHHostKeyChanged,
			map[string]any{"trusted": cur, "seen": fp, "proxy": proxy})
	}
}

// ListSSHHostKeys gives the kept keys, changed ones first.
func (s *Service) ListSSHHostKeys(ctx context.Context) ([]SSHHostKey, error) {
	rows, err := s.pool.Query(ctx, `SELECT target, fingerprint, first_seen, last_seen, seen_by, changed_fingerprint, changed_at, trusted_by
		FROM mon_ssh_host_keys ORDER BY changed_fingerprint = '', target`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SSHHostKey{}
	for rows.Next() {
		var k SSHHostKey
		if err := rows.Scan(&k.Target, &k.Fingerprint, &k.FirstSeen, &k.LastSeen, &k.SeenBy, &k.ChangedFingerprint, &k.ChangedAt, &k.TrustedBy); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// TrustSSHHostKey trusts the changed key of a target. fingerprint is the
// one the administrator saw: when the target showed another key since then,
// nothing is trusted.
func (s *Service) TrustSSHHostKey(ctx context.Context, actor events.Actor, target, fingerprint string) error {
	if fingerprint == "" {
		return invalid("geef de vingerafdruk die je vertrouwt")
	}
	var old, fp string
	err := s.pool.QueryRow(ctx, `SELECT fingerprint, changed_fingerprint FROM mon_ssh_host_keys WHERE target = $1`, target).Scan(&old, &fp)
	if err != nil {
		return dbErr(err)
	}
	if fp == "" {
		return invalid("de SSH-sleutel van %s is niet veranderd", target)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE mon_ssh_host_keys SET fingerprint = changed_fingerprint, changed_fingerprint = '', changed_at = NULL,
		trusted_by = $2, first_seen = now() WHERE target = $1 AND changed_fingerprint = $3`, target, actor.ID, fingerprint)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return stale("%s toont intussen een andere SSH-sleutel; bekijk de lijst opnieuw", target)
	}
	s.auditName(ctx, actor, "mon_ssh_host_key", target, EventSSHHostKeyTrusted, map[string]any{"old": old, "new": fingerprint})
	return nil
}

// ForgetSSHHostKey removes the key of a target: the next key seen is
// trusted again.
func (s *Service) ForgetSSHHostKey(ctx context.Context, actor events.Actor, target string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM mon_ssh_host_keys WHERE target = $1`, target)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.auditName(ctx, actor, "mon_ssh_host_key", target, EventSSHHostKeyTrusted, map[string]any{"forgotten": true})
	return nil
}
