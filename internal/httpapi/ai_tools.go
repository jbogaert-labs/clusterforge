package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/logs"
	"github.com/Jonasz1996/clusterforge/internal/plugins"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// De leestools en de toestand voor de AI met het lokale model (plugin ai).
// De tools van de assistent komen mee (dezelfde weergaven, met de rechten
// van wie vraagt); daarbij een paar eigen. Elke tool leest alleen.

// aiTools zijn alle leestools van de AI.
func (s *Server) aiTools() []aiops.ReadTool {
	var out []aiops.ReadTool
	if s.assistant != nil {
		for _, t := range s.assistant.Tools {
			scope := aiops.ScopeRead
			if t.Name == "kube_logs" {
				scope = aiops.ScopeLogs
			}
			out = append(out, aiops.ReadTool{Name: t.Name, Description: t.Description, Properties: t.Properties, Required: t.Required,
				Scope: scope, Run: t.Run})
		}
	}
	return append(out, s.aiOwnTools()...)
}

// aiTone is de ernst van een regel van Wat moet ik doen in woorden.
func aiTone(t gen.AttentionItemTone) string {
	if t == gen.AttentionItemToneRed {
		return "rood"
	}
	return "oranje"
}

func (s *Server) aiOwnTools() []aiops.ReadTool {
	return []aiops.ReadTool{
		{
			Name: "aandacht",
			Description: "Wat moet ik doen: de regels die nu aandacht vragen (rood en oranje), met het id van de regel, de betrokken " +
				"clusters of nodes, de pagina waar je het oplost en sinds wanneer. Begin hiermee bij 'wat is er mis' of 'wat moet ik doen'.",
			Scope: aiops.ScopeRead,
			Run: func(ctx context.Context, c assistant.Caller, raw json.RawMessage) (any, error) {
				if err := assistant.Decode(raw, &struct{}{}); err != nil {
					return nil, err
				}
				items, err := s.attentionFor(ctx, c.Principal)
				if err != nil {
					return nil, err
				}
				out := make([]any, 0, len(items))
				for _, it := range items {
					out = append(out, compact(map[string]any{"id": it.Id, "ernst": aiTone(it.Tone), "titel": it.Title, "detail": it.Detail,
						"pagina": it.Href, "aantal": it.Count, "sinds": it.Since, "impact": it.Impact, "hulp": it.Help}))
				}
				return orNote(withList(map[string]any{}, "regels", out, false, false), "niets vraagt nu aandacht"), nil
			},
		},
		{
			Name: "agents",
			Description: "De agents per node: versie, protocol, online, en of ze verouderd zijn ten opzichte van de server " +
				"(bijwerken met de actie agents_bijwerken).",
			Properties: map[string]any{"alleen_problemen": boolean("true: alleen verouderde, mislukte of offline agents")},
			Required:   []string{"alleen_problemen"},
			Scope:      aiops.ScopeRead,
			Run: func(ctx context.Context, c assistant.Caller, raw json.RawMessage) (any, error) {
				var in struct {
					AlleenProblemen bool `json:"alleen_problemen"`
				}
				if err := assistant.Decode(raw, &in); err != nil {
					return nil, err
				}
				if s.upgrades == nil {
					return map[string]any{"opmerking": "agentupdates staan niet aan op deze server"}, nil
				}
				ov, err := s.upgrades.Overview(ctx)
				if err != nil {
					return nil, err
				}
				var gov gen.AgentUpgradeOverview
				b, _ := json.Marshal(ov)
				_ = json.Unmarshal(b, &gov)
				counts := map[string]int{}
				var rows []any
				for _, a := range gov.Agents {
					counts[string(a.State)]++
					if in.AlleenProblemen && a.Online && a.State != gen.AgentUpgradeAgentStateOutdated && a.State != gen.AgentUpgradeAgentStateFailed {
						continue
					}
					rows = append(rows, compact(map[string]any{"node": a.Hostname, "node_id": a.NodeId, "cluster": a.ClusterName, "versie": a.Version,
						"protocol": a.Protocol, "online": a.Online, "stand": a.State, "waarom": a.Why}))
				}
				return withList(map[string]any{"server": s.version, "tellers": counts}, "agents", rows, false, false), nil
			},
		},
		{
			Name: "logs",
			Description: "Logregels van één node: het journaal (heel of van één unit), een bestand onder /var/log of de log van een " +
				"Docker-container, met een zoekterm en een niveau. Geheimen zijn al gemaskeerd. Gebruik een korte periode.",
			Properties: map[string]any{
				"node":   strProp("Hostname of id van de node"),
				"soort":  enum("journal (standaard), file of docker", "journal", "file", "docker"),
				"bron":   strProp("De unit (leeg = heel het journaal), het pad onder /var/log of de naam van de container"),
				"sinds":  strProp("Hoe ver terug: 15m, 1h, 6h of 24h (standaard 1h)"),
				"zoek":   strProp("Alleen regels met deze tekst, of leeg"),
				"niveau": enum("Alleen dit niveau en erger, of leeg", "", "error", "warn"),
			},
			Required: []string{"node", "soort", "bron", "sinds", "zoek", "niveau"},
			Scope:    aiops.ScopeLogs,
			Run:      s.aiLogsTool,
		},
		{
			Name:        "plugins",
			Description: "De plugins van ClusterForge en of ze aan of uit staan. Een uitgezette plugin draait niet en zijn acties kunnen niet.",
			Scope:       aiops.ScopeRead,
			Run: func(ctx context.Context, c assistant.Caller, raw json.RawMessage) (any, error) {
				if err := assistant.Decode(raw, &struct{}{}); err != nil {
					return nil, err
				}
				if s.plugins == nil {
					return map[string]any{"opmerking": "geen plugins op deze server"}, nil
				}
				list, err := s.plugins.List(ctx)
				if err != nil {
					return nil, err
				}
				out := make([]any, 0, len(list))
				for _, p := range list {
					out = append(out, map[string]any{"plugin": p.Key, "naam": p.Name, "aan": p.Enabled})
				}
				return map[string]any{"plugins": out}, nil
			},
		},
		{
			Name: "versies",
			Description: "Versies: ClusterForge zelf, de agents (per versie), de templates en hun versie per cluster, en het model " +
				"van de AI.",
			Scope: aiops.ScopeRead,
			Run: func(ctx context.Context, c assistant.Caller, raw json.RawMessage) (any, error) {
				if err := assistant.Decode(raw, &struct{}{}); err != nil {
					return nil, err
				}
				return s.aiVersions(ctx, c)
			},
		},
		{
			Name: "firewall",
			Description: "De firewall (ufw) per node die ClusterForge beheert: de stand (uit, voorbeeld, beheerd), niet toegepaste " +
				"wijzigingen, een mislukte toepassing, waarschuwingen (zoals VRRP die niet binnen mag) en hoeveel verkeer er de laatste " +
				"tijd geweigerd werd.",
			Properties: map[string]any{"node": strProp(nodeDesc)},
			Required:   []string{"node"},
			Scope:      aiops.ScopeRead,
			Run: func(ctx context.Context, c assistant.Caller, raw json.RawMessage) (any, error) {
				var in struct {
					Node string `json:"node"`
				}
				if err := assistant.Decode(raw, &in); err != nil {
					return nil, err
				}
				if s.firewall == nil || (s.plugins != nil && s.plugins.Off(plugins.Owner("/firewall"))) {
					return map[string]any{"opmerking": "het firewallbeheer staat niet aan"}, nil
				}
				var only uuid.UUID
				if strings.TrimSpace(in.Node) != "" {
					id, err := s.findNode(ctx, c, in.Node)
					if err != nil {
						return nil, err
					}
					only = id
				}
				nodes, err := s.firewall.Nodes(ctx)
				if err != nil {
					return nil, err
				}
				var rows []any
				for _, n := range nodes {
					if only != uuid.Nil && n.NodeID != only {
						continue
					}
					row := map[string]any{"node": n.Hostname, "node_id": n.NodeID, "cluster": n.ClusterName, "stand": n.Mode,
						"niet_toegepast": n.Pending(), "fout": n.ApplyError, "status_fout": n.StatusError}
					if n.Plan != nil {
						row["waarschuwingen"] = n.Plan.Warnings
						row["vrrp_ontbreekt"] = n.Plan.VRRPMissing
					}
					if n.BlockedAt != nil {
						row["laatst_geweigerd"] = n.BlockedAt
						row["laatst_geweigerd_van"] = n.BlockedSource
					}
					rows = append(rows, compact(row))
				}
				return orNote(withList(map[string]any{}, "nodes", rows, false, false), "geen node met firewallbeheer"), nil
			},
		},
		{
			Name: "ai_voorstellen",
			Description: "De acties die de AI al voorstelde en die nog op een bevestiging wachten (stel niet hetzelfde nog eens voor), " +
				"en de laatst uitgevoerde of mislukte.",
			Scope: aiops.ScopeRead,
			Admin: true,
			Run: func(ctx context.Context, c assistant.Caller, raw json.RawMessage) (any, error) {
				if err := assistant.Decode(raw, &struct{}{}); err != nil {
					return nil, err
				}
				if s.ai == nil {
					return map[string]any{"opmerking": "de AI staat niet aan"}, nil
				}
				as, err := s.ai.Actions(ctx, aiops.ActionFilter{Limit: 30})
				if err != nil {
					return nil, err
				}
				var rows []any
				for _, a := range as {
					rows = append(rows, compact(map[string]any{"id": a.ID, "actie": a.Tool, "titel": a.Title, "stand": a.Status,
						"risico": a.Risk, "voorgesteld": a.CreatedAt, "uitkomst": a.ResultStatus}))
				}
				return orNote(withList(map[string]any{}, "voorstellen", rows, false, false), "de AI stelde nog niets voor"), nil
			},
		},
	}
}

