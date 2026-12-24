package zoneopt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/cloudflare"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
)

var tokenAAD = []byte("zoneopt:api_token")

// ScanEvery is how often the plugin reads the zone by itself.
const ScanEvery = 24 * time.Hour

// FieldError is an input or precondition error the page shows as it is.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Service is the plugin.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	Box  *secrets.Box
	Net  *Net
	HTTP *http.Client
	// API is the base of the Cloudflare API; tests set their own.
	API string
	// Enabled says whether the plugin is on; nil = on.
	Enabled func() bool
	Now     func() time.Time
	// NewProvider builds the provider; tests replace it.
	NewProvider func(ctx context.Context, st Settings, token string) (Provider, error)

	mu sync.Mutex
}

// NewService creates the plugin.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, box *secrets.Box) *Service {
	s := &Service{pool: pool, ev: ev, log: log, Box: box, Net: NewNet(),
		HTTP: &http.Client{Timeout: 30 * time.Second}, API: cloudflare.DefaultAPI, Now: time.Now}
	s.NewProvider = s.cloudflareProvider
	return s
}

func (s *Service) on() bool { return s.Enabled == nil || s.Enabled() }

// Settings are the plugin settings.
type Settings struct {
	Provider string `json:"provider"`
	// Zone: empty = the domain of the publication.
	Zone          string   `json:"zone"`
	EffectiveZone string   `json:"effective_zone"`
	HasToken      bool     `json:"has_token"`
	CAAIssuers    []string `json:"caa_issuers"`
	DMARCReport   string   `json:"dmarc_report"`

	tokenEnc []byte
	tokenKey string
}

// Settings reads the settings.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var st Settings
	var domain string
	err := s.pool.QueryRow(ctx, `SELECT z.provider, z.zone, z.token_enc, z.token_key_id, z.caa_issuers, z.dmarc_report,
		coalesce((SELECT domain FROM publish_settings LIMIT 1), '')
		FROM zoneopt_settings z`).Scan(&st.Provider, &st.Zone, &st.tokenEnc, &st.tokenKey, &st.CAAIssuers, &st.DMARCReport, &domain)
	if err != nil {
		return st, err
	}
	st.HasToken = len(st.tokenEnc) > 0
	st.EffectiveZone = st.Zone
	if st.EffectiveZone == "" {
		st.EffectiveZone = strings.ToLower(domain)
	}
	return st, nil
}

// SettingsInput is what the page saves.
type SettingsInput struct {
	Zone        string   `json:"zone"`
	CAAIssuers  []string `json:"caa_issuers"`
	DMARCReport string   `json:"dmarc_report"`
	// Token: empty = unchanged; ClearToken removes it.
	Token      string `json:"token,omitempty"`
	ClearToken bool   `json:"clear_token,omitempty"`
}

var hostRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// SaveSettings stores the settings (audit zoneopt.settings_changed).
func (s *Service) SaveSettings(ctx context.Context, actor events.Actor, user *uuid.UUID, in SettingsInput) (Settings, error) {
	cur, err := s.Settings(ctx)
	if err != nil {
		return cur, err
	}
	in.Zone = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Zone), "."))
	if in.Zone != "" && !hostRE.MatchString(in.Zone) {
		return cur, &FieldError{"de zone is geen geldige domeinnaam"}
	}
	issuers := []string{}
	for _, ca := range in.CAAIssuers {
		ca = strings.ToLower(strings.TrimSpace(ca))
		if ca == "" || slices.Contains(issuers, ca) {
			continue
		}
		if !hostRE.MatchString(ca) {
			return cur, &FieldError{fmt.Sprintf("%q is geen domeinnaam van een certificaatautoriteit", ca)}
		}
		issuers = append(issuers, ca)
	}
	if len(issuers) == 0 {
		return cur, &FieldError{"geef minstens één certificaatautoriteit voor CAA (bijvoorbeeld letsencrypt.org)"}
	}
	in.DMARCReport = strings.TrimSpace(in.DMARCReport)
	if in.DMARCReport != "" {
		if a, err := mail.ParseAddress(in.DMARCReport); err != nil || a.Address != in.DMARCReport {
			return cur, &FieldError{"het adres voor DMARC-rapporten is geen geldig e-mailadres"}
		}
	}
	enc, key := cur.tokenEnc, cur.tokenKey
	if t := strings.TrimSpace(in.Token); t != "" {
		if strings.ContainsAny(t, " \r\n") || len(t) > 256 {
			return cur, &FieldError{"dat lijkt geen API-token"}
		}
		if s.Box == nil {
			return cur, &FieldError{"de server heeft geen masterkey (CF_MASTER_KEY), dus hij kan geen token bewaren"}
		}
		enc, key = s.Box.Seal([]byte(t), tokenAAD), s.Box.KeyID
	}
	if in.ClearToken {
		enc, key = nil, ""
	}
	if _, err := s.pool.Exec(ctx, `UPDATE zoneopt_settings SET zone = $1, caa_issuers = $2, dmarc_report = $3, token_enc = $4,
		token_key_id = $5, updated_at = now(), updated_by = $6`,
		in.Zone, issuers, in.DMARCReport, enc, key, user); err != nil {
		return cur, err
	}
	s.event(ctx, actor, "zoneopt.settings_changed", map[string]any{
		"zone": in.Zone, "caa_issuers": issuers, "token_changed": in.Token != "" || in.ClearToken,
	})
	return s.Settings(ctx)
}

