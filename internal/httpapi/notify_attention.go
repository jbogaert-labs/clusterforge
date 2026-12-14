package httpapi

import (
	"context"
	"fmt"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// notifyFailAfter: zoveel afleveringen na elkaar mislukt geeft een regel.
const notifyFailAfter = 3

// notifyChannelAttention (backlog 101): een oranje regel als een
// meldingskanaal drie keer na elkaar niets kon afleveren. Dan komen de
// meldingen van ClusterForge daar niet aan, ook niet over storingen.
func (s *Server) notifyChannelAttention(ctx context.Context) []gen.AttentionItem {
	if s.notify == nil {
		return nil
	}
	st, err := s.notify.Settings(ctx)
	if err != nil {
		return nil
	}
	var parts []string
	for _, c := range st.Channels {
		l, ok := st.Status[c.ID]
		if !ok || l.OK || l.Fails < notifyFailAfter {
			continue
		}
		msg := l.Error
		if len(msg) > 80 {
			msg = msg[:80] + "…"
		}
		parts = append(parts, fmt.Sprintf("%s: %d keer na elkaar mislukt (%s)", c.Name, l.Fails, msg))
	}
	if len(parts) == 0 {
		return nil
	}
	return []gen.AttentionItem{{Id: "notify-channel-failing", Tone: gen.AttentionItemToneAmber, Count: len(parts), Href: "/instellingen#meldingen",
		Title:  plural(len(parts), "meldingskanaal krijgt", "meldingskanalen krijgen") + " niets meer aan",
		Detail: strings.Join(parts, "; "),
		Help: ptr("ClusterForge kon zijn meldingen de laatste keren niet afleveren. Kijk de fout na onder Instellingen → Meldingen: vaak is " +
			"een token verlopen, een webhook verwijderd of de ntfy-server onbereikbaar. Pas het kanaal aan, bewaar en klik Test; " +
			"na één gelukte aflevering verdwijnt de regel.")}}
}
