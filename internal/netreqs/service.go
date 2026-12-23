package netreqs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/opnsense"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// Every is hoe vaak de lus de firewalls vergelijkt (voor Aandacht nodig).
const Every = 30 * time.Minute

// FieldError is een fout in de invoer.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// ErrNotFound: geen cluster.
var ErrNotFound = errors.New("cluster niet gevonden")

// Service is de plugin firewall-vereisten.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	opn  *opnsense.Service
	reg  *templates.Registry
	log  *slog.Logger
	Now  func() time.Time
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, opn *opnsense.Service, reg *templates.Registry, log *slog.Logger) *Service {
	if reg == nil {
		reg = templates.BuiltinRegistry()
	}
	return &Service{pool: pool, ev: ev, opn: opn, reg: reg, log: log, Now: time.Now}
}

func (s *Service) event(ctx context.Context, actor events.Actor, subjectType, subject, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: subjectType, SubjectID: subject, Action: action, Payload: payload}); err != nil {
		s.log.Warn("writing an event failed", "err", err)
	}
}

// --- Instellingen -----------------------------------------------------------

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st := DefaultSettings()
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT settings FROM netreqs_settings WHERE id`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return DefaultSettings(), nil
	}
	if st.Ignored == nil {
		st.Ignored = []string{}
	}
	return st, nil
}

func (st *Settings) validate() error {
	st.LANSource = strings.TrimSpace(st.LANSource)
	if st.LANSource == "" || (!templates.ValidNet(st.LANSource) && !templates.ValidAliasName(st.LANSource)) {
		return &FieldError{"de LAN-bron is een net (192.168.0.0/16) of de naam van een alias"}
	}
	for _, p := range st.Protected {
		if !templates.ValidNet(p) {
			return &FieldError{fmt.Sprintf("beschermd: %q is geen adres of net", p)}
		}
	}
	for _, p := range st.NoForward {
		if p < 1 || p > 65535 {
			return &FieldError{fmt.Sprintf("nooit doorsturen: %d is geen poort", p)}
		}
	}
	if len(st.Base.EgressPorts)+len(st.Base.IngressLAN)+len(st.Base.WANForward)+len(st.Base.PublishNPM) > 0 {
		return &FieldError{"de basis kent alleen egress_fqdn, egress_nets en egress_fqdn_ports"}
	}
	if err := st.Base.Check(false); err != nil {
		return &FieldError{"basis: " + err.Error()}
	}
	st.BaseFrom = strings.TrimSpace(st.BaseFrom)
	if st.BaseFrom != "" && !templates.ValidAliasName(st.BaseFrom) {
		return &FieldError{"basis overnemen uit: de naam van een alias, of leeg"}
	}
	st.CloudflareAlias = strings.TrimSpace(st.CloudflareAlias)
	if st.CloudflareAlias == "" {
		st.CloudflareAlias = "Cloudflare_IPs"
	}
	if !templates.ValidAliasName(st.CloudflareAlias) {
		return &FieldError{"alias van Cloudflare: de naam van een alias (zoals Cloudflare_IPs)"}
	}
	if st.Ignored == nil {
		st.Ignored = []string{}
	}
	if len(st.Ignored) > 2000 {
		return &FieldError{"te veel genegeerde punten"}
	}
	return nil
}

// SetSettings bewaart de instellingen (auditlog netreqs.settings_changed).
func (s *Service) SetSettings(ctx context.Context, actor events.Actor, user *uuid.UUID, in Settings) (Settings, error) {
	cur, err := s.Settings(ctx)
	if err != nil {
		return in, err
	}
	in.Ignored = cur.Ignored
	for i, p := range in.Protected {
		in.Protected[i] = strings.TrimSpace(p)
	}
	if err := in.validate(); err != nil {
		return in, err
	}
	if err := s.save(ctx, user, in); err != nil {
		return in, err
	}
	s.event(ctx, actor, "plugin", "firewallvereisten", "netreqs.settings_changed", map[string]any{
		"lan_source": in.LANSource, "protected": in.Protected, "no_forward": in.NoForward, "base_on": in.BaseOn, "base_from": in.BaseFrom, "notify": in.Notify,
		"extern_cloudflare": in.ExternCloudflare, "cloudflare_alias": in.CloudflareAlias,
	})
	return in, nil
}

func (s *Service) save(ctx context.Context, user *uuid.UUID, st Settings) error {
	raw, _ := json.Marshal(st)
	_, err := s.pool.Exec(ctx, `INSERT INTO netreqs_settings (id, settings, updated_by) VALUES (true, $1, $2)
		ON CONFLICT (id) DO UPDATE SET settings = $1, updated_by = $2, updated_at = now()`, raw, user)
	return err
}

// Ignore negeert een punt of toont het weer.
func (s *Service) Ignore(ctx context.Context, actor events.Actor, key string, ignore bool) error {
	if key == "" || len(key) > 300 {
		return &FieldError{"ongeldige sleutel"}
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	st.Ignored = slices.DeleteFunc(st.Ignored, func(k string) bool { return k == key })
	if ignore {
		st.Ignored = append(st.Ignored, key)
	}
	if err := s.save(ctx, nil, st); err != nil {
		return err
	}
	s.event(ctx, actor, "plugin", "firewallvereisten", "netreqs.ignored", map[string]any{"key": key, "ignore": ignore})
	return nil
}

// --- Clusters ---------------------------------------------------------------

type clusterRow struct {
	ID                 uuid.UUID
	Name, Slug         string
	Template, Version  string
	Params             map[string]any
	Extra              string
	VIPs               []string
	Hosts              []struct{ Name, Role, IP string }
	firewallNodesCount int
}

func (s *Service) clusters(ctx context.Context, only *uuid.UUID) ([]clusterRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.name, c.slug, coalesce(c.template_name, ''), coalesce(c.template_version, ''),
			coalesce(c.spec -> 'params', '{}'::jsonb), coalesce(x.extra, ''),
			coalesce((SELECT array_agg(host(v.address) ORDER BY v.address) FROM vips v WHERE v.cluster_id = c.id), '{}')
		FROM clusters c LEFT JOIN netreqs_clusters x ON x.cluster_id = c.id
		WHERE $1::uuid IS NULL OR c.id = $1 ORDER BY c.name`, only)
	if err != nil {
		return nil, err
	}
	var out []clusterRow
	idx := map[uuid.UUID]int{}
	for rows.Next() {
		var c clusterRow
		var params []byte
		if err := rows.Scan(&c.ID, &c.Name, &c.Slug, &c.Template, &c.Version, &params, &c.Extra, &c.VIPs); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(params, &c.Params)
		idx[c.ID] = len(out)
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT n.cluster_id, n.hostname, n.role, coalesce(host(n.primary_ip), ''),
			coalesce(f.facts ->> 'primary_address', ''),
			jsonb_typeof(f.facts -> 'opnsense') = 'object' OR jsonb_typeof(f.facts -> 'proxmox') = 'object' OR jsonb_typeof(f.facts -> 'truenas') = 'object'
		FROM nodes n LEFT JOIN node_facts f ON f.node_id = n.id
		WHERE n.cluster_id IS NOT NULL AND n.lifecycle <> 'decommissioned' ORDER BY n.hostname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var name, role, ip, primary string
		var fw *bool
		if err := rows.Scan(&id, &name, &role, &ip, &primary, &fw); err != nil {
			return nil, err
		}
		i, ok := idx[id]
		if !ok {
			continue
		}
		// Firewalls, Proxmox-hosts en TrueNAS: beheertoegang, nooit aanraken.
		if fw != nil && *fw {
			out[i].firewallNodesCount++
			continue
		}
		if ip == "" {
			ip, _, _ = strings.Cut(primary, "/")
		}
		if net.ParseIP(ip) == nil {
			continue
		}
		out[i].Hosts = append(out[i].Hosts, struct{ Name, Role, IP string }{name, role, ip})
	}
	return out, rows.Err()
}