// aiSince leest een periode als 15m, 1h of 24h (hoogstens 24 uur).
func aiSince(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, assistant.ToolError{Msg: "sinds is zoals 15m, 1h of 24h"}
	}
	if d > 24*time.Hour {
		d = 24 * time.Hour
	}
	return d, nil
}

func (s *Server) aiLogsTool(ctx context.Context, c assistant.Caller, raw json.RawMessage) (any, error) {
	var in struct {
		Node   string `json:"node"`
		Soort  string `json:"soort"`
		Bron   string `json:"bron"`
		Sinds  string `json:"sinds"`
		Zoek   string `json:"zoek"`
		Niveau string `json:"niveau"`
	}
	if err := assistant.Decode(raw, &in); err != nil {
		return nil, err
	}
	if s.logs == nil {
		return map[string]any{"opmerking": "logs lezen staat niet aan op deze server"}, nil
	}
	id, err := s.findNode(ctx, c, in.Node)
	if err != nil {
		return nil, err
	}
	kind := in.Soort
	if kind == "" {
		kind = "journal"
	}
	d, err := aiSince(in.Sinds)
	if err != nil {
		return nil, err
	}
	q := logs.Query{Sources: []logs.Source{{NodeID: id, Kind: kind, Name: strings.TrimSpace(in.Bron)}}}
	q.Filter = protocol.LogFilter{Since: time.Now().Add(-d), Pattern: in.Zoek, IgnoreCase: true, Limit: 200}
	switch in.Niveau {
	case "error":
		q.Filter.Levels = []string{"error"}
	case "warn":
		q.Filter.Levels = []string{"error", "warn"}
	}
	if err := logs.CheckQuery(q); err != nil {
		var fe *logs.FieldError
		if errors.As(err, &fe) {
			return nil, assistant.ToolError{Msg: fe.Msg}
		}
		return nil, err
	}
	res, err := s.logs.Query(ctx, q)
	if err != nil {
		var fe *logs.FieldError
		if errors.As(err, &fe) {
			return nil, assistant.ToolError{Msg: fe.Msg}
		}
		return nil, err
	}
	out := map[string]any{}
	for _, src := range res.Sources {
		if src.Error != "" {
			out["fout"] = src.Error
		}
	}
	lines := make([]any, 0, len(res.Entries))
	for _, e := range res.Entries {
		ts := ""
		if e.TS != nil {
			ts = e.TS.UTC().Format("2006-01-02T15:04:05Z")
		}
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", ts, e.Level, e.Proc, e.Msg)))
	}
	return orNote(withList(out, "regels", lines, true, res.Truncated), "geen regels in deze periode"), nil
}

