// Package ollamaaccess regelt de verbinding naar Ollama op de AI-machine
// (plugin ollama-toegang, Jonas 7/12): de nodes van een mediacluster met de
// AI-assistent (parameter ai_assistent van de template media-platform) en,
// met de plugin ai, ClusterForge zelf mogen naar de Ollama-poort; de rest
// niet.
//
// ClusterForge beheert Ollama zelf niet: het zet niets op de AI-machine
// behalve eigen firewallregels (firewall_rules met het commentaar
// "ollama-toegang: ..."), en die gelden alleen als de firewall van de
// AI-machine in ClusterForge op beheerd staat. Dan zet ufw de poort open
// voor de toegelaten bronnen; met "alleen de toegelaten bronnen" (standaard
// uit) gaat ze voor de rest dicht. Staat de firewall uit, of is de
// AI-machine geen node, dan verandert er niets en zegt het overzicht wat er
// ontbreekt.
package ollamaaccess

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/firewall"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Marker begint het commentaar van elke regel van deze plugin; andere
// regels raakt ze nooit.
const Marker = "ollama-toegang"

// Standaarden: zoals de template media-platform en de plugin ai.
const (
	DefaultURL = "http://192.168.10.151:11434"
	// MediaTemplate is de template van het mediaplatform.
	MediaTemplate = "media-platform"
	maxExtra      = 20
)