// resolve maakt van een cluster de rollen met hun vereisten: het blok uit
// de template (met de parameters ingevuld), plus de extra vereisten (rol of
// * voor alle rollen).
func (s *Service) resolve(c clusterRow) App {
	app := App{ID: c.ID, Name: c.Name, Slug: c.Slug, Template: c.Template, VIPs: c.VIPs, NPM: c.Template == "nginx-proxy-manager"}
	if app.VIPs == nil {
		app.VIPs = []string{}
	}
	extra, err := templates.ParseNetwork([]byte(c.Extra))
	if err != nil {
		app.Error = "extra vereisten: " + err.Error()
		return app
	}
	roleNames := []string{}
	if t, ok := s.reg.Get(c.Template, c.Version); ok {
		for _, r := range t.Roles {
			roleNames = append(roleNames, r.Name)
		}
	} else if t, ok := s.reg.Latest(c.Template); ok {
		for _, r := range t.Roles {
			roleNames = append(roleNames, r.Name)
		}
	}
	for _, h := range c.Hosts {
		if h.Role != "" && !slices.Contains(roleNames, h.Role) {
			roleNames = append(roleNames, h.Role)
		}
	}
	if len(roleNames) == 0 {
		roleNames = []string{""}
	}
	for _, rn := range roleNames {
		r := Role{Name: rn, Hosts: []Host{}}
		for _, h := range c.Hosts {
			// Een node zonder rol (overgenomen cluster) hoort bij de eerste rol.
			if h.Role == rn || (h.Role == "" && rn == roleNames[0]) {
				r.Hosts = append(r.Hosts, Host{Name: h.Name, IP: h.IP})
			}
		}
		var src []string
		if c.Template != "" && rn != "" {
			if n := s.reg.NetworkFor(c.Template, c.Version, rn); n != nil {
				got, err := n.Render(s.reg.NetworkParams(c.Template, c.Params))
				if err != nil {
					app.Error = fmt.Sprintf("rol %s: %v", rn, err)
					return app
				}
				r.Net = got
				src = append(src, "template")
			}
		}
		for _, k := range []string{"*", rn} {
			if x, ok := extra[k]; ok {
				r.Net = merge(r.Net, x)
				if !slices.Contains(src, "extra") {
					src = append(src, "extra")
				}
			}
		}
		if r.Name == "" {
			r.Name = "node"
		}
		r.Source = strings.Join(src, "+")
		app.Roles = append(app.Roles, r)
	}
	return app
}