// aiVersions zijn de versies van ClusterForge, de agents en de templates.
func (s *Server) aiVersions(ctx context.Context, c assistant.Caller) (any, error) {
	out := map[string]any{"clusterforge": s.version, "agentprotocol": protocol.Version}
	if s.upgrades != nil {
		if ov, err := s.upgrades.Overview(ctx); err == nil {
			var gov gen.AgentUpgradeOverview
			b, _ := json.Marshal(ov)
			_ = json.Unmarshal(b, &gov)
			per := map[string]int{}
			for _, a := range gov.Agents {
				per[a.Version]++
			}
			out["agents_per_versie"] = per
		}
	}
	var cl list[gen.ClusterListItem]
	if err := s.view(ctx, c, s.ListClusters, &cl); err != nil {
		return nil, err
	}
	var tpl []any
	for _, x := range cl.Items {
		name, _ := x.TemplateName.Get()
		ver, _ := x.TemplateVersion.Get()
		if name == "" {
			continue
		}
		tpl = append(tpl, map[string]any{"cluster": x.Name, "template": name, "versie": ver, "revisie": x.SpecRevision, "toegepast": x.AppliedRevision})
	}
	out["templates"] = tpl
	if s.ai != nil {
		if st, err := s.ai.Settings(ctx); err == nil {
			out["ai_model"] = st.Model
		}
	}
	return compact(out), nil
}

