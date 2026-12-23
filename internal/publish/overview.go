package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Toestanden van Authentik bij een host.
const (
	AKProtected = "beschermd"
	AKHalf      = "half"
	AKOpen      = "open"
	// AKUnknown: Authentik is niet gekoppeld of niet gelezen.
	AKUnknown = ""
)

// Problem is iets dat niet klopt bij een host.
type Problem struct {
	Code  string `json:"code"`
	Level string `json:"level"` // crit of warn
	Text  string `json:"text"`
}

// HostView is een proxy host met wat ClusterForge erover weet.
type HostView struct {
	ID            int        `json:"id"`
	Domains       []string   `json:"domains"`
	ForwardScheme string     `json:"forward_scheme"`
	ForwardHost   string     `json:"forward_host"`
	ForwardPort   int        `json:"forward_port"`
	Enabled       bool       `json:"enabled"`
	SSLForced     bool       `json:"ssl_forced"`
	Websockets    bool       `json:"websockets"`
	CertID        int        `json:"certificate_id"`
	CertName      string     `json:"certificate_name,omitempty"`
	CertExpires   *time.Time `json:"certificate_expires,omitempty"`
	AccessList    string     `json:"access_list,omitempty"`
	HasAdvanced   bool       `json:"has_advanced"`
	// Managed: ClusterForge beheert de host (gemaakt of overgenomen).
	Managed     bool `json:"managed"`
	CreatedByCF bool `json:"created_by_cf"`
	// Authentik is beschermd, half, open of leeg.
	Authentik       string    `json:"authentik"`
	AuthentikDetail string    `json:"authentik_detail,omitempty"`
	AuthentikByCF   bool      `json:"authentik_by_cf"`
	Problems        []Problem `json:"problems"`
	Drift           []string  `json:"drift,omitempty"`
	// Service is de dienst waar de host naar wijst.
	ServiceKey  string `json:"service_key,omitempty"`
	ServiceName string `json:"service_name,omitempty"`
	ClusterName string `json:"cluster_name,omitempty"`
	// VIP is het VIP om naar te wijzen als de host nu naar één node wijst.
	SuggestVIP string `json:"suggest_vip,omitempty"`
	// Suggest: nieuw doel voor een host die naar een oud of onbekend adres
	// wijst (fase 42).
	Suggest *TargetSuggestion `json:"suggest,omitempty"`
	// AdvancedFix: oude adressen in proxy_pass van Advanced (fase 42c).
	AdvancedFix []AdvFix `json:"advanced_fix,omitempty"`
	// Voor het bewerken (fase 42).
	HTTP2         bool   `json:"http2"`
	HSTS          bool   `json:"hsts"`
	BlockExploits bool   `json:"block_exploits"`
	Advanced      string `json:"advanced,omitempty"`
	// Themed: het sjabloon staat in Advanced; CSS is het css-bestand dat
	// het sjabloon zou gebruiken, CSSSet de eigen keuze ("-" = geen thema).
	Themed bool `json:"themed,omitempty"`
	// EdgeBlock: the host blocks by real visitor address (CrowdSec).
	EdgeBlock bool `json:"edge_block,omitempty"`
	// Options are the NPM options ClusterForge set on the host; Manual the
	// directives among them that the own Advanced sets by hand instead
	// (name → value), which ClusterForge leaves alone.
	Options *HostOptions      `json:"options,omitempty"`
	Manual  map[string]string `json:"manual_options,omitempty"`
	CSS     string            `json:"css,omitempty"`
	CSSSet  string            `json:"css_set,omitempty"`
	// Typo: verbeterde naam bij een tikfout in het domein.
	Typo string `json:"typo,omitempty"`
	// TypoDomains: alle namen met de tikfout rechtgezet (voor één klik).
	TypoDomains []string `json:"typo_domains,omitempty"`
	// Testlijst 3: wat het doel zelf antwoordde (vanaf de NPM-node).
	TargetProbe *Probe `json:"target_probe,omitempty"`
	TargetAlive bool   `json:"target_alive,omitempty"`
	// Cleanup: het doel antwoordt niet en er is geen dienst met dezelfde
	// naam; opruimen is het voorstel, geen gegokt nieuw doel (N14).
	Cleanup bool `json:"cleanup,omitempty"`
	// OtherApp: de host toont de pagina van een andere dienst (N29), met
	// de wijziging van ClusterForge om terug te zetten als die er is.
	OtherApp     string     `json:"other_app,omitempty"`
	RevertChange *uuid.UUID `json:"revert_change,omitempty"`
	// guess is de gok vóór de titelcontrole (voor ProbeTargets).
	guess *TargetSuggestion
}

// CertView is een certificaat in NPM, om te kiezen bij een host.
type CertView struct {
	ID       int        `json:"id"`
	Name     string     `json:"name"`
	Domains  []string   `json:"domains"`
	Provider string     `json:"provider"`
	Expires  *time.Time `json:"expires,omitempty"`
}

// AKAppView is een applicatie van Authentik met zijn provider en host.
type AKAppView struct {
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	Provider  string `json:"provider,omitempty"`
	Mode      string `json:"mode,omitempty"`
	External  string `json:"external_host,omitempty"`
	InOutpost bool   `json:"in_outpost"`
	HostID    int    `json:"host_id,omitempty"`
	// Snippet: de NPM-host heeft de forward-auth-config.
	Snippet bool   `json:"snippet"`
	State   string `json:"state"`
	Detail  string `json:"detail,omitempty"`
}

