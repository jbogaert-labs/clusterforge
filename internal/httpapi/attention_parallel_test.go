package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// TestAttnParOrder: de regels komen in de volgorde van de onderdelen, ook
// als een later onderdeel eerst klaar is; de timer kent elk onderdeel.
func TestAttnParOrder(t *testing.T) {
	slow := func(id string, d time.Duration) func(context.Context) []gen.AttentionItem {
		return func(context.Context) []gen.AttentionItem {
			time.Sleep(d)
			return []gen.AttentionItem{{Id: id}}
		}
	}
	p := &attnPar{jobs: []attnJob{{"a", slow("a", 30*time.Millisecond)}, {"b", slow("b", 0)}, {"c", func(context.Context) []gen.AttentionItem { return nil }}}}
	p.results = make([][]gen.AttentionItem, len(p.jobs))
	p.took = make([]time.Duration, len(p.jobs))
	start := time.Now()
	for i, j := range p.jobs {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			p.results[i] = j.f(context.Background())
			p.took[i] = time.Since(start)
		}()
	}
	tm := newAttnTimer()
	got := p.wait(tm)
	if len(got) != 2 || got[0].Id != "a" || got[1].Id != "b" || len(tm.parts) != 3 || tm.parts[0].name != "∥a" || tm.parts[0].d < 30*time.Millisecond {
		t.Fatalf("%+v %+v", got, tm.parts)
	}
}