// --- de namen van een actie opzoeken ---

// aiResolver zoekt de namen die de AI noemt, met de rechten van de
// aanroeper.
type aiResolver struct{ s *Server }

func (r aiResolver) Cluster(ctx context.Context, c assistant.Caller, name string) (aiops.Target, error) {
	if strings.TrimSpace(name) == "" {
		return aiops.Target{}, aiops.ArgError{Msg: "geef een cluster"}
	}
	id, err := r.s.findCluster(ctx, c, name)
	if err != nil {
		return aiops.Target{}, err
	}
	var d gen.ClusterDetail
	if err := r.s.view(ctx, c, func(w http.ResponseWriter, rq *http.Request) { r.s.GetCluster(w, rq, id) }, &d); err != nil {
		return aiops.Target{}, err
	}
	return aiops.Target{ID: id, Name: d.Name, Slug: d.Slug, Prod: d.Environment == gen.Prod}, nil
}

func (r aiResolver) Node(ctx context.Context, c assistant.Caller, name string) (aiops.Target, error) {
	if strings.TrimSpace(name) == "" {
		return aiops.Target{}, aiops.ArgError{Msg: "geef een node"}
	}
	id, err := r.s.findNode(ctx, c, name)
	if err != nil {
		return aiops.Target{}, err
	}
	var n gen.Node
	if err := r.s.view(ctx, c, func(w http.ResponseWriter, rq *http.Request) { r.s.GetNode(w, rq, id) }, &n); err != nil {
		return aiops.Target{}, err
	}
	t := aiops.Target{ID: id, Name: n.Hostname}
	if cn, err := n.ClusterName.Get(); err == nil {
		t.ClusterName = cn
	}
	if px, err := n.Proxmox.Get(); err == nil && px.Found && px.Vmid > 0 {
		conn := px.ConnectionId
		t.ProxmoxID, t.VMID = &conn, px.Vmid
	}
	return t, nil
}

func (r aiResolver) Heal(ctx context.Context, c assistant.Caller, cluster string) (string, string, error) {
	id, err := r.s.findCluster(ctx, c, cluster)
	if err != nil {
		return "", "", err
	}
	var reps list[gen.HealReport]
	if err := r.s.view(ctx, c, r.s.ListHeal, &reps); err != nil {
		return "", "", err
	}
	for _, rep := range reps.Items {
		cid, err := rep.ClusterId.Get()
		if err != nil || cid != id {
			continue
		}
		plan, err := rep.Plan.Get()
		if err != nil {
			continue
		}
		if plan.Blocked != "" {
			return "", "", aiops.ArgError{Msg: "het herstelplan van " + cluster + " kan nu niet: " + plan.Blocked}
		}
		return rep.Key, plan.Hash, nil
	}
	return "", "", aiops.ArgError{Msg: "Zelfherstel heeft geen herstelplan voor de database van " + cluster}
}