// Overview is alles voor de pagina Publicatie.
type Overview struct {
	Settings  Settings     `json:"settings"`
	Services  []ServiceRow `json:"services"`
	Hosts     []HostView   `json:"hosts"`
	Apps      []AKAppView  `json:"apps"`
	Nodes     []NodeState  `json:"nodes"`
	NPM       ReadState    `json:"npm"`
	Authentik ReadState    `json:"authentik"`
	Notices   []Notice     `json:"notices"`
	Counts    Counts       `json:"counts"`
	Clusters  []ClusterRef `json:"clusters"`
	Certs     []CertView   `json:"certs"`
	// Outpost is het adres van de Authentik-outpost voor sjablonen (fase 42b).
	Outpost  string `json:"outpost,omitempty"`
	Protocol int    `json:"protocol"`
	// DeadNets: netten waar geen enkel doel nog antwoordt (192.168.0.x).
	DeadNets []DeadNet `json:"dead_nets"`
	// rawHosts zijn de hosts zoals NPM ze gaf (met de volledige Advanced).
	rawHosts []NPMHost
	// AKHealth: outposts en certificaten van Authentik (backlog 24).
	AKHealth *AKHealthView `json:"ak_health,omitempty"`
	// rawAK is wat ClusterForge laatst in Authentik las (fase 49).
	rawAK AKRead
	// appLines zijn de vaste regels van de app per proxy host.
	appLines map[int][]string
}

// ClusterRef is een cluster om in de instellingen te kiezen.
type ClusterRef struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Template string    `json:"template,omitempty"`
	VIPs     []string  `json:"vips,omitempty"`
}

// NodeState is de stand van de ontdekking op een node.
type NodeState struct {
	ID          uuid.UUID  `json:"id"`
	Hostname    string     `json:"hostname"`
	ClusterName string     `json:"cluster_name,omitempty"`
	Ready       string     `json:"ready,omitempty"`
	Error       string     `json:"error,omitempty"`
	CheckedAt   *time.Time `json:"checked_at,omitempty"`
	Services    int        `json:"services"`
	// Standby: NPM-node zonder het VIP; NPM staat daar bewust uit en neemt
	// de laatste kopie over bij een failover (testlijst 3, N19).
	Standby  bool       `json:"npm_standby,omitempty"`
	CopiedAt *time.Time `json:"npm_copied_at,omitempty"`
}

// ReadState zegt wanneer en van waar NPM of Authentik laatst gelezen is.
type ReadState struct {
	Linked   bool       `json:"linked"`
	Hostname string     `json:"hostname,omitempty"`
	Version  string     `json:"version,omitempty"`
	ReadAt   *time.Time `json:"read_at,omitempty"`
	Error    string     `json:"error,omitempty"`
}

// Counts zijn de aantallen bovenaan (ook voor de dashboard-API).
type Counts struct {
	Services    int `json:"services"`
	Web         int `json:"web"`
	Unpublished int `json:"unpublished"`
	// Internal: interne diensten die niet gepubliceerd zijn (standaard verborgen).
	Internal  int `json:"internal"`
	Hosts     int `json:"hosts"`
	Managed   int `json:"managed"`
	Protected int `json:"protected"`
	Problems  int `json:"problems"`
}

// Notice is een melding voor Aandacht nodig.
type Notice struct {
	ID     string   `json:"id"`
	Red    bool     `json:"red"`
	Title  string   `json:"title"`
	Detail string   `json:"detail,omitempty"`
	Names  []string `json:"names,omitempty"`
	Href   string   `json:"href"`
	Count  int      `json:"count"`
}

// managedHost is een rij uit publish_hosts.
type managedHost struct {
	ID          uuid.UUID
	NPMHostID   int
	Domain      string
	Desired     map[string]any
	ClusterID   *uuid.UUID
	NodeID      *uuid.UUID
	ServicePort *int
	CreatedByCF bool
	AKProvider  *int
	AKAppSlug   *string
	AKCreated   bool
}

func (s *Service) managed(ctx context.Context) (map[int]managedHost, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, npm_host_id, domain, desired, cluster_id, node_id, service_port, created_by_cf,
		ak_provider_pk, ak_app_slug, ak_created FROM publish_hosts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]managedHost{}
	for rows.Next() {
		var m managedHost
		var desired []byte
		if err := rows.Scan(&m.ID, &m.NPMHostID, &m.Domain, &desired, &m.ClusterID, &m.NodeID, &m.ServicePort, &m.CreatedByCF,
			&m.AKProvider, &m.AKAppSlug, &m.AKCreated); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(desired, &m.Desired)
		wantHTTP2(m.Desired)
		out[m.NPMHostID] = m
	}
	return out, rows.Err()
}

// inDomain zegt of een naam onder het hoofddomein valt.
func inDomain(name, domain string) bool {
	name = strings.ToLower(name)
	return name == domain || strings.HasSuffix(name, "."+domain)
}

// hasSnippet zegt of de config van een host forward auth naar Authentik doet.
func hasSnippet(adv string) bool { return strings.Contains(adv, "outpost.goauthentik.io") }

