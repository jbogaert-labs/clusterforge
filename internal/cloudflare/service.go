package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

var tokenAAD = []byte("cloudflare:api_token")

const (
	// RangesEvery: zo vaak haalt ClusterForge de reeksen op.
	RangesEvery = 24 * time.Hour
	// RecordsEvery: zo vaak kijkt het de gepubliceerde namen na.
	RecordsEvery = 6 * time.Hour
	// RealIPEvery: zo vaak zet het de real_ip opnieuw, ook zonder wijziging
	// (een node die zijn /data kwijt was, krijgt hem zo terug).
	RealIPEvery = 24 * time.Hour
)

// FieldError is een fout in wat de gebruiker invulde.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Runner voert een script uit op een node.
type Runner interface {
	DoWith(ctx context.Context, log noderun.Log, ss noderun.StepState, nodeID uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error)
}

// Service is de plugin.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	Box  *secrets.Box
	Run  Runner
	HTTP *http.Client
	// API is de basis van de API van Cloudflare; tests zetten een eigen.
	API string
	// Enabled zegt of de plugin aan staat; nil = aan.
	Enabled func() bool
	Now     func() time.Time

	kick chan struct{}
	mu   sync.Mutex
}

// NewService maakt de plugin.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, box *secrets.Box, run Runner) *Service {
	return &Service{pool: pool, ev: ev, log: log, Box: box, Run: run, HTTP: &http.Client{Timeout: 30 * time.Second},
		API: DefaultAPI, Now: time.Now, kick: make(chan struct{}, 1)}
}

func (s *Service) on() bool { return s.Enabled == nil || s.Enabled() }

// Settings zijn de instellingen.
type Settings struct {
	// Zone: leeg = het domein van de publicatie.
	Zone string `json:"zone"`
	// EffectiveZone is de zone die geldt.
	EffectiveZone string `json:"effective_zone"`
	RecordTarget  string `json:"record_target"`
	RealIP        bool   `json:"realip"`
	HasToken      bool   `json:"has_token"`

	tokenEnc []byte
	tokenKey string
	zoneID   string
}

// RangesView zijn de reeksen met hun stand.
type RangesView struct {
	Ranges
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	Error     string     `json:"error,omitempty"`
	// Fallback: nog nooit opgehaald, de ingebouwde lijst geldt.
	Fallback bool `json:"fallback"`
}

// Settings leest de instellingen.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var st Settings
	var domain string
	err := s.pool.QueryRow(ctx, `SELECT c.zone, c.record_target, c.realip, c.token_enc, c.token_key_id, c.zone_id,
		coalesce((SELECT domain FROM publish_settings LIMIT 1), '')
		FROM cloudflare_settings c`).Scan(&st.Zone, &st.RecordTarget, &st.RealIP, &st.tokenEnc, &st.tokenKey, &st.zoneID, &domain)
	if err != nil {
		return st, err
	}
	st.HasToken = len(st.tokenEnc) > 0
	st.EffectiveZone = st.Zone
	if st.EffectiveZone == "" {
		st.EffectiveZone = domain
	}
	return st, nil
}

// SettingsInput is wat de pagina bewaart.
type SettingsInput struct {
	Zone         string `json:"zone"`
	RecordTarget string `json:"record_target"`
	RealIP       bool   `json:"realip"`
	// Token: leeg = ongewijzigd; ClearToken haalt het weg.
	Token      string `json:"token,omitempty"`
	ClearToken bool   `json:"clear_token,omitempty"`
}