func merge(a, b templates.Network) templates.Network {
	a.EgressFQDN = append(slices.Clone(a.EgressFQDN), b.EgressFQDN...)
	a.EgressNets = append(slices.Clone(a.EgressNets), b.EgressNets...)
	if len(b.EgressFQDNPorts) > 0 {
		a.EgressFQDNPorts = b.EgressFQDNPorts
	}
	a.EgressPorts = append(slices.Clone(a.EgressPorts), b.EgressPorts...)
	a.IngressLAN = append(slices.Clone(a.IngressLAN), b.IngressLAN...)
	a.WANForward = append(slices.Clone(a.WANForward), b.WANForward...)
	a.PublishNPM = append(slices.Clone(a.PublishNPM), b.PublishNPM...)
	return a
}

// apps geeft alle clusters met vereisten. ClusterForge zelf en de
// firewallclusters slaat hij over: die raakt de plugin nooit.
func (s *Service) apps(ctx context.Context) ([]App, error) {
	rows, err := s.clusters(ctx, nil)
	if err != nil {
		return nil, err
	}
	var out []App
	for _, c := range rows {
		if c.Template == "clusterforge" || c.firewallNodesCount > 0 || len(c.Hosts) == 0 {
			continue
		}
		a := s.resolve(c)
		has := a.NPM || a.Error != ""
		for _, r := range a.Roles {
			has = has || !r.Net.Empty()
		}
		if has || len(a.Roles) > 0 {
			out = append(out, a)
		}
	}
	return out, nil
}