// Overview bouwt de pagina Publicatie.
func (s *Service) Overview(ctx context.Context) (*Overview, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := s.nodes(ctx)
	if err != nil {
		return nil, err
	}
	clusters, err := s.clusters(ctx)
	if err != nil {
		return nil, err
	}
	found, err := s.loadServices(ctx, nodes)
	if err != nil {
		return nil, err
	}
	managed, err := s.managed(ctx)
	if err != nil {
		return nil, err
	}
	var npm NPMRead
	npmAt, npmErr, err := s.read(ctx, "npm", &npm)
	if err != nil {
		return nil, err
	}
	var ak AKRead
	akAt, akErr, err := s.read(ctx, "authentik", &ak)
	if err != nil {
		return nil, err
	}
	// Lege lijsten, nooit null: op een verse installatie zonder clusters of
	// nodes deed `ov.clusters.map` de pagina Instellingen crashen.
	ov := &Overview{Settings: st, Protocol: 51, Clusters: []ClusterRef{}, Nodes: []NodeState{}}
	ov.Services = buildServices(nodes, clusters, found, st.Defaults)
	pols, err := s.policyMap(ctx)
	if err != nil {
		return nil, err
	}
	applyPolicies(ov.Services, pols, st)
	for _, c := range clusters {
		ref := ClusterRef{ID: c.ID, Name: c.Name, Template: c.Template}
		for _, v := range c.VIPs {
			ref.VIPs = append(ref.VIPs, v.Address)
		}
		ov.Clusters = append(ov.Clusters, ref)
	}
	for _, n := range nodes {
		ns := NodeState{ID: n.ID, Hostname: n.Hostname, ClusterName: n.ClusterName, Ready: n.Ready()}
		if f, ok := found[n.ID]; ok {
			ns.Error, ns.Services = f.err, len(f.services)
			at := f.at
			ns.CheckedAt = &at
		}
		if st.NPMClusterID != nil && n.ClusterID != nil && *n.ClusterID == *st.NPMClusterID && len(n.VIPs) == 0 {
			ns.Standby = true
			var at *time.Time
			if err := s.pool.QueryRow(ctx, `SELECT max(r.ended_at) FROM cron_runs r JOIN cron_jobs j ON j.id = r.job_id
				WHERE j.cluster_id = $1 AND j.name = 'NPM-configuratie' AND r.node_id = $2 AND r.result = 'ok'`, *st.NPMClusterID, n.ID).Scan(&at); err == nil {
				ns.CopiedAt = at
			}
		}
		ov.Nodes = append(ov.Nodes, ns)
	}
	ov.NPM = ReadState{Linked: st.NPMLinked(), Error: npmErr, Hostname: npm.Hostname, Version: npm.Version}
	if !npmAt.IsZero() {
		ov.NPM.ReadAt = &npmAt
	}
	ov.Authentik = ReadState{Linked: st.AuthentikLinked(), Error: akErr, Hostname: ak.Hostname, Version: ak.Version}
	if !akAt.IsZero() {
		ov.Authentik.ReadAt = &akAt
	}
	if !st.NPMLinked() {
		npm = NPMRead{}
	}
	akRead := st.AuthentikLinked() && !akAt.IsZero()
	if st.AuthentikLinked() {
		ov.Outpost, _ = s.outpostFor(ctx, st)
	}
	ov.Hosts = buildHosts(st, nodes, clusters, ov.Services, npm, ak, akRead, managed, s.Now(), ov.Outpost, s.probes(ctx))
	s.revertFor(ctx, ov.Hosts)
	ov.DeadNets = deadNets(ov.Hosts, nodes)
	if ov.DeadNets == nil {
		ov.DeadNets = []DeadNet{}
	}
	ov.rawHosts = npm.Hosts
	ov.appLines = map[int][]string{}
	for _, h := range npm.Hosts {
		if l := appLines(clusters, nodes, h.ForwardHost, h.ForwardPort); len(l) > 0 {
			ov.appLines[h.ID] = l
		}
	}
	if akRead {
		ov.rawAK = ak
		ov.AKHealth = akHealthView(ak, s.Now())
	}
	ov.Apps = buildApps(npm, ak)
	if th, err := s.Theme(ctx); err == nil {
		for i, h := range ov.Hosts {
			if len(h.Domains) > 0 {
				ov.Hosts[i].CSS, ov.Hosts[i].CSSSet = th.cssFor(h.ID, h.Domains[0]), th.Hosts[h.ID]
			}
		}
	}
	ov.Certs = make([]CertView, 0, len(npm.Certs))
	for _, c := range npm.Certs {
		cv := CertView{ID: c.ID, Name: certLabel(c), Domains: c.DomainNames, Provider: c.Provider}
		if exp := c.Expires(); !exp.IsZero() {
			cv.Expires = &exp
		}
		ov.Certs = append(ov.Certs, cv)
	}
	// Bij elke dienst: de hosts die er nu naartoe wijzen.
	byKey := map[string]int{}
	for i, r := range ov.Services {
		byKey[r.Key] = i
	}
	for _, h := range ov.Hosts {
		if i, ok := byKey[h.ServiceKey]; ok && len(h.Domains) > 0 {
			ov.Services[i].Published = append(ov.Services[i].Published, PublishedRef{HostID: h.ID, Domain: h.Domains[0], Authentik: h.Authentik})
		}
	}
	ov.Counts = Counts{Services: len(ov.Services), Hosts: len(ov.Hosts)}
	for _, r := range ov.Services {
		if r.Internal && len(r.Published) == 0 {
			ov.Counts.Internal++
			continue
		}
		if r.Web {
			ov.Counts.Web++
			if len(r.Published) == 0 {
				ov.Counts.Unpublished++
			}
		}
	}
	for _, h := range ov.Hosts {
		if h.Managed {
			ov.Counts.Managed++
		}
		if h.Authentik == AKProtected {
			ov.Counts.Protected++
		}
		if realProblems(h.Problems) || len(h.Drift) > 0 {
			ov.Counts.Problems++
		}
	}
	ov.Notices = notices(ov)
	if ov.Notices == nil {
		ov.Notices = []Notice{}
	}
	return ov, nil
}