// SaveSettings bewaart de instellingen (auditlog cloudflare.settings_changed).
func (s *Service) SaveSettings(ctx context.Context, actor events.Actor, user *uuid.UUID, in SettingsInput) (Settings, error) {
	cur, err := s.Settings(ctx)
	if err != nil {
		return cur, err
	}
	in.Zone = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Zone), "."))
	if in.Zone != "" && !protocol.ValidDomain(in.Zone) {
		return cur, &FieldError{fmt.Sprintf("%q is geen domein (zoals jbogaert.be)", in.Zone)}
	}
	in.RecordTarget = strings.TrimSuffix(strings.TrimSpace(in.RecordTarget), ".")
	if in.RecordTarget != "" {
		if r := NewRecord("x", "", in.RecordTarget); r.Type == "CNAME" && !protocol.ValidDomain(in.RecordTarget) {
			return cur, &FieldError{"doel van nieuwe records: een IP-adres of een naam (leeg = de zone zelf)"}
		}
	}
	enc, key := cur.tokenEnc, cur.tokenKey
	if t := strings.TrimSpace(in.Token); t != "" {
		if strings.ContainsAny(t, " \r\n") || len(t) > 256 {
			return cur, &FieldError{"dat lijkt geen API-token van Cloudflare"}
		}
		if s.Box == nil {
			return cur, &FieldError{"de server heeft geen masterkey (CF_MASTER_KEY), dus hij kan geen token bewaren"}
		}
		enc, key = s.Box.Seal([]byte(t), tokenAAD), s.Box.KeyID
	}
	if in.ClearToken {
		enc, key = nil, ""
	}
	zoneID := cur.zoneID
	if in.Zone != cur.Zone || in.Token != "" || in.ClearToken {
		zoneID = ""
	}
	if _, err := s.pool.Exec(ctx, `UPDATE cloudflare_settings SET zone = $1, record_target = $2, realip = $3, token_enc = $4,
		token_key_id = $5, zone_id = $6, records_at = NULL, updated_at = now(), updated_by = $7`,
		in.Zone, in.RecordTarget, in.RealIP, enc, key, zoneID, user); err != nil {
		return cur, err
	}
	s.event(ctx, actor, "cloudflare.settings_changed", map[string]any{
		"zone": in.Zone, "record_target": in.RecordTarget, "realip": in.RealIP, "token_changed": in.Token != "" || in.ClearToken,
	})
	s.Kick()
	return s.Settings(ctx)
}

func (s *Service) event(ctx context.Context, actor events.Actor, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, Action: action, SubjectType: "plugin", SubjectID: Plugin, Payload: payload}); err != nil {
		s.log.Warn("cloudflare: logboek schrijven mislukt", "err", err)
	}
}

func (s *Service) client(ctx context.Context, st Settings) (*Client, string, error) {
	if !st.HasToken {
		return nil, "", &FieldError{"geen API-token van Cloudflare: vul het in bij Publicatie → Cloudflare (Zone: DNS: Edit en Zone: Zone: Read), of zet de plugin cloudflare uit"}
	}
	if s.Box == nil {
		return nil, "", errors.New("het token van Cloudflare is niet te lezen zonder masterkey")
	}
	b, err := s.Box.Open(st.tokenEnc, tokenAAD, st.tokenKey)
	if err != nil {
		return nil, "", errors.New("het token van Cloudflare is niet te ontsleutelen (is CF_MASTER_KEY veranderd?); vul het opnieuw in")
	}
	c := &Client{Base: s.API, Token: string(b), HTTP: s.HTTP}
	if st.EffectiveZone == "" {
		return nil, "", &FieldError{"geen zone: vul het domein van de publicatie in, of de zone bij Cloudflare"}
	}
	zid := st.zoneID
	if zid == "" {
		if zid, err = c.ZoneID(ctx, st.EffectiveZone); err != nil {
			return nil, "", err
		}
		_, _ = s.pool.Exec(ctx, `UPDATE cloudflare_settings SET zone_id = $1`, zid)
	}
	return c, zid, nil
}

// --- Records ----------------------------------------------------------------

