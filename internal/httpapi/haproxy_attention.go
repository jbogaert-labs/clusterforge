package httpapi

import (
	"fmt"

	"github.com/Jonasz1996/clusterforge/internal/haproxymon"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// haproxyAttention (backlog 30): servers in een HAProxy-backend die DOWN
// zijn door een time-out of een geweigerde verbinding; rood als een hele
// backend plat ligt.
func (s *Server) haproxyAttention() []gen.AttentionItem {
	if s.haproxy == nil {
		return nil
	}
	probs := s.haproxy.Problems()
	if len(probs) == 0 {
		return nil
	}
	// Webcheck 14/12: "99 HAProxy-servers staan DOWN" was één weggevallen
	// server die in tientallen backends staat. Per node en server één regel.
	type group struct {
		first    haproxymon.Server
		backends []string
		down     []string
	}
	var order []string
	groups := map[string]*group{}
	for _, p := range probs {
		k := p.NodeID.String() + "\x00" + p.Server
		g, ok := groups[k]
		if !ok {
			g = &group{first: p}
			groups[k] = g
			order = append(order, k)
		}
		g.backends = append(g.backends, p.Backend)
		if p.BackendDown {
			g.down = append(g.down, p.Backend)
		}
	}
	var parts []string
	red := false
	href := "/nodes"
	nodes := map[string]bool{}
	for _, k := range order {
		g := groups[k]
		p := g.first
		nodes[p.NodeID.String()] = true
		check := ""
		if p.Check != "" {
			check = ", " + p.Check
		}
		where := p.Backend
		if len(g.backends) > 1 {
			where = fmt.Sprintf("%d backends", len(g.backends))
		}
		line := p.Server + " in " + where + " op " + p.Hostname + " (" + p.Status + check + ")"
		switch {
		case len(g.down) == 1 && len(g.backends) == 1:
			line = "backend " + p.Backend + " op " + p.Hostname + " helemaal plat: " + p.Server + " " + p.Status + check
			red = true
		case len(g.down) > 0:
			line += fmt.Sprintf("; %d backends helemaal plat", len(g.down))
			red = true
		}
		parts = append(parts, line)
	}
	if len(nodes) == 1 {
		href = "/nodes/detail?id=" + probs[0].NodeID.String()
	}
	tone := gen.AttentionItemToneAmber
	if red {
		tone = gen.AttentionItemToneRed
	}
	help := "HAProxy stuurt geen verkeer meer naar deze servers: de controle liep in een time-out (L7TOUT, L4TOUT) of de verbinding werd geweigerd (L4CON). " +
		"Kijk op die server of de dienst draait en antwoordt (bij Patroni: curl -s localhost:8008/health). Servers die met opzet DOWN staan omdat ze geen primary zijn, of in onderhoud (MAINT), staan hier niet."
	return []gen.AttentionItem{{
		Id: "haproxy-backend", Tone: tone, Count: len(parts), Href: href,
		Title:  plural(len(probs), "HAProxy-server staat", "HAProxy-servers staan") + " DOWN",
		Detail: names(parts), Help: &help,
	}}
}