// ClusterView is wat de clusterpagina toont.
type ClusterView struct {
	Cluster string `json:"cluster"`
	// Extra is de YAML met de extra vereisten.
	Extra string `json:"extra"`
	App   App    `json:"app"`
	// Skipped: ClusterForge zelf of een firewall; de plugin raakt het niet.
	Skipped string `json:"skipped,omitempty"`
	// Open telt per firewall de openstaande punten van dit cluster bij de
	// laatste controle.
	Open []OpenCount `json:"open"`
}

type OpenCount struct {
	FirewallKey string    `json:"firewall_key"`
	Firewall    string    `json:"firewall"`
	Count       int       `json:"count"`
	CheckedAt   time.Time `json:"checked_at"`
}

func (s *Service) Cluster(ctx context.Context, id uuid.UUID) (ClusterView, error) {
	rows, err := s.clusters(ctx, &id)
	if err != nil {
		return ClusterView{}, err
	}
	if len(rows) == 0 {
		return ClusterView{}, ErrNotFound
	}
	c := rows[0]
	v := ClusterView{Cluster: c.Name, Extra: c.Extra, App: s.resolve(c), Open: []OpenCount{}}
	switch {
	case c.Template == "clusterforge":
		v.Skipped = "ClusterForge zelf: de plugin raakt de firewallregels van ClusterForge nooit."
	case c.firewallNodesCount > 0:
		v.Skipped = "Dit cluster heeft firewalls, Proxmox-hosts of TrueNAS: beheertoegang, die raakt de plugin nooit."
	}
	r, err := s.pool.Query(ctx, `SELECT firewall_key, firewall, checked_at, coalesce((per_cluster ->> $1)::int, 0) FROM netreqs_status ORDER BY firewall`, c.Name)
	if err != nil {
		return v, err
	}
	defer r.Close()
	for r.Next() {
		var o OpenCount
		if err := r.Scan(&o.FirewallKey, &o.Firewall, &o.CheckedAt, &o.Count); err != nil {
			return v, err
		}
		v.Open = append(v.Open, o)
	}
	return v, r.Err()
}