// aiCallerOf geeft de aanroeper voor een gebruiker (de wachtrij werkt met
// zijn rol van nu).
func (s *Server) aiCallerOf(ctx context.Context, id *uuid.UUID) (assistant.Caller, error) {
	if id == nil {
		return assistant.SystemCaller(), nil
	}
	u, err := s.q.GetUserByID(ctx, *id)
	if err != nil {
		return assistant.Caller{}, err
	}
	if u.DisabledAt != nil {
		return assistant.Caller{}, errors.New("de gebruiker is uitgeschakeld")
	}
	return assistant.Caller{Principal: auth.Principal{User: u}}, nil
}

// --- korte context en de toestand ---

// aiBrief is de korte stand bij een vraag aan de assistent.
func (s *Server) aiBrief(ctx context.Context, c assistant.Caller) (string, error) {
	var b strings.Builder
	var cl list[gen.ClusterListItem]
	if err := s.view(ctx, c, s.ListClusters, &cl); err != nil {
		return "", err
	}
	per := map[string]int{}
	var bad []string
	for _, x := range cl.Items {
		per[string(x.Status)]++
		if x.Status != gen.StatusHealthy {
			bad = append(bad, fmt.Sprintf("%s (%s: %s)", x.Name, x.Status, clipStr(x.StatusReason, 80)))
		}
	}
	fmt.Fprintf(&b, "- %d clusters: %s\n", len(cl.Items), countsText(per))
	if len(bad) > 0 {
		fmt.Fprintf(&b, "- clusters niet gezond: %s\n", strings.Join(firstN(bad, 6), "; "))
	}
	var nl list[gen.Node]
	if err := s.view(ctx, c, s.ListNodes, &nl); err == nil {
		var badN []string
		for _, n := range nl.Items {
			if n.Status != gen.StatusHealthy && n.Lifecycle == gen.NodeLifecycleActive {
				badN = append(badN, fmt.Sprintf("%s (%s)", n.Hostname, n.Status))
			}
		}
		fmt.Fprintf(&b, "- %d nodes", len(nl.Items))
		if len(badN) > 0 {
			fmt.Fprintf(&b, ", niet gezond: %s", strings.Join(firstN(badN, 8), ", "))
		}
		b.WriteString("\n")
	}
	if items, err := s.attentionFor(ctx, c.Principal); err == nil && len(items) > 0 {
		var t []string
		for _, it := range items {
			t = append(t, fmt.Sprintf("[%s] %s", aiTone(it.Tone), clipStr(it.Title, 80)))
		}
		fmt.Fprintf(&b, "- Wat moet ik doen (%d): %s\n", len(items), strings.Join(firstN(t, 6), "; "))
	}
	if s.ai != nil {
		if n, err := s.ai.PendingCount(ctx); err == nil && n > 0 {
			fmt.Fprintf(&b, "- %d voorstellen van de AI wachten op een bevestiging (tool ai_voorstellen)\n", n)
		}
	}
	return b.String(), nil
}

func clipStr(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func firstN(xs []string, n int) []string {
	if len(xs) <= n {
		return xs
	}
	return append(slices.Clone(xs[:n]), fmt.Sprintf("en %d meer", len(xs)-n))
}

func countsText(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%d %s", m[k], k)
	}
	return strings.Join(parts, ", ")
}

func fmtTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04Z") }

// aiSnapshot leest de hele toestand van ClusterForge voor de scan, in
// delen in volgorde van belang. Wat niet past, valt bij Render weg.
func (s *Server) aiSnapshot(ctx context.Context) (aiops.Snapshot, error) {
	return s.aiSnapshotAs(ctx, assistant.SystemCaller())
}

