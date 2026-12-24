package publish

// cssthema-pagina's (30/11): de agent op de node van een gepubliceerde app
// haalt de pagina van die app op (protocol.WebOpPage, via 127.0.0.1 met de
// publieke host, dus zonder Authentik ervoor) en ClusterForge levert hem aan
// cssthema (POST /api/v1/agent-snapshots, met een API-key). Zo heeft
// cssthema van elke app een actuele snapshot om het thema op te testen.
//
// Elke ronde van de publicatie (vijf minuten) kijkt welke hosts aan de beurt
// zijn: nog nooit gedaan, een andere versie van de app, of zes uur geleden.
// Is de HTML en CSS dezelfde als de vorige keer (controlesom van de agent),
// dan stuurt ClusterForge niets, behalve één keer per dag.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"mime/multipart"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	// cssthemaEvery: zo vaak haalt de agent een pagina op als er niets
	// veranderde aan de app.
	cssthemaEvery = 6 * time.Hour
	// cssthemaResend: zo vaak stuurt ClusterForge een ongewijzigde pagina
	// toch, zodat cssthema ziet dat de app er nog is.
	cssthemaResend = 24 * time.Hour
	// cssthemaPerRound is het meeste aantal pagina's per ronde.
	cssthemaPerRound = 20
	// cssthemaParallel: zoveel pagina's tegelijk.
	cssthemaParallel = 4
	// cssthemaMaxExtra: zoveel extra paden per host (naast de startpagina).
	cssthemaMaxExtra = 5
	// cssthemaRetry: zo snel volgt een nieuwe poging na een fout.
	cssthemaRetry = 30 * time.Minute
	// cssthemaAlarm: zo lang mag een pagina falen voor er een melding komt.
	cssthemaAlarm = 24 * time.Hour
	// cssthemaSlowRound: duurt een ronde langer, dan komt er een melding.
	cssthemaSlowRound = 10 * time.Minute
	// cssthemaStart is de naam van de startpagina in cssthema.
	cssthemaStart = "start"
)

var cssthemaAAD = []byte("publish:cssthema")

// Toestand van één host.
const (
	CSSSent      = "verstuurd"
	CSSUnchanged = "ongewijzigd"
	CSSSkipped   = "overgeslagen"
	CSSError     = "fout"
)

// CssthemaSettings is de koppeling met cssthema.
type CssthemaSettings struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	HasKey  bool   `json:"has_key"`
	// KeyHint is het openbare begin van de bewaarde key (ct_<prefix>), zoals
	// cssthema het toont bij Beheer → API-keys; het geheim zelf nooit.
	KeyHint string `json:"key_hint,omitempty"`
	// KeyBroad: bij het bewaren bleek de key meer te mogen dan aanleveren.
	KeyBroad bool `json:"key_broad,omitempty"`
	// PlainPublic: de key gaat over gewoon http naar een adres dat niet op het
	// LAN lijkt; wie meekijkt op de weg leest hem.
	PlainPublic bool `json:"plain_public,omitempty"`
	// Skip zijn woorden in de host: die pagina's niet.
	Skip []string `json:"skip"`
	// ExtraPaths zijn paden die naast de startpagina ook naar cssthema gaan
	// (zoals /login); een host waar het pad niet bestaat slaat het over.
	ExtraPaths []string `json:"extra_paths"`
	// SkipHosts zijn proxy hosts (NPM-id) die niet opgehaald worden.
	SkipHosts []int `json:"skip_hosts"`
	// StartPaths: per domein een ander startpad dan / (plex.example=/web).
	StartPaths map[string]string `json:"start_paths"`
	// HostPaths: per domein extra pagina's bovenop ExtraPaths.
	HostPaths map[string][]string `json:"host_paths"`
	UpdatedAt *time.Time          `json:"updated_at,omitempty"`

	keyEnc []byte
	keyID  string
}

// CssthemaInput verandert de koppeling; een lege APIKey houdt de oude.
type CssthemaInput struct {
	Enabled  bool     `json:"enabled"`
	URL      string   `json:"url"`
	APIKey   string   `json:"api_key"`
	ClearKey bool     `json:"clear_key"`
	Skip     []string `json:"skip"`
	// ExtraPaths: nil houdt de bewaarde.
	ExtraPaths []string `json:"extra_paths"`
	// SkipHosts: nil houdt de bewaarde.
	SkipHosts []int `json:"skip_hosts"`
	// StartPaths: nil houdt de bewaarde.
	StartPaths map[string]string `json:"start_paths"`
	// HostPaths: nil houdt de bewaarde.
	HostPaths map[string][]string `json:"host_paths"`
}

// CssthemaPage is de stand van één host.
type CssthemaPage struct {
	HostID int `json:"host_id"`
	// Off: deze host staat uit (SkipHosts).
	Off bool `json:"off,omitempty"`
	// Page is de naam in cssthema: start, of afgeleid van het extra pad.
	Page       string     `json:"page"`
	Domain     string     `json:"domain"`
	Node       string     `json:"node"`
	App        string     `json:"app"`
	Version    string     `json:"version"`
	Path       string     `json:"path"`
	Status     string     `json:"status"`
	Detail     string     `json:"detail"`
	SnapshotID string     `json:"snapshot_id,omitempty"`
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	SentAt     *time.Time `json:"sent_at,omitempty"`
	// FailingSince: sinds wanneer de pagina een fout geeft.
	FailingSince *time.Time `json:"failing_since,omitempty"`
	sha          string
}

// CssthemaView is wat de webinterface toont.
type CssthemaView struct {
	Settings CssthemaSettings `json:"settings"`
	Pages    []CssthemaPage   `json:"pages"`
	// Waiting zijn hosts met een dienst op een node die nog niet gedaan zijn.
	Waiting int `json:"waiting"`
	// Round telt na "Nu ophalen" de pagina's per stand (verstuurd, fout…).
	Round map[string]int `json:"round,omitempty"`
	// LastRound is de laatste ronde die iets deed (ook de automatische).
	LastRound *CssthemaRound `json:"last_round,omitempty"`
	// Next is wat de volgende automatische ronde doet.
	Next *CssthemaNext `json:"next,omitempty"`
	// OldAgents wachten op een nieuwere agent (onder protocol 58).
	OldAgents []CssthemaOldAgent `json:"old_agents"`
}

// CssthemaNext: hoeveel pagina's nu aan de beurt zijn (hoogstens
// cssthemaPerRound per ronde), een paar als voorbeeld, en anders wanneer
// de eerste weer aan de beurt is.
type CssthemaNext struct {
	Due    int        `json:"due"`
	Sample []string   `json:"sample"`
	At     *time.Time `json:"at,omitempty"`
}

// CssthemaRound is één ronde: wanneer, hoe lang en de pagina's per stand.
type CssthemaRound struct {
	At     time.Time      `json:"at"`
	Ms     int            `json:"ms"`
	Counts map[string]int `json:"counts"`
}

// cssKey is één pagina van één host.
type cssKey struct {
	Host int
	Page string
}

// cssJob is één pagina die deze ronde opgehaald wordt.
type cssJob struct {
	t    cssTarget
	page string
	path string
}