// targetIndex koppelt host:poort aan een dienst.
func targetIndex(nodes []nodeRow, services []ServiceRow) (map[string]int, map[string]bool) {
	idx := map[string]int{}
	known := map[string]bool{}
	for _, n := range nodes {
		if n.PrimaryIP != "" {
			known[n.PrimaryIP] = true
		}
		known[strings.ToLower(n.Hostname)] = true
		for _, v := range n.VIPs {
			known[v] = true
		}
	}
	for i, r := range services {
		if r.Proto != "tcp" {
			continue
		}
		port := strconv.Itoa(r.Port)
		if r.TargetVIP {
			idx[r.Target+":"+port] = i
			known[r.Target] = true
		}
		for _, n := range r.Nodes {
			if n.IP != "" {
				if _, taken := idx[n.IP+":"+port]; !taken {
					idx[n.IP+":"+port] = i
				}
			}
			idx[strings.ToLower(n.Hostname)+":"+port] = i
		}
	}
	return idx, known
}

func buildHosts(st Settings, nodes []nodeRow, clusters []clusterRow, services []ServiceRow, npm NPMRead, ak AKRead, akRead bool,
	managed map[int]managedHost, now time.Time, outpost string, probes Probes) []HostView {
	idx, known := targetIndex(nodes, services)
	// vipOf: VIP van een ClusterForge-cluster → naam van dat cluster. Een
	// VIP is een bekend doel, ook als de ontdekking op die poort geen dienst
	// zag (8/12: media .145:80, cf-platform achter keepalived).
	vipOf := map[string]string{}
	for _, c := range clusters {
		for _, v := range c.VIPs {
			known[v.Address] = true
			vipOf[strings.ToLower(v.Address)] = c.Name
		}
	}
	certByID := map[int]NPMCert{}
	for _, c := range npm.Certs {
		certByID[c.ID] = c
	}
	listByID := map[int]string{}
	for _, l := range npm.AccessLists {
		listByID[l.ID] = l.Name
	}
	provByHost := map[string]AKProxyProvider{}
	for _, p := range ak.Providers {
		if h := p.Host(); h != "" {
			provByHost[h] = p
		}
	}
	out := make([]HostView, 0, len(npm.Hosts))
	for _, h := range npm.Hosts {
		v := HostView{
			ID: h.ID, Domains: h.DomainNames, ForwardScheme: h.ForwardScheme, ForwardHost: h.ForwardHost, ForwardPort: h.ForwardPort,
			Enabled: h.IsEnabled(), SSLForced: bool(h.SSLForced), Websockets: bool(h.AllowWebsocketUpgrade), CertID: h.CertID(),
			HasAdvanced: strings.TrimSpace(h.AdvancedConfig) != "", AccessList: listByID[h.AccessListID], Problems: []Problem{},
			HTTP2: bool(h.HTTP2Support), HSTS: bool(h.HSTSEnabled), BlockExploits: bool(h.BlockExploits),
			Advanced: ownAdvanced(h.AdvancedConfig), Themed: themeBlock(h.AdvancedConfig) != "", EdgeBlock: HasEdgeBlock(h.AdvancedConfig),
		}
		if o, b := optionsOf(h.AdvancedConfig); b != "" {
			v.Options = &o
		}
		if m := manualOptions(h.AdvancedConfig); len(m) > 0 {
			v.Manual = m
		}
		add := func(code, level, format string, args ...any) {
			v.Problems = append(v.Problems, Problem{Code: code, Level: level, Text: fmt.Sprintf(format, args...)})
		}
		if c, ok := certByID[v.CertID]; ok {
			v.CertName = c.NiceName
			if v.CertName == "" && len(c.DomainNames) > 0 {
				v.CertName = c.DomainNames[0]
			}
			if exp := c.Expires(); !exp.IsZero() {
				v.CertExpires = &exp
				switch days := exp.Sub(now).Hours() / 24; {
				case days < 0:
					add("cert_verlopen", "crit", "het certificaat %s is verlopen op %s", v.CertName, exp.Format("2006-01-02"))
				case days < 21:
					add("cert_verloopt", "warn", "het certificaat %s verloopt over %d dagen", v.CertName, int(days))
				}
			}
		}
		if m, ok := managed[h.ID]; ok {
			v.Managed, v.CreatedByCF, v.AuthentikByCF = true, m.CreatedByCF, m.AKCreated
			for k, val := range diffFields(h.fields(), m.Desired) {
				// HTTP/2 is nooit drift: aan in NPM is altijd goed, uit krijgt
				// een eigen regel in Scannen (HTTP/2 aanzetten).
				if k == "http2_support" {
					continue
				}
				// SSL afdwingen en websockets aan in NPM is nooit drift
				// (8/12, media host 106): ClusterForge zet ze nooit uit.
				if onlyUp[k] && h.fields()[k] == true {
					continue
				}
				// Testlijst 3: de gewenste naam met een tikfout (proxmox50.bogaert.be)
				// is geen drift als NPM de rechtgezette naam heeft.
				if k == "domain_names" && typoOnly(val, h.DomainNames, st.Domain) {
					continue
				}
				v.Drift = append(v.Drift, driftText(k, h.fields()[k], val))
			}
			sort.Strings(v.Drift)
		}
		if h.Meta.NginxOnline != nil && !*h.Meta.NginxOnline {
			msg := "nginx weigert de config van deze host"
			if h.Meta.NginxErr != nil && *h.Meta.NginxErr != "" {
				msg += ": " + trimText(*h.Meta.NginxErr, 200)
			}
			add("nginx_fout", "crit", "%s", msg)
		}
		inDom := false
		for _, d := range h.DomainNames {
			if inDomain(d, st.Domain) {
				inDom = true
			}
		}
		var typoMsgs []string
		fixedNames := make([]string, 0, len(h.DomainNames))
		for _, d := range h.DomainNames {
			d = strings.ToLower(d)
			if tail, fixed, ok := domainTypo(d, st.Domain); ok {
				msg := fmt.Sprintf("%s staat onder %s, dat lijkt op %s: tikfout? Bedoeld is waarschijnlijk %s", d, tail, st.Domain, fixed)
				if _, ok := provByHost[fixed]; ok {
					msg += " (in Authentik staat die naam al)"
				}
				typoMsgs = append(typoMsgs, msg)
				if v.Typo == "" {
					v.Typo = fixed
				}
				d = fixed
			}
			if !slices.Contains(fixedNames, d) {
				fixedNames = append(fixedNames, d)
			}
		}
		if len(typoMsgs) > 0 {
			v.TypoDomains = fixedNames
			add("domein_tikfout", "warn", "%s", strings.Join(typoMsgs, "; "))
		} else if !inDom && len(h.DomainNames) > 0 {
			add("buiten_domein", "info", "niet onder %s", st.Domain)
		}
		fh := strings.ToLower(h.ForwardHost)
		if i, ok := idx[fh+":"+strconv.Itoa(h.ForwardPort)]; ok {
			r := services[i]
			v.ServiceKey, v.ServiceName, v.ClusterName = r.Key, r.Name, r.ClusterName
			if r.TargetVIP && fh != r.Target {
				v.SuggestVIP = r.Target
				add("naar_node", "warn", "wijst naar één node (%s) terwijl %s op het VIP %s draait", h.ForwardHost, r.Name, r.Target)
			}
		} else {
			var cur *Probe
			if p, ok := probes[targetURL(h.ForwardScheme, h.ForwardHost, h.ForwardPort)]; ok && p.Conclusive() {
				cur = &p
				v.TargetProbe = &p
				v.TargetAlive = p.Alive()
			}
			if cl, isVIP := vipOf[fh]; isVIP && (cur == nil || v.TargetAlive) {
				// Het VIP van een cluster: bekend doel. Alleen een probe die
				// echt geen antwoord kreeg is een storing; opruimen nooit.
				if v.ClusterName == "" {
					v.ClusterName = cl
				}
				what := "nog niet bekeken"
				if cur != nil {
					what = fmt.Sprintf("HTTP %d", cur.Status)
				}
				add("doel_vip", "info", "wijst naar het VIP van cluster %s (%s:%d, %s)", cl, h.ForwardHost, h.ForwardPort, what)
			} else if cl, isVIP := vipOf[fh]; isVIP && v.Enabled {
				if v.ClusterName == "" {
					v.ClusterName = cl
				}
				add("doel_weg", "crit", "op het VIP van cluster %s (%s:%d) antwoordt niets (%s): dienst gestopt?", cl, h.ForwardHost, h.ForwardPort, trimText(cur.Error, 80))
			} else if v.TargetAlive {
				// Er antwoordt iets dat de ontdekking niet zag: geen alarm en
				// geen voorstel (testlijst 3: authentik op .103.244:9000).
				what := fmt.Sprintf("HTTP %d", cur.Status)
				if cur.Title != "" {
					what += fmt.Sprintf(", titel %q", cur.Title)
				}
				add("doel_onbekend", "info", "op %s:%d antwoordt een dienst (%s) die ClusterForge niet ontdekte; niets aan te doen", h.ForwardHost, h.ForwardPort, what)
			} else {
				dead := cur != nil
				if known[fh] && v.Enabled {
					if dead {
						add("doel_weg", "crit", "op %s:%d antwoordt niets (%s): dienst gestopt of verhuisd?", h.ForwardHost, h.ForwardPort, trimText(cur.Error, 80))
					} else {
						add("doel_weg", "crit", "op %s:%d draait niets dat ClusterForge kent (dienst gestopt of verhuisd?)", h.ForwardHost, h.ForwardPort)
					}
				}
				var sg *TargetSuggestion
				if len(h.DomainNames) > 0 {
					sg = suggestTarget(h.DomainNames[0], h.ForwardPort, services)
				}
				if sg != nil && !sg.Sure {
					// Een gok alleen tonen als de pagina van het nieuwe doel
					// bij de naam past.
					v.guess = sg
					p, ok := probes[targetURL(sg.Scheme, sg.Host, sg.Port)]
					if ok && p.Alive() && p.Status < 400 && titleFits(p.Title, h.DomainNames[0], "") {
						sg.Why += fmt.Sprintf("; de pagina daar heet %q", p.Title)
					} else {
						sg = nil
					}
				}
				v.Suggest = sg
				switch {
				case v.Suggest != nil && !known[fh]:
					add("oud_doel", "warn", "wijst naar %s:%d, een adres dat ClusterForge niet kent; voorstel: %s://%s:%d (%s)",
						h.ForwardHost, h.ForwardPort, v.Suggest.Scheme, v.Suggest.Host, v.Suggest.Port, v.Suggest.ServiceName)
				case v.Suggest == nil && dead && v.Enabled:
					v.Cleanup = true
					add("doel_dood", "warn", "op %s:%d antwoordt niets en geen enkele dienst heet zo: opruimen?", h.ForwardHost, h.ForwardPort)
				}
			}
		}
		if len(h.DomainNames) > 0 {
			v.AdvancedFix = advancedFixes(h.AdvancedConfig, h.DomainNames[0], idx, services, outpost)
			for _, f := range v.AdvancedFix {
				add("advanced_oud", "warn", "Advanced wijst naar %s, een adres dat ClusterForge niet kent; voorstel: %s (%s)", f.Old, f.New, f.Why)
			}
		}
		// Authentik.
		if akRead && len(h.DomainNames) > 0 {
			name := strings.ToLower(h.DomainNames[0])
			p, hasProv := provByHost[name]
			snippet := hasSnippet(h.AdvancedConfig)
			inOut := hasProv && ak.InOutpost(p.PK)
			hasApp := hasProv && p.AssignedAppSlug != ""
			switch {
			case snippet && hasProv && inOut && hasApp:
				v.Authentik = AKProtected
			case !snippet && !hasProv:
				v.Authentik = AKOpen
			default:
				v.Authentik = AKHalf
				var miss []string
				if !snippet {
					miss = append(miss, "forward auth in NPM")
				}
				if !hasProv {
					miss = append(miss, "proxy provider")
				} else {
					if !hasApp {
						miss = append(miss, "applicatie")
					}
					if !inOut {
						miss = append(miss, "outpost")
					}
				}
				v.AuthentikDetail = "ontbreekt: " + strings.Join(miss, ", ")
				add("authentik_half", "warn", "Authentik half ingesteld (%s)", strings.Join(miss, ", "))
			}
		}
		out = append(out, v)
	}
	// Testlijst 2, 1.1: meerdere hosts naar hetzelfde host:poort.
	for i, v := range out {
		if !v.Enabled || len(v.Domains) == 0 {
			continue
		}
		if others := sameTarget(npm.Hosts, v.ID, v.ForwardHost, v.ForwardPort); len(others) > 0 {
			// Naar het VIP van een cluster is meestal bewust (8/12: media en
			// browser op .145:80): alleen info.
			level := "warn"
			if _, isVIP := vipOf[strings.ToLower(v.ForwardHost)]; isVIP {
				level = "info"
			}
			out[i].Problems = append(out[i].Problems, Problem{Code: "zelfde_doel", Level: level,
				Text: fmt.Sprintf("wijst naar hetzelfde doel %s:%d als %s; kijk na of dat de juiste app is", v.ForwardHost, v.ForwardPort, strings.Join(others, ", "))})
		}
	}
	otherApps(out, probes)
	wrongPage(out, probes, outpost)
	dupHeaders(out, probes)
	return out
}