// RecordState is de stand van één naam.
type RecordState struct {
	Name      string    `json:"name"`
	State     string    `json:"state"`
	Detail    string    `json:"detail,omitempty"`
	Type      string    `json:"type,omitempty"`
	Content   string    `json:"content,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

func (s *Service) saveRecord(ctx context.Context, name, state, detail string, r *Record) {
	var typ, content string
	if r != nil {
		typ, content = r.Type, r.Content
	}
	_, _ = s.pool.Exec(ctx, `INSERT INTO cloudflare_records (name, state, detail, record_type, content, checked_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (name) DO UPDATE SET state = $2, detail = $3, record_type = $4, content = $5, checked_at = now()`,
		strings.ToLower(name), state, detail, typ, content)
}

// look geeft de beslissing voor name.
func (s *Service) look(ctx context.Context, c *Client, zid string, st Settings, name string) (Decision, []Record, error) {
	exact, err := c.Records(ctx, zid, name)
	if err != nil {
		return Decision{}, nil, err
	}
	var wild []Record
	if w := WildcardOf(name); w != "" && Under(strings.TrimPrefix(w, "*."), st.EffectiveZone) && !hasAddr(exact) {
		if wild, err = c.Records(ctx, zid, w); err != nil {
			return Decision{}, nil, err
		}
	}
	return Decide(name, st.EffectiveZone, st.RecordTarget, exact, wild), exact, nil
}

func hasAddr(rs []Record) bool { return slices.ContainsFunc(rs, addrRecord) }

// Ensure maakt of controleert het proxied record van name. De publicatie
// roept het aan vóór de host in NPM komt: zonder proxied record komt
// niemand van buiten bij de app (en Let's Encrypt via HTTP ook niet). Een
// naam buiten de zone slaat het over. Met de plugin uit doet het niets.
func (s *Service) Ensure(ctx context.Context, actor events.Actor, name string, logf func(string, ...any)) error {
	if !s.on() {
		return nil
	}
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if !Under(name, st.EffectiveZone) {
		logf("%s valt niet onder de zone %s in Cloudflare: overgeslagen", name, st.EffectiveZone)
		return nil
	}
	if strings.HasPrefix(name, "*.") {
		logf("%s is een wildcard: zet hem zelf in Cloudflare (proxied)", name)
		return nil
	}
	c, zid, err := s.client(ctx, st)
	if err != nil {
		return err
	}
	d, _, err := s.look(ctx, c, zid, st, name)
	if err != nil {
		s.saveRecord(ctx, name, "error", err.Error(), nil)
		return fmt.Errorf("bij Cloudflare: %w", err)
	}
	return s.apply(ctx, actor, c, zid, name, d, logf)
}

func (s *Service) apply(ctx context.Context, actor events.Actor, c *Client, zid, name string, d Decision, logf func(string, ...any)) error {
	switch d.Op {
	case "ok":
		logf("Cloudflare: %s %s", name, d.Why)
		s.saveRecord(ctx, name, "ok", d.Why, nil)
	case "proxy":
		for _, r := range d.Proxy {
			got, err := c.SetProxied(ctx, zid, r.ID)
			if err != nil {
				s.saveRecord(ctx, name, "error", err.Error(), &r)
				return fmt.Errorf("oranje wolk aanzetten op %s in Cloudflare: %w", name, err)
			}
			logf("Cloudflare: %s %s %s staat nu proxied (was DNS only)", name, got.Type, got.Content)
			s.event(ctx, actor, "cloudflare.record_proxied", map[string]any{"name": name, "type": got.Type, "content": got.Content})
			s.saveRecord(ctx, name, "ok", "proxied gezet door ClusterForge", &got)
		}
	case "create":
		got, err := c.Create(ctx, zid, *d.Create)
		if err != nil {
			s.saveRecord(ctx, name, "error", err.Error(), d.Create)
			return fmt.Errorf("record voor %s maken in Cloudflare: %w", name, err)
		}
		logf("Cloudflare: %s %s → %s gemaakt, proxied (%s)", got.Type, name, got.Content, d.Why)
		s.event(ctx, actor, "cloudflare.record_created", map[string]any{"name": name, "type": got.Type, "content": got.Content})
		s.saveRecord(ctx, name, "ok", "gemaakt door ClusterForge", &got)
	default:
		s.saveRecord(ctx, name, "conflict", d.Why, nil)
		return fmt.Errorf("bij Cloudflare: %s", d.Why)
	}
	return nil
}

// names zijn de gepubliceerde namen van ClusterForge.
func (s *Service) names(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT lower(domain) FROM publish_hosts WHERE domain <> '' ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out, rows.Err()
}

// CheckRecords kijkt alle gepubliceerde namen na (alleen lezen). Met fix
// zet het ook de oranje wolk aan en maakt het ontbrekende records.
func (s *Service) CheckRecords(ctx context.Context, actor events.Actor, fix bool) (int, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return 0, err
	}
	c, zid, err := s.client(ctx, st)
	if err != nil {
		return 0, err
	}
	names, err := s.names(ctx)
	if err != nil {
		return 0, err
	}
	fixed := 0
	for _, n := range names {
		if !Under(n, st.EffectiveZone) {
			s.saveRecord(ctx, n, "outside", "valt niet onder de zone "+st.EffectiveZone, nil)
			continue
		}
		d, exact, err := s.look(ctx, c, zid, st, n)
		if err != nil {
			s.saveRecord(ctx, n, "error", err.Error(), nil)
			continue
		}
		var first *Record
		if len(exact) > 0 {
			first = &exact[0]
		}
		switch {
		case d.Op == "ok":
			s.saveRecord(ctx, n, "ok", d.Why, first)
		case fix && (d.Op == "proxy" || d.Op == "create"):
			if s.apply(ctx, actor, c, zid, n, d, func(string, ...any) {}) == nil {
				fixed++
			}
		case d.Op == "proxy":
			s.saveRecord(ctx, n, "not_proxied", d.Why, first)
		case d.Op == "create":
			s.saveRecord(ctx, n, "missing", d.Why, nil)
		default:
			s.saveRecord(ctx, n, "conflict", d.Why, first)
		}
	}
	// Namen die niet meer gepubliceerd zijn, vallen weg.
	_, _ = s.pool.Exec(ctx, `DELETE FROM cloudflare_records WHERE NOT (name = ANY($1)) AND name <> $2`, names, MinTLSName)
	_, _ = s.pool.Exec(ctx, `UPDATE cloudflare_settings SET records_at = now()`)
	if fix {
		s.event(ctx, actor, "cloudflare.records_fixed", map[string]any{"fixed": fixed})
	}
	if s.checkMinTLS(ctx, actor, c, zid, fix) {
		fixed++
	}
	return fixed, nil
}

// MinTLS is de minimale TLS-versie die ClusterForge op de zone zet
// (webcheck 14/12: SSL Labs gaf B, Cloudflare liet TLS 1.0/1.1 toe).
const MinTLS = "1.2"

// MinTLSName is de regel in de lijst van records met de stand van de zone.
const MinTLSName = "Minimum TLS-versie (zone)"

// checkMinTLS kijkt de minimale TLS-versie van de zone na; met fix zet het
// haar op MinTLS als ze lager staat (true = gezet). Een token zonder Zone
// Settings: Edit geeft een melding: dan zet je het zelf in Cloudflare
// (SSL/TLS → Edge Certificates → Minimum TLS Version).
func (s *Service) checkMinTLS(ctx context.Context, actor events.Actor, c *Client, zid string, fix bool) bool {
	cur, err := c.MinTLS(ctx, zid)
	switch {
	case err != nil:
		s.saveRecord(ctx, MinTLSName, "error", minTLSHelp(err), nil)
		return false
	case cur >= MinTLS:
		s.saveRecord(ctx, MinTLSName, "ok", "TLS "+cur+" of hoger", nil)
		return false
	case !fix:
		s.saveRecord(ctx, MinTLSName, "tls_low", "staat op TLS "+cur+"; Herstellen zet "+MinTLS+" (SSL Labs geeft hoogstens B zolang TLS 1.0/1.1 aan staat)", nil)
		return false
	}
	if err := c.SetMinTLS(ctx, zid, MinTLS); err != nil {
		s.saveRecord(ctx, MinTLSName, "error", "staat op TLS "+cur+"; "+minTLSHelp(err), nil)
		return false
	}
	s.event(ctx, actor, "cloudflare.min_tls_set", map[string]any{"from": cur, "to": MinTLS})
	s.saveRecord(ctx, MinTLSName, "ok", "van TLS "+cur+" naar "+MinTLS+" gezet", nil)
	return true
}

func minTLSHelp(err error) string {
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusUnauthorized) {
		return "het token mag de zone-instellingen niet lezen of wijzigen (Zone: Zone Settings: Edit ontbreekt); zet Minimum TLS Version op " + MinTLS + " in Cloudflare (SSL/TLS → Edge Certificates) of geef het token dat recht"
	}
	return "minimale TLS-versie niet te controleren: " + err.Error()
}

// --- Reeksen ----------------------------------------------------------------

// Ranges geeft de geldende reeksen (opgehaald, anders de ingebouwde).
func (s *Service) Ranges(ctx context.Context) RangesView {
	var v RangesView
	var at *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT ranges_v4, ranges_v6, ranges_at, ranges_error FROM cloudflare_settings`).
		Scan(&v.V4, &v.V6, &at, &v.Error); err != nil {
		v.Error = err.Error()
	}
	v.FetchedAt = at
	if r, err := CheckRanges(v.Ranges); err == nil {
		v.Ranges = r
	} else {
		v.Ranges = Ranges{V4: slices.Clone(FallbackV4), V6: slices.Clone(FallbackV6)}
		v.Fallback = true
	}
	return v
}

