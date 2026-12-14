package httpapi

import (
	"context"
	"strconv"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// vipFlapAttention: VIP's die het voorbije uur minstens vier keer van
// eigenaar wisselden (backlog 42).
func (s *Server) vipFlapAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.q.FlappingVIPs(ctx, store.FlappingVIPsParams{Since: time.Now().Add(-status.FlapWindow), MinChanges: status.FlapChanges})
	if err != nil {
		s.log.WarnContext(ctx, "wisselende VIP's lezen", "err", err)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	var list []string
	href := "/clusters"
	for _, r := range rows {
		line := r.Address + " (" + strconv.Itoa(int(r.Changes)) + " keer"
		if r.ClusterName != "" {
			line += ", " + r.ClusterName
		}
		list = append(list, line+")")
		if len(rows) == 1 && r.ClusterID != "" {
			href = "/clusters/detail?id=" + r.ClusterID
		}
	}
	return []gen.AttentionItem{{Id: "vip-flapping", Tone: gen.AttentionItemToneAmber, Count: len(rows), Href: href,
		Title:  plural(len(rows), "VIP wisselt", "VIP's wisselen") + " vaak van eigenaar",
		Detail: names(list),
		Help: ptr("Het VIP sprong het voorbije uur minstens vier keer naar een andere node; bij elke wissel breken de open verbindingen. " +
			"Meestal komt VRRP (protocol 112) niet tussen de nodes door, faalt het controlescript van Keepalived telkens even, of hebben de nodes een ander VRID of wachtwoord. " +
			"De tijdlijn van het cluster toont elke wissel.")}}
}