// SetExtra bewaart de extra vereisten van een cluster (YAML: rol → blok).
func (s *Service) SetExtra(ctx context.Context, actor events.Actor, user *uuid.UUID, id uuid.UUID, extra string) (ClusterView, error) {
	if len(extra) > 32768 {
		return ClusterView{}, &FieldError{"te lang (hoogstens 32 kB)"}
	}
	if _, err := templates.ParseNetwork([]byte(extra)); err != nil {
		return ClusterView{}, &FieldError{err.Error()}
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO netreqs_clusters (cluster_id, extra, updated_by)
		SELECT id, $2, $3 FROM clusters WHERE id = $1
		ON CONFLICT (cluster_id) DO UPDATE SET extra = $2, updated_by = $3, updated_at = now()`, id, extra, user)
	if err != nil {
		return ClusterView{}, err
	}
	if tag.RowsAffected() == 0 {
		return ClusterView{}, ErrNotFound
	}
	v, err := s.Cluster(ctx, id)
	if err == nil {
		s.event(ctx, actor, "cluster", id.String(), "netreqs.extra_changed", map[string]any{"cluster": v.Cluster, "extra": extra})
	}
	return v, err
}

// --- Per firewall -----------------------------------------------------------

// View is wat de pagina OPNsense → Vereisten toont.
type View struct {
	Cluster  string   `json:"cluster"`
	Firewall string   `json:"firewall"`
	Confirm  string   `json:"confirm"`
	Settings Settings `json:"settings"`
	Apps     []App    `json:"apps"`
	Plan
	Checklist string    `json:"checklist"`
	CheckedAt time.Time `json:"checked_at"`
}

func ifacesOf(fw *opnsense.Firewall) []Iface {
	var out []Iface
	if fw.Facts == nil {
		return out
	}
	for _, i := range fw.Facts.Interfaces {
		x := Iface{Name: i.Name, Descr: i.Descr}
		for _, a := range i.Addresses {
			if _, n, err := net.ParseCIDR(a); err == nil && n.IP.To4() != nil {
				x.Nets = append(x.Nets, n)
			}
		}
		out = append(out, x)
	}
	return out
}

func objs(rows []opnsense.Row) []Obj {
	out := make([]Obj, 0, len(rows))
	for _, r := range rows {
		out = append(out, Obj{UUID: r.UUID, F: r.F})
	}
	return out
}

// view vergelijkt de vereisten met de firewall van cluster c.
func (s *Service) view(ctx context.Context, c opnsense.Cluster) (View, error) {
	v := View{Cluster: c.Name, Confirm: c.Name, CheckedAt: s.Now().UTC()}
	fw := opnsense.ReadNode(c)
	if fw == nil {
		return v, &FieldError{"geen firewall van dit cluster is klaar om te lezen"}
	}
	v.Firewall = fw.Hostname
	st, err := s.Settings(ctx)
	if err != nil {
		return v, err
	}
	v.Settings = st
	apps, err := s.apps(ctx)
	if err != nil {
		return v, err
	}
	in := Input{Settings: st, Ifaces: ifacesOf(fw)}
	// Alleen clusters met nodes achter deze firewall.
	for _, a := range apps {
		behind := false
		for _, r := range a.Roles {
			for _, h := range r.Hosts {
				ip := net.ParseIP(h.IP)
				for _, i := range in.Ifaces {
					if i.Name != "wan" && slices.ContainsFunc(i.Nets, func(n *net.IPNet) bool { return n.Contains(ip) }) {
						behind = true
					}
				}
			}
		}
		if behind {
			in.Apps = append(in.Apps, a)
		}
	}
	v.Apps = in.Apps
	if v.Apps == nil {
		v.Apps = []App{}
	}
	al, err := s.opn.SearchRows(ctx, fw.NodeID, "firewall/alias/searchItem")
	if err != nil {
		return v, fmt.Errorf("aliassen lezen op %s: %w", fw.Hostname, err)
	}
	in.Have.Aliases = objs(al)
	if rows, err := s.opn.SearchRows(ctx, fw.NodeID, "firewall/filter/searchRule"); err == nil {
		in.Have.Filter, in.Have.FilterOK = objs(rows), true
	}
	if rows, err := s.opn.SearchRows(ctx, fw.NodeID, "firewall/d_nat/searchRule"); err == nil {
		in.Have.DNAT, in.Have.DNATOK = objs(rows), true
	}
	v.Plan = Build(in)
	if !in.Have.FilterOK {
		v.Notes = append(v.Notes, "De MVC-firewallregels (firewall/filter) zijn niet te lezen: regels staan alleen op de checklist.")
	}
	if !in.Have.DNATOK {
		v.Notes = append(v.Notes, "De port forwards (firewall/d_nat) zijn niet te lezen: port forwards staan alleen op de checklist.")
	}
	if !templates.ValidNet(st.LANSource) && !slices.ContainsFunc(in.Have.Aliases, func(o Obj) bool { return o.F["name"] == st.LANSource }) {
		v.Notes = append(v.Notes, fmt.Sprintf("De LAN-bron %s bestaat niet als alias op %s; LAN-regels werken pas als die alias er is (of kies een net in de instellingen).", st.LANSource, fw.Hostname))
	}
	v.Checklist = v.Plan.Checklist(c.Name)
	s.remember(ctx, c, v, "")
	return v, nil
}

func (s *Service) remember(ctx context.Context, c opnsense.Cluster, v View, errText string) {
	per, _ := json.Marshal(v.PerCluster)
	if per == nil || string(per) == "null" {
		per = []byte("{}")
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO netreqs_status (firewall_key, firewall, checked_at, pending, per_cluster, error)
		VALUES ($1, $2, now(), $3, $4, $5)
		ON CONFLICT (firewall_key) DO UPDATE SET firewall = $2, checked_at = now(), pending = $3, per_cluster = $4, error = $5`,
		c.Key, c.Name, v.Pending, per, errText); err != nil {
		s.log.Warn("saving the firewall requirements state failed", "err", err)
	}
}