// Settings zijn de instellingen van de plugin.
type Settings struct {
	ExtraSources []string `json:"extra_sources"`
	// OnlyAllowed zet de poort dicht voor alle andere adressen. Standaard
	// uit: de AI-machine wordt elders beheerd en een andere gebruiker van
	// Ollama mag niet plots dicht staan.
	OnlyAllowed bool       `json:"only_allowed"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

// Source is een adres dat naar Ollama mag.
type Source struct {
	Address   string     `json:"address"`
	Label     string     `json:"label"`
	Kind      string     `json:"kind"` // media, clusterforge, extra
	ClusterID *uuid.UUID `json:"cluster_id,omitempty"`
	NodeID    *uuid.UUID `json:"node_id,omitempty"`
}

// Rule is een regel die de plugin op de AI-machine wil.
type Rule struct {
	Action  string `json:"action"`
	Source  string `json:"source"`
	Comment string `json:"comment"`
	// Present: de regel staat al bij de eigen regels.
	Present bool `json:"present"`
}

// Blocked is verkeer naar de Ollama-poort dat ufw weggooide.
type Blocked struct {
	Source   string    `json:"source"`
	Count    int64     `json:"count"`
	LastSeen time.Time `json:"last_seen"`
}

// Target is één Ollama met wie hem gebruikt.
type Target struct {
	URL  string `json:"url"`
	Host string `json:"host"`
	Port string `json:"port"`
	// Users: de clusters (en ClusterForge) die dit adres gebruiken.
	Users    []string   `json:"users"`
	NodeID   *uuid.UUID `json:"node_id"`
	Hostname string     `json:"hostname"`
	// Firewall: de stand van de firewall van de AI-machine in
	// ClusterForge (off, preview, managed), leeg als ze geen node is.
	Firewall string `json:"firewall"`
	// Applied: het firewallplan met deze regels staat op de AI-machine.
	Applied bool      `json:"applied"`
	Sources []Source  `json:"sources"`
	Rules   []Rule    `json:"rules"`
	Blocked []Blocked `json:"blocked"`
	Notes   []string  `json:"notes"`
}

// Overview is de stand van de plugin.
type Overview struct {
	Settings Settings   `json:"settings"`
	Targets  []Target   `json:"targets"`
	SyncedAt *time.Time `json:"synced_at"`
	Error    string     `json:"error"`
}

// Service houdt de regels bij.
type Service struct {
	pool *pgxpool.Pool
	fw   *firewall.Service
	ev   *events.Writer
	log  *slog.Logger
	// Kick laat de firewall meteen een ronde doen (plan opnieuw, en op een
	// beheerde node met automatisch toepassen ook toepassen).
	Kick func()
	// AIOn zegt of de plugin ai aan staat; AIURL is dan het adres van
	// Ollama dat ClusterForge zelf gebruikt.
	AIOn  func() bool
	AIURL func(ctx context.Context) string
	// Self geeft de adressen waarmee ClusterForge zelf bij de AI-machine
	// aankomt.
	Self func(ctx context.Context) []string
	// Resolve zoekt een hostnaam op (een test zet een vaste).
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// Enabled zegt of de plugin zelf aan staat: stopt de lus omdat hij uit
	// ging, dan haalt hij zijn regels weg.
	Enabled  func() bool
	Interval time.Duration

	mu       sync.Mutex
	syncedAt *time.Time
	lastErr  string
	kick     chan struct{}
}

func NewService(pool *pgxpool.Pool, fw *firewall.Service, ev *events.Writer, log *slog.Logger) *Service {
	return &Service{pool: pool, fw: fw, ev: ev, log: log, Interval: 2 * time.Minute, kick: make(chan struct{}, 1),
		Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}}
}

// FieldError is foute invoer.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Settings leest de instellingen.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st := Settings{ExtraSources: []string{}}
	err := s.pool.QueryRow(ctx, `SELECT extra_sources, only_allowed, updated_at FROM ollama_access_settings WHERE id`).Scan(
		&st.ExtraSources, &st.OnlyAllowed, &st.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{ExtraSources: []string{}}, nil
	}
	if st.ExtraSources == nil {
		st.ExtraSources = []string{}
	}
	return st, err
}

// SaveSettings bewaart de instellingen en past de regels meteen aan.
func (s *Service) SaveSettings(ctx context.Context, actor events.Actor, by *uuid.UUID, in Settings) (Settings, error) {
	clean := []string{}
	for _, e := range in.ExtraSources {
		e = strings.TrimSpace(e)
		if e == "" || slices.Contains(clean, e) {
			continue
		}
		if protocol.ValidSource(e) != nil || e == "any" {
			return Settings{}, &FieldError{fmt.Sprintf("%q is geen IP-adres of netwerk (zoals 192.168.10.50 of 192.168.90.0/24)", e)}
		}
		clean = append(clean, e)
	}
	if len(clean) > maxExtra {
		return Settings{}, &FieldError{fmt.Sprintf("hoogstens %d extra bronnen", maxExtra)}
	}
	cur, err := s.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO ollama_access_settings (id, extra_sources, only_allowed, updated_at, updated_by)
		VALUES (true, $1, $2, now(), $3) ON CONFLICT (id) DO UPDATE SET extra_sources = $1, only_allowed = $2, updated_at = now(), updated_by = $3`,
		clean, in.OnlyAllowed, by); err != nil {
		return Settings{}, err
	}
	if !slices.Equal(cur.ExtraSources, clean) || cur.OnlyAllowed != in.OnlyAllowed {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "ollama_access", SubjectID: "settings", Action: "ollama_access.settings_updated",
			Payload: map[string]any{"extra_sources": clean, "only_allowed": in.OnlyAllowed}})
	}
	s.Trigger()
	return s.Settings(ctx)
}

// Trigger laat de lus meteen synchroniseren.
func (s *Service) Trigger() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Loop houdt de regels bij (lus ollamatoegang). Gaat de plugin uit, dan
// stopt de lus en haalt hij eerst zijn eigen regels weg; bij het stoppen
// van de server blijven ze staan.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(s.Interval)
	defer t.Stop()
	for {
		if _, err := s.Sync(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("Ollama-toegang bijhouden mislukt", "err", err)
		}
		select {
		case <-ctx.Done():
			s.cleanupIfOff()
			return
		case <-t.C:
		case <-s.kick:
		}
	}
}