// aiSnapshotAs leest de toestand met de rechten van c: de scan als
// ClusterForge zelf, de AI-API als alleen-lezen gebruiker.
func (s *Server) aiSnapshotAs(ctx context.Context, c assistant.Caller) (aiops.Snapshot, error) {
	snap := aiops.Snapshot{Taken: time.Now()}
	add := func(title string, lines []string) {
		snap.Sections = append(snap.Sections, aiops.Section{Title: title, Lines: lines})
	}

	// 1. Wat moet ik doen.
	if items, err := s.attentionFor(ctx, c.Principal); err == nil {
		var lines []string
		for _, it := range items {
			l := fmt.Sprintf("[%s] %s: %s (pagina %s, regel-id %s", aiTone(it.Tone), it.Title, clipStr(it.Detail, 200), it.Href, it.Id)
			if it.Since != nil {
				l += ", sinds " + fmtTime(*it.Since)
			}
			if it.Impact != nil && *it.Impact == gen.AttentionItemImpactServiceDown {
				l += ", dienst ligt plat"
			}
			lines = append(lines, l+")")
		}
		add("Wat moet ik doen", lines)
	}
	// 2. Clusters.
	var cl list[gen.ClusterListItem]
	if err := s.view(ctx, c, s.ListClusters, &cl); err != nil {
		return snap, err
	}
	var lines []string
	for _, x := range cl.Items {
		l := fmt.Sprintf("%s (id %s, %s, %s): %s", x.Name, x.Id, x.Type, x.Environment, x.Status)
		if x.StatusReason != "" {
			l += " — " + clipStr(x.StatusReason, 160)
		}
		l += fmt.Sprintf("; %d nodes; drift %s", x.NodeCount, x.Drift.Status)
		if x.AppliedRevision < x.SpecRevision {
			l += fmt.Sprintf("; revisie %d niet toegepast (op %d)", x.SpecRevision, x.AppliedRevision)
		}
		if len(x.ImpactedBy) > 0 {
			l += "; geraakt door " + strings.Join(x.ImpactedBy, ", ")
		}
		if name, err := x.TemplateName.Get(); err == nil && name != "" {
			ver, _ := x.TemplateVersion.Get()
			l += "; template " + name + " " + ver
		}
		lines = append(lines, l)
	}
	add("Clusters", lines)
	// 3. Nodes met een probleem, en alle nodes kort (voor de ids).
	var nl list[gen.Node]
	if err := s.view(ctx, c, s.ListNodes, &nl); err != nil {
		return snap, err
	}
	var badN, allN []string
	var problemNodes []uuid.UUID
	for _, n := range nl.Items {
		cn, _ := n.ClusterName.Get()
		ip, _ := n.PrimaryIp.Get()
		agent := "geen agent"
		if a, err := n.Agent.Get(); err == nil {
			agent = "agent " + a.Version + " " + string(a.Connection)
			if seen, err := a.LastSeenAt.Get(); err == nil && time.Since(seen) > 5*time.Minute {
				agent += ", laatst gezien " + fmtTime(seen)
			}
		}
		short := fmt.Sprintf("%s (id %s, %s, %s)", n.Hostname, n.Id, orDashStr(cn), orDashStr(ip))
		allN = append(allN, short+": "+string(n.Status))
		if n.Status == gen.StatusHealthy && n.Lifecycle == gen.NodeLifecycleActive {
			continue
		}
		l := fmt.Sprintf("%s rol %s, %s: %s", short, n.Role, n.Lifecycle, n.Status)
		if n.StatusReason != "" {
			l += " — " + clipStr(n.StatusReason, 160)
		}
		l += "; " + agent
		if d, err := n.DriftStatus.Get(); err == nil && d != "in_sync" {
			l += "; drift " + string(d)
		}
		badN = append(badN, l)
		if n.Lifecycle == gen.NodeLifecycleActive && len(problemNodes) < 3 {
			problemNodes = append(problemNodes, n.Id)
		}
	}
	add("Nodes met een probleem", badN)
	// 4. Open incidenten.
	var inc gen.IncidentList
	open, all, lim := gen.ListIncidentsParamsStatus("open"), true, 30
	if err := s.view(ctx, c, func(w http.ResponseWriter, r *http.Request) {
		from := time.Now().AddDate(0, -3, 0)
		s.ListIncidents(w, r, gen.ListIncidentsParams{Status: &open, IncludeTests: &all, Limit: &lim, From: &from})
	}, &inc); err == nil {
		var il []string
		for _, i := range inc.Items {
			il = append(il, fmt.Sprintf("#%d %s (%s, sinds %s, id %s)", i.Number, i.Title, i.Severity, fmtTime(i.StartedAt), i.Id))
		}
		add("Open incidenten", il)
	}
	// 5. Mislukte taken van het laatste etmaal.
	add("Mislukte taken (24 uur)", s.aiFailedJobs(ctx))
	// 6. Databases (Zelfherstel).
	var reps list[gen.HealReport]
	if err := s.view(ctx, c, s.ListHeal, &reps); err == nil {
		var dl []string
		for _, r := range reps.Items {
			if len(r.Problems) == 0 {
				continue
			}
			where := r.ClusterName
			if where == "" {
				where = r.Hostname
			}
			var probs []string
			for _, p := range r.Problems {
				probs = append(probs, clipStr(fmt.Sprintf("%s (%s): %s %s", p.Code, p.Level, p.Title, p.Why), 160))
			}
			l := fmt.Sprintf("%s %s %s: %s", where, r.Engine, r.Health, strings.Join(firstN(probs, 3), "; "))
			if plan, err := r.Plan.Get(); err == nil {
				l += "; herstelplan " + plan.Action
				if plan.Blocked != "" {
					l += " (kan nu niet: " + clipStr(plan.Blocked, 100) + ")"
				}
			}
			dl = append(dl, l)
		}
		add("Databases met een probleem (Zelfherstel)", dl)
	}
	// 7. Agents.
	if s.upgrades != nil {
		if ov, err := s.upgrades.Overview(ctx); err == nil {
			var gov gen.AgentUpgradeOverview
			b, _ := json.Marshal(ov)
			_ = json.Unmarshal(b, &gov)
			per := map[string]int{}
			var outdated, offline []string
			for _, a := range gov.Agents {
				per[a.Version]++
				if a.State == gen.AgentUpgradeAgentStateOutdated || a.State == gen.AgentUpgradeAgentStateFailed {
					outdated = append(outdated, a.Hostname)
				}
				if !a.Online {
					offline = append(offline, a.Hostname)
				}
			}
			al := []string{"server " + s.version + "; agents per versie: " + countsText(per)}
			if len(outdated) > 0 {
				al = append(al, "verouderd of mislukt: "+strings.Join(firstN(outdated, 15), ", "))
			}
			if len(offline) > 0 {
				al = append(al, "offline: "+strings.Join(firstN(offline, 15), ", "))
			}
			add("Agents", al)
		}
	}
	// 8. Fouten in de logs van de nodes met een probleem.
	snap.Sections = append(snap.Sections, aiops.Section{Title: "Fouten in de logs (laatste uur, nodes met een probleem)",
		Lines: s.aiProblemLogs(ctx, problemNodes), Logs: true})
	// 9. Firewall.
	if s.firewall != nil && (s.plugins == nil || !s.plugins.Off(plugins.Owner("/firewall"))) {
		if nodes, err := s.firewall.Nodes(ctx); err == nil {
			var fl []string
			for _, n := range nodes {
				var issues []string
				if n.ApplyError != "" {
					issues = append(issues, "toepassen mislukt: "+clipStr(n.ApplyError, 120))
				}
				if n.Mode == "managed" && n.Pending() {
					issues = append(issues, "wijzigingen niet toegepast")
				}
				if n.Plan != nil && len(n.Plan.VRRPMissing) > 0 {
					issues = append(issues, "VRRP van "+strings.Join(n.Plan.VRRPMissing, ", ")+" niet toegelaten")
				}
				if len(issues) > 0 {
					fl = append(fl, fmt.Sprintf("%s (id %s, %s): %s", n.Hostname, n.NodeID, n.Mode, strings.Join(issues, "; ")))
				}
			}
			add("Firewall", fl)
		}
	}
	// 10. Recente wijzigingen.
	add("Wijzigingen in het logboek (24 uur)", s.aiRecentChanges(ctx, c))
	// 11. Versies en plugins.
	var vl []string
	vl = append(vl, "ClusterForge "+s.version+", agentprotocol "+fmt.Sprint(protocol.Version))
	if s.plugins != nil {
		if list, err := s.plugins.List(ctx); err == nil {
			var on, off []string
			for _, p := range list {
				if p.Enabled {
					on = append(on, p.Key)
				} else {
					off = append(off, p.Key)
				}
			}
			vl = append(vl, "plugins aan: "+strings.Join(on, ", "), "plugins uit: "+strings.Join(off, ", "))
		}
	}
	add("Versies en plugins", vl)
	// 12. Alle nodes (voor de ids).
	add("Alle nodes", allN)
	return snap, nil
}

