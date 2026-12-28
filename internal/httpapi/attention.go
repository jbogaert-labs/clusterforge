package httpapi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/agentupgrade"
	"github.com/Jonasz1996/clusterforge/internal/apps"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/diskwatch"
	"github.com/Jonasz1996/clusterforge/internal/firewall"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/plugins"
	"github.com/Jonasz1996/clusterforge/internal/resources"
	"github.com/Jonasz1996/clusterforge/internal/servicedown"
	"github.com/Jonasz1996/clusterforge/internal/soc"
)

// "Aandacht nodig" (fase 24): één lijst met wat nu een actie vraagt, voor
// het overzicht en de tellers in het menu. Alleen lezen, uit gegevens die
// ClusterForge al heeft; elke regel verwijst naar de pagina waar je het
// oplost.

const attentionNames = 4

// attnLoadTimeout bounds the work on the shared list, which does not stop
// when the request that started it is dropped.
const attnLoadTimeout = 30 * time.Second

// names geeft de eerste paar namen, met "en n andere" erachter.
func names(list []string) string {
	slices.Sort(list)
	if len(list) <= attentionNames {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s en %d andere", strings.Join(list[:attentionNames], ", "), len(list)-attentionNames)
}

func (s *Server) GetAttention(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	a, err := s.attention(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) attention(ctx context.Context, p auth.Principal) (gen.Attention, error) {
	items, err := s.attentionFor(ctx, p)
	if err != nil {
		return gen.Attention{}, err
	}
	red, amber := gen.AttentionItemToneRed, gen.AttentionItemToneAmber
	if s.needs2FA(ctx, p) {
		items = append(items, gen.AttentionItem{Id: "totp-off", Tone: amber, Title: "Tweestapsverificatie staat uit voor je account", Detail: "Nodig voor acties op prod", Href: "/instellingen#tweestap", Count: 1})
	}
	return attentionFinish(items, red), nil
}

// attentionCached gives the list that is the same for everyone, from the
// cache or made now. The list goes into the cache, so making it does not
// follow the request that happens to start it: a browser that drops that
// request would cut the work off halfway, each part would log that it could
// not read, and the cache would hold a list with those parts missing.
func (s *Server) attentionCached(ctx context.Context) ([]gen.AttentionItem, error) {
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), attnLoadTimeout)
	defer cancel()
	event := int64(-1)
	if s.attnTTL > 0 {
		if id, err := s.q.MaxEventID(lctx); err == nil {
			event = id
		}
	}
	return s.attnCache.get(s.attnTTL, event, func() ([]gen.AttentionItem, error) {
		return s.attentionBase(lctx)
	})
}

// attentionShared geeft de regels die voor iedereen gelden, zonder wat
// weggezet is: uit de cache, als kopie die de aanroeper mag wijzigen.
func (s *Server) attentionShared(ctx context.Context) ([]gen.AttentionItem, error) {
	base, err := s.attentionCached(ctx)
	if err != nil {
		return nil, err
	}
	// Een kopie: decorate en de sortering mogen de cache niet wijzigen.
	items := slices.Clone(base)
	items = s.withoutOffPlugins(items)
	// Backlog 17: wat iemand tijdelijk wegzette, valt weg.
	if snoozed, err := s.snoozes(ctx); err == nil {
		items = withoutSnoozed(items, snoozed)
	}
	return items, nil
}

// withoutOffPlugins laat de regels weg die naar een pagina van een
// uitgezette plugin wijzen: die vraagt geen aandacht.
func (s *Server) withoutOffPlugins(items []gen.AttentionItem) []gen.AttentionItem {
	if s.plugins == nil {
		return items
	}
	return slices.DeleteFunc(items, func(i gen.AttentionItem) bool { return s.plugins.Off(plugins.WebOwner(i.Href)) })
}