var (
	cssDomainRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	cssPathRe     = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/-]{0,99}$`)
	cssPageNameRe = regexp.MustCompile(`[^a-z0-9]+`)
)

// cssPageName maakt van een pad de naam van de pagina in cssthema
// (/admin/settings → admin-settings), zoals cssthema ze zelf normaliseert.
func cssPageName(path string) string {
	n := strings.Trim(cssPageNameRe.ReplaceAllString(strings.ToLower(path), "-"), "-")
	if len(n) > 60 {
		n = strings.TrimRight(n[:60], "-")
	}
	if n == "" || n == cssthemaStart {
		return "pagina-" + n
	}
	return n
}

// cssPages zijn de pagina's per host: de start en de extra paden.
func cssPages(extra []string) [][2]string {
	out := [][2]string{{cssthemaStart, "/"}}
	for _, p := range extra {
		out = append(out, [2]string{cssPageName(p), p})
	}
	return out
}

// hostPages zijn de pagina's van één domein: de start, de extra paden voor
// alle hosts en die voor dit domein (dubbele namen één keer).
func hostPages(st CssthemaSettings, domain string) [][2]string {
	out := cssPages(st.ExtraPaths)
	seen := map[string]bool{}
	for _, pg := range out {
		seen[pg[0]] = true
	}
	for _, p := range st.HostPaths[strings.ToLower(domain)] {
		if n := cssPageName(p); !seen[n] {
			seen[n] = true
			out = append(out, [2]string{n, p})
		}
	}
	return out
}

// cssTarget is een host met de dienst erachter.
type cssTarget struct {
	HostID  int
	Domain  string
	NodeID  uuid.UUID
	Node    string
	Port    int
	HTTPS   bool
	App     string
	Version string
}

var cssthemaURLRe = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?$`)

// CssthemaSettings leest de koppeling.
func (s *Service) CssthemaSettings(ctx context.Context) (CssthemaSettings, error) {
	st := CssthemaSettings{Skip: []string{}, ExtraPaths: []string{}, SkipHosts: []int{}, StartPaths: map[string]string{}, HostPaths: map[string][]string{}}
	var at time.Time
	var skipHosts []int32
	err := s.pool.QueryRow(ctx, `SELECT enabled, url, api_key, api_key_key, skip, extra_paths, skip_hosts, start_paths, host_paths, key_broad, updated_at FROM publish_cssthema`).
		Scan(&st.Enabled, &st.URL, &st.keyEnc, &st.keyID, &st.Skip, &st.ExtraPaths, &skipHosts, &st.StartPaths, &st.HostPaths, &st.KeyBroad, &at)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return st, nil
	case err != nil:
		return st, err
	}
	st.UpdatedAt = &at
	st.HasKey = len(st.keyEnc) > 0
	st.PlainPublic = plainPublic(st.URL)
	if key, err := s.cssthemaKey(st); err == nil {
		st.KeyHint = keyHint(key)
	}
	if st.Skip == nil {
		st.Skip = []string{}
	}
	if st.ExtraPaths == nil {
		st.ExtraPaths = []string{}
	}
	for _, id := range skipHosts {
		st.SkipHosts = append(st.SkipHosts, int(id))
	}
	if st.StartPaths == nil {
		st.StartPaths = map[string]string{}
	}
	if st.HostPaths == nil {
		st.HostPaths = map[string][]string{}
	}
	return st, nil
}

