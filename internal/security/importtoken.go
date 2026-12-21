package security

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Importsleutels (fase 43b): een pentestsysteem stuurt zelf zijn
// nmap-rapporten naar ClusterForge met een eigen sleutel (cfi_…). De
// sleutel kan alleen rapporten inlezen, niets anders.

// ImportTokenPrefix staat voor elke importsleutel.
const ImportTokenPrefix = "cfi_"

// ImportToken is een sleutel zonder het geheim.
type ImportToken struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	LastUsedIP string     `json:"last_used_ip"`
	Imports    int        `json:"imports"`
	// ExpiresAt: daarna werkt de sleutel niet meer; nil = verloopt niet
	// (backlog 16).
	ExpiresAt *time.Time `json:"expires_at"`
	// RotatedAt: wanneer het geheim voor het laatst vernieuwd werd.
	RotatedAt *time.Time `json:"rotated_at"`
	Expired   bool       `json:"expired"`
	// Limited24h: zoveel aanvragen kregen de voorbije 24 uur 429 (backlog
	// 79); de API vult het in, de database kent het niet.
	Limited24h int `json:"limited_24h"`
	// Rate (backlog 97): normal of high, de rem van de sleutel.
	Rate string `json:"rate"`
	// KnownIPs (backlog 118, 125): adressen waarvandaan de sleutel al kwam,
	// oudste eerst, hoogstens 20.
	KnownIPs []string `json:"known_ips"`
	// Usage14d (backlog 126): aanvragen per dag van de laatste 14 dagen,
	// oudste eerst; de API vult het in.
	Usage14d []int64 `json:"usage_14d,omitempty"`
	// AutoFix: uploads with this key may start the automatic fixes
	// (pentest auto-fix); off by default (security review CF-21).
	AutoFix bool `json:"auto_fix"`
}

// MaxImportTokenDays is de langste geldigheid die je kunt kiezen.
const MaxImportTokenDays = 730

const importCols = `id, name, created_at, last_used_at, last_used_ip, imports, expires_at, rotated_at, rate, known_ips, auto_fix`

func scanImportToken(row pgx.Row, now time.Time) (ImportToken, error) {
	var t ImportToken
	err := row.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.LastUsedAt, &t.LastUsedIP, &t.Imports, &t.ExpiresAt, &t.RotatedAt, &t.Rate, &t.KnownIPs, &t.AutoFix)
	t.Expired = t.ExpiresAt != nil && !now.Before(*t.ExpiresAt)
	return t, err
}

func newImportSecret() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return ImportTokenPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

func expiry(days int) (*time.Time, error) {
	if days < 0 || days > MaxImportTokenDays {
		return nil, &FieldError{"Geldigheid: 0 (verloopt niet) tot 730 dagen."}
	}
	if days == 0 {
		return nil, nil
	}
	t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	return &t, nil
}

func hashImportToken(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}

