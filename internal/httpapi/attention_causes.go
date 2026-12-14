package httpapi

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Aandacht per oorzaak (fase 47). Dezelfde dienst die op 25 nodes faalt, is
// één regel met 25 nodes en één oplossing, niet 25 clusters "verminderd".
// Elke regel krijgt acties bij zich: de logs van de dienst, herstarten, en
// waar het hoort de pagina die het oplost.

// attentionCauses groepeert de diensten die op actieve nodes falen. covered
// zijn de clusters die alleen verminderd zijn door zo'n dienst: hun dienst
// werkt, en ze staan al bij de oorzaak.
func attentionCauses(clusters []store.ListClustersRow, nodes []gen.Node) (items []gen.AttentionItem, covered map[uuid.UUID]bool) {
	clusterStatus := map[uuid.UUID]string{}
	for _, c := range clusters {
		clusterStatus[c.Cluster.ID] = c.Cluster.Status
	}
	type group struct {
		p     status.ServiceProblem
		ids   []uuid.UUID
		hosts []string
		down  bool
	}
	groups := map[status.ServiceProblem]*group{}
	var order []status.ServiceProblem
	// Per cluster: is elke node die niet gezond is dat alleen door diensten?
	onlyServices := map[uuid.UUID]bool{}
	for _, n := range nodes {
		if n.Lifecycle != gen.NodeLifecycleActive || n.Status == gen.StatusHealthy || n.Status == gen.StatusUnknown {
			continue
		}
		cid, cerr := n.ClusterId.Get()
		svc, other := status.ParseReason(n.StatusReason)
		if cerr == nil {
			ok, seen := onlyServices[cid]
			onlyServices[cid] = (ok || !seen) && len(other) == 0 && len(svc) > 0 && n.Status == gen.StatusDegraded
		}
		for _, p := range svc {
			g := groups[p]
			if g == nil {
				g = &group{p: p}
				groups[p] = g
				order = append(order, p)
			}
			g.ids = append(g.ids, n.Id)
			g.hosts = append(g.hosts, n.Hostname)
			if cerr == nil {
				if st := clusterStatus[cid]; st == string(gen.StatusDown) || st == string(gen.StatusSplitBrain) {
					g.down = true
				}
			}
		}
	}
	covered = map[uuid.UUID]bool{}
	for cid, ok := range onlyServices {
		if ok && clusterStatus[cid] == string(gen.StatusDegraded) {
			covered[cid] = true
		}
	}
	slices.SortFunc(order, func(a, b status.ServiceProblem) int {
		if d := len(groups[b].ids) - len(groups[a].ids); d != 0 {
			return d
		}
		return strings.Compare(a.Unit, b.Unit)
	})
	for _, p := range order {
		g := groups[p]
		tone := gen.AttentionItemToneAmber
		if p.State != status.ServiceStopped || g.down {
			tone = gen.AttentionItemToneRed
		}
		where := "op " + g.hosts[0]
		href := "/nodes/detail?id=" + g.ids[0].String()
		if len(g.ids) > 1 {
			where = "op " + plural(len(g.ids), "node", "nodes")
			href = "/nodes?zoek=" + url.QueryEscape(p.Unit)
		}
		impact := gen.AttentionItemImpactServiceOk
		if g.down {
			impact = gen.AttentionItemImpactServiceDown
		}
		help := causeHelp(p, len(g.ids), g.down)
		it := gen.AttentionItem{
			Id: "cause-" + string(p.State) + "-" + p.Unit, Tone: tone, Title: p.Text() + " " + where,
			Detail: names(slices.Clone(g.hosts)), Href: href, Count: len(g.ids), Impact: &impact, Help: &help,
		}
		ids := slices.Clone(g.ids)
		actions := []gen.AttentionAction{
			{Kind: gen.AttentionActionKindLink, Label: "Logs van " + p.Unit,
				Href: ptr("/logs?node=" + g.ids[0].String() + "&kind=journal&name=" + url.QueryEscape(p.Unit))},
			{Kind: gen.AttentionActionKindRestartService, Label: restartLabel(len(ids)), Unit: ptr(p.Unit), NodeIds: &ids},
		}
		switch {
		case p.Unit == "ufw":
			actions = append(actions, gen.AttentionAction{Kind: gen.AttentionActionKindLink, Label: "Firewall", Href: ptr("/firewall?tab=nodes")})
		case p.Unit == "crowdsec" || strings.HasPrefix(p.Unit, "crowdsec-"):
			actions = append(actions, gen.AttentionAction{Kind: gen.AttentionActionKindLink, Label: "CrowdSec", Href: ptr("/crowdsec")})
		case p.Unit == "docker" || p.Unit == "containerd":
			actions = append(actions, gen.AttentionAction{Kind: gen.AttentionActionKindLink, Label: "Docker", Href: ptr("/docker")})
		}
		it.Actions = &actions
		items = append(items, it)
	}
	return items, covered
}

func restartLabel(n int) string {
	if n == 1 {
		return "Herstarten"
	}
	return "Herstarten op alle " + plural(n, "node", "nodes")[2:]
}

