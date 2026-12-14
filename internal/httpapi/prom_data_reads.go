package httpapi

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// dataReads telt per tabel hoe vaak /api/v1/data gelezen werd en wanneer
// het laatst (backlog 217), zodat Prometheus ziet of Power BI nog ververst.
// Alleen in het geheugen van deze server; de nulwaarde is bruikbaar.
type dataReads struct {
	mu sync.Mutex
	by map[string]*dataRead
}

type dataRead struct {
	n    int64
	last time.Time
	// cut (backlog 227): antwoorden die op dataMaxRows afgekapt werden.
	cut int64
	// secs en lastSecs (backlog 241): hoe lang het ophalen duurde, samen en
	// de laatste keer.
	secs, lastSecs float64
}

func (d *dataReads) note(table string, at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.by == nil {
		d.by = map[string]*dataRead{}
	}
	r := d.by[table]
	if r == nil {
		r = &dataRead{}
		d.by[table] = r
	}
	r.n++
	r.last = at
}

// took telt hoe lang het ophalen van de rijen duurde (na note).
func (d *dataReads) took(table string, dur time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r := d.by[table]; r != nil {
		r.secs += dur.Seconds()
		r.lastSecs = dur.Seconds()
	}
}

// truncated telt een afgekapt antwoord (na note voor dezelfde tabel).
func (d *dataReads) truncated(table string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r := d.by[table]; r != nil {
		r.cut++
	}
}

// write schrijft de tellers; zonder lezingen staat er niets.
func (d *dataReads) write(m *promWriter) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.by) == 0 {
		return
	}
	names := make([]string, 0, len(d.by))
	for k := range d.by {
		names = append(names, k)
	}
	sort.Strings(names)
	m.help("clusterforge_data_reads_total", "counter", "Lezingen van /api/v1/data per tabel sinds de start van deze server.")
	for _, k := range names {
		m.line("clusterforge_data_reads_total", map[string]string{"table": k}, float64(d.by[k].n))
	}
	m.help("clusterforge_data_read_seconds_total", "counter", "Seconden die het ophalen van deze tabel samen duurde; gedeeld door clusterforge_data_reads_total is het gemiddelde.")
	for _, k := range names {
		m.line("clusterforge_data_read_seconds_total", map[string]string{"table": k}, d.by[k].secs)
	}
	m.help("clusterforge_data_last_read_seconds", "gauge", "Hoe lang de laatste lezing van deze tabel duurde.")
	for _, k := range names {
		m.line("clusterforge_data_last_read_seconds", map[string]string{"table": k}, d.by[k].lastSecs)
	}
	m.help("clusterforge_data_truncated_total", "counter", "Antwoorden van /api/v1/data die op 50.000 rijen afgekapt werden; vraag een kortere periode.")
	for _, k := range names {
		m.line("clusterforge_data_truncated_total", map[string]string{"table": k}, float64(d.by[k].cut))
	}
	m.help("clusterforge_data_last_read_timestamp_seconds", "gauge", "Wanneer deze tabel het laatst gelezen werd (Unix-tijd).")
	for _, k := range names {
		m.line("clusterforge_data_last_read_timestamp_seconds", map[string]string{"table": k}, float64(d.by[k].last.Unix()))
	}
}

// dataStaleAfter: zo lang zonder lezing van een tabel die eerder wel gelezen
// werd, geeft een regel in Wat moet ik doen (backlog 228). Power BI ververst
// meestal dagelijks; twee dagen laat één gemiste vernieuwing toe.
const dataStaleAfter = 48 * time.Hour

// stale geeft de tabellen die al dataStaleAfter niet meer gelezen werden,
// met hun laatste lezing, op naam.
func (d *dataReads) stale(now time.Time) (names []string, last time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, r := range d.by {
		if now.Sub(r.last) >= dataStaleAfter {
			names = append(names, k)
			if r.last.After(last) {
				last = r.last
			}
		}
	}
	sort.Strings(names)
	return names, last
}

// dataStaleAttention: een rapport (Power BI, Grafana) las een tabel eerder
// wel, maar al twee dagen niet meer. Een tabel die nooit gelezen werd, geeft
// niets.
func (s *Server) dataStaleAttention(_ context.Context) []gen.AttentionItem {
	names, last := s.dataReads.stale(time.Now())
	if len(names) == 0 {
		return nil
	}
	return []gen.AttentionItem{{Id: "data-stale", Tone: gen.AttentionItemToneAmber, Count: len(names), Href: "/instellingen/api",
		Title:  "Een rapport leest /data niet meer",
		Detail: strings.Join(names, ", ") + ": laatst gelezen " + last.Local().Format("2/1 15:04"),
		Help: ptr("Power BI, Excel of Grafana las deze tabellen eerder, maar al twee dagen niet meer. Kijk of de geplande vernieuwing " +
			"nog loopt, of de on-premises data gateway draait en of het token nog geldig is (Instellingen → API-tokens). Gebruik je het " +
			"rapport niet meer, zet de regel dan weg. Na een herstart van ClusterForge begint de telling opnieuw.")}}
}
