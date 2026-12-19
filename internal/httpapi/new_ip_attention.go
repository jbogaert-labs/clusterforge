package httpapi

import (
	"context"
	"fmt"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// manyIPs: zoveel nieuwe adressen in 24 uur voor één sleutel geeft een
// rode regel (backlog 127).
const manyIPs = 3

// manyIPsAttention: een API-token of importsleutel die de voorbije 24 uur
// vanaf minstens drie nieuwe adressen kwam, is misschien uitgelekt. Het
// eerste gebruik telt niet mee.
func (s *Server) manyIPsAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT coalesce(payload->>'name', subject_id), action = 'security.import_token_new_ip', count(*)::int,
			string_agg(payload->>'ip', ', ' ORDER BY ts DESC)
		FROM events WHERE action IN ('api_token.new_ip', 'security.import_token_new_ip') AND ts > now() - interval '24 hours'
			AND coalesce(payload->>'first', 'false') <> 'true'
		GROUP BY subject_id, 1, 2 HAVING count(*) >= $1 ORDER BY 3 DESC, 1`, manyIPs)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var parts []string
	api := false
	for rows.Next() {
		var name, ips string
		var imp bool
		var n int
		if rows.Scan(&name, &imp, &n, &ips) != nil {
			return nil
		}
		what := "token"
		if imp {
			what = "importsleutel"
		} else {
			api = true
		}
		parts = append(parts, fmt.Sprintf("%s %s: %d nieuwe adressen (%s)", what, name, n, ips))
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
	return []gen.AttentionItem{{Id: "token-many-ips", Tone: gen.AttentionItemToneRed, Count: len(parts), Href: href,
		Title:  plural(len(parts), "sleutel komt", "sleutels komen") + " vanaf veel nieuwe adressen",
		Detail: strings.Join(parts, "; ") + " in de laatste 24 uur",
		Help: ptr("Een sleutel die op korte tijd vanaf meerdere onbekende adressen gebruikt wordt, is misschien uitgelekt (bv. in een " +
			"script of een chat). Herken je de adressen niet, vernieuw dan het geheim (Vernieuwen bij de sleutel) of trek de sleutel in. " +
			"Zijn ze wel van jou (bv. een dashboard achter wisselende adressen), dan verdwijnt de regel vanzelf na 24 uur; wis dan ook de " +
			"gekende adressen niet, zodat ze bekend blijven.")}}
}