func orDashStr(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// aiFailedJobs zijn de mislukte taken van het laatste etmaal.
func (s *Server) aiFailedJobs(ctx context.Context) []string {
	rows, err := s.pool.Query(ctx, `SELECT j.id, j.kind, j.title, j.error, j.created_at, coalesce(c.name, ''), coalesce(n.hostname, '')
		FROM jobs j LEFT JOIN clusters c ON c.id = j.cluster_id LEFT JOIN nodes n ON n.id = j.node_id
		WHERE j.status = 'failed' AND j.created_at > now() - interval '24 hours' ORDER BY j.created_at DESC LIMIT 25`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id uuid.UUID
		var kind, title, msg, cluster, node string
		var at time.Time
		if rows.Scan(&id, &kind, &title, &msg, &at, &cluster, &node) != nil {
			return out
		}
		where := strings.TrimSpace(cluster + " " + node)
		out = append(out, fmt.Sprintf("%s %s %q op %s: %s (taak-id %s)", fmtTime(at), kind, clipStr(title, 80), orDashStr(where), clipStr(msg, 200), id))
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return out
}

// aiRecentChanges zijn de wijzigingen van het laatste etmaal uit het
// logboek (zonder de AI zelf).
func (s *Server) aiRecentChanges(ctx context.Context, c assistant.Caller) []string {
	hide, err := s.hiddenEvents(ctx, c.Principal)
	if err != nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT ts, action, subject_type, coalesce(payload->>'title', payload->>'name', payload->>'hostname', '')
		FROM events WHERE ts > now() - interval '24 hours' AND action NOT LIKE 'ai.%' ORDER BY id DESC LIMIT 200`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var at time.Time
		var action, subject, what string
		if rows.Scan(&at, &action, &subject, &what) != nil {
			return out
		}
		if events.ClassOf(action, nil) != events.ClassChange || hide != nil && hide(action) {
			continue
		}
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %s %s", fmtTime(at), action, clipStr(what, 80))))
		if len(out) >= 40 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	return out
}

// aiProblemLogs leest de fouten van het laatste uur op een paar nodes.
func (s *Server) aiProblemLogs(ctx context.Context, nodes []uuid.UUID) []string {
	if s.logs == nil || len(nodes) == 0 {
		return nil
	}
	lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var srcs []logs.Source
	for _, id := range nodes {
		srcs = append(srcs, logs.Source{NodeID: id, Kind: "journal"})
	}
	res, err := s.logs.Query(lctx, logs.Query{Sources: srcs, Filter: protocol.LogFilter{Since: time.Now().Add(-time.Hour), Levels: []string{"error"}, Limit: 60}})
	if err != nil {
		return []string{"logs lezen mislukte: " + clipStr(err.Error(), 120)}
	}
	var out []string
	for _, src := range res.Sources {
		if src.Error != "" {
			out = append(out, src.Hostname+": "+clipStr(src.Error, 120))
		}
	}
	for _, e := range res.Entries {
		host := ""
		if e.Source >= 0 && e.Source < len(res.Sources) {
			host = res.Sources[e.Source].Hostname
		}
		ts := ""
		if e.TS != nil {
			ts = e.TS.UTC().Format("15:04:05Z")
		}
		out = append(out, clipStr(fmt.Sprintf("%s %s %s: %s", host, ts, e.Proc, e.Msg), 240))
	}
	return out
}

// aiRouteOff zegt of een route van een actie bij een plugin hoort die uit
// staat.
func (s *Server) aiRouteOff(route string) bool {
	return s.plugins != nil && s.plugins.Off(plugins.Owner(route))
}