// cleanupIfOff haalt de regels weg als de plugin uit staat.
func (s *Service) cleanupIfOff() {
	if s.Enabled == nil || s.Enabled() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	n, err := s.RemoveAll(ctx, events.System())
	if err != nil {
		s.log.Warn("Ollama-toegang: regels weghalen na uitzetten mislukt", "err", err)
		return
	}
	if n > 0 {
		s.log.Info("Ollama-toegang: plugin uit, regels weggehaald", "regels", n)
	}
}

// CleanupIfOff is voor het starten van de server: stond de plugin uit
// terwijl de server niet draaide, dan staan er misschien nog regels.
func (s *Service) CleanupIfOff() { s.cleanupIfOff() }

// SelfAddrs zijn de adressen waarmee ClusterForge bij de AI-machine
// aankomt: de host waarmee de agents hem bereiken (CF_NATS_ADVERTISE) en,
// bij ClusterForge in HA, de nodes van zijn eigen cluster (een andere node
// kan het overnemen).
func SelfAddrs(ctx context.Context, pool *pgxpool.Pool, advertise, selfCluster string) []string {
	var out []string
	add := func(a netip.Addr) {
		a = a.Unmap()
		if !a.IsValid() || a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() {
			return
		}
		if v := a.String(); !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	if host := advertiseHost(advertise); host != "" {
		if a, err := netip.ParseAddr(host); err == nil {
			add(a)
		} else {
			rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			as, err := net.DefaultResolver.LookupNetIP(rctx, "ip", host)
			cancel()
			if err == nil {
				for _, a := range as {
					add(a)
				}
			}
		}
	}
	if selfCluster != "" && pool != nil {
		rows, err := pool.Query(ctx, `SELECT host(n.primary_ip) FROM nodes n JOIN clusters c ON c.id = n.cluster_id
			WHERE c.slug = $1 AND n.primary_ip IS NOT NULL AND n.lifecycle <> 'decommissioned' ORDER BY n.hostname`, selfCluster)
		if err == nil {
			for rows.Next() {
				var v string
				if rows.Scan(&v) == nil {
					if a, err := netip.ParseAddr(v); err == nil {
						add(a)
					}
				}
			}
			rows.Close()
		}
	}
	return out
}

// advertiseHost haalt de host uit "cf.lan:4222", "nats://cf.lan:4222" of
// "192.168.113.153".
func advertiseHost(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return ""
	}
	if strings.Contains(h, "://") {
		if u, err := url.Parse(h); err == nil {
			return u.Hostname()
		}
		return ""
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return strings.Trim(h, "[]")
}

// user is wie Ollama gebruikt.
type user struct {
	label   string
	url     string
	sources []Source
	// missing is de uitleg als er geen bronnen zijn.
	missing string
}

// params leest de parameters van een cluster uit zijn spec.
func params(spec []byte) map[string]any {
	var sp struct {
		Params map[string]any `json:"params"`
	}
	_ = json.Unmarshal(spec, &sp)
	if sp.Params == nil {
		return map[string]any{}
	}
	return sp.Params
}

func boolParam(p map[string]any, name string, def bool) bool {
	switch v := p[name].(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "ja", "aan", "yes":
			return true
		case "false", "0", "nee", "uit", "no":
			return false
		}
	}
	return def
}