// refreshRanges haalt de reeksen op als ze ouder zijn dan RangesEvery (of
// altijd met force). Een mislukte ophaling houdt de vorige lijst.
func (s *Service) refreshRanges(ctx context.Context, force bool) {
	cur := s.Ranges(ctx)
	if !force && cur.FetchedAt != nil && s.Now().Sub(*cur.FetchedAt) < RangesEvery {
		return
	}
	r, err := FetchRanges(ctx, s.HTTP, s.API)
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE cloudflare_settings SET ranges_error = $1`, "ophalen mislukt: "+err.Error())
		s.log.Warn("cloudflare: reeksen ophalen mislukt; de vorige lijst blijft", "err", err)
		return
	}
	_, _ = s.pool.Exec(ctx, `UPDATE cloudflare_settings SET ranges_v4 = $1, ranges_v6 = $2, ranges_at = now(), ranges_error = ''`, r.V4, r.V6)
	if !slices.Equal(r.V4, cur.V4) || !slices.Equal(r.V6, cur.V6) {
		s.event(ctx, events.System(), "cloudflare.ranges_changed", map[string]any{"v4": len(r.V4), "v6": len(r.V6)})
	}
}

// --- real_ip op NPM -----------------------------------------------------------

// NPMNode is een node van NPM.
type NPMNode struct {
	ID       uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	Online   bool      `json:"online"`
}

// npmNodes zijn de nodes van NPM uit de publicatie: alle nodes van het
// NPM-cluster (ook de standby's), of de ene NPM-node.
func (s *Service) npmNodes(ctx context.Context) ([]NPMNode, error) {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, coalesce(st.heartbeat_at > now() - interval '3 minutes', false)
		FROM publish_settings p
		JOIN nodes n ON n.cluster_id = p.npm_cluster_id OR n.id = p.npm_node_id
		LEFT JOIN node_status st ON st.node_id = n.id
		ORDER BY n.hostname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NPMNode
	for rows.Next() {
		var n NPMNode
		if err := rows.Scan(&n.ID, &n.Hostname, &n.Online); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// IsNPMNode zegt of node een node van NPM is (voor de whitelist van
// CrowdSec).
func (s *Service) IsNPMNode(ctx context.Context, node uuid.UUID) bool {
	ns, err := s.npmNodes(ctx)
	return err == nil && slices.ContainsFunc(ns, func(n NPMNode) bool { return n.ID == node })
}

// Whitelist is wat CrowdSec op node nooit mag bannen: de reeksen van
// Cloudflare op de NPM-nodes (plugin aan). Anders niets.
func (s *Service) Whitelist(ctx context.Context, node uuid.UUID) []string {
	if !s.on() || !s.IsNPMNode(ctx, node) {
		return nil
	}
	return s.Ranges(ctx).All()
}

// RealIPState is de stand van één NPM-node.
type RealIPState struct {
	NPMNode
	State     string     `json:"state"`
	Detail    string     `json:"detail,omitempty"`
	Current   bool       `json:"current"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

type capture struct{ lines []string }

func (c *capture) Logf(format string, args ...any) {
	c.lines = append(c.lines, strings.Split(strings.TrimRight(fmt.Sprintf(format, args...), "\n"), "\n")...)
}
func (c *capture) Flush(context.Context) error { return nil }

type memState struct{ b []byte }

func (m *memState) State(v any) bool { return m.b != nil && json.Unmarshal(m.b, v) == nil }
func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.b = b
	return err
}