// SaveCssthema bewaart de koppeling.
func (s *Service) SaveCssthema(ctx context.Context, actor events.Actor, in CssthemaInput) (CssthemaSettings, error) {
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	in.URL = strings.TrimSuffix(in.URL, "/api/v1")
	if in.URL != "" && !cssthemaURLRe.MatchString(in.URL) {
		return CssthemaSettings{}, invalid("%q is geen adres van LookForge (zoals http://10.42.0.30)", in.URL)
	}
	if in.Enabled && in.URL == "" {
		return CssthemaSettings{}, invalid("vul het adres van LookForge in")
	}
	key := strings.TrimSpace(in.APIKey)
	if key != "" && (!strings.HasPrefix(key, "ct_") || len(key) > 200 || strings.ContainsAny(key, " \r\n")) {
		return CssthemaSettings{}, invalid("de API-key van LookForge begint met ct_ (Beheer → API-keys in LookForge)")
	}
	skip := []string{}
	for _, w := range in.Skip {
		if w = strings.ToLower(strings.TrimSpace(w)); w != "" && !slices.Contains(skip, w) && len(skip) < 100 {
			skip = append(skip, w)
		}
	}
	old, err := s.CssthemaSettings(ctx)
	if err != nil {
		return CssthemaSettings{}, err
	}
	skipHosts := make([]int32, 0, len(old.SkipHosts))
	for _, id := range old.SkipHosts {
		skipHosts = append(skipHosts, int32(id))
	}
	if in.SkipHosts != nil {
		skipHosts = skipHosts[:0]
		for _, id := range in.SkipHosts {
			// Negatief: een herkende webdienst zonder proxy host (cssUnpublishedID).
			if id != 0 && !slices.Contains(skipHosts, int32(id)) && len(skipHosts) < 1000 {
				skipHosts = append(skipHosts, int32(id))
			}
		}
	}
	starts := old.StartPaths
	if in.StartPaths != nil {
		if starts, err = cleanStartPaths(in.StartPaths); err != nil {
			return CssthemaSettings{}, err
		}
	}
	hostPaths := old.HostPaths
	if in.HostPaths != nil {
		if hostPaths, err = cleanHostPaths(in.HostPaths); err != nil {
			return CssthemaSettings{}, err
		}
	}
	extra := old.ExtraPaths
	if in.ExtraPaths != nil {
		if extra, err = cleanExtraPaths(in.ExtraPaths); err != nil {
			return CssthemaSettings{}, err
		}
	}
	enc, keyID, broad := old.keyEnc, old.keyID, old.KeyBroad
	switch {
	case key != "":
		broad = false
		if in.URL != "" {
			// Mag de nieuwe key meer dan aanleveren? Dan een melding in Aandacht nodig.
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			broad = keyReadsServices(cctx, &http.Client{Timeout: 10 * time.Second, CheckRedirect: noRedirect}, in.URL, key)
			cancel()
		}
		if s.Box == nil {
			return CssthemaSettings{}, invalid("geen masterkey: ClusterForge kan de API-key niet versleuteld bewaren")
		}
		enc, keyID = s.Box.Seal([]byte(key), cssthemaAAD), s.Box.KeyID
	case in.ClearKey:
		enc, keyID, broad = nil, "", false
	}
	if in.Enabled && len(enc) == 0 {
		return CssthemaSettings{}, invalid("plak de API-key van LookForge (scopes services:read en services:write)")
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO publish_cssthema (id, enabled, url, api_key, api_key_key, skip, extra_paths, skip_hosts, start_paths, key_broad, host_paths, updated_at)
		VALUES (true, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now())
		ON CONFLICT (id) DO UPDATE SET enabled = $1, url = $2, api_key = $3, api_key_key = $4, skip = $5, extra_paths = $6,
			skip_hosts = $7, start_paths = $8, key_broad = $9, host_paths = $10, updated_at = now()`,
		in.Enabled, in.URL, enc, keyID, skip, extra, skipHosts, starts, broad, hostPaths); err != nil {
		return CssthemaSettings{}, err
	}
	s.event(ctx, actor, "publish.cssthema_saved", map[string]any{"enabled": in.Enabled, "url": in.URL, "key_changed": key != "" || in.ClearKey})
	if in.Enabled {
		s.Kick()
	}
	return s.CssthemaSettings(ctx)
}

// cleanExtraPaths controleert de extra paden: beginnen met /, geen query of
// fragment, niet de startpagina, hoogstens cssthemaMaxExtra.
func cleanExtraPaths(in []string) ([]string, error) {
	out := []string{}
	names := map[string]bool{}
	for _, p := range in {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if p == "/" || !cssPathRe.MatchString(p) || strings.Contains(p, "..") {
			return nil, invalid("%q is geen geldig pad (zoals /login, zonder ? of #)", p)
		}
		if names[cssPageName(p)] {
			continue
		}
		names[cssPageName(p)] = true
		out = append(out, p)
	}
	if len(out) > cssthemaMaxExtra {
		return nil, invalid("hoogstens %d extra pagina's per host", cssthemaMaxExtra)
	}
	return out, nil
}

// cleanStartPaths controleert de startpaden: domein in kleine letters, pad
// zoals bij de extra pagina's; "/" of leeg haalt het domein weg.
func cleanStartPaths(in map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for d, p := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		p = strings.TrimSpace(p)
		if d == "" || p == "" || p == "/" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if !cssDomainRe.MatchString(d) {
			return nil, invalid("%q is geen domein (zoals plex.example.com)", d)
		}
		if !cssPathRe.MatchString(p) || strings.Contains(p, "..") {
			return nil, invalid("%q is geen geldig startpad (zoals /web, zonder ? of #)", p)
		}
		out[d] = p
	}
	if len(out) > 200 {
		return nil, invalid("hoogstens 200 startpaden")
	}
	return out, nil
}

// cleanHostPaths controleert de extra pagina's per domein, zoals de
// algemene; een domein zonder paden valt weg.
func cleanHostPaths(in map[string][]string) (map[string][]string, error) {
	out := map[string][]string{}
	for d, paths := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		if !cssDomainRe.MatchString(d) {
			return nil, invalid("%q is geen domein (zoals grafana.example.com)", d)
		}
		clean, err := cleanExtraPaths(paths)
		if err != nil {
			return nil, err
		}
		if len(clean) > 0 {
			out[d] = clean
		}
	}
	if len(out) > 200 {
		return nil, invalid("hoogstens 200 hosts met eigen pagina's")
	}
	return out, nil
}

// keyHint geeft ct_<prefix> van een key ct_<prefix>_<geheim>.
func keyHint(key string) string {
	rest, ok := strings.CutPrefix(key, "ct_")
	if !ok {
		return ""
	}
	prefix, _, ok := strings.Cut(rest, "_")
	if !ok || prefix == "" || len(prefix) > 16 {
		return ""
	}
	return "ct_" + prefix
}

func (s *Service) cssthemaKey(st CssthemaSettings) (string, error) {
	if len(st.keyEnc) == 0 {
		return "", errors.New("geen API-key")
	}
	if s.Box == nil {
		return "", errors.New("geen masterkey")
	}
	b, err := s.Box.Open(st.keyEnc, cssthemaAAD, st.keyID)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// CssthemaOverview geeft de koppeling en de stand per host.
func (s *Service) CssthemaOverview(ctx context.Context) (*CssthemaView, error) {
	st, err := s.CssthemaSettings(ctx)
	if err != nil {
		return nil, err
	}
	pages, err := s.cssthemaPages(ctx)
	if err != nil {
		return nil, err
	}
	v := &CssthemaView{Settings: st, Pages: []CssthemaPage{}, LastRound: s.cssthemaLastRound(ctx), OldAgents: []CssthemaOldAgent{}}
	for _, p := range pages {
		p.Off = slices.Contains(st.SkipHosts, p.HostID)
		v.Pages = append(v.Pages, p)
	}
	slices.SortFunc(v.Pages, func(a, b CssthemaPage) int {
		if c := strings.Compare(a.Domain, b.Domain); c != 0 {
			return c
		}
		if (a.Page == cssthemaStart) != (b.Page == cssthemaStart) {
			if a.Page == cssthemaStart {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Page, b.Page)
	})
	if ov, err := s.Overview(ctx); err == nil {
		nodes, _ := s.nodes(ctx)
		targets := cssTargets(ov, nodes, st.Skip, st.SkipHosts, nil)
		for _, t := range targets {
			if _, ok := pages[cssKey{t.HostID, cssthemaStart}]; !ok {
				v.Waiting++
			}
		}
		if st.Enabled {
			v.Next = cssNext(targets, s.nodeVersions(ctx), pages, st, s.Now())
		}
		v.OldAgents = cssOldAgents(ov, nodes, st.Skip, st.SkipHosts)
	}
	return v, nil
}

func (s *Service) cssthemaPages(ctx context.Context) (map[cssKey]CssthemaPage, error) {
	rows, err := s.pool.Query(ctx, `SELECT host_id, page, domain, node, app, version, path, status, detail, snapshot_id, sha256, checked_at, sent_at, failing_since
		FROM publish_cssthema_pages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[cssKey]CssthemaPage{}
	for rows.Next() {
		var p CssthemaPage
		if err := rows.Scan(&p.HostID, &p.Page, &p.Domain, &p.Node, &p.App, &p.Version, &p.Path, &p.Status, &p.Detail, &p.SnapshotID, &p.sha,
			&p.CheckedAt, &p.SentAt, &p.FailingSince); err != nil {
			return nil, err
		}
		out[cssKey{p.HostID, p.Page}] = p
	}
	return out, rows.Err()
}

func (s *Service) saveCssthemaPage(ctx context.Context, t cssTarget, p CssthemaPage, sent bool) {
	if p.Page == "" {
		p.Page = cssthemaStart
	}
	var nodeID *uuid.UUID
	if t.NodeID != uuid.Nil {
		nodeID = &t.NodeID
	}
	// was: de pagina gaf al een fout vóór deze ronde (de CTE ziet de oude rij).
	var was bool
	if err := s.pool.QueryRow(ctx, `WITH old AS (SELECT failing_since FROM publish_cssthema_pages WHERE host_id = $1 AND page = $13)
		INSERT INTO publish_cssthema_pages
		(host_id, domain, node_id, node, app, version, path, status, detail, snapshot_id, sha256, checked_at, sent_at, page, failing_since)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now(), CASE WHEN $12 THEN now() END, $13, CASE WHEN $8 = 'fout' THEN now() END)
		ON CONFLICT (host_id, page) DO UPDATE SET domain = $2, node_id = $3, node = $4, app = $5, version = $6, path = $7, status = $8,
			detail = $9, snapshot_id = CASE WHEN $10 = '' THEN publish_cssthema_pages.snapshot_id ELSE $10 END,
			sha256 = CASE WHEN $11 = '' THEN publish_cssthema_pages.sha256 ELSE $11 END, checked_at = now(),
			sent_at = CASE WHEN $12 THEN now() ELSE publish_cssthema_pages.sent_at END,
			failing_since = CASE WHEN $8 = 'fout' THEN coalesce(publish_cssthema_pages.failing_since, now()) END
		RETURNING coalesce((SELECT failing_since IS NOT NULL FROM old), false)`,
		t.HostID, t.Domain, nodeID, t.Node, t.App, t.Version, p.Path, p.Status, clip(p.Detail, 500), p.SnapshotID, p.sha, sent, p.Page).Scan(&was); err != nil {
		s.log.Warn("cssthema: saving the state", "host", t.Domain, "err", err)
		return
	}
	s.cssthemaTurned(ctx, t, p, was)
}

// cssthemaTurned schrijft een event als een pagina begint te falen of weer
// lukt, zodat het in de activiteit en de tijdlijn van What Broke staat.
func (s *Service) cssthemaTurned(ctx context.Context, t cssTarget, p CssthemaPage, was bool) {
	now := p.Status == CSSError
	if s.ev == nil || now == was {
		return
	}
	e := events.Event{Actor: events.System(), SubjectType: "publish", SubjectID: t.Domain,
		Action: "publish.cssthema_recovered", Payload: map[string]any{"host": t.Domain, "page": p.Page, "status": p.Status}}
	if now {
		e.Action = "publish.cssthema_failed"
		e.Payload["detail"] = clip(p.Detail, 200)
	}
	if err := s.ev.Write(ctx, nil, e); err != nil {
		s.log.Warn("writing an event failed", "action", e.Action, "err", err)
	}
}

func clip(s string, n int) string { return textcut.At(s, n) }

// cssTargets zijn de hosts met een webdienst op een node die een pagina
// kan ophalen. only beperkt tot die host-id's.
func cssTargets(ov *Overview, nodes []nodeRow, skip []string, skipHosts, only []int) []cssTarget {
	byKey := map[string]ServiceRow{}
	for _, r := range ov.Services {
		byKey[r.Key] = r
	}
	byID := map[uuid.UUID]nodeRow{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	var out []cssTarget
	for _, h := range ov.Hosts {
		domain, ok := cssHostDomain(h, skip, skipHosts, only)
		if !ok {
			continue
		}
		r, ok := byKey[h.ServiceKey]
		if !ok || !r.Web || r.Port < 1 {
			continue
		}
		var pick *nodeRow
		for _, ns := range r.Nodes {
			if n, ok := byID[ns.ID]; ok && n.Ready() == "" && n.Protocol >= protocol.PageSince {
				pick = &n
				break
			}
		}
		if pick == nil {
			continue
		}
		app, version := appOf(r)
		out = append(out, cssTarget{HostID: h.ID, Domain: domain, NodeID: pick.ID, Node: pick.Hostname, Port: r.Port,
			HTTPS: r.Kind == protocol.WebKindHTTPS, App: app, Version: version})
	}
	return append(out, cssUnpublished(ov, byID, skip, skipHosts, only)...)
}

// cssUnpublished zijn de herkende webdiensten zonder proxy host in NPM: ook
// die gaan naar cssthema, onder de naam <label>.<node> (of <label>.<cluster>
// als de dienst op elke node draait), met een vaste negatieve host-id uit de
// sleutel van de dienst. Zo kan cssthema er ook een thema voor maken; per
// dienst uit te zetten zoals een proxy host (skipHosts).
func cssUnpublished(ov *Overview, byID map[uuid.UUID]nodeRow, skip []string, skipHosts, only []int) []cssTarget {
	used := map[string]bool{}
	for _, h := range ov.Hosts {
		if h.ServiceKey != "" {
			used[h.ServiceKey] = true
		}
	}
	var out []cssTarget
	for _, r := range ov.Services {
		if !r.Web || r.Port < 1 || used[r.Key] || len(r.Published) > 0 {
			continue
		}
		id := cssUnpublishedID(r.Key)
		if slices.Contains(skipHosts, id) || (len(only) > 0 && !slices.Contains(only, id)) {
			continue
		}
		var pick *nodeRow
		for _, ns := range r.Nodes {
			if n, ok := byID[ns.ID]; ok && n.Ready() == "" && n.Protocol >= protocol.PageSince {
				pick = &n
				break
			}
		}
		if pick == nil {
			continue
		}
		domain, ok := cssUnpublishedDomain(r, pick.Hostname)
		if !ok || slices.ContainsFunc(skip, func(w string) bool { return strings.Contains(domain, w) }) {
			continue
		}
		app, version := appOf(r)
		out = append(out, cssTarget{HostID: id, Domain: domain, NodeID: pick.ID, Node: pick.Hostname, Port: r.Port,
			HTTPS: r.Kind == protocol.WebKindHTTPS, App: app, Version: version})
	}
	return out
}

var cssLabelRe = regexp.MustCompile(`[^a-z0-9-]+`)

// cssUnpublishedDomain maakt de naam waaronder een dienst zonder proxy host
// in cssthema komt: <label>.<node>, of <label>.<cluster> als hij op elke node
// draait.
func cssUnpublishedDomain(r ServiceRow, node string) (string, bool) {
	part := func(s string) string { return strings.Trim(cssLabelRe.ReplaceAllString(strings.ToLower(s), "-"), "-") }
	label := part(r.Label)
	if label == "" {
		label, _ = appOf(r)
		label = part(label)
	}
	where := part(node)
	if r.OnAll && r.ClusterName != "" {
		where = part(r.ClusterName)
	}
	if label == "" || where == "" || len(label) > 63 || len(where) > 63 {
		return "", false
	}
	domain := label + "." + where
	return domain, cssDomainRe.MatchString(domain)
}

// cssUnpublishedID is de vaste host-id van een dienst zonder proxy host:
// negatief, zodat hij nooit botst met een id van NPM.
func cssUnpublishedID(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return -int(h.Sum32()&0x3fffffff) - 1
}

// cssHostDomain geeft het domein van een host die naar cssthema mag: aan,
// met een dienst, geen wildcard, niet uitgezet of overgeslagen.
func cssHostDomain(h HostView, skip []string, skipHosts, only []int) (string, bool) {
	if !h.Enabled || h.ServiceKey == "" || len(h.Domains) == 0 || (len(only) > 0 && !slices.Contains(only, h.ID)) ||
		slices.Contains(skipHosts, h.ID) {
		return "", false
	}
	domain := strings.ToLower(h.Domains[0])
	if strings.HasPrefix(domain, "*.") || !protocol.ValidDomain(domain) || slices.ContainsFunc(skip, func(w string) bool { return strings.Contains(domain, w) }) {
		return "", false
	}
	return domain, true
}

// CssthemaOldAgent is een host die wacht op een nieuwere agent: zijn dienst
// draait alleen op nodes met een agent onder protocol.PageSince.
type CssthemaOldAgent struct {
	Domain   string `json:"domain"`
	Node     string `json:"node"`
	Protocol int    `json:"protocol"`
}

// cssOldAgents geeft de hosts die cssTargets overslaat omdat geen enkele
// online node een agent heeft die pagina's kan ophalen (offline nodes tellen
// niet: daar helpt bijwerken niet).
func cssOldAgents(ov *Overview, nodes []nodeRow, skip []string, skipHosts []int) []CssthemaOldAgent {
	byKey := map[string]ServiceRow{}
	for _, r := range ov.Services {
		byKey[r.Key] = r
	}
	byID := map[uuid.UUID]nodeRow{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	out := []CssthemaOldAgent{}
	for _, h := range ov.Hosts {
		domain, ok := cssHostDomain(h, skip, skipHosts, nil)
		if !ok {
			continue
		}
		r, ok := byKey[h.ServiceKey]
		if !ok || !r.Web || r.Port < 1 {
			continue
		}
		var old *nodeRow
		fine := false
		for _, ns := range r.Nodes {
			n, ok := byID[ns.ID]
			if !ok || !n.Online {
				continue
			}
			if n.Ready() == "" && n.Protocol >= protocol.PageSince {
				fine = true
				break
			}
			if n.Protocol < protocol.PageSince && old == nil {
				old = &n
			}
		}
		if !fine && old != nil {
			out = append(out, CssthemaOldAgent{Domain: domain, Node: old.Hostname, Protocol: old.Protocol})
		}
	}
	slices.SortFunc(out, func(a, b CssthemaOldAgent) int { return strings.Compare(a.Domain, b.Domain) })
	return out
}

// appOf haalt app en versie uit het image (jc21/nginx-proxy-manager:2.12.3)
// of de naam van de dienst.
func appOf(r ServiceRow) (string, string) {
	if img := r.Image; img != "" {
		if i := strings.Index(img, "@"); i >= 0 {
			img = img[:i]
		}
		name, tag := img, ""
		if i := strings.LastIndex(img, ":"); i > strings.LastIndex(img, "/") {
			name, tag = img[:i], img[i+1:]
		}
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		return clip(name, 120), clip(tag, 120)
	}
	for _, n := range []string{r.Unit, r.Name, r.Title} {
		if n = strings.TrimSuffix(strings.TrimPrefix(n, "cf-"), ".service"); n != "" {
			return clip(n, 120), ""
		}
	}
	return "", ""
}

// nodeVersions leest de versie van de template-app per node (facts).
func (s *Service) nodeVersions(ctx context.Context) map[uuid.UUID]protocol.AppStatus {
	out := map[uuid.UUID]protocol.AppStatus{}
	rows, err := s.pool.Query(ctx, `SELECT node_id, coalesce(facts->'apps', '[]'::jsonb) FROM node_facts`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var b []byte
		if rows.Scan(&id, &b) != nil {
			continue
		}
		var apps []protocol.AppStatus
		if json.Unmarshal(b, &apps) == nil && len(apps) > 0 {
			out[id] = apps[0]
		}
	}
	return out
}

// due zegt of een host deze ronde aan de beurt is.
func cssDue(t cssTarget, p CssthemaPage, ok bool, now time.Time) bool {
	switch {
	case !ok || p.CheckedAt == nil:
		return true
	case p.Version != t.Version || p.Node != t.Node:
		return true
	case p.Status == CSSError:
		return now.Sub(*p.CheckedAt) >= cssRetryWait(p, now)
	default:
		return now.Sub(*p.CheckedAt) >= cssthemaEvery
	}
}

// cssDueJobs kiest de pagina's voor deze ronde: per host de start (op zijn
// startpad) en de extra paden, alleen die aan de beurt zijn (force: alle) en
// hoogstens cssthemaPerRound (force: geen grens); met page alleen die pagina.
func cssDueJobs(targets []cssTarget, versions map[uuid.UUID]protocol.AppStatus, pages map[cssKey]CssthemaPage,
	st CssthemaSettings, force bool, page string, now time.Time) []cssJob {
	var due []cssJob
	for _, t := range targets {
		if a, ok := versions[t.NodeID]; ok && t.Version == "" && a.Version != "" {
			// Template-app zonder image: de commit uit de facts.
			if t.App == "" {
				t.App = a.App
			}
			t.Version = clip(a.Version, 40)
		}
		for _, pg := range hostPages(st, t.Domain) {
			if page != "" && pg[0] != page {
				continue
			}
			if !force && len(due) >= cssthemaPerRound {
				return due
			}
			if sp, ok := st.StartPaths[strings.ToLower(t.Domain)]; ok && pg[0] == cssthemaStart {
				pg[1] = sp
			}
			p, ok := pages[cssKey{t.HostID, pg[0]}]
			if !force && !cssDue(t, p, ok, now) {
				continue
			}
			due = append(due, cssJob{t: t, page: pg[0], path: pg[1]})
		}
	}
	return due
}

// cssRetryWait: hoe lang een foute pagina wacht voor een nieuwe poging. Zo
// lang als ze al faalt, minstens cssthemaRetry en hoogstens cssthemaEvery:
// een app die even plat lag komt snel terug, een die al dagen weg is kost
// niet elk half uur een poging.
func cssRetryWait(p CssthemaPage, now time.Time) time.Duration {
	if p.FailingSince == nil {
		return cssthemaRetry
	}
	return min(max(now.Sub(*p.FailingSince), cssthemaRetry), cssthemaEvery)
}

// cssNext beschrijft de volgende ronde: de pagina's die cssDueJobs nu zou
// kiezen, of anders wanneer de eerste weer aan de beurt is.
func cssNext(targets []cssTarget, versions map[uuid.UUID]protocol.AppStatus, pages map[cssKey]CssthemaPage,
	st CssthemaSettings, now time.Time) *CssthemaNext {
	due := cssDueJobs(targets, versions, pages, st, false, "", now)
	n := &CssthemaNext{Due: len(due), Sample: []string{}}
	for _, j := range due {
		if len(n.Sample) == 5 {
			break
		}
		name := j.t.Domain
		if j.page != cssthemaStart {
			name += " · " + j.page
		}
		n.Sample = append(n.Sample, name)
	}
	if len(due) > 0 {
		return n
	}
	for _, t := range targets {
		for _, pg := range hostPages(st, t.Domain) {
			p, ok := pages[cssKey{t.HostID, pg[0]}]
			if !ok || p.CheckedAt == nil {
				continue
			}
			wait := cssthemaEvery
			if p.Status == CSSError {
				wait = cssRetryWait(p, now)
			}
			at := p.CheckedAt.Add(wait)
			if n.At == nil || at.Before(*n.At) {
				n.At = &at
			}
		}
	}
	return n
}

// SyncCssthema haalt de pagina's op die aan de beurt zijn (force: alle, of
// alleen only; met page alleen die pagina) en levert ze aan cssthema. Geeft
// het aantal pagina's per stand.
func (s *Service) SyncCssthema(ctx context.Context, force bool, only []int, page string) (map[string]int, error) {
	st, err := s.CssthemaSettings(ctx)
	if err != nil {
		return nil, err
	}
	if !st.Enabled {
		if force {
			return nil, invalid("de koppeling met LookForge staat uit")
		}
		return nil, nil
	}
	key, err := s.cssthemaKey(st)
	if err != nil {
		return nil, invalid("de API-key van LookForge is niet te lezen (%v); plak hem opnieuw", err)
	}
	ov, err := s.Overview(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := s.nodes(ctx)
	if err != nil {
		return nil, err
	}
	pages, err := s.cssthemaPages(ctx)
	if err != nil {
		return nil, err
	}
	versions := s.nodeVersions(ctx)
	now := s.Now()
	if len(only) == 0 && len(ov.Hosts) > 0 {
		s.cleanCssthemaPages(ctx, cssAlive(ov), st, pages)
	}
	due := cssDueJobs(cssTargets(ov, nodes, st.Skip, st.SkipHosts, only), versions, pages, st, force, page, now)
	return s.runCssJobs(ctx, st.URL, key, due, pages, force, now), nil
}

// runCssJobs voert de pagina's van één ronde uit, hoogstens cssthemaParallel
// tegelijk, en bewaart de ronde als er iets te doen was. Geeft het aantal
// pagina's per stand.
func (s *Service) runCssJobs(ctx context.Context, base, key string, due []cssJob, pages map[cssKey]CssthemaPage, force bool, now time.Time) map[string]int {
	started := time.Now()
	// Hoogstens cssthemaParallel tegelijk: elke agent werkt voor zijn eigen
	// app, cssthema krijgt nooit meer dan een paar tegelijk.
	sem := make(chan struct{}, cssthemaParallel)
	var wg sync.WaitGroup
	var mu sync.Mutex
	counts := map[string]int{}
	for _, j := range due {
		p, ok := pages[cssKey{j.t.HostID, j.page}]
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			// Gaf cssthema een 429, dan de rest van de ronde niet meer sturen:
			// die pagina's blijven aan de beurt voor later.
			status := CSSDeferred
			if s.Now().Unix() >= s.cssBusyUntil.Load() {
				status = s.cssthemaOne(ctx, base, key, j, p, ok, force)
			}
			mu.Lock()
			counts[status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(due) > 0 {
		s.saveCssthemaRound(ctx, CssthemaRound{At: now, Ms: int(time.Since(started).Milliseconds()), Counts: counts})
	}
	return counts
}

// saveCssthemaRound bewaart de laatste ronde; een fout komt alleen in de log.
func (s *Service) saveCssthemaRound(ctx context.Context, r CssthemaRound) {
	if _, err := s.pool.Exec(ctx, `UPDATE publish_cssthema SET last_round_at = $1, last_round_ms = $2, last_round = $3`,
		r.At, r.Ms, r.Counts); err != nil {
		s.log.Warn("cssthema: last round not saved", "err", err)
	}
}

// cssthemaLastRound leest de laatste ronde; nil als er nog geen was.
func (s *Service) cssthemaLastRound(ctx context.Context) *CssthemaRound {
	var at *time.Time
	r := CssthemaRound{Counts: map[string]int{}}
	err := s.pool.QueryRow(ctx, `SELECT last_round_at, last_round_ms, last_round FROM publish_cssthema`).Scan(&at, &r.Ms, &r.Counts)
	if err != nil || at == nil {
		return nil
	}
	r.At = *at
	return &r
}

// cssAlive zijn de host-id's die nog bestaan: de proxy hosts van NPM en de
// herkende webdiensten zonder proxy host.
func cssAlive(ov *Overview) map[int]bool {
	alive := map[int]bool{}
	for _, h := range ov.Hosts {
		alive[h.ID] = true
	}
	for _, r := range ov.Services {
		if r.Web {
			alive[cssUnpublishedID(r.Key)] = true
		}
	}
	return alive
}

// cleanCssthemaPages haalt de stand weg van hosts die niet meer in NPM staan
// en van extra pagina's die niet meer ingesteld zijn.
func (s *Service) cleanCssthemaPages(ctx context.Context, alive map[int]bool, st CssthemaSettings, pages map[cssKey]CssthemaPage) {
	wanted := func(p CssthemaPage, name string) bool {
		for _, pg := range hostPages(st, p.Domain) {
			if pg[0] == name {
				return true
			}
		}
		return false
	}
	var hostIDs []int32
	var names []string
	for k, p := range pages {
		if !alive[k.Host] || !wanted(p, k.Page) {
			hostIDs = append(hostIDs, int32(k.Host))
			names = append(names, k.Page)
		}
	}
	if len(hostIDs) == 0 {
		return
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM publish_cssthema_pages p USING unnest($1::int[], $2::text[]) AS g(host_id, page)
		WHERE p.host_id = g.host_id AND p.page = g.page`, hostIDs, names); err != nil {
		s.log.Warn("cssthema: oude hosts opruimen", "err", err)
	}
}

// cssthemaOne doet één pagina en geeft de stand waarin ze eindigde.
func (s *Service) cssthemaOne(ctx context.Context, base, key string, j cssJob, prev CssthemaPage, hadPrev, force bool) (status string) {
	t := j.t
	p := CssthemaPage{Page: j.page, Path: j.path}
	defer func() { status = p.Status }()
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := s.bus.Web(cctx, t.NodeID, protocol.WebRequest{
		ID: uuid.NewString(), Deadline: time.Now().Add(callTimeout), Op: protocol.WebOpPage,
		Page: &protocol.WebPage{Port: t.Port, HTTPS: t.HTTPS, Host: t.Domain, Path: j.path},
	})
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	if res.Page != nil && res.Page.FinalPath != "" {
		p.Path = res.Page.FinalPath
	}
	extra := j.page != cssthemaStart
	switch {
	case extra && res.Page != nil && res.Page.Status >= 400:
		// Een extra pad dat deze app niet heeft: geen fout.
		p.Status, p.Detail = CSSSkipped, fmt.Sprintf("deze app heeft geen %s (http %d)", j.path, res.Page.Status)
		s.saveCssthemaPage(ctx, t, p, false)
		return
	case extra && err == nil && res.Page != nil && res.Page.FinalPath == "/":
		p.Status, p.Detail = CSSSkipped, j.path+" stuurt door naar de startpagina"
		s.saveCssthemaPage(ctx, t, p, false)
		return
	case err != nil:
		p.Status, p.Detail = CSSError, "agent op "+t.Node+": "+err.Error()
		s.saveCssthemaPage(ctx, t, p, false)
		return
	case res.Page == nil:
		p.Status, p.Detail = CSSError, "de agent gaf geen pagina"
		s.saveCssthemaPage(ctx, t, p, false)
		return
	case res.Page.OffHost != "":
		p.Status, p.Detail = CSSSkipped, "de app stuurt door naar "+res.Page.OffHost+" (een login op een andere host); leg die pagina vast met vastleggen.py"
		s.saveCssthemaPage(ctx, t, p, false)
		return
	}
	pg := res.Page
	p.sha = pg.SHA256
	note := fmt.Sprintf("%d stylesheets, %d afbeeldingen/fonts", pg.Sheets, pg.Assets)
	if pg.Shell {
		note = "alleen een lege shell: de app bouwt de pagina met JavaScript op, dus de snapshot toont weinig; leg hem vast met vastleggen.py. " + note
	}
	if len(pg.Missing) > 0 {
		note += fmt.Sprintf("; %d stylesheets niet mee (%s)", len(pg.Missing), strings.Join(pg.Missing[:min(3, len(pg.Missing))], ", "))
	}
	if !force && hadPrev && prev.sha == pg.SHA256 && (prev.Status == CSSSent || prev.Status == CSSUnchanged) &&
		prev.SentAt != nil && s.Now().Sub(*prev.SentAt) < cssthemaResend && prev.Version == t.Version {
		p.Status, p.Detail = CSSUnchanged, "niets veranderd sinds "+prev.SentAt.Local().Format("02/01 15:04")+"; "+note
		s.saveCssthemaPage(ctx, t, p, false)
		return
	}
	out, err := pushCssthema(ctx, base, key, t, j.page, pg)
	if busy := (*cssBusyError)(nil); errors.As(err, &busy) {
		s.cssBusyUntil.Store(s.Now().Add(busy.retry).Unix())
	}
	if err != nil {
		p.Status, p.Detail = CSSError, "LookForge: "+err.Error()
		p.sha = ""
		s.saveCssthemaPage(ctx, t, p, false)
		return
	}
	p.SnapshotID = out.SnapshotID
	p.Status = CSSSent
	if out.Unchanged {
		p.Status = CSSUnchanged
	}
	p.Detail = note
	s.saveCssthemaPage(ctx, t, p, true)
	return
}

// cssBusyError: cssthema gaf een 429; de rest van de ronde wacht retry.
type cssBusyError struct {
	msg   string
	retry time.Duration
}

func (e *cssBusyError) Error() string { return e.msg }

// CSSDeferred: niet geprobeerd, want cssthema vroeg om te wachten (429).
const CSSDeferred = "uitgesteld"

type cssthemaResult struct {
	SnapshotID string `json:"snapshot_id"`
	Unchanged  bool   `json:"unchanged"`
}

// pushCssthema stuurt één pagina naar cssthema.
func pushCssthema(ctx context.Context, base, key string, t cssTarget, page string, pg *protocol.PageResult) (cssthemaResult, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range map[string]string{"hostname": t.Domain, "page": page, "app": t.App, "app_version": t.Version,
		"node": t.Node, "path": pg.FinalPath} {
		if v != "" {
			_ = mw.WriteField(k, v)
		}
	}
	fw, err := mw.CreateFormFile("file", "index.zip")
	if err != nil {
		return cssthemaResult{}, err
	}
	if _, err := fw.Write(pg.Zip); err != nil {
		return cssthemaResult{}, err
	}
	if err := mw.Close(); err != nil {
		return cssthemaResult{}, err
	}
	u, err := url.Parse(base + "/api/v1/agent-snapshots")
	if err != nil {
		return cssthemaResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), &body)
	if err != nil {
		return cssthemaResult{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ClusterForge-cssthema/1")
	c := &http.Client{Timeout: 60 * time.Second, CheckRedirect: noRedirect}
	res, err := c.Do(req)
	if err != nil {
		return cssthemaResult{}, fmt.Errorf("niet bereikbaar op %s: %w", base, unwrapURLErr(err))
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != http.StatusOK {
		var prob struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
		}
		_ = json.Unmarshal(data, &prob)
		msg := strings.TrimSpace(prob.Title + ": " + prob.Detail)
		if prob.Title == "" {
			msg = strings.TrimSpace(string(data))
		}
		if hint := redirectHint(res); hint != "" {
			return cssthemaResult{}, fmt.Errorf("http %d: %s", res.StatusCode, clip(hint, 300))
		}
		switch res.StatusCode {
		case http.StatusUnauthorized:
			msg = "de API-key is ongeldig, ingetrokken of verlopen (" + msg + ")"
		case http.StatusTooManyRequests:
			msg = "LookForge neemt even niets meer aan van deze key (te veel pagina's); ClusterForge probeert het over " +
				cmp.Or(res.Header.Get("Retry-After"), "enkele") + " s opnieuw"
			retry, err := strconv.Atoi(res.Header.Get("Retry-After"))
			if err != nil || retry <= 0 || retry > 3600 {
				retry = 300
			}
			return cssthemaResult{}, &cssBusyError{msg: fmt.Sprintf("http %d: %s", res.StatusCode, msg), retry: time.Duration(retry) * time.Second}
		case http.StatusForbidden:
			msg = "geweigerd: heeft de key scope snapshots:push en staat ClusterForge in TRUSTED_PROXIES van LookForge? (" + msg + ")"
		case http.StatusRequestEntityTooLarge:
			// nginx antwoordt met HTML: die tekst zegt niets.
			msg = fmt.Sprintf("de pagina is te groot voor LookForge (%.1f MB, de grens is 4 MB); zet dit pad uit of leg de pagina vast met vastleggen.py",
				float64(len(pg.Zip))/(1<<20))
		case http.StatusUnprocessableEntity:
			msg = "LookForge kon de pagina niet lezen (" + msg + "); werk de agent op deze node bij of meld het met de foutmelding"
		}
		return cssthemaResult{}, fmt.Errorf("http %d: %s", res.StatusCode, clip(msg, 300))
	}
	var out cssthemaResult
	if err := json.Unmarshal(data, &out); err != nil {
		return cssthemaResult{}, fmt.Errorf("onverwacht antwoord: %w", err)
	}
	return out, nil
}

// noRedirect: nooit een doorverwijzing volgen met de key in de header. Een
// POST wordt na een 301/302 een GET zonder pagina, en een doorverwijzing naar
// een andere host zou de key daar kunnen afleveren.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// redirectHint: cssthema (of NPM ervoor) stuurt door, bijvoorbeeld van http
// naar https of naar een andere naam. Dan moet het adres in de koppeling dat
// nieuwe adres zijn; "" als het geen doorverwijzing is.
func redirectHint(res *http.Response) string {
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return ""
	}
	loc := res.Header.Get("Location")
	if loc == "" {
		return "LookForge stuurt door zonder nieuw adres; controleer het adres in de koppeling"
	}
	if u, err := res.Request.URL.Parse(loc); err == nil {
		u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/api/v1/agent-snapshots"), "/api/v1/meta")
		u.RawQuery, u.Fragment = "", ""
		loc = strings.TrimRight(u.String(), "/")
	}
	return "LookForge stuurt door naar " + loc + "; vul dat adres in bij de koppeling (ClusterForge volgt geen doorverwijzing met de key)"
}

func unwrapURLErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// CssthemaTest is de uitkomst van "Verbinding testen".
type CssthemaTest struct {
	OK      bool   `json:"ok"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail"`
	// Broad: de key werkt, maar mag meer dan pagina's aanleveren.
	Broad bool `json:"broad,omitempty"`
}

// plainPublic: http (geen https) naar een host die geen LAN-adres is. Een IP
// telt als LAN als het privé, loopback of link-local is; een naam als ze
// geen punt heeft of eindigt op .lan, .local, .internal of .home.arpa.
func plainPublic(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return false
	}
	for _, suffix := range []string{".lan", ".local", ".internal", ".home.arpa", ".localdomain"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

// keyReadsServices kijkt of de key meer mag dan aanleveren: een key met alleen
// snapshots:push krijgt op GET /api/v1/services een 403.
func keyReadsServices(ctx context.Context, c *http.Client, base, key string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/services", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "ClusterForge-cssthema/1")
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// TestCssthema probeert de koppeling zonder iets te veranderen: /api/v1/meta
// (bereikbaar, versie) en een lege aanlevering (de key: 401 ongeldig, 403
// geen scope, 422 = key in orde, alleen geen pagina).
func (s *Service) TestCssthema(ctx context.Context, in CssthemaInput) (CssthemaTest, error) {
	st, err := s.CssthemaSettings(ctx)
	if err != nil {
		return CssthemaTest{}, err
	}
	base := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(in.URL), "/"), "/api/v1")
	if base == "" {
		base = st.URL
	}
	if !cssthemaURLRe.MatchString(base) {
		return CssthemaTest{}, invalid("%q is geen adres van LookForge (zoals http://10.42.0.30)", base)
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		if key, err = s.cssthemaKey(st); err != nil {
			return CssthemaTest{Detail: "Geen API-key: plak de key uit LookForge (Beheer → API-keys, scope snapshots:push)."}, nil
		}
	}
	return testCssthema(ctx, base, key), nil
}

func testCssthema(ctx context.Context, base, key string) CssthemaTest {
	c := &http.Client{Timeout: 15 * time.Second, CheckRedirect: noRedirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/meta", nil)
	if err != nil {
		return CssthemaTest{Detail: err.Error()}
	}
	res, err := c.Do(req)
	if err != nil {
		return CssthemaTest{Detail: fmt.Sprintf("LookForge is niet bereikbaar op %s: %v", base, unwrapURLErr(err))}
	}
	var meta struct {
		Version string `json:"version"`
	}
	data, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	_ = res.Body.Close()
	if hint := redirectHint(res); hint != "" {
		return CssthemaTest{Detail: hint + "."}
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(data, &meta) != nil {
		return CssthemaTest{Detail: fmt.Sprintf("%s/api/v1/meta gaf http %d; is dit het adres van LookForge?", base, res.StatusCode)}
	}
	out := CssthemaTest{Version: meta.Version}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("hostname", "verbindingstest.invalid")
	fw, _ := mw.CreateFormFile("file", "leeg.zip")
	_, _ = fw.Write([]byte("geen zip"))
	_ = mw.Close()
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/agent-snapshots", &body)
	if err != nil {
		out.Detail = err.Error()
		return out
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "ClusterForge-cssthema/1")
	res, err = c.Do(req)
	if err != nil {
		out.Detail = "aanleveren niet bereikbaar: " + unwrapURLErr(err).Error()
		return out
	}
	_ = res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnprocessableEntity, http.StatusOK:
		out.OK = true
		out.Detail = "LookForge " + meta.Version + " bereikbaar en de key mag pagina's aanleveren."
		if plainPublic(base) {
			out.Detail += " Let op: het adres gebruikt gewoon http naar een host buiten het LAN, dus de key gaat onversleuteld over het netwerk. Gebruik het LAN-adres van LookForge of https."
		}
		if keyReadsServices(ctx, c, base, key) {
			out.Broad = true
			out.Detail += " Maar de key mag ook meer (de diensten lezen): maak in LookForge een key met alleen scope snapshots:push en trek deze in, zodat een gelekte key niets anders kan."
		}
	case http.StatusUnauthorized:
		out.Detail = "LookForge is bereikbaar, maar de key is ongeldig, ingetrokken of verlopen."
	case http.StatusForbidden:
		out.Detail = "Geweigerd: geef de key scope snapshots:push, en zet het IP van ClusterForge in TRUSTED_PROXIES van LookForge."
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		out.Detail = "Deze LookForge kent /api/v1/agent-snapshots nog niet: werk LookForge bij."
	default:
		out.Detail = fmt.Sprintf("Onverwacht antwoord http %d bij het aanleveren.", res.StatusCode)
	}
	return out
}

// cssthemaNotices: pagina's die al een dag niet in cssthema geraken. Weigert
// cssthema de key (401/403), dan is het rood: dan komt niets meer door.
func (s *Service) cssthemaNotices(ctx context.Context) []Notice {
	st, err := s.CssthemaSettings(ctx)
	if err != nil || !st.Enabled {
		return nil
	}
	pages, err := s.cssthemaPages(ctx)
	if err != nil {
		return nil
	}
	out := cssthemaNoticesFor(pages, s.Now())
	if n, ok := slowRoundNotice(s.cssthemaLastRound(ctx), s.Now()); ok {
		out = append(out, n)
	}
	if st.KeyBroad {
		out = append(out, broadKeyNotice(st.KeyHint))
	}
	return out
}

// slowRoundNotice: de laatste ronde (van het voorbije etmaal) duurde langer dan
// cssthemaSlowRound. Meestal een trage of hangende app, of te veel extra paden.
func slowRoundNotice(r *CssthemaRound, now time.Time) (Notice, bool) {
	if r == nil || time.Duration(r.Ms)*time.Millisecond <= cssthemaSlowRound || now.Sub(r.At) > cssthemaAlarm {
		return Notice{}, false
	}
	return Notice{ID: "publish-cssthema-slow",
		Title: fmt.Sprintf("De laatste ronde naar LookForge duurde %d minuten", r.Ms/60000),
		Detail: "een app antwoordt traag of er staan veel extra paden; kijk in de paginatabel welke pagina's lang duren " +
			"en zet hosts die je niet thematiseert uit",
		Href: "/publicatie?cssthema=1", Count: 1}, true
}

// broadKeyNotice: de bewaarde key mag meer dan aanleveren; lekt hij uit
// ClusterForge, dan kan iemand ook de diensten en thema's van cssthema lezen.
func broadKeyNotice(hint string) Notice {
	return Notice{ID: "publish-cssthema-broad-key", Title: "De API-key voor LookForge mag meer dan pagina's aanleveren",
		Detail: "maak in LookForge (Beheer → API-keys) een key met alleen scope snapshots:push, plak die in ClusterForge en trek " +
			cmp.Or(hint, "de oude") + " in",
		Href: "/publicatie?cssthema=1", Count: 1}
}

func cssthemaNoticesFor(pages map[cssKey]CssthemaPage, now time.Time) []Notice {
	var names, refused []string
	for _, p := range pages {
		if p.Status != CSSError || p.FailingSince == nil || now.Sub(*p.FailingSince) < cssthemaAlarm {
			continue
		}
		name := p.Domain
		if p.Page != "" && p.Page != cssthemaStart {
			name += " (" + p.Page + ")"
		}
		names = append(names, name)
		// Pages saved before the rename still say cssthema.
		detail := strings.ReplaceAll(p.Detail, "cssthema: ", "LookForge: ")
		if strings.Contains(detail, "LookForge: http 401") || strings.Contains(detail, "LookForge: http 403") {
			refused = append(refused, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	href := "/publicatie?cssthema=1"
	if len(refused) > 0 {
		return []Notice{{ID: "publish-cssthema-refused", Red: true, Title: "LookForge weigert de pagina's van ClusterForge al een dag",
			Detail: "de API-key is ingetrokken of mist scope snapshots:push; maak een nieuwe in LookForge (Beheer → API-keys)",
			Href:   href, Count: len(refused)}}
	}
	return []Notice{{ID: "publish-cssthema-failing", Title: fmt.Sprintf("%d pagina's geraken al een dag niet in LookForge", len(names)),
		Names: names, Href: href, Count: len(names)}}
}