// ImportTokens geeft de sleutels.
func (s *Service) ImportTokens(ctx context.Context) ([]ImportToken, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+importCols+` FROM security_import_tokens ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportToken{}
	now := time.Now()
	for rows.Next() {
		t, err := scanImportToken(rows, now)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CreateImportToken maakt een sleutel; het geheim komt maar één keer terug.
// days is de geldigheid; 0 = verloopt niet.
func (s *Service) CreateImportToken(ctx context.Context, actor events.Actor, userID *uuid.UUID, name string, days int, rate string) (ImportToken, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "pentest"
	}
	if len(name) > 60 {
		return ImportToken{}, "", &FieldError{"De naam is te lang (hoogstens 60 tekens)."}
	}
	exp, err := expiry(days)
	if err != nil {
		return ImportToken{}, "", err
	}
	if rate, err = importRate(rate); err != nil {
		return ImportToken{}, "", err
	}
	secret, err := newImportSecret()
	if err != nil {
		return ImportToken{}, "", err
	}
	t, err := scanImportToken(s.pool.QueryRow(ctx, `INSERT INTO security_import_tokens (name, token_hash, created_by, expires_at, rate) VALUES ($1, $2, $3, $4, $5)
		RETURNING `+importCols, name, hashImportToken(secret), userID, exp, rate), time.Now())
	if err != nil {
		return ImportToken{}, "", err
	}
	s.event(ctx, actor, "security_import_token", t.ID.String(), nil, "security.import_token_created", map[string]any{"name": name, "days": days, "rate": rate})
	return t, secret, nil
}

// RotateImportToken geeft een sleutel een nieuw geheim (backlog 16): het
// oude werkt meteen niet meer. days zet een nieuwe geldigheid vanaf nu
// (0 = verloopt niet).
func (s *Service) RotateImportToken(ctx context.Context, actor events.Actor, id uuid.UUID, days int) (ImportToken, string, error) {
	exp, err := expiry(days)
	if err != nil {
		return ImportToken{}, "", err
	}
	secret, err := newImportSecret()
	if err != nil {
		return ImportToken{}, "", err
	}
	t, err := scanImportToken(s.pool.QueryRow(ctx, `UPDATE security_import_tokens SET token_hash = $2, expires_at = $3, rotated_at = now()
		WHERE id = $1 RETURNING `+importCols, id, hashImportToken(secret), exp), time.Now())
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportToken{}, "", ErrNotFound
	}
	if err != nil {
		return ImportToken{}, "", err
	}
	s.event(ctx, actor, "security_import_token", id.String(), nil, "security.import_token_rotated", map[string]any{"name": t.Name, "days": days})
	return t, secret, nil
}

// importRate controleert de rem; leeg = normal.
func importRate(rate string) (string, error) {
	switch rate {
	case "":
		return "normal", nil
	case "normal", "high":
		return rate, nil
	}
	return "", &FieldError{"Rem: normal of high."}
}

// UpdateImportToken wijzigt naam (backlog 107), rem (backlog 97) of de
// toestemming voor automatische fixes (CF-21) van een sleutel; nil laat het
// veld staan. Het geheim blijft.
func (s *Service) UpdateImportToken(ctx context.Context, actor events.Actor, id uuid.UUID, name, rate *string, autoFix *bool) (ImportToken, error) {
	var oldName, oldRate string
	var oldFix bool
	if err := s.pool.QueryRow(ctx, `SELECT name, rate, auto_fix FROM security_import_tokens WHERE id = $1`, id).Scan(&oldName, &oldRate, &oldFix); errors.Is(err, pgx.ErrNoRows) {
		return ImportToken{}, ErrNotFound
	} else if err != nil {
		return ImportToken{}, err
	}
	newName, newRate := oldName, oldRate
	if name != nil {
		newName = strings.TrimSpace(*name)
		if newName == "" || len(newName) > 60 {
			return ImportToken{}, &FieldError{"Geef de sleutel een naam van hoogstens 60 tekens."}
		}
	}
	if rate != nil {
		if *rate == "" {
			return ImportToken{}, &FieldError{"Rem: normal of high."}
		}
		r, err := importRate(*rate)
		if err != nil {
			return ImportToken{}, err
		}
		newRate = r
	}
	newFix := oldFix
	if autoFix != nil {
		newFix = *autoFix
	}
	t, err := scanImportToken(s.pool.QueryRow(ctx, `UPDATE security_import_tokens SET name = $2, rate = $3, auto_fix = $4 WHERE id = $1 RETURNING `+importCols,
		id, newName, newRate, newFix), time.Now())
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportToken{}, ErrNotFound
	}
	if err != nil {
		return ImportToken{}, err
	}
	if newName != oldName || newRate != oldRate || newFix != oldFix {
		p := map[string]any{"name": t.Name, "rate": newRate, "auto_fix": newFix}
		if newName != oldName {
			p["old_name"] = oldName
		}
		s.event(ctx, actor, "security_import_token", id.String(), nil, "security.import_token_updated", p)
	}
	return t, nil
}

// RevokeImportToken trekt een sleutel in.
func (s *Service) RevokeImportToken(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name string
	err := s.pool.QueryRow(ctx, `DELETE FROM security_import_tokens WHERE id = $1 RETURNING name`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.event(ctx, actor, "security_import_token", id.String(), nil, "security.import_token_revoked", map[string]any{"name": name})
	return nil
}

// ClearImportTokenIPs wist de gekende adressen van een sleutel (backlog
// 125); het volgende gebruik staat weer als eerste gebruik in het logboek.
func (s *Service) ClearImportTokenIPs(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name string
	var n int
	err := s.pool.QueryRow(ctx, `UPDATE security_import_tokens t SET known_ips = '{}' FROM (SELECT id, cardinality(known_ips) AS n
		FROM security_import_tokens WHERE id = $1 FOR UPDATE) old WHERE t.id = old.id RETURNING t.name, old.n`, id).Scan(&name, &n)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.event(ctx, actor, "security_import_token", id.String(), nil, "security.import_token_known_ips_cleared", map[string]any{"name": name, "count": n})
	return nil
}

// CheckImportToken zoekt de sleutel bij een geheim; ok=false als die niet bestaat.
// Alleen bij count telt het als een import (lezen telt niet).
func (s *Service) CheckImportToken(ctx context.Context, secret, ip string, count bool) (ImportToken, bool, error) {
	if !strings.HasPrefix(secret, ImportTokenPrefix) {
		return ImportToken{}, false, nil
	}
	// Een verlopen sleutel werkt niet en telt niet als gebruikt.
	t, err := scanImportToken(s.pool.QueryRow(ctx, `UPDATE security_import_tokens SET last_used_at = now(), last_used_ip = $2, imports = imports + CASE WHEN $3 THEN 1 ELSE 0 END
		WHERE token_hash = $1 AND (expires_at IS NULL OR expires_at > now()) RETURNING `+importCols, hashImportToken(secret), ip, count), time.Now())
	if errors.Is(err, pgx.ErrNoRows) {
		return ImportToken{}, false, nil
	}
	if err != nil {
		return ImportToken{}, false, err
	}
	return t, true, nil
}