func causeHelp(p status.ServiceProblem, n int, down bool) string {
	var b strings.Builder
	switch p.State {
	case status.ServiceCrashing:
		b.WriteString("De dienst " + p.Unit + " stopt telkens en systemd start hem opnieuw. ")
	case status.ServiceFailed:
		b.WriteString("De dienst " + p.Unit + " is gestopt met een fout. ")
	default:
		b.WriteString("De dienst " + p.Unit + " staat aan bij het opstarten, maar draait nu niet. ")
	}
	if down {
		b.WriteString("Een cluster ligt daardoor plat. ")
	} else {
		b.WriteString("De clusters werken nog: dit is een waarschuwing, geen storing. ")
	}
	b.WriteString("Kijk eerst in de logs waarom; herstarten lost een eenmalige fout op. ")
	if p.State == status.ServiceStopped {
		b.WriteString("Zette je de dienst bewust uit, schakel hem dan ook uit bij het opstarten (systemctl disable), dan verdwijnt de melding.")
	}
	if n > 1 {
		b.WriteString(" Herstarten gebeurt één node tegelijk.")
	}
	return strings.TrimSpace(b.String())
}

// decorate zet de impact en de vaste acties bij de andere regels.
func decorate(it *gen.AttentionItem) {
	link := func(label, href string) gen.AttentionAction {
		return gen.AttentionAction{Kind: gen.AttentionActionKindLink, Label: label, Href: ptr(href)}
	}
	set := func(i gen.AttentionItemImpact) {
		if it.Impact == nil {
			it.Impact = &i
		}
	}
	var acts []gen.AttentionAction
	switch it.Id {
	case "clusters-down", "clusters-split":
		set(gen.AttentionItemImpactServiceDown)
		acts = append(acts, link("Wat brak er?", "/incidenten"), link("Logs", "/logs"))
	case "guests-onboot-stopped":
		set(gen.AttentionItemImpactServiceDown)
		acts = append(acts, link("Gasten", "/proxmox/gasten"))
	case "clusters-degraded":
		set(gen.AttentionItemImpactServiceOk)
	case "agents-offline":
		acts = append(acts, link("Nodes", "/nodes"))
	case "jobs-failed":
		acts = append(acts, link("Mislukte taken", "/taken?filter=mislukt"))
	case "agents-outdated", "agents-upgrade-failed":
		acts = append(acts, link("Agents bijwerken", "/instellingen#agents-bijwerken"))
	case "security-kev":
		acts = append(acts, link("Updates", "/updates"))
	case "docker-problems":
		acts = append(acts, link("Containers", "/docker/containers?filter=problem"), link("Logs", "/logs"))
	}
	if len(acts) > 0 && it.Actions == nil {
		it.Actions = &acts
	}
}

// loginBlockAttention (backlog 13): lopende blokkades van inloggen met
// wachtwoord, per gebruikersnaam of IP.
func (s *Server) loginBlockAttention(ctx context.Context) []gen.AttentionItem {
	if s.auth == nil {
		return nil
	}
	blocks := s.auth.LoginBlocks(ctx)
	if len(blocks) == 0 {
		return nil
	}
	var parts []string
	for _, b := range blocks {
		until := b.Until.Local().Format("15:04")
		if b.ByIP {
			parts = append(parts, "adres "+b.Key+" tot "+until)
		} else {
			parts = append(parts, b.Key+" tot "+until)
		}
	}
	help := "Na te veel mislukte inlogpogingen blokkeert ClusterForge inloggen met wachtwoord een tijd, per gebruikersnaam (15 minuten) of per adres (een uur). " +
		"Inloggen via Authentik blijft werken. Was jij het niet, kijk dan in het logboek vanaf welk adres en blokkeer het in de firewall of CrowdSec. " +
		"Was het een vergissing, hef de blokkade dan op bij Instellingen → Login-blokkades."
	return []gen.AttentionItem{{
		Id: "login-blocked", Tone: gen.AttentionItemToneAmber, Count: len(blocks), Href: "/instellingen#login-blokkades",
		Actions: &[]gen.AttentionAction{{Kind: gen.AttentionActionKindLink, Label: "Opheffen…", Href: ptr("/instellingen#login-blokkades")}, {Kind: gen.AttentionActionKindLink, Label: "Logboek", Href: ptr("/logboek")}},
		Title:   plural(len(blocks), "blokkade", "blokkades") + " van inloggen na mislukte pogingen",
		Detail:  names(parts), Help: &help,
	}}
}

// importTokenAttention (backlog 16): importsleutels die verlopen zijn of
// binnen twee weken verlopen; het pentestproject kan dan niets meer sturen.
func (s *Server) importTokenAttention(ctx context.Context) []gen.AttentionItem {
	if s.security == nil {
		return nil
	}
	list, err := s.security.ImportTokens(ctx)
	if err != nil {
		return nil
	}
	soon := time.Now().Add(14 * 24 * time.Hour)
	var parts []string
	for _, t := range list {
		switch {
		case t.Expired:
			parts = append(parts, t.Name+" (verlopen)")
		case t.ExpiresAt != nil && t.ExpiresAt.Before(soon):
			parts = append(parts, t.Name+" (tot "+t.ExpiresAt.Local().Format("2/1")+")")
		}
	}
	if len(parts) == 0 {
		return nil
	}
	help := "Een importsleutel (cfi_) met een vervaldatum werkt daarna niet meer. Kies Vernieuwen bij de sleutel: je krijgt een nieuw geheim en een nieuwe termijn; zet het geheim daarna in het systeem dat de rapporten stuurt."
	return []gen.AttentionItem{{
		Id: "import-tokens-expiring", Tone: gen.AttentionItemToneAmber, Count: len(parts), Href: "/kwetsbaarheden/scans",
		Title:  plural(len(parts), "importsleutel verloopt (bijna)", "importsleutels verlopen (bijna)"),
		Detail: names(parts), Help: &help,
	}}
}