// dupHeaders markeert een host waarvan het antwoord (via NPM, https) een
// beveiligingsheader meer dan één keer heeft (webcheck 14/12: media stuurde
// HSTS twee keer). Meestal zet de app of een eigen add_header in Advanced
// hem al, naast de centrale headers van NPM.
func dupHeaders(out []HostView, probes Probes) {
	for i, v := range out {
		if !v.Enabled || len(v.Domains) == 0 {
			continue
		}
		p, ok := probes[headerProbeKey(v.Domains[0])]
		if !ok || len(p.Dup) == 0 {
			continue
		}
		out[i].Problems = append(out[i].Problems, Problem{Code: "dubbele_header", Level: "warn",
			Text: fmt.Sprintf("stuurt %s meer dan één keer; haal de add_header uit Advanced (of het sjabloon) of zet hem uit in de app: NPM zet ze centraal", strings.Join(p.Dup, ", "))})
	}
}

// wrongPage markeert een host waarvan het doel de pagina van een andere
// host toont (testronde 30/11, punt 6: fittrackee toonde een andere dienst),
// ook als geen andere host naar hetzelfde doel wijst. De titel van het doel
// moet dan passen bij de naam van een andere host (minstens 4 tekens) en
// niet bij de eigen naam of dienst. De outpost van Authentik telt niet.
func wrongPage(out []HostView, probes Probes, outpost string) {
	labels := map[string]string{}
	for _, v := range out {
		if !v.Enabled || len(v.Domains) == 0 {
			continue
		}
		l := strings.ToLower(v.Domains[0])
		if i := strings.Index(l, "."); i > 0 {
			l = l[:i]
		}
		if n := norm(l); len(n) >= 4 {
			labels[n] = v.Domains[0]
		}
	}
	for i, v := range out {
		if !v.Enabled || len(v.Domains) == 0 || v.ForwardHost == "" || v.OtherApp != "" {
			continue
		}
		if outpost != "" && strings.Contains(outpost, "//"+v.ForwardHost+":") {
			continue
		}
		p, ok := probes[targetURL(v.ForwardScheme, v.ForwardHost, v.ForwardPort)]
		if !ok || !p.Alive() || p.Status >= 400 || p.Title == "" {
			continue
		}
		t := norm(p.Title)
		if strings.Contains(t, "authentik") || titleFits(p.Title, v.Domains[0], v.ServiceName) {
			continue
		}
		var other []string
		for l, d := range labels {
			if d != v.Domains[0] && strings.Contains(t, l) {
				other = append(other, d)
			}
		}
		if len(other) == 0 {
			continue
		}
		sort.Strings(other)
		out[i].OtherApp = p.Title
		out[i].Problems = append(out[i].Problems, Problem{Code: "andere_dienst", Level: "crit",
			Text: fmt.Sprintf("toont de pagina %q, die bij %s hoort; kijk het doel %s:%d na", p.Title, strings.Join(other, ", "), v.ForwardHost, v.ForwardPort)})
	}
}