// syncRealIP zet het blok op elke NPM-node waar het verouderd is (of op
// allemaal met force). conf leeg haalt het weg.
func (s *Service) syncRealIP(ctx context.Context, conf string, force bool) {
	if s.Run == nil {
		return
	}
	nodes, err := s.npmNodes(ctx)
	if err != nil {
		s.log.Warn("cloudflare: NPM-nodes lezen mislukt", "err", err)
		return
	}
	want := Hash(conf)
	for _, n := range nodes {
		var hash, state string
		var at time.Time
		_ = s.pool.QueryRow(ctx, `SELECT hash, state, checked_at FROM cloudflare_realip WHERE node_id = $1`, n.ID).Scan(&hash, &state, &at)
		if !force && hash == want && state == "ok" && s.Now().Sub(at) < RealIPEvery {
			continue
		}
		if conf == "" && hash == "" && state != "" && !force {
			continue
		}
		if !n.Online {
			s.saveRealIP(ctx, n, hash, "offline", "de agent is offline; volgt zodra hij terug is")
			continue
		}
		c := &capture{}
		spec := protocol.RunSpec{ID: "cf-cloudflare-realip-" + uuid.NewString(), Kind: protocol.RunScript, Title: "Cloudflare real_ip in NPM",
			Script: RealIPScript(conf), TimeoutSeconds: 120}
		res, err := s.Run.DoWith(ctx, c, &memState{}, n.ID, spec)
		switch {
		case err != nil:
			s.saveRealIP(ctx, n, hash, "error", err.Error())
		case res.State != protocol.RunOK:
			s.saveRealIP(ctx, n, hash, "error", noderun.Describe(res)+": "+lastLine(c.lines))
		default:
			line := lastLine(c.lines)
			st := "ok"
			if strings.HasPrefix(line, "CFRI skip") {
				st = "skip"
			}
			s.saveRealIP(ctx, n, want, st, strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "CFRI ok"), "CFRI skip")))
			if hash != want {
				s.event(ctx, events.System(), "cloudflare.realip_applied", map[string]any{"node": n.Hostname, "removed": conf == "", "result": line})
			}
		}
	}
}

