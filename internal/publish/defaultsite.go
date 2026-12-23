package publish

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Standaardsite van NPM (pentest 13/12): wie de kale VIP of een onbekende
// naam opvraagt, kreeg de "Congratulations"-pagina van NPM, zonder https,
// zonder clickjacking-header, CSP, nosniff of Referrer-Policy. Met "444"
// sluit nginx zo'n verbinding zonder antwoord, op 80 en op 443. Een eigen
// keuze van de beheerder (redirect of eigen html) blijft staan; alleen de
// standaardpagina's van NPM worden 444.

// DefaultSite is wat NPM toont voor een onbekende host.
const DefaultSite = "444"

// npmDefaults zijn de waarden die NPM zelf zet; die vervangt ClusterForge.
var npmDefaults = []string{"", "congratulations", "404"}

func (s *Service) ensureDefaultSite(ctx context.Context, st Settings) {
	node, err := s.npmNode(ctx, st)
	if err != nil {
		return
	}
	status, data, err := s.npmCall(ctx, st, node, http.MethodGet, "/settings/default-site", nil)
	if err != nil || status != http.StatusOK {
		return
	}
	var cur struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(data, &cur) != nil || !slices.Contains(npmDefaults, cur.Value) {
		return
	}
	status, data, err = s.npmCall(ctx, st, node, http.MethodPut, "/settings/default-site", map[string]any{"value": DefaultSite, "meta": map[string]any{}})
	if err != nil || status >= 300 {
		msg := npmMessage(status, data)
		if err != nil {
			msg = err.Error()
		}
		s.log.Warn("setting the NPM default site to 444", "node", node.Hostname, "err", msg)
		return
	}
	s.log.Info("NPM default site set to 444", "node", node.Hostname, "was", cur.Value)
	if s.ev != nil {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "publish", SubjectID: "npm",
			Action: "publish.default_site", Payload: map[string]any{"node": node.Hostname, "was": cur.Value, "now": DefaultSite}})
	}
}