// otherApps markeert hosts die de pagina van een andere dienst tonen
// (testlijst 3, N29): meerdere hosts wijzen naar hetzelfde doel, de titel
// van dat doel (of de naam van de dienst) past bij de naam van minstens één
// van die hosts en niet bij deze.
func otherApps(out []HostView, probes Probes) {
	groups := map[string][]int{}
	for i, v := range out {
		if !v.Enabled || len(v.Domains) == 0 || v.ForwardHost == "" {
			continue
		}
		k := strings.ToLower(v.ForwardHost) + ":" + fmt.Sprint(v.ForwardPort)
		groups[k] = append(groups[k], i)
	}
	for _, idx := range groups {
		if len(idx) < 2 {
			continue
		}
		first := out[idx[0]]
		title := ""
		if p, ok := probes[targetURL(first.ForwardScheme, first.ForwardHost, first.ForwardPort)]; ok && p.Alive() && p.Status < 400 {
			title = p.Title
		}
		fits := func(v HostView) bool {
			if title != "" && titleFits(title, v.Domains[0], "") {
				return true
			}
			return v.ServiceName != "" && titleFits(v.ServiceName, v.Domains[0], "")
		}
		var good []string
		for _, i := range idx {
			if fits(out[i]) {
				good = append(good, out[i].Domains[0])
			}
		}
		if len(good) == 0 || len(good) == len(idx) {
			continue
		}
		shows := title
		if shows == "" {
			shows = first.ServiceName
		}
		for _, i := range idx {
			if fits(out[i]) {
				continue
			}
			out[i].OtherApp = shows
			out[i].Problems = append(out[i].Problems, Problem{Code: "andere_dienst", Level: "crit",
				Text: fmt.Sprintf("toont de pagina van %q, de dienst van %s; terugzetten of opruimen?", shows, strings.Join(good, ", "))})
		}
	}
}

