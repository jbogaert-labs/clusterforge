package httpapi

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// metricsRead is wanneer /metrics het laatst gelezen werd en met welk
// token (backlog 122). Alleen in het geheugen van deze server.
type metricsRead struct {
	At    time.Time
	Token string
}

// metricsReads houdt de laatste lezing bij; de nulwaarde is bruikbaar.
type metricsReads struct{ last atomic.Pointer[metricsRead] }

func (m *metricsReads) note(token string, at time.Time) {
	m.last.Store(&metricsRead{At: at, Token: token})
}

// get geeft de laatste lezing, of nil als /metrics nog niet gelezen werd.
func (m *metricsReads) get() *metricsRead { return m.last.Load() }

// metricsStaleAfter: zo lang zonder lezing na een eerdere lezing geeft een
// regel in Wat moet ik doen (backlog 123).
const metricsStaleAfter = 30 * time.Minute

// metricsStaleAttention: /metrics werd sinds de start van deze server wel
// gelezen, maar al een half uur niet meer. Een scraper die nooit las, geeft
// niets: dan is er geen Prometheus.
func (s *Server) metricsStaleAttention(_ context.Context) []gen.AttentionItem {
	m := s.metricsRead.get()
	if m == nil || time.Since(m.At) < metricsStaleAfter {
		return nil
	}
	return []gen.AttentionItem{{Id: "metrics-stale", Tone: gen.AttentionItemToneAmber, Count: 1, Href: "/instellingen#clusterforge-zelf",
		Title:  "Prometheus leest /metrics niet meer",
		Detail: "Laatst gelezen " + m.At.Local().Format("2/1 15:04") + " met token " + m.Token,
		Help: ptr("Een scraper (Prometheus, VictoriaMetrics) las /metrics eerder wel, maar al een half uur niet meer. Kijk of de scraper " +
			"draait, of zijn token nog geldig is (Instellingen → API-tokens) en of hij de server nog bereikt. Bij een andere server achter " +
			"dezelfde naam telt elke server zijn eigen lezingen. De regel verdwijnt bij de volgende lezing en na een herstart van ClusterForge.")}}
}
