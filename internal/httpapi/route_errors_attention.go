package httpapi

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// routeErrMin en routeErrShare: vanaf zoveel 5xx in het laatste uur, en dat
// deel van de antwoorden, is een route in de fout.
const (
	routeErrMin   = 10
	routeErrShare = 0.2
)

// routeErrorsAttention (backlog 100): een oranje regel als een API-route
// het laatste uur vaak een serverfout (5xx) gaf: minstens 10 keer en een
// vijfde van zijn antwoorden. Alleen deze server; na een herstart begint
// het opnieuw.
func (s *Server) routeErrorsAttention(_ context.Context) []gen.AttentionItem {
	if s.routes == nil {
		return nil
	}
	bad := s.routes.failing(time.Now(), routeErrMin, routeErrShare)
	if len(bad) == 0 {
		return nil
	}
	parts := make([]string, 0, len(bad))
	for i, b := range bad {
		if i == 5 {
			parts = append(parts, fmt.Sprintf("en nog %d", len(bad)-5))
			break
		}
		parts = append(parts, fmt.Sprintf("%s: %d van %d", b.Route, b.Errors, b.Total))
	}
	return []gen.AttentionItem{{Id: "api-route-errors", Tone: gen.AttentionItemToneAmber, Count: len(bad), Href: "/instellingen#clusterforge-zelf",
		Title:  plural(len(bad), "API-route geeft", "API-routes geven") + " het laatste uur vaak een serverfout",
		Detail: strings.Join(parts, "; "),
		Help: ptr("Een serverfout (5xx) is een fout in ClusterForge of in iets waar het van afhangt, niet in de aanvraag. Kijk in de log van " +
			"de server naar 'interne fout' met dat pad; vaak is het de database of een dienst die niet antwoordt. Onder Instellingen → " +
			"ClusterForge zelf staan de routes met fouten van het laatste uur. De regel verdwijnt vanzelf als de fouten een uur wegblijven.")}}
}