func (s *Service) event(ctx context.Context, actor events.Actor, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, Action: action, SubjectType: "plugin", SubjectID: Plugin, Payload: payload}); err != nil {
		s.log.Warn("zoneopt: writing the audit log failed", "err", err)
	}
}

func (s *Service) cloudflareProvider(ctx context.Context, st Settings, token string) (Provider, error) {
	c := &cloudflare.Client{Base: s.API, Token: token, HTTP: s.HTTP}
	// Looked up every time: without a zone of its own the plugin follows the
	// domain of the publication, and a kept ID would stay with the old one.
	zid, err := c.ZoneID(ctx, st.EffectiveZone)
	if err != nil {
		return nil, err
	}
	return &Cloudflare{C: c, ZoneID: zid}, nil
}

// provider opens the token and builds the provider and its environment.
func (s *Service) provider(ctx context.Context) (Provider, Env, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, Env{}, err
	}
	if !st.HasToken {
		return nil, Env{}, &FieldError{"nog geen API-token: vul een token met alleen leesrechten in om te beginnen"}
	}
	if st.EffectiveZone == "" {
		return nil, Env{}, &FieldError{"geen zone: vul het domein van de publicatie in, of de zone hier"}
	}
	if s.Box == nil {
		return nil, Env{}, errors.New("het token is niet te lezen zonder masterkey")
	}
	b, err := s.Box.Open(st.tokenEnc, tokenAAD, st.tokenKey)
	if err != nil {
		return nil, Env{}, errors.New("het token is niet te ontsleutelen (is CF_MASTER_KEY veranderd?); vul het opnieuw in")
	}
	p, err := s.NewProvider(ctx, st, string(b))
	if err != nil {
		return nil, Env{}, err
	}
	env := Env{Zone: st.EffectiveZone, Issuers: st.CAAIssuers, DMARCReport: st.DMARCReport, Net: s.Net}
	if env.Names, err = s.names(ctx, env.Zone); err != nil {
		return nil, Env{}, err
	}
	if env.Origins, err = s.origins(ctx); err != nil {
		return nil, Env{}, err
	}
	return p, env, nil
}

// names are the published names inside the zone.
func (s *Service) names(ctx context.Context, zone string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT lower(domain) FROM publish_hosts WHERE domain <> '' ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil && cloudflare.Under(n, zone) && !strings.HasPrefix(n, "*.") {
			out = append(out, n)
		}
	}
	return out, rows.Err()
}

// origins are the nodes of the reverse proxy (NPM) with their address.
func (s *Service) origins(ctx context.Context) ([]Origin, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT n.hostname, host(n.primary_ip)
		FROM publish_settings p
		JOIN nodes n ON n.cluster_id = p.npm_cluster_id OR n.id = p.npm_node_id
		WHERE n.primary_ip IS NOT NULL
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Origin{}
	for rows.Next() {
		var o Origin
		if err := rows.Scan(&o.Host, &o.Addr); err != nil {
			return nil, err
		}
		if net.ParseIP(o.Addr) != nil {
			out = append(out, o)
		}
	}
	return out, rows.Err()
}

// Scan reads the zone and stores the result. It changes nothing at the
// provider.
func (s *Service) Scan(ctx context.Context) ([]Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanLocked(ctx)
}

func (s *Service) scanLocked(ctx context.Context) ([]Item, error) {
	p, env, err := s.provider(ctx)
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE zoneopt_settings SET scan_error = $1, scanned_at = now()`, err.Error())
		return nil, err
	}
	items, err := p.Scan(ctx, env)
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE zoneopt_settings SET scan_error = $1, scanned_at = now()`, err.Error())
		return nil, err
	}
	b, _ := json.Marshal(items)
	_, err = s.pool.Exec(ctx, `UPDATE zoneopt_settings SET scan = $1, scan_zone = $2, scan_error = '', scanned_at = now()`, b, env.Zone)
	return items, err
}