// onlyUp zijn velden die ClusterForge alleen aanzet, nooit uit: staan ze aan
// in NPM, dan is dat de gewenste staat (8/12: media heeft websockets nodig
// voor Gesprekken en meldingen, en SSL afdwingen staat er bewust aan).
var onlyUp = map[string]bool{"ssl_forced": true, "allow_websocket_upgrade": true, "http2_support": true}

// wantHTTP2 legt HTTP/2 vast in de gewenste waarden van een beheerde host
// met een certificaat (8/12, media.jbogaert.be host 106): Terugzetten zet
// HTTP/2 dan aan en nooit meer uit.
func wantHTTP2(desired map[string]any) {
	if desired != nil && toInt(desired["certificate_id"]) > 0 {
		desired["http2_support"] = true
	}
}

func driftText(field string, have, want any) string {
	h, _ := json.Marshal(have)
	w, _ := json.Marshal(want)
	if field == "advanced_config" {
		return "advanced_config is in NPM aangepast"
	}
	return fmt.Sprintf("%s: in NPM %s, gewenst %s", field, trimText(string(h), 80), trimText(string(w), 80))
}

func buildApps(npm NPMRead, ak AKRead) []AKAppView {
	hostByName := map[string]NPMHost{}
	for _, h := range npm.Hosts {
		for _, d := range h.DomainNames {
			hostByName[strings.ToLower(d)] = h
		}
	}
	provByPK := map[int]AKProxyProvider{}
	for _, p := range ak.Providers {
		provByPK[p.PK] = p
	}
	out := []AKAppView{}
	for _, a := range ak.Applications {
		v := AKAppView{Name: a.Name, Slug: a.Slug}
		if a.Provider != nil {
			p, ok := provByPK[*a.Provider]
			if !ok {
				// Geen proxy provider (OAuth2, SAML, ...): niet voor NPM.
				continue
			}
			v.Provider, v.Mode, v.External, v.InOutpost = p.Name, p.Mode, p.ExternalHost, ak.InOutpost(p.PK)
			if h, ok := hostByName[p.Host()]; ok {
				v.HostID, v.Snippet = h.ID, hasSnippet(h.AdvancedConfig)
			}
		} else {
			continue
		}
		switch {
		case v.HostID == 0 && v.Mode != "proxy":
			v.State, v.Detail = AKHalf, "geen proxy host in NPM voor "+v.External
		case v.HostID == 0:
			v.State, v.Detail = AKOpen, "proxy-modus (eigen outpost), geen host in NPM"
		case !v.InOutpost:
			v.State, v.Detail = AKHalf, "provider zit in geen enkele outpost"
		case !v.Snippet && v.Mode != "proxy":
			v.State, v.Detail = AKHalf, "de NPM-host heeft geen forward auth"
		default:
			v.State = AKProtected
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// realProblems: minstens één probleem dat geen info is.
func realProblems(ps []Problem) bool {
	for _, p := range ps {
		if p.Level != "info" {
			return true
		}
	}
	return false
}

// notices maakt de meldingen voor Aandacht nodig.
func notices(ov *Overview) []Notice {
	var out []Notice
	href := "/publicatie/npm"
	// Hosts in een verdwenen net staan in één melding per net (N14).
	inDead := map[int]bool{}
	for _, d := range ov.DeadNets {
		for _, id := range d.Hosts {
			inDead[id] = true
		}
		out = append(out, Notice{ID: "publish-net-" + strings.TrimSuffix(d.Prefix, ".x"), Title: fmt.Sprintf("Net %s bestaat niet meer: %d proxy hosts wijzen ernaar (opruimen?)", d.Prefix, len(d.Hosts)),
			Names: d.Names, Href: href + "?net=" + d.Prefix, Count: len(d.Hosts)})
	}
	group := func(code string) []string {
		var names []string
		for _, h := range ov.Hosts {
			if inDead[h.ID] && (code == "doel_weg" || code == "doel_dood" || code == "zelfde_doel") {
				continue
			}
			for _, p := range h.Problems {
				if p.Code == code && p.Level != "info" && len(h.Domains) > 0 {
					names = append(names, h.Domains[0])
				}
			}
		}
		return names
	}
	if ov.NPM.Linked && ov.NPM.Error != "" {
		out = append(out, Notice{ID: "publish-npm", Red: true, Title: "NPM niet te lezen", Detail: ov.NPM.Error, Href: href, Count: 1})
	}
	if ov.Authentik.Linked && ov.Authentik.Error != "" {
		out = append(out, Notice{ID: "publish-authentik", Red: true, Title: "Authentik niet te lezen", Detail: ov.Authentik.Error, Href: "/publicatie/authentik", Count: 1})
	}
	for _, g := range []struct {
		code, title string
		red         bool
	}{
		{"doel_weg", "Proxy host naar een dienst die niet draait", true},
		{"nginx_fout", "Proxy host met een nginx-fout", true},
		{"cert_verlopen", "Certificaat verlopen", true},
		{"cert_verloopt", "Certificaat verloopt binnenkort", false},
		{"naar_node", "Proxy host wijst naar één node in plaats van het VIP", false},
		{"oud_doel", "Proxy host wijst naar een oud adres (voorstel klaar)", false},
		{"doel_dood", "Proxy host naar een adres dat niet antwoordt (opruimen?)", false},
		{"advanced_oud", "Advanced van een proxy host wijst naar een oud adres (voorstel klaar)", false},
		{"domein_tikfout", "Proxy host onder een domein dat op het hoofddomein lijkt (tikfout?)", false},
		{"andere_dienst", "Proxy host toont de pagina van een andere dienst (terugzetten?)", true},
		{"zelfde_doel", "Meerdere proxy hosts wijzen naar hetzelfde doel", false},
		{"authentik_half", "Authentik half ingesteld", false},
	} {
		if names := group(g.code); len(names) > 0 {
			out = append(out, Notice{ID: "publish-" + g.code, Red: g.red, Title: g.title, Names: names, Href: href, Count: len(names)})
		}
	}
	var drift []string
	for _, h := range ov.Hosts {
		if len(h.Drift) > 0 && len(h.Domains) > 0 {
			drift = append(drift, h.Domains[0])
		}
	}
	if len(drift) > 0 {
		out = append(out, Notice{ID: "publish-drift", Title: "Beheerde proxy host buiten ClusterForge gewijzigd", Names: drift, Href: href, Count: len(drift)})
	}
	return out
}

// Notices geeft de meldingen voor Aandacht nodig.
func (s *Service) Notices(ctx context.Context) ([]Notice, error) {
	ov, err := s.Overview(ctx)
	if err != nil {
		return nil, err
	}
	out := ov.Notices
	if ov.Authentik.Linked && ov.Authentik.Error == "" {
		out = append(out, akHealthNotices(ov.rawAK, s.Now())...)
	}
	out = append(out, s.feedNotices(ctx)...)
	return append(out, s.cssthemaNotices(ctx)...), nil
}

// revertFor zoekt voor hosts die een andere dienst tonen de laatste
// wijziging van ClusterForge aan hun doel (NPM-historiek) om terug te zetten.
func (s *Service) revertFor(ctx context.Context, hosts []HostView) {
	for i, h := range hosts {
		if h.OtherApp == "" {
			continue
		}
		var id uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT id FROM publish_changes WHERE npm_host_id = $1 AND reverted_at IS NULL AND NOT created AND NOT deleted
			AND (old ? 'forward_host' OR old ? 'forward_port') ORDER BY changed_at DESC LIMIT 1`, h.ID).Scan(&id)
		if err == nil {
			hosts[i].RevertChange = &id
		}
	}
}