// Firewall geeft de vereisten tegenover de firewall van node id.
func (s *Service) Firewall(ctx context.Context, id uuid.UUID) (View, error) {
	c, err := s.opn.ClusterOf(ctx, id)
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, c)
}

// Apply past de gekozen punten toe als één opnsense.change: herstelpunt,
// terugdraaitimer, proeven en de naam van het cluster overtikken.
func (s *Service) Apply(ctx context.Context, actor events.Actor, id uuid.UUID, keys []string, confirm string) (store.Job, error) {
	if len(keys) == 0 {
		return store.Job{}, &FieldError{"kies minstens één punt"}
	}
	c, err := s.opn.ClusterOf(ctx, id)
	if err != nil {
		return store.Job{}, err
	}
	v, err := s.view(ctx, c)
	if err != nil {
		return store.Job{}, err
	}
	calls, picked := v.Calls(keys)
	if len(calls) == 0 {
		return store.Job{}, &FieldError{"deze punten gelden niet meer; laad de pagina opnieuw"}
	}
	if len(calls) > MaxCalls {
		return store.Job{}, &FieldError{fmt.Sprintf("dat zijn %d aanroepen (met de aliassen die erbij horen); kies er minder, hoogstens %d per keer", len(calls), MaxCalls)}
	}
	fw := opnsense.ReadNode(c)
	if fw == nil {
		return store.Job{}, &FieldError{"geen firewall van dit cluster is klaar"}
	}
	j, err := s.opn.StartChange(ctx, actor, fw.NodeID, opnsense.Change{Calls: calls, Confirm: confirm})
	if err != nil {
		return j, err
	}
	s.event(ctx, actor, "node", fw.NodeID.String(), "netreqs.applied", map[string]any{
		"cluster": c.Name, "firewall": fw.Hostname, "keys": picked, "job_id": j.ID.String(),
	})
	return j, nil
}

// --- Lus en Aandacht nodig ----------------------------------------------------

// Loop vergelijkt elke Every alle firewalls.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.Tick(ctx)
		t.Reset(Every)
	}
}

// Tick vergelijkt één keer elke firewall.
func (s *Service) Tick(ctx context.Context) {
	cs, err := s.opn.Clusters(ctx)
	if err != nil {
		s.log.Warn("firewall requirements: reading firewalls failed", "err", err)
		return
	}
	for _, c := range cs {
		if opnsense.ReadNode(c) == nil {
			continue
		}
		if _, err := s.view(ctx, c); err != nil {
			s.remember(ctx, c, View{}, err.Error())
		}
	}
}

// Notice is een melding voor Aandacht nodig.
type Notice struct {
	ID, Title, Href string
	Names           []string
	Count           int
}

// Notices: per firewall de clusters waarvoor nog vereisten ontbreken.
func (s *Service) Notices(ctx context.Context) []Notice {
	st, err := s.Settings(ctx)
	if err != nil || !st.Notify {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT firewall_key, firewall, pending, per_cluster, error FROM netreqs_status ORDER BY firewall`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Notice
	for rows.Next() {
		var key, name, errText string
		var pending int
		var per map[string]int
		if rows.Scan(&key, &name, &pending, &per, &errText) != nil {
			continue
		}
		href := "/opnsense/vereisten?fw=" + key
		if errText != "" {
			out = append(out, Notice{ID: "netreqs-err-" + key, Title: "Firewall-vereisten van " + name + " niet te controleren", Names: []string{errText}, Href: href, Count: 1})
			continue
		}
		var names []string
		total := 0
		for c, n := range per {
			if n > 0 {
				names = append(names, fmt.Sprintf("%s (%d)", c, n))
				total += n
			}
		}
		slices.Sort(names)
		if total > 0 {
			out = append(out, Notice{ID: "netreqs-" + key, Title: fmt.Sprintf("%d firewall-vereisten ontbreken op %s", total, name), Names: names, Href: href, Count: total})
		}
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return out
}