func strParam(p map[string]any, name, def string) string {
	if v, ok := p[name].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

// HostPort geeft host en poort van een adres (zonder poort: die van het
// schema).
func HostPort(raw string) (string, string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", false
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return u.Hostname(), port, true
}

// users zoekt wie Ollama gebruikt: de mediaclusters met de AI-assistent en
// ClusterForge zelf.
func (s *Service) users(ctx context.Context) ([]user, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, spec FROM clusters WHERE template_name = $1 ORDER BY name`, MediaTemplate)
	if err != nil {
		return nil, err
	}
	type cl struct {
		id   uuid.UUID
		name string
		spec []byte
	}
	var cls []cl
	for rows.Next() {
		var c cl
		if err := rows.Scan(&c.id, &c.name, &c.spec); err != nil {
			rows.Close()
			return nil, err
		}
		cls = append(cls, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []user
	for _, c := range cls {
		p := params(c.spec)
		if !boolParam(p, "ai_assistent", true) {
			continue
		}
		u := user{label: c.name, url: strParam(p, "ollama_url", DefaultURL)}
		// De platformnodes (rol node); een camera-node praat niet met Ollama.
		nrows, err := s.pool.Query(ctx, `SELECT id, hostname, host(primary_ip) FROM nodes
			WHERE cluster_id = $1 AND role = 'node' AND primary_ip IS NOT NULL AND lifecycle <> 'decommissioned' ORDER BY hostname`, c.id)
		if err != nil {
			return nil, err
		}
		for nrows.Next() {
			var id uuid.UUID
			var host, addr string
			if err := nrows.Scan(&id, &host, &addr); err != nil {
				nrows.Close()
				return nil, err
			}
			cid := c.id
			u.sources = append(u.sources, Source{Address: addr, Label: c.name + "/" + host, Kind: "media", ClusterID: &cid, NodeID: &id})
		}
		nrows.Close()
		if err := nrows.Err(); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	if s.AIOn != nil && s.AIOn() && s.AIURL != nil {
		u := user{label: "ClusterForge (AI-assistent)", url: s.AIURL(ctx),
			missing: "ClusterForge: zijn eigen adres is onbekend (CF_NATS_ADVERTISE); voeg het toe als extra bron"}
		if s.Self != nil {
			for _, a := range s.Self(ctx) {
				u.sources = append(u.sources, Source{Address: a, Label: "ClusterForge", Kind: "clusterforge"})
			}
		}
		out = append(out, u)
	}
	return out, nil
}

// comment is het commentaar van een regel: hoogstens 60 bytes (de grens
// van de firewall), afgekapt op een hele letter.
func comment(label string) string {
	c := Marker + ": " + label
	for len(c) > 60 {
		_, size := utf8.DecodeLastRuneInString(c)
		c = c[:len(c)-size]
	}
	return c
}

// Plan rekent uit welke regels er moeten staan, zonder iets te wijzigen.
func (s *Service) Plan(ctx context.Context) (Overview, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Overview{}, err
	}
	us, err := s.users(ctx)
	if err != nil {
		return Overview{}, err
	}
	byKey := map[string]*Target{}
	var keys []string
	for _, u := range us {
		host, port, ok := HostPort(u.url)
		if !ok {
			continue
		}
		k := host + ":" + port
		t, ok := byKey[k]
		if !ok {
			t = &Target{URL: u.url, Host: host, Port: port, Users: []string{}, Sources: []Source{}, Rules: []Rule{}, Blocked: []Blocked{}, Notes: []string{}}
			byKey[k] = t
			keys = append(keys, k)
		}
		t.Users = append(t.Users, u.label)
		for _, src := range u.sources {
			if !slices.ContainsFunc(t.Sources, func(x Source) bool { return x.Address == src.Address }) {
				t.Sources = append(t.Sources, src)
			}
		}
		if len(u.sources) == 0 {
			t.Notes = append(t.Notes, cmpOr(u.missing, u.label+": nog geen nodes met een adres"))
		}
	}
	sort.Strings(keys)
	ov := Overview{Settings: st, Targets: []Target{}}
	rules, err := s.fw.Rules(ctx)
	if err != nil {
		return Overview{}, err
	}
	for _, k := range keys {
		t := byKey[k]
		if err := s.locate(ctx, t); err != nil {
			return Overview{}, err
		}
		// Dezelfde AI-machine onder een andere naam (IP-adres en hostnaam):
		// één doel, anders staan de regels er dubbel.
		if t.NodeID != nil {
			if i := slices.IndexFunc(ov.Targets, func(x Target) bool { return x.NodeID != nil && *x.NodeID == *t.NodeID && x.Port == t.Port }); i >= 0 {
				m := &ov.Targets[i]
				m.Users = append(m.Users, t.Users...)
				for _, src := range t.Sources {
					if !slices.ContainsFunc(m.Sources, func(x Source) bool { return x.Address == src.Address }) {
						m.Sources = append(m.Sources, src)
					}
				}
				for _, n := range t.Notes {
					if !slices.Contains(m.Notes, n) {
						m.Notes = append(m.Notes, n)
					}
				}
				continue
			}
		}
		ov.Targets = append(ov.Targets, *t)
	}
	for i := range ov.Targets {
		t := &ov.Targets[i]
		for _, e := range st.ExtraSources {
			if !slices.ContainsFunc(t.Sources, func(x Source) bool { return x.Address == e }) {
				t.Sources = append(t.Sources, Source{Address: e, Label: "extra bron", Kind: "extra"})
			}
		}
		if t.NodeID == nil {
			continue
		}
		want := desired(*t, st)
		for i, r := range want {
			want[i].Present = slices.ContainsFunc(rules, func(x firewall.Rule) bool { return same(x, *t.NodeID, t.Port, r) })
		}
		t.Rules = want
		if err := s.blocked(ctx, t); err != nil {
			return Overview{}, err
		}
	}
	s.mu.Lock()
	ov.SyncedAt, ov.Error = s.syncedAt, s.lastErr
	s.mu.Unlock()
	return ov, nil
}

// desired zijn de regels voor een Ollama op een node: open per bron, en de
// rest dicht als dat ingesteld is.
func desired(t Target, st Settings) []Rule {
	out := []Rule{}
	if len(t.Sources) == 0 {
		return out
	}
	for _, src := range t.Sources {
		out = append(out, Rule{Action: "open", Source: src.Address, Comment: comment(src.Label)})
	}
	if st.OnlyAllowed {
		out = append(out, Rule{Action: "close", Comment: comment("alleen de toegelaten bronnen")})
	}
	return out
}

func same(x firewall.Rule, node uuid.UUID, port string, r Rule) bool {
	return x.NodeID != nil && *x.NodeID == node && strings.HasPrefix(x.Comment, Marker+":") && x.Action == r.Action && x.Proto == "tcp" &&
		x.Port == port && (r.Action == "close" || x.Source == r.Source)
}

// locate zoekt de AI-machine bij de nodes en de stand van zijn firewall.
func (s *Service) locate(ctx context.Context, t *Target) error {
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(t.Host); err == nil {
		addrs = []netip.Addr{a.Unmap()}
	} else {
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		as, err := s.Resolve(rctx, t.Host)
		cancel()
		if err != nil {
			t.Notes = append(t.Notes, "de naam "+t.Host+" is niet op te zoeken")
			return nil
		}
		for _, a := range as {
			addrs = append(addrs, a.Unmap())
		}
	}
	strs := make([]string, len(addrs))
	for i, a := range addrs {
		strs[i] = a.String()
	}
	var id uuid.UUID
	var host string
	err := s.pool.QueryRow(ctx, `SELECT id, hostname FROM nodes WHERE host(primary_ip) = ANY($1) AND lifecycle <> 'decommissioned'
		ORDER BY hostname LIMIT 1`, strs).Scan(&id, &host)
	if errors.Is(err, pgx.ErrNoRows) {
		t.Notes = append(t.Notes, "de AI-machine ("+t.Host+") is geen node in ClusterForge: ClusterForge kan haar firewall niet regelen. "+
			"De verbinding werkt zolang Ollama op het netwerk luistert en er geen firewall tussen zit.")
		return nil
	}
	if err != nil {
		return err
	}
	t.NodeID, t.Hostname = &id, host
	n, err := s.fw.Node(ctx, id)
	switch {
	case errors.Is(err, firewall.ErrNotFound):
		t.Firewall = "off"
	case err != nil:
		return err
	default:
		t.Firewall = n.Mode
		t.Applied = n.Mode == "managed" && n.PlanHash != "" && n.PlanHash == n.AppliedHash
	}
	switch t.Firewall {
	case "managed":
		if !t.Applied {
			t.Notes = append(t.Notes, "de firewall van "+host+" heeft nog niet toegepaste wijzigingen (Firewall, "+host+", Toepassen)")
		}
	case "preview":
		t.Notes = append(t.Notes, "de firewall van "+host+" staat op voorbeeld: de regels staan klaar maar gelden pas als ze beheerd is")
	default:
		t.Notes = append(t.Notes, "ClusterForge beheert de firewall van "+host+" niet: de regels gelden pas als ze beheerd is (Firewall)")
	}
	return nil
}

// blocked leest het verkeer naar de poort dat ufw de laatste 24 uur
// weggooide: zo zie je wie Ollama ook gebruikt (en een extra bron nodig
// heeft).
func (s *Service) blocked(ctx context.Context, t *Target) error {
	port := 0
	_, _ = fmt.Sscanf(t.Port, "%d", &port)
	rows, err := s.pool.Query(ctx, `SELECT src, sum(count)::bigint, max(last_seen) FROM firewall_blocked
		WHERE node_id = $1 AND proto = 'tcp' AND port = $2 AND hour > now() - interval '24 hours' GROUP BY src ORDER BY 2 DESC LIMIT 20`,
		*t.NodeID, port)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b Blocked
		if err := rows.Scan(&b.Source, &b.Count, &b.LastSeen); err != nil {
			return err
		}
		t.Blocked = append(t.Blocked, b)
	}
	return rows.Err()
}

// Sync zet de regels zoals Plan ze uitrekent: wat ontbreekt erbij, eigen
// regels die niet meer horen weg. Andere regels raakt hij niet.
func (s *Service) Sync(ctx context.Context) (Overview, error) {
	ov, err := s.Plan(ctx)
	now := time.Now()
	s.mu.Lock()
	s.syncedAt = &now
	s.lastErr = ""
	if err != nil {
		s.lastErr = err.Error()
	}
	s.mu.Unlock()
	if err != nil {
		return Overview{}, err
	}
	rules, err := s.fw.Rules(ctx)
	if err != nil {
		return Overview{}, err
	}
	changed := false
	actor := events.System()
	keep := map[uuid.UUID]bool{}
	for _, t := range ov.Targets {
		if t.NodeID == nil {
			continue
		}
		for _, r := range t.Rules {
			i := slices.IndexFunc(rules, func(x firewall.Rule) bool { return same(x, *t.NodeID, t.Port, r) && !keep[x.ID] })
			if i >= 0 {
				keep[rules[i].ID] = true
				continue
			}
			node := *t.NodeID
			added, err := s.fw.AddRule(ctx, actor, nil, firewall.Rule{NodeID: &node, Action: r.Action, Proto: "tcp", Port: t.Port, Source: r.Source, Comment: r.Comment})
			if err != nil {
				return Overview{}, fmt.Errorf("regel voor %s op %s: %w", r.Source, t.Hostname, err)
			}
			keep[added.ID] = true
			changed = true
		}
	}
	for _, x := range rules {
		if keep[x.ID] || !strings.HasPrefix(x.Comment, Marker+":") {
			continue
		}
		if err := s.fw.DeleteRule(ctx, actor, x.ID); err != nil && !errors.Is(err, firewall.ErrRuleNotFound) {
			return Overview{}, err
		}
		changed = true
	}
	if changed {
		if s.Kick != nil {
			s.Kick()
		}
		return s.Plan(ctx)
	}
	return ov, nil
}

// RemoveAll haalt alle regels van de plugin weg (de plugin gaat uit).
func (s *Service) RemoveAll(ctx context.Context, actor events.Actor) (int, error) {
	rules, err := s.fw.Rules(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range rules {
		if !strings.HasPrefix(x.Comment, Marker+":") {
			continue
		}
		if err := s.fw.DeleteRule(ctx, actor, x.ID); err != nil && !errors.Is(err, firewall.ErrRuleNotFound) {
			return n, err
		}
		n++
	}
	if n > 0 && s.Kick != nil {
		s.Kick()
	}
	return n, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