// attentionBase verzamelt alles wat niet van de gebruiker afhangt. Het
// resultaat gaat kort in de cache (backlog 9): het overzicht en de tellers
// in het menu vragen dit bij elke pagina op.
func (s *Server) attentionBase(ctx context.Context) ([]gen.AttentionItem, error) {
	t := newAttnTimer()
	var items []gen.AttentionItem
	add := func(id string, tone gen.AttentionItemTone, title, detail, href string, count int) {
		if count > 0 {
			items = append(items, gen.AttentionItem{Id: id, Tone: tone, Title: title, Detail: detail, Href: href, Count: count})
		}
	}
	red, amber := gen.AttentionItemToneRed, gen.AttentionItemToneAmber

	// Backlog 44: de onderdelen die op zichzelf staan, lopen tegelijk met
	// de rest; hun regels komen er op het einde bij, in deze volgorde.
	par := s.attentionParallel(ctx)

	// Clusters in storing of met een probleem.
	clusters, err := s.q.ListClusters(ctx)
	if err != nil {
		return nil, err
	}
	// Nodes: agents die niet antwoorden en drift, alleen voor actieve nodes
	// (onderhoud of afbouwen is bewust).
	nodeRows, err := s.q.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	nodes := make([]gen.Node, 0, len(nodeRows))
	for _, row := range nodeRows {
		nodes = append(nodes, toAPINode(nodeRow(row)))
	}
	t.mark("clusters en nodes")
	causes, covered := attentionCauses(clusters, nodes)

	var down, degraded, split []string
	for _, c := range clusters {
		switch c.Cluster.Status {
		case string(gen.StatusDown):
			down = append(down, c.Cluster.Name)
		case string(gen.StatusDegraded):
			// Een cluster waar alleen een dienst op een node faalt, staat al
			// bij die oorzaak (fase 47); de dienst van het cluster werkt.
			if !covered[c.Cluster.ID] {
				degraded = append(degraded, c.Cluster.Name)
			}
		case string(gen.StatusSplitBrain):
			split = append(split, c.Cluster.Name)
		}
	}
	add("clusters-split", red, plural(len(split), "cluster heeft", "clusters hebben")+" split-brain (VIP op meer dan één node)", names(split), "/clusters", len(split))
	add("clusters-down", red, plural(len(down), "cluster ligt", "clusters liggen")+" plat", names(down), "/clusters", len(down))
	// VM's en containers met onboot=1 die al een kwartier uit staan
	// (testronde 30/11: 10 containers op I9 stonden 26 uur uit).
	if down, err := servicedown.List(ctx, s.q, time.Now()); err == nil {
		var guests []string
		for _, it := range down {
			if it.Guest != nil {
				guests = append(guests, it.Guest.Name+" ("+strconv.Itoa(it.Guest.VMID)+")")
			}
		}
		add("guests-onboot-stopped", red, plural(len(guests), "VM of container staat", "VM's of containers staan")+" uit terwijl ze bij het opstarten horen te starten",
			names(guests), "/proxmox/gasten", len(guests))
	}
	add("clusters-degraded", amber, plural(len(degraded), "cluster werkt", "clusters werken")+" met minder reserve", names(degraded), "/clusters", len(degraded))

	var offline, drift []string
	for _, n := range nodes {
		if n.Lifecycle != gen.NodeLifecycleActive {
			continue
		}
		if a, err := n.Agent.Get(); err == nil && a.Connection == gen.Offline {
			offline = append(offline, n.Hostname)
		}
		if d, err := n.DriftStatus.Get(); err == nil && d == gen.NodeDriftStatusDrift {
			drift = append(drift, n.Hostname)
		}
	}
	add("agents-offline", red, plural(len(offline), "agent antwoordt", "agents antwoorden")+" niet", names(offline), "/nodes", len(offline))
	add("drift", amber, plural(len(drift), "node wijkt", "nodes wijken")+" af van de gewenste staat", names(drift), "/clusters", len(drift))
	items = append(items, causes...)
	items = append(items, s.haproxyAttention()...)

	incidents, err := s.q.CountOpenIncidents(ctx)
	if err != nil {
		return nil, err
	}
	add("incidents", red, plural(int(incidents), "open incident", "open incidenten"), "", "/incidenten", int(incidents))

	t.mark("incidenten")
	// Agents die bijgewerkt moeten worden en dat niet vanzelf doen.
	if s.upgrades != nil {
		ov, err := s.upgrades.Overview(ctx)
		if err != nil {
			return nil, err
		}
		var old, failed []string
		for _, a := range ov.Agents {
			switch {
			case a.State == agentupgrade.StateFailed:
				failed = append(failed, a.Hostname)
			case a.State == agentupgrade.StateOutdated && !a.Auto:
				old = append(old, a.Hostname)
			}
		}
		add("agents-upgrade-failed", red, "Bijwerken mislukt voor "+plural(len(failed), "agent", "agents"), names(failed), "/instellingen#agents-bijwerken", len(failed))
		add("agents-outdated", amber, plural(len(old), "agent is", "agents zijn")+" verouderd", names(old), "/instellingen#agents-bijwerken", len(old))
	}

	failedJobs, err := s.q.CountFailedJobsSince(ctx, time.Now().Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	add("jobs-failed", amber, plural(int(failedJobs), "taak", "taken")+" mislukt in de laatste 24 uur", "", "/taken", int(failedJobs))

	if pending, err := s.q.CountPendingGitChanges(ctx); err == nil {
		add("git-pending", amber, plural(int(pending), "wijziging", "wijzigingen")+" uit Git wacht op goedkeuring", "", "/gitops", int(pending))
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	t.mark("agents, taken, git")
	// Het beveiligingsoverzicht (fase 25): vanaf verhoogd een regel met de
	// reden. Het overzicht is gecachet, dus dit kost bijna niets.
	if s.soc != nil && s.plugins.Enabled("soc") {
		o, err := s.soc.Overview(ctx, soc.Window24h)
		if err != nil {
			return nil, err
		}
		switch o.Level.Level {
		case soc.LevelCritical, soc.LevelElevated:
			tone := amber
			if o.Level.Level == soc.LevelCritical {
				tone = red
			}
			add("soc", tone, "Dreigingsniveau "+o.Level.Level, strings.Join(o.Level.Reasons, " · "), "/soc", 1)
		}
	}

	t.mark("soc")
	// Kwetsbaarheden (fase 27): actief misbruikt en kritieke netwerkbevindingen.
	if s.security != nil && s.plugins.Enabled("kwetsbaarheden") {
		sm, err := s.security.Summary(ctx)
		if err != nil {
			return nil, err
		}
		add("security-network", red, plural(len(sm.CriticalNet), "adres heeft", "adressen hebben")+" een kritieke netwerkbevinding",
			names(sm.CriticalNet), "/kwetsbaarheden/scans?tab=bevindingen", len(sm.CriticalNet))
		add("security-kev", red, plural(len(sm.KEVNodes), "node heeft", "nodes hebben")+" een actief misbruikte kwetsbaarheid",
			names(sm.KEVNodes), "/kwetsbaarheden", len(sm.KEVNodes))
		add("security-malware", red, plural(len(sm.Malware), "node heeft", "nodes hebben")+" malware of een rootkit volgens ClamAV of chkrootkit",
			names(sm.Malware), "/kwetsbaarheden/tools", len(sm.Malware))
		add("security-ssh-waiting", amber, plural(len(sm.SSHWaiting), "node wacht", "nodes wachten")+" op bevestiging van een SSH-wijziging",
			names(sm.SSHWaiting)+". Kun je nog inloggen? Bevestig, anders zet de node de oude instellingen terug.", "/kwetsbaarheden/verharding", len(sm.SSHWaiting))
	}

	t.mark("kwetsbaarheden")
	// Docker (fase 28): containers die niet gezond draaien en containers
	// die root op de host geven.
	if s.docker != nil && s.plugins.Enabled("docker") {
		if hosts, err := s.docker.Hosts(ctx); err == nil {
			var bad, risky, dubbel, los []string
			nBad, nRisky := 0, 0
			for _, h := range hosts {
				if h.Summary == nil || !h.Online {
					continue
				}
				for _, pr := range h.Summary.Problems {
					nBad++
					bad = append(bad, pr.Name+" op "+h.Hostname+" ("+pr.Reason+")")
				}
				for _, st := range h.Summary.Strays {
					if st.Duplicate != "" {
						dubbel = append(dubbel, st.Name+" op "+h.Hostname+" naast "+st.Duplicate)
					} else {
						los = append(los, st.Name+" op "+h.Hostname+" ("+st.State+")")
					}
				}
				seen := map[string]bool{}
				for _, f := range h.Summary.Findings {
					if f.Serious() && !seen[f.ID] {
						seen[f.ID] = true
						nRisky++
						risky = append(risky, f.Name+" op "+h.Hostname)
					}
				}
			}
			add("docker-problems", red, plural(nBad, "container draait", "containers draaien")+" niet gezond", names(bad), "/docker/containers?filter=problem", nBad)
			add("docker-root", amber, plural(nRisky, "container kan", "containers kunnen")+" root worden op de host (privileged of de Docker-socket)",
				names(risky), "/docker", nRisky)
			// Losse containers naast ClusterForge (7/12).
			add("docker-dubbel", amber, plural(len(dubbel), "container draait", "containers draaien")+" dubbel naast ClusterForge (oude stack)",
				names(dubbel), "/docker/los", len(dubbel))
			add("docker-los", amber, plural(len(los), "losse container staat", "losse containers staan")+" naast ClusterForge",
				names(los), "/docker/los", len(los))
		}
	}

	t.mark("docker")
	// Apps van templates (fase 29): wat hun ctl-scripts melden en de
	// opslag van SeaweedFS. Eén regel per cluster en kleur.
	if overviews, err := s.appOverviews(ctx, nil); err == nil {
		byID := map[string]string{}
		for _, c := range clusters {
			byID[c.Cluster.ID.String()] = c.Cluster.Name
		}
		ids := make([]string, 0, len(overviews))
		for id := range overviews {
			ids = append(ids, id.String())
		}
		slices.Sort(ids)
		for _, id := range ids {
			cid, _ := uuid.Parse(id)
			o := overviews[cid]
			var issues []apps.Issue
			for _, a := range o.Apps {
				issues = append(issues, a.Issues...)
			}
			if o.Storage != nil {
				issues = append(issues, o.Storage.Issues...)
			}
			for _, tone := range []gen.AttentionItemTone{red, amber} {
				var titles []string
				for _, i := range issues {
					if i.Tone == string(tone) {
						titles = append(titles, i.Title)
					}
				}
				if len(titles) == 0 {
					continue
				}
				title := byID[id] + ": " + titles[0]
				if len(titles) > 1 {
					title = byID[id] + ": " + plural(len(titles), "probleem", "problemen") + " met de applicatie"
				}
				add("apps-"+string(tone)+"-"+id, tone, title, names(titles), "/clusters/detail?id="+id+"#applicatie", len(titles))
			}
		}
	} else {
		return nil, err
	}

	t.mark("apps")
	// Proxmox Backup Server (fase 32): de waarschuwingen van elke PBS en de
	// back-ups van de clusternodes, uit de laatste achtergrondronde.
	if s.pbs != nil && s.plugins.Enabled("pbs") {
		s.pbsAttention(add)
	}

	// TrueNAS (fase 37): pools, schijven, mislukte taken en updates, uit
	// de laatste achtergrondronde.
	if s.truenas != nil && s.plugins.Enabled("truenas") {
		s.trueNASAttention(add)
	}

	// AI-verslag (fase 38): dreigingsniveau, ongeziene alarmen, diensten,
	// oude analyse en schijf, uit de laatste achtergrondronde.
	if s.aiverslag != nil && s.plugins.Enabled("aiverslag") {
		s.aivAttention(add)
	}

	t.mark("pbs, truenas, aiverslag")
	// Certificaten (module 18): verlopen of binnen een week, buiten wat
	// Let's Encrypt zelf vernieuwt.
	s.certAttention(ctx, add)
	s.brakeAttention(ctx, add)

	t.mark("certificaten en remmen")
	// Zabbix-monitoring (fase 33): API, proxy, HA, problemen die niemand
	// bevestigt en nodes die Zabbix niet ziet.
	if s.zabbixMon != nil && s.plugins.Enabled("zabbix") {
		for _, n := range s.zabbixMon.Notices() {
			tone, detail := amber, n.Detail
			if n.Red {
				tone = red
			}
			if len(n.Names) > 0 {
				detail = names(n.Names)
			}
			add(n.ID, tone, n.Title, detail, n.Href, n.Count)
		}
	}

	t.mark("zabbix")
	// Testlijst 2, 1.4: ufw laat VRRP van de andere keepalived-nodes niet
	// binnen. Per node een regel met de oplossing als eenmalig commando.
	if s.firewall != nil {
		if fws, err := s.firewall.Nodes(ctx); err == nil {
			for _, n := range fws {
				if n.Plan == nil || len(n.Plan.VRRPMissing) == 0 {
					continue
				}
				it := gen.AttentionItem{Id: "firewall-vrrp-" + n.NodeID.String(), Tone: red, Count: 1, Href: "/firewall?tab=nodes",
					Title:  "ufw blokkeert VRRP op " + n.Hostname + ": split-brain-gevaar",
					Detail: "geen VRRP (protocol 112) van " + strings.Join(n.Plan.VRRPMissing, ", "),
					Help: ptr("keepalived op " + n.Hostname + " hoort de andere node niet en neemt het VIP er ook bij: twee nodes met hetzelfde IP. " +
						"VRRP toelaten zet per andere node een ufw-regel (ufw allow proto vrrp from <ip>) en verandert verder niets."),
					Actions: &[]gen.AttentionAction{{Kind: gen.AttentionActionKindRunCommand, Label: "VRRP toelaten", Title: ptr("VRRP toelaten op " + n.Hostname),
						Script: ptr(firewall.VRRPScript(n.Plan.VRRPMissing)), NodeIds: &[]uuid.UUID{n.NodeID}}}}
				items = append(items, it)
			}
		}
	}

	t.mark("firewall")
	// OPNsense (fase 34): problemen per firewallcluster, onderhoudsmodus en
	// oude back-ups.
	if s.opnsense != nil && s.plugins.Enabled("opnsense") {
		if ns, err := s.opnsense.Notices(ctx); err == nil {
			for _, n := range ns {
				tone, detail := amber, n.Detail
				if n.Red {
					tone = red
				}
				if len(n.Names) > 0 {
					detail = names(n.Names)
				}
				add(n.ID, tone, n.Title, detail, n.Href, n.Count)
			}
		} else {
			s.log.Warn("OPNsense-aandacht", "err", err)
		}
	}

	t.mark("opnsense")
	// Publicatie (fase 35): NPM of Authentik onbereikbaar, drift, hosts
	// met een fout of zonder VIP.
	if s.publish != nil && s.plugins.Enabled("publicatie") {
		if ns, err := s.publish.Notices(ctx); err == nil {
			for _, n := range ns {
				tone, detail := amber, n.Detail
				if n.Red {
					tone = red
				}
				if len(n.Names) > 0 {
					detail = names(n.Names)
				}
				add(n.ID, tone, n.Title, detail, n.Href, n.Count)
			}
		} else {
			s.log.Warn("Publicatie-aandacht", "err", err)
		}
	}

	t.mark("publicatie")
	// Testlijst 3, N2: clusters waar alle sites, de aanmelding of
	// ClusterForge zelf op draaien, horen op Prod; anders zijn "alleen
	// Lab/Test" en "ook productie" zinloos.
	if ids, names, err := s.shouldBeProd(ctx); err == nil && len(ids) > 0 {
		href := "/clusters"
		if len(ids) == 1 {
			href = "/clusters/detail?id=" + ids[0].String()
		}
		add("cluster-should-be-prod", amber, "Belangrijk cluster staat niet op Prod (NPM, Authentik of ClusterForge zelf)",
			names+": zet de omgeving op Prod bij het cluster (Bewerken → Omgeving)", href, len(ids))
	}

	t.mark("prod")
	// Vervangen installaties (fase 48): na de termijn zonder problemen
	// voorstellen om de oude op te ruimen.
	if s.replace != nil {
		if ns, err := s.replace.Notices(ctx); err == nil {
			for _, n := range ns {
				add(n.ID, amber, n.Title, n.Detail, n.Href, n.Count)
			}
		} else {
			s.log.Warn("Vervangen-aandacht", "err", err)
		}
	}

	t.mark("vervangen")
	// Schijfbewaking (fase 41): nodes boven de drempels.
	if s.disk != nil {
		if full, err := s.disk.Full(ctx); err == nil {
			var crit, warn []string
			var critHref, warnHref string
			for _, n := range full {
				label := fmt.Sprintf("%s (%s %.0f %%)", n.Hostname, n.Mount, math.Floor(n.Ratio*100))
				href := "/nodes/detail?id=" + n.NodeID.String() + "#schijf"
				if n.Level == diskwatch.LevelCrit {
					crit, critHref = append(crit, label), href
				} else {
					warn, warnHref = append(warn, label), href
				}
			}
			if len(crit) > 1 {
				critHref = "/nodes"
			}
			if len(warn) > 1 {
				warnHref = "/nodes"
			}
			add("disk-crit", red, plural(len(crit), "schijf is", "schijven zijn")+" (bijna) vol", names(crit), critHref, len(crit))
			add("disk-warn", amber, plural(len(warn), "schijf raakt", "schijven raken")+" vol", names(warn), warnHref, len(warn))
		} else {
			s.log.Warn("schijfbewaking", "err", err)
		}
	}

	t.mark("schijven")
	// Testlijst 3, N27: voorstellen voor resources met één klik.
	if s.resources != nil {
		var crit, warn []string
		for _, pr := range s.resources.Peek() {
			switch {
			case pr.Kind == resources.KindDisk:
				// Volle schijven staan al hierboven (disk-crit/disk-warn).
			case pr.Level == "crit":
				crit = append(crit, pr.Title)
			case pr.Level == "warn":
				warn = append(warn, pr.Title)
			}
		}
		add("resources-crit", red, plural(len(crit), "probleem met resources", "problemen met resources")+" (voorstel klaar)", names(crit), "/onderhoud/resources", len(crit))
		add("resources-warn", amber, plural(len(warn), "voorstel voor resources", "voorstellen voor resources")+" (swap, geheugen, load, containers)", names(warn), "/onderhoud/resources", len(warn))
	}

	if s.mailrelay != nil {
		var crit, warn, nt []string
		critHref, warnHref, ntHref := "/clusters", "/clusters", "/clusters"
		for _, n := range s.mailrelay.Notices() {
			if n.Kind == "ntfy" {
				if s.plugins == nil || s.plugins.Enabled("ntfy") {
					nt = append(nt, n.Text)
					ntHref = n.Href
				}
				continue
			}
			if n.Level == "crit" {
				crit = append(crit, n.Text)
				critHref = n.Href
			} else {
				warn = append(warn, n.Text)
				warnHref = n.Href
			}
		}
		add("mailrelay-crit", red, plural(len(crit), "probleem met de Postfix-relay", "problemen met de Postfix-relay"), names(crit), critHref, len(crit))
		add("mailrelay-queue", amber, plural(len(warn), "melding over de Postfix-wachtrij", "meldingen over de Postfix-wachtrij"), names(warn), warnHref, len(warn))
		add("mailrelay-ntfy", amber, plural(len(nt), "melding over ntfy", "meldingen over ntfy")+" (draait niet of gebruikers verschillen per node)", names(nt), ntHref, len(nt))
	}

	t.mark("volgorde")
	items = append(items, par.wait(t)...)

	// Backlog 36: sinds wanneer elke regel er staat.
	if err := s.attentionSince(ctx, items); err != nil {
		s.log.WarnContext(ctx, "sinds van Wat moet ik doen bijhouden", "err", err)
	}
	t.done(s.log)
	return items, nil
}

// attentionFinish: hulp, sortering en tellers per menu-item.
func attentionFinish(items []gen.AttentionItem, red gen.AttentionItemTone) gen.Attention {
	for i := range items {
		if h := helpFor(items[i].Id); h != "" && items[i].Help == nil {
			items[i].Help = &h
		}
		decorate(&items[i])
	}

	// Rood eerst, dan op aantal.
	slices.SortStableFunc(items, func(a, b gen.AttentionItem) int {
		if a.Tone != b.Tone {
			if a.Tone == red {
				return -1
			}
			return 1
		}
		return b.Count - a.Count
	})
	// Menutellers alleen voor rood (beoordeling GUI v2, 20/12): met elke
	// oranje regel erbij stond het menu vol 99+ en zag je niets meer. Oranje
	// blijft in Wat moet ik doen staan.
	badges := map[string]gen.AttentionBadge{}
	for _, it := range items {
		if it.Tone != red {
			continue
		}
		href, _, _ := strings.Cut(it.Href, "#")
		href, _, _ = strings.Cut(href, "?")
		// Kwetsbaarheden is één menu-item met tabbladen.
		if strings.HasPrefix(href, "/kwetsbaarheden/") {
			href = "/kwetsbaarheden"
		}
		// Zabbix is één menu-item met tabbladen.
		if href == "/zabbix" || strings.HasPrefix(href, "/zabbix/") {
			href = "/zabbix/overzicht"
		}
		// Een clusterpagina telt bij Clusters.
		if strings.HasPrefix(href, "/clusters/") {
			href = "/clusters"
		}
		if strings.HasPrefix(href, "/nodes/") {
			href = "/nodes"
		}
		b := badges[href]
		b.Count += it.Count
		b.Tone = gen.AttentionBadgeToneRed
		badges[href] = b
	}
	if items == nil {
		items = []gen.AttentionItem{}
	}
	return gen.Attention{Items: items, Badges: badges}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// shouldBeProd geeft de clusters die niet op prod staan maar NPM, Authentik
// of ClusterForge zelf draaien.
func (s *Server) shouldBeProd(ctx context.Context) ([]uuid.UUID, string, error) {
	var extra []uuid.UUID
	if s.publish != nil {
		if st, err := s.publish.Settings(ctx); err == nil {
			for _, id := range []*uuid.UUID{st.NPMClusterID, st.AuthentikClusterID} {
				if id != nil {
					extra = append(extra, *id)
				}
			}
		}
	}
	self := ""
	if s.selfHost != nil {
		self = s.selfHost.Cluster
	}
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM clusters
		WHERE environment::text <> 'prod'
		AND (coalesce(template_name, '') IN ('nginx-proxy-manager', 'authentik', 'clusterforge') OR id = ANY($1) OR (slug = $2 AND $2 <> ''))
		ORDER BY name`, extra, self)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var ids []uuid.UUID
	var ns []string
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, "", err
		}
		ids = append(ids, id)
		ns = append(ns, name)
	}
	return ids, names(ns), rows.Err()
}