// Change is one applied item.
type Change struct {
	ID           uuid.UUID  `json:"id"`
	Provider     string     `json:"provider"`
	Zone         string     `json:"zone"`
	Item         string     `json:"item"`
	CurrentValue string     `json:"current_value"`
	NewValue     string     `json:"new_value"`
	AppliedAt    time.Time  `json:"applied_at"`
	AppliedBy    string     `json:"applied_by,omitempty"`
	VerifyState  string     `json:"verify_state"`
	VerifyDetail []string   `json:"verify_detail"`
	VerifiedAt   *time.Time `json:"verified_at,omitempty"`
	RevertedAt   *time.Time `json:"reverted_at,omitempty"`
	RevertedBy   string     `json:"reverted_by,omitempty"`

	before, after json.RawMessage
}

const changeCols = `c.id, c.provider, c.zone, c.item, c.current_value, c.new_value, c.applied_at, coalesce(ua.username, ''),
	c.verify_state, c.verify_detail, c.verified_at, c.reverted_at, coalesce(ur.username, ''), c.before, c.after`

const changeFrom = ` FROM zoneopt_changes c LEFT JOIN users ua ON ua.id = c.applied_by LEFT JOIN users ur ON ur.id = c.reverted_by`

func scanChange(row pgx.Row) (Change, error) {
	var c Change
	err := row.Scan(&c.ID, &c.Provider, &c.Zone, &c.Item, &c.CurrentValue, &c.NewValue, &c.AppliedAt, &c.AppliedBy,
		&c.VerifyState, &c.VerifyDetail, &c.VerifiedAt, &c.RevertedAt, &c.RevertedBy, &c.before, &c.after)
	return c, err
}

// of says whether the change was made in the zone and at the provider that are
// set now; anything else cannot be checked or reverted through them.
func (c Change) of(p Provider, env Env) bool { return c.Provider == p.Key() && c.Zone == env.Zone }

var errOtherZone = &FieldError{"deze wijziging hoort bij een andere zone of provider dan nu ingesteld"}

// ErrNotFound means the change does not exist.
var ErrNotFound = errors.New("niet gevonden")