func lastLine(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if j := strings.Index(l, "CFRI "); j >= 0 {
				return l[j:]
			}
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

func (s *Service) saveRealIP(ctx context.Context, n NPMNode, hash, state, detail string) {
	_, _ = s.pool.Exec(ctx, `INSERT INTO cloudflare_realip (node_id, hostname, hash, state, detail, checked_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (node_id) DO UPDATE SET hostname = $2, hash = $3, state = $4, detail = $5, checked_at = now()`,
		n.ID, n.Hostname, hash, state, detail)
}

// --- Lus ------------------------------------------------------------------------

// Kick laat de lus meteen draaien.
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Loop draait zolang de plugin aan staat: reeksen elke dag, real_ip waar
// verouderd, records elke 6 uur. Gaat de plugin uit, dan haalt hij de
// real_ip weer weg (NPM vertrouwt dan weer alleen zijn eigen standaard).
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	s.Tick(ctx, false)
	for {
		select {
		case <-ctx.Done():
			s.cleanupIfOff()
			return
		case <-t.C:
			s.Tick(ctx, false)
		case <-s.kick:
			s.Tick(ctx, false)
		}
	}
}

// Tick doet één ronde; force haalt alles opnieuw.
func (s *Service) Tick(ctx context.Context, force bool) {
	if !s.mu.TryLock() {
		return
	}
	defer s.mu.Unlock()
	st, err := s.Settings(ctx)
	if err != nil {
		s.log.Warn("cloudflare: instellingen lezen mislukt", "err", err)
		return
	}
	// Without an API token ClusterForge does not contact Cloudflare at all:
	// real_ip then uses the built-in list of ranges (Fallback).
	if st.HasToken {
		s.refreshRanges(ctx, force)
	}
	conf := ""
	if st.RealIP {
		conf = RealIPConf(s.Ranges(ctx).Ranges)
	}
	s.syncRealIP(ctx, conf, force)
	if st.HasToken {
		var at *time.Time
		_ = s.pool.QueryRow(ctx, `SELECT records_at FROM cloudflare_settings`).Scan(&at)
		if force || at == nil || s.Now().Sub(*at) >= RecordsEvery {
			if _, err := s.CheckRecords(ctx, events.System(), false); err != nil {
				_, _ = s.pool.Exec(ctx, `UPDATE cloudflare_settings SET records_at = now()`)
				s.log.Warn("cloudflare: records nakijken mislukt", "err", err)
				s.saveRecord(ctx, "*", "error", err.Error(), nil)
			} else {
				_, _ = s.pool.Exec(ctx, `DELETE FROM cloudflare_records WHERE name = '*'`)
			}
		}
	}
}

