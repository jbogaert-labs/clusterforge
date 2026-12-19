package httpapi

import (
	"context"
	"fmt"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// limitedHours: in zoveel van de laatste 24 uur geremd geeft een regel.
const limitedHours = 6

// limitedTokenAttention (backlog 104): een oranje regel voor een API-token
// of importsleutel die in minstens 6 van de laatste 24 uur geremd werd.
// Telt de logboekregels uit backlog 74 (één per uur per token), dus ook
// over een herstart heen.
func (s *Server) limitedTokenAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT coalesce(payload->>'name', subject_id), coalesce(payload->>'kind', 'api'), count(*)::int
		FROM events WHERE action = 'api_token.rate_limited' AND ts > now() - interval '24 hours'
		GROUP BY subject_id, 1, 2 HAVING count(*) >= $1 ORDER BY 3 DESC, 1`, limitedHours)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var parts []string
	api := false
	for rows.Next() {
		var name, kind string
		var n int
		if rows.Scan(&name, &kind, &n) != nil {
			return nil
		}
		what := "token"
		if kind == "import" {
			what = "importsleutel"
		} else {
			api = true
		}
		parts = append(parts, fmt.Sprintf("%s %s: %d uur", what, name, n))
	}
	if err := rows.Err(); err != nil {
		return nil
	}
	if len(parts) == 0 {
		return nil
	}
	href := "/kwetsbaarheden/scans"
	if api {
		href = "/instellingen#dashboard-api"
	}
	return []gen.AttentionItem{{Id: "api-token-limited", Tone: gen.AttentionItemToneAmber, Count: len(parts), Href: href,
		Title:  plural(len(parts), "sleutel wordt", "sleutels worden") + " vaak geremd",
		Detail: strings.Join(parts, "; ") + " van de laatste 24 geremd",
		Help: ptr("Wat met deze sleutel vraagt, doet dat sneller dan de rem toelaat en krijgt dan 429 (te veel aanvragen): een dashboard " +
			"mist zo gegevens. Laat het minder vaak vragen, of geef de sleutel de ruime rem (300 meteen, 10 per seconde) via Wijzigen bij " +
			"API-tokens of 'ruime rem' bij de importsleutel.")}}
}