func (s *Service) change(ctx context.Context, id uuid.UUID) (Change, error) {
	c, err := scanChange(s.pool.QueryRow(ctx, `SELECT `+changeCols+changeFrom+` WHERE c.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// Apply sets one item to its proposed value after an administrator approved
// it. The zone is read again first: only an item that is still a proposal
// with the same proposed value is applied, so a stale page never applies
// something else than what was shown.
func (s *Service) Apply(ctx context.Context, user uuid.UUID, key, proposed string) (Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, env, err := s.provider(ctx)
	if err != nil {
		return Change{}, err
	}
	items, err := p.Scan(ctx, env)
	if err != nil {
		return Change{}, err
	}
	i := slices.IndexFunc(items, func(it Item) bool { return it.Key == key })
	if i < 0 {
		return Change{}, &FieldError{"onbekend onderdeel"}
	}
	it := items[i]
	if it.State != StateProposal {
		return Change{}, &FieldError{"dit onderdeel heeft geen voorstel (meer); kijk de zone opnieuw na"}
	}
	if it.Proposed != proposed {
		return Change{}, &FieldError{"het voorstel is intussen veranderd; kijk het opnieuw na voor je het toepast"}
	}
	// From here on the page may close: a change at the provider without a
	// row here could not be reverted.
	ctx = context.WithoutCancel(ctx)
	before, after, err := p.Apply(ctx, env, it)
	if err != nil {
		return Change{}, err
	}
	var id uuid.UUID
	if err := s.pool.QueryRow(ctx, `INSERT INTO zoneopt_changes (provider, zone, item, current_value, new_value, before, after, applied_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		p.Key(), env.Zone, key, it.Current, it.Proposed, before, after, user).Scan(&id); err != nil {
		return Change{}, err
	}
	s.event(ctx, events.User(user), "zoneopt.applied", map[string]any{
		"provider": p.Key(), "zone": env.Zone, "item": key, "from": it.Current, "to": it.Proposed,
	})
	s.verifyLocked(ctx, p, env, id)
	_, _ = s.scanLocked(ctx)
	return s.change(ctx, id)
}

// Revert undoes an applied change.
func (s *Service) Revert(ctx context.Context, user uuid.UUID, id uuid.UUID) (Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.change(ctx, id)
	if err != nil {
		return c, err
	}
	if c.RevertedAt != nil {
		return c, &FieldError{"deze wijziging is al teruggedraaid"}
	}
	p, env, err := s.provider(ctx)
	if err != nil {
		return c, err
	}
	if !c.of(p, env) {
		return c, errOtherZone
	}
	ctx = context.WithoutCancel(ctx)
	if err := p.Revert(ctx, env, c.Item, c.before, c.after); err != nil {
		if errors.Is(err, ErrDSStillPublished) || errors.Is(err, ErrNotApplicable) {
			return c, &FieldError{err.Error()}
		}
		return c, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE zoneopt_changes SET reverted_at = now(), reverted_by = $2 WHERE id = $1`, id, user); err != nil {
		return c, err
	}
	s.event(ctx, events.User(user), "zoneopt.reverted", map[string]any{
		"provider": c.Provider, "zone": c.Zone, "item": c.Item, "from": c.NewValue, "to": c.CurrentValue,
	})
	_, _ = s.scanLocked(ctx)
	return s.change(ctx, id)
}

// Verify checks an applied change again from the outside.
func (s *Service) Verify(ctx context.Context, id uuid.UUID) (Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.change(ctx, id)
	if err != nil {
		return c, err
	}
	p, env, err := s.provider(ctx)
	if err != nil {
		return c, err
	}
	if !c.of(p, env) {
		return c, errOtherZone
	}
	s.verifyLocked(ctx, p, env, id)
	return s.change(ctx, id)
}

func (s *Service) verifyLocked(ctx context.Context, p Provider, env Env, id uuid.UUID) {
	c, err := s.change(ctx, id)
	if err != nil || c.RevertedAt != nil || !c.of(p, env) {
		return
	}
	v := p.Verify(ctx, env, c.Item, c.after)
	state := "ok"
	if !v.OK {
		state = "pending"
		if s.Now().Sub(c.AppliedAt) > Grace(c.Item) {
			state = "failed"
		}
	}
	if v.Detail == nil {
		v.Detail = []string{}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE zoneopt_changes SET verify_state = $2, verify_detail = $3, verified_at = now() WHERE id = $1`,
		id, state, v.Detail); err != nil {
		s.log.Warn("zoneopt: storing the verification failed", "err", err)
		return
	}
	if state == "failed" && c.VerifyState != "failed" {
		s.event(ctx, events.System(), "zoneopt.verify_failed", map[string]any{
			"provider": c.Provider, "zone": c.Zone, "item": c.Item, "detail": strings.Join(v.Detail, "; "),
		})
	}
}

// Tick reads the zone once a day and verifies recent changes that are not
// confirmed yet.
func (s *Service) Tick(ctx context.Context) {
	if !s.on() || !s.mu.TryLock() {
		return
	}
	defer s.mu.Unlock()
	st, err := s.Settings(ctx)
	if err != nil || !st.HasToken {
		return
	}
	var at *time.Time
	_ = s.pool.QueryRow(ctx, `SELECT scanned_at FROM zoneopt_settings`).Scan(&at)
	if at == nil || s.Now().Sub(*at) >= ScanEvery {
		if _, err := s.scanLocked(ctx); err != nil {
			s.log.Warn("zoneopt: reading the zone failed", "err", err)
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM zoneopt_changes
		WHERE reverted_at IS NULL AND verify_state = 'pending' AND applied_at > now() - interval '8 days'`)
	if err != nil {
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil || len(ids) == 0 {
		return
	}
	p, env, err := s.provider(ctx)
	if err != nil {
		return
	}
	for _, id := range ids {
		s.verifyLocked(ctx, p, env, id)
	}
}

// Loop runs while the server runs.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	s.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
		}
	}
}

// View is what the page shows.
type View struct {
	Settings  Settings   `json:"settings"`
	Items     []Item     `json:"items"`
	ScanZone  string     `json:"scan_zone"`
	ScanError string     `json:"scan_error,omitempty"`
	ScannedAt *time.Time `json:"scanned_at,omitempty"`
	Changes   []Change   `json:"changes"`
	Names     int        `json:"names"`
	Origins   []Origin   `json:"origins"`
}

// View reads the page.
func (s *Service) View(ctx context.Context) (View, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Settings: st, Items: []Item{}, Changes: []Change{}}
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT scan, scan_zone, scan_error, scanned_at FROM zoneopt_settings`).
		Scan(&raw, &v.ScanZone, &v.ScanError, &v.ScannedAt); err != nil {
		return v, err
	}
	_ = json.Unmarshal(raw, &v.Items)
	if v.Items == nil {
		v.Items = []Item{}
	}
	rows, err := s.pool.Query(ctx, `SELECT `+changeCols+changeFrom+` ORDER BY c.applied_at DESC LIMIT 50`)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return v, err
		}
		v.Changes = append(v.Changes, c)
	}
	if err := rows.Err(); err != nil {
		return v, err
	}
	names, err := s.names(ctx, st.EffectiveZone)
	if err != nil {
		return v, err
	}
	v.Names = len(names)
	if v.Origins, err = s.origins(ctx); err != nil {
		return v, err
	}
	return v, nil
}
