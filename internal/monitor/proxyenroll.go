package monitor

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Enrollment without database access (security review CF-06). The server
// writes two files into the state directory of the proxy on its own node
// (CF_MON_BOOTSTRAP_DIR on the server, the same directory as
// CF_MON_STATE_DIR of the proxy):
//
//   - nats.pem: the certificate of the server's NATS, public, so the proxy
//     can pin it;
//   - enroll.code: a one-time code, valid for EnrollCodeTTL, only while the
//     proxy that last enrolled there (enrolled, written by the proxy) has
//     no active key.
//
// The server keeps only the SHA-256 of a code (mon_settings key
// proxy_enroll_codes); a code works once.

const (
	// EnrollCodeFile, EnrolledFile and NATSCertFile are the file names in
	// the state directory of the proxy.
	EnrollCodeFile = "enroll.code"
	EnrolledFile   = "enrolled"
	NATSCertFile   = "nats.pem"

	// EnrollCodeTTL is how long an enrollment code works.
	EnrollCodeTTL = 24 * time.Hour
	// enrollCodeRenew is the age at which the server writes a new code, so
	// a proxy never finds one that is about to expire.
	enrollCodeRenew = 12 * time.Hour

	enrollCodesKey = "proxy_enroll_codes"
	maxEnrollCodes = 20
)

// enrollNow is the clock of the enrollment codes; tests move it.
var enrollNow = time.Now

type enrollCode struct {
	Hash    string    `json:"hash"`
	Expires time.Time `json:"expires"`
}

func codeHash(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

// NewEnrollCode makes a one-time enrollment code and keeps its hash.
func (s *Service) NewEnrollCode(ctx context.Context) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(b)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		codes, err := lockEnrollCodes(ctx, tx)
		if err != nil {
			return err
		}
		now := enrollNow()
		keep := []enrollCode{}
		for _, c := range codes {
			if c.Expires.After(now) {
				keep = append(keep, c)
			}
		}
		keep = append(keep, enrollCode{Hash: codeHash(code), Expires: now.Add(EnrollCodeTTL)})
		if len(keep) > maxEnrollCodes {
			keep = keep[len(keep)-maxEnrollCodes:]
		}
		return saveEnrollCodes(ctx, tx, keep)
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// useEnrollCode uses up a valid code; false if it is unknown or expired.
func (s *Service) useEnrollCode(ctx context.Context, code string) (bool, error) {
	if code == "" {
		return false, nil
	}
	want := codeHash(code)
	used := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		codes, err := lockEnrollCodes(ctx, tx)
		if err != nil {
			return err
		}
		now := enrollNow()
		keep := []enrollCode{}
		for _, c := range codes {
			switch {
			case !c.Expires.After(now):
			case !used && subtle.ConstantTimeCompare([]byte(c.Hash), []byte(want)) == 1:
				used = true
			default:
				keep = append(keep, c)
			}
		}
		return saveEnrollCodes(ctx, tx, keep)
	})
	return used, err
}

func lockEnrollCodes(ctx context.Context, tx pgx.Tx) ([]enrollCode, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, '[]') ON CONFLICT (key) DO NOTHING`, enrollCodesKey); err != nil {
		return nil, err
	}
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1 FOR UPDATE`, enrollCodesKey).Scan(&raw); err != nil {
		return nil, err
	}
	var codes []enrollCode
	unjs(raw, &codes)
	return codes, nil
}

func saveEnrollCodes(ctx context.Context, tx pgx.Tx, codes []enrollCode) error {
	_, err := tx.Exec(ctx, `UPDATE mon_settings SET value = $2 WHERE key = $1`, enrollCodesKey, js(codes))
	return err
}

var errKeyRevoked = errors.New(keyRevoked)

