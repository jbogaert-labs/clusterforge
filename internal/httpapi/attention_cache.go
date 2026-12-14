package httpapi

import (
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Backlog 9: "Wat moet ik doen" vraagt bij elke pagina tientallen query's.
// De lijst gaat daarom 15 seconden in een cache; elke wijzigende vraag aan
// de API maakt die leeg, zodat je na een knop meteen het nieuwe beeld ziet.
// Backlog 21: ook wat achter de schermen verandert (een taak die klaar is,
// een agent die wegvalt) schrijft een event; een nieuw event maakt de cache
// ongeldig. Dat kost één query op de primaire sleutel van events.

// attnSlow: boven deze tijd komt een regel met de traagste delen in het log.
const attnSlow = 500 * time.Millisecond

type attnCache struct {
	mu    sync.Mutex
	at    time.Time
	items []gen.AttentionItem
	gen   uint64
	// event is het laatste event toen de lijst gemaakt werd.
	event int64
}

// get geeft de lijst uit de cache als die jonger is dan ttl en er sindsdien
// geen event bijkwam (event is het laatste event nu; -1 als dat niet te
// lezen is), anders roept het load op. Een ttl van 0 zet de cache uit
// (tests).
func (c *attnCache) get(ttl time.Duration, event int64, load func() ([]gen.AttentionItem, error)) ([]gen.AttentionItem, error) {
	if ttl <= 0 {
		return load()
	}
	c.mu.Lock()
	if c.items != nil && time.Since(c.at) < ttl && event >= 0 && event == c.event {
		items := c.items
		c.mu.Unlock()
		return items, nil
	}
	g := c.gen
	c.mu.Unlock()

	items, err := load()
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []gen.AttentionItem{}
	}
	c.mu.Lock()
	// Werd de cache intussen leeggemaakt, dan is dit resultaat misschien
	// al oud: wel teruggeven, niet bewaren.
	if c.gen == g {
		c.items, c.at, c.event = items, time.Now(), event
	}
	c.mu.Unlock()
	return items, nil
}

func (c *attnCache) clear() {
	c.mu.Lock()
	c.items = nil
	c.gen++
	c.mu.Unlock()
}

// clearAttentionOnWrite maakt de cache leeg na elke POST, PUT, PATCH of
// DELETE.
func (s *Server) clearAttentionOnWrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			s.attnCache.clear()
		}
	})
}

// attnTimer meet hoe lang elk deel van de lijst duurt.
type attnTimer struct {
	start, last time.Time
	parts       []attnPart
}

type attnPart struct {
	name string
	d    time.Duration
}

func newAttnTimer() *attnTimer {
	now := time.Now()
	return &attnTimer{start: now, last: now}
}

// mark sluit het deel af dat sinds de vorige mark liep.
func (t *attnTimer) mark(name string) {
	now := time.Now()
	t.parts = append(t.parts, attnPart{name, now.Sub(t.last)})
	t.last = now
}

// slowest geeft de n traagste delen, traagste eerst.
func (t *attnTimer) slowest(n int) []attnPart {
	parts := slices.Clone(t.parts)
	slices.SortFunc(parts, func(a, b attnPart) int { return int(b.d - a.d) })
	if len(parts) > n {
		parts = parts[:n]
	}
	return parts
}

func (t *attnTimer) done(log *slog.Logger) {
	t.mark("rest")
	total := time.Since(t.start)
	if total < attnSlow || log == nil {
		return
	}
	args := []any{"duur", total.Round(time.Millisecond)}
	for _, p := range t.slowest(3) {
		args = append(args, p.name, p.d.Round(time.Millisecond))
	}
	log.Warn("aandacht nodig is traag", args...)
}