func (s *Service) cleanupIfOff() {
	if s.on() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncRealIP(ctx, "", false)
}

// CleanupIfOff is voor het starten van de server: stond de plugin uit
// terwijl de server niet draaide, dan staat de real_ip er misschien nog.
func (s *Service) CleanupIfOff() { s.cleanupIfOff() }

// --- Weergave -------------------------------------------------------------------

// View is de pagina Publicatie → Cloudflare.
type View struct {
	Settings Settings      `json:"settings"`
	Ranges   RangesView    `json:"ranges"`
	RealIP   []RealIPState `json:"realip"`
	Records  []RecordState `json:"records"`
	// RecordsAt: wanneer de namen laatst nagekeken zijn.
	RecordsAt *time.Time `json:"records_at,omitempty"`
	// Conf is het blok dat op de NPM-nodes komt.
	Conf  string   `json:"conf"`
	Notes []string `json:"notes"`
}

// View geeft de stand.
func (s *Service) View(ctx context.Context) (View, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Settings: st, Ranges: s.Ranges(ctx), RealIP: []RealIPState{}, Records: []RecordState{}, Notes: []string{}}
	v.Conf = RealIPConf(v.Ranges.Ranges)
	want := ""
	if st.RealIP {
		want = Hash(v.Conf)
	}
	_ = s.pool.QueryRow(ctx, `SELECT records_at FROM cloudflare_settings`).Scan(&v.RecordsAt)
	nodes, err := s.npmNodes(ctx)
	if err != nil {
		return v, err
	}
	for _, n := range nodes {
		r := RealIPState{NPMNode: n, State: "pending"}
		var hash string
		var at time.Time
		if s.pool.QueryRow(ctx, `SELECT hash, state, detail, checked_at FROM cloudflare_realip WHERE node_id = $1`, n.ID).
			Scan(&hash, &r.State, &r.Detail, &at) == nil {
			r.CheckedAt = &at
		}
		r.Current = hash == want && (r.State == "ok" || r.State == "skip")
		v.RealIP = append(v.RealIP, r)
	}
	rows, err := s.pool.Query(ctx, `SELECT name, state, detail, record_type, content, checked_at FROM cloudflare_records
		ORDER BY (state = 'ok'), name`)
	if err == nil {
		for rows.Next() {
			var r RecordState
			if rows.Scan(&r.Name, &r.State, &r.Detail, &r.Type, &r.Content, &r.CheckedAt) == nil {
				v.Records = append(v.Records, r)
			}
		}
		rows.Close()
	}
	if len(nodes) == 0 {
		v.Notes = append(v.Notes, "Geen NPM gekoppeld in Instellingen → Domeinen en publicatie: de real_ip kan nergens heen.")
	}
	if !st.HasToken {
		v.Notes = append(v.Notes, "Zonder API-token van Cloudflare kan publiceren het record niet maken of controleren en stopt een publicatie met een fout. Maak een token met Zone: DNS: Edit en Zone: Zone: Read op "+st.EffectiveZone+".")
	}
	if !st.RealIP {
		v.Notes = append(v.Notes, "De real_ip staat uit: NPM, CrowdSec en de apps zien als bron alleen adressen van Cloudflare.")
	}
	v.Notes = append(v.Notes, "RustDesk, TURN en torrent lopen rechtstreeks via hun eigen port forwards, niet via Cloudflare; daar verandert niets.")
	return v, nil
}

