package httpapi

import (
	"context"

	"github.com/Jonasz1996/clusterforge/internal/databases"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// databaseAttention: een database die niet helemaal in orde is (backlog
// 41), met de zin van Databases: welke Galera-node niet Synced is, welke
// Patroni-replica achterloopt of niet streamt, of dat er geen primary is.
// Rood als de database geen schrijfacties meer aanneemt.
func (s *Server) databaseAttention(ctx context.Context) []gen.AttentionItem {
	if s.databases == nil {
		return nil
	}
	groups, err := s.databases.Overview(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "databases lezen voor Wat moet ik doen", "err", err)
		return nil
	}
	var red, amber []string
	for _, g := range groups {
		if g.Health != databases.HealthWarning && g.Health != databases.HealthDown || unreadable(g) {
			continue
		}
		name := databases.EngineName(g.Engine)
		if g.ClusterName != "" {
			name = g.ClusterName + " (" + name + ")"
		} else if len(g.Servers) > 0 {
			name = g.Servers[0].Hostname + " (" + name + ")"
		}
		line := name + ": " + g.Summary
		if g.Health == databases.HealthDown {
			red = append(red, line)
		} else {
			amber = append(amber, line)
		}
	}
	help := ptr("Open Databases voor de toestand per server. Een Galera-node die niet Synced is of een replica die achterloopt, haalt meestal vanzelf in; " +
		"blijft het staan, kijk dan naar de schijf, het netwerk en het log van de database op die node. Het draaiboek van het cluster beschrijft herstel en overschakelen.")
	var out []gen.AttentionItem
	if len(red) > 0 {
		out = append(out, gen.AttentionItem{Id: "databases-down", Tone: gen.AttentionItemToneRed, Count: len(red), Href: "/databases",
			Title: plural(len(red), "database neemt", "databases nemen") + " geen schrijfacties aan", Detail: names(red), Help: help})
	}
	if len(amber) > 0 {
		out = append(out, gen.AttentionItem{Id: "databases-degraded", Tone: gen.AttentionItemToneAmber, Count: len(amber), Href: "/databases",
			Title: plural(len(amber), "database is", "databases zijn") + " niet helemaal in orde", Detail: names(amber), Help: help})
	}
	return out
}

// unreadable: geen enkele server van de groep was te lezen (agent offline
// of te oud). Dat staat al bij de agents; hier zou het dubbel staan.
func unreadable(g databases.Group) bool {
	for _, srv := range g.Servers {
		if srv.ErrorKind == "" {
			return false
		}
	}
	return true
}