// EnrollWithCode registers the key of a new proxy that hands in a one-time
// enrollment code. It does not need the shared token: the code is the proof
// that the proxy runs where the server put the code.
func (s *Service) EnrollWithCode(ctx context.Context, req EnrollRequest, remote string) EnrollReply {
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
	if revoked, err := s.proxyKeyRevoked(ctx, req.NKey); err != nil || revoked {
		return EnrollReply{Error: keyRevoked}
	}
	var cur, status string
	err = s.pool.QueryRow(ctx, `SELECT nkey, status FROM mon_proxy_keys WHERE name = $1`, req.Name).Scan(&cur, &status)
	switch {
	case err == nil && cur == req.NKey && status == "active":
		return EnrollReply{Status: "active"}
	case err == nil && status == "revoked":
		return EnrollReply{Error: keyRevoked}
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return EnrollReply{Error: err.Error()}
	}
	ok, err := s.useEnrollCode(ctx, req.Code)
	if err != nil {
		return EnrollReply{Error: "inschrijfcode controleren mislukt"}
	}
	if !ok {
		return EnrollReply{Error: "inschrijfcode onbekend, verlopen of al gebruikt"}
	}
	// The code proves that this is the reinstalled proxy of that name, so its
	// new key takes the place of the old one, which stays refused.
	old := ""
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var nkey, status string
		err := tx.QueryRow(ctx, `SELECT nkey, status FROM mon_proxy_keys WHERE name = $1 FOR UPDATE`, req.Name).Scan(&nkey, &status)
		switch {
		case err == nil && status == "revoked":
			return errKeyRevoked
		case err == nil && status == "active" && nkey != req.NKey:
			old = nkey
			if err := revokeKey(ctx, tx, req.Name, nkey); err != nil {
				return err
			}
		case err != nil && !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO mon_proxy_keys (name, nkey, status, source, remote, approved_at, approved_by)
			VALUES ($1, $2, 'active', 'enroll-code', $3, now(), 'enroll code')
			ON CONFLICT (name) DO UPDATE SET nkey = EXCLUDED.nkey, status = 'active', source = 'enroll-code', remote = EXCLUDED.remote,
				approved_at = now(), approved_by = 'enroll code', revoked_at = NULL
			WHERE mon_proxy_keys.status <> 'revoked'`, req.Name, req.NKey, remote)
		if err == nil && tag.RowsAffected() == 0 {
			err = errKeyRevoked
		}
		return err
	})
	if errors.Is(err, errKeyRevoked) {
		return EnrollReply{Error: keyRevoked}
	}
	if err != nil {
		return EnrollReply{Error: "sleutel bewaren mislukt"}
	}
	payload := map[string]any{"nkey": req.NKey, "remote": remote, "via": "enroll code"}
	if old != "" {
		payload["replaced"] = old
		if s.disconnectKey != nil {
			s.disconnectKey(old)
		}
	}
	s.auditName(ctx, events.System(), "mon_proxy", req.Name, EventProxyKeyEnrolled, payload)
	return EnrollReply{Status: "active"}
}

// ProxyEnrollAuth is the NATS check of an enroll-only connection: an
// unknown key with the connection name "cf-monproxy-enroll <name>". It may
// only hand in an enrollment code. A new or pending key may; a revoked key
// or a key that is already active (it signs in normally) may not.
func (s *Service) ProxyEnrollAuth(nkey, connName string) (string, bool) {
	if s.enabled != nil && !s.enabled() {
		return "", false
	}
	name, ok := strings.CutPrefix(connName, "cf-monproxy-enroll ")
	if !ok || !validProxyName(name) {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var status string
	err := s.pool.QueryRow(ctx, `SELECT status FROM mon_proxy_keys WHERE nkey = $1`, nkey).Scan(&status)
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && status == "pending":
		revoked, err := s.proxyKeyRevoked(ctx, nkey)
		return name, err == nil && !revoked
	}
	return "", false
}

// RunBootstrap keeps the NATS certificate and, while needed, an enrollment
// code in dir, the state directory of the proxy on this node. It returns
// when ctx ends. An empty dir does nothing.
func (s *Service) RunBootstrap(ctx context.Context, dir string) {
	if dir == "" {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if s.enabled == nil || s.enabled() {
			if err := s.BootstrapOnce(ctx, dir); err != nil {
				s.log.Warn("monitoring: inschrijving van de lokale proxy voorbereiden mislukt", "dir", dir, "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// BootstrapOnce writes the NATS certificate into dir and, while the proxy
// there has no active key, a fresh enrollment code. On a ClusterForge HA
// node the monitoring unit runs it before the proxy starts (subcommand
// monproxy-bootstrap), since the server runs on one node only.
func (s *Service) BootstrapOnce(ctx context.Context, dir string) error {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return errors.New("map bestaat niet")
	}
	var cert []byte
	if err := s.pool.QueryRow(ctx, `SELECT value FROM server_secrets WHERE name = $1`, NATSCertSecret).Scan(&cert); err != nil {
		return err
	}
	if cur, _ := os.ReadFile(filepath.Join(dir, NATSCertFile)); !bytes.Equal(cur, cert) {
		if err := writeFileAtomic(dir, NATSCertFile, cert, 0o644); err != nil {
			return err
		}
	}
	codePath := filepath.Join(dir, EnrollCodeFile)
	if name, err := os.ReadFile(filepath.Join(dir, EnrolledFile)); err == nil {
		var status string
		err := s.pool.QueryRow(ctx, `SELECT status FROM mon_proxy_keys WHERE name = $1`, strings.TrimSpace(string(name))).Scan(&status)
		if err == nil && status == "active" {
			if err := os.Remove(codePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
	}
	if st, err := os.Stat(codePath); err == nil && enrollNow().Sub(st.ModTime()) < enrollCodeRenew {
		return nil
	}
	code, err := s.NewEnrollCode(ctx)
	if err != nil {
		return err
	}
	return writeFileAtomic(dir, EnrollCodeFile, []byte(code+"\n"), 0o600)
}

// writeFileAtomic writes name in dir through a temporary file, so the proxy
// never reads half a file.
func writeFileAtomic(dir, name string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}