// Notice is een punt voor Aandacht nodig.
type Notice struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Detail string   `json:"detail,omitempty"`
	Names  []string `json:"names,omitempty"`
	Red    bool     `json:"red"`
}

// Notices: namen zonder oranje wolk, ontbrekende records, real_ip die op
// een NPM-node niet lukt, en een token dat ontbreekt.
func (s *Service) Notices(ctx context.Context) []Notice {
	if !s.on() {
		return nil
	}
	v, err := s.View(ctx)
	if err != nil {
		return nil
	}
	var out []Notice
	var off, miss, bad []string
	for _, r := range v.Records {
		switch r.State {
		case "tls_low":
			out = append(out, Notice{ID: "cloudflare-min-tls", Title: "Cloudflare laat TLS 1.0/1.1 toe", Detail: r.Detail + ". Publicatie → Cloudflare → Herstellen."})
		case "not_proxied":
			off = append(off, r.Name)
		case "missing":
			miss = append(miss, r.Name)
		case "conflict", "error":
			bad = append(bad, r.Name+": "+r.Detail)
		}
	}
	if len(off) > 0 {
		out = append(out, Notice{ID: "cloudflare-not-proxied", Red: true, Title: "Gepubliceerde namen zonder oranje wolk in Cloudflare",
			Detail: "De firewall laat WAN 80/443 alleen nog toe vanaf Cloudflare: deze apps zijn van buiten onbereikbaar. Zet ze proxied (Publicatie → Cloudflare).", Names: off})
	}
	if len(miss) > 0 {
		out = append(out, Notice{ID: "cloudflare-missing", Red: true, Title: "Gepubliceerde namen zonder record in Cloudflare", Names: miss})
	}
	if len(bad) > 0 {
		out = append(out, Notice{ID: "cloudflare-error", Title: "Cloudflare: records niet te controleren", Names: bad})
	}
	var ri []string
	for _, r := range v.RealIP {
		if r.State == "error" {
			ri = append(ri, r.Hostname+": "+r.Detail)
		}
	}
	if len(ri) > 0 {
		out = append(out, Notice{ID: "cloudflare-realip", Red: true, Title: "real_ip van Cloudflare niet gezet op NPM",
			Detail: "NPM ziet dan adressen van Cloudflare als bron in plaats van het echte client-IP.", Names: ri})
	}
	if !v.Settings.HasToken {
		out = append(out, Notice{ID: "cloudflare-token", Title: "Geen API-token van Cloudflare",
			Detail: "Publiceren kan het proxied record niet maken of controleren."})
	}
	return out
}

// Active zegt of de plugin aan staat (voor de publicatie).
func (s *Service) Active() bool { return s.on() }
