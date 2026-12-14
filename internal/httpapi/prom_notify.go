package httpapi

import (
	"context"
	"sort"
	"strings"
)

// promNotify schrijft per meldingskanaal hoe de laatste aflevering afliep
// (backlog 115), zodat externe bewaking een kanaal ziet dat niet meer
// aflevert. Een kanaal zonder aflevering staat er niet in.
func (s *Server) promNotify(ctx context.Context, m *promWriter) {
	if s.notify == nil {
		return
	}
	st, err := s.notify.Settings(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: meldingen", "err", err)
		return
	}
	type row struct {
		id     string
		labels map[string]string
		ok     bool
		fails  int
		at     float64
	}
	// Zonder kanalen gaat er niets weg en staat er niets.
	if len(st.Channels) > 0 {
		s.promNotifyNoise(ctx, m)
	}
	var rows []row
	for _, c := range st.Channels {
		cs, found := st.Status[c.ID]
		if !found || cs.At.IsZero() {
			continue
		}
		rows = append(rows, row{c.ID, map[string]string{"channel": c.Name, "kind": c.Kind}, cs.OK, cs.Fails, float64(cs.At.Unix())})
	}
	if len(rows) == 0 {
		return
	}
	m.help("clusterforge_notify_channel_ok", "gauge", "1 als de laatste aflevering naar dit meldingskanaal lukte.")
	for _, r := range rows {
		m.line("clusterforge_notify_channel_ok", r.labels, boolGauge(r.ok))
	}
	m.help("clusterforge_notify_channel_failures", "gauge", "Afleveringen naar dit kanaal die na elkaar mislukten.")
	for _, r := range rows {
		m.line("clusterforge_notify_channel_failures", r.labels, float64(r.fails))
	}
	m.help("clusterforge_notify_channel_last_timestamp_seconds", "gauge", "Wanneer het laatst naar dit kanaal afgeleverd werd (Unix-tijd).")
	for _, r := range rows {
		m.line("clusterforge_notify_channel_last_timestamp_seconds", r.labels, r.at)
	}
	// Backlog 263: afleveringen van de laatste 24 uur per kanaal, gelukt en
	// mislukt (tests niet), uit notify_deliveries. Zo zie je een kanaal dat
	// af en toe hapert, ook als de laatste aflevering lukte.
	n := map[string][2]int{}
	q, err := s.pool.Query(ctx, `SELECT channel_id, count(*) FILTER (WHERE ok)::int, count(*) FILTER (WHERE NOT ok)::int
		FROM notify_deliveries WHERE NOT test AND ts >= now() - interval '24 hours' GROUP BY 1`)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: afleveringen", "err", err)
		return
	}
	for q.Next() {
		var id string
		var ok, failed int
		if q.Scan(&id, &ok, &failed) == nil {
			n[id] = [2]int{ok, failed}
		}
	}
	q.Close()
	if q.Err() != nil {
		return
	}
	m.help("clusterforge_notify_deliveries_24h", "gauge", "Afleveringen naar dit meldingskanaal de laatste 24 uur (zonder tests), per result: ok of failed.")
	for _, r := range rows {
		c := n[r.id]
		m.line("clusterforge_notify_deliveries_24h", withLabel(r.labels, "result", "ok"), float64(c[0]))
		m.line("clusterforge_notify_deliveries_24h", withLabel(r.labels, "result", "failed"), float64(c[1]))
	}
}

// promNotifyNoise (backlog 197): wat er de laatste 24 uur met de meldingen
// gebeurde (Jonas 1/12, punt 3), uit het meldingenlogboek.
func (s *Server) promNotifyNoise(ctx context.Context, m *promWriter) {
	n, err := s.notify.Noise(ctx, 1)
	if err != nil {
		s.log.WarnContext(ctx, "metrics: meldingsruis", "err", err)
		return
	}
	keys := make([]string, 0, len(n.Outcomes))
	for k := range n.Outcomes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Backlog 216: wat gedempt is, en tot wanneer.
	// Backlog 250: hoeveel er gedempt is per soort demping, ook 0, zodat
	// een alarm op een gedempt cluster kan.
	byKind := map[string]int{"event": 0, "title": 0, "cluster": 0}
	for _, src := range n.Muted {
		switch {
		case strings.HasPrefix(src.Event, "cluster:"):
			byKind["cluster"]++
		case strings.Contains(src.Event, "|"):
			byKind["title"]++
		default:
			byKind["event"]++
		}
	}
	m.help("clusterforge_notify_muted_count", "gauge", "Hoeveel er nu gedempt is: soorten (event), losse titels (title) en clusters (cluster).")
	for _, k := range []string{"cluster", "event", "title"} {
		m.line("clusterforge_notify_muted_count", map[string]string{"kind": k}, float64(byKind[k]))
	}
	if len(n.Muted) > 0 {
		m.help("clusterforge_notify_muted", "gauge", "1 per soort melding die nu gedempt is (kritiek komt toch).")
		for _, src := range n.Muted {
			m.line("clusterforge_notify_muted", map[string]string{"event": src.Event}, 1)
		}
		m.help("clusterforge_notify_muted_until_timestamp_seconds", "gauge", "Tot wanneer een soort tijdelijk gedempt is (Unix-tijd); ontbreekt bij voor altijd.")
		for _, src := range n.Muted {
			if src.Until != nil {
				m.line("clusterforge_notify_muted_until_timestamp_seconds", map[string]string{"event": src.Event}, float64(src.Until.Unix()))
			}
		}
	}
	m.help("clusterforge_notify_outcomes_24h", "gauge", "Meldingen van de laatste 24 uur per uitkomst: sent (los), bundled, repeat (zelfde binnen het uur), muted, limited (boven 30 per uur), quiet (stille uren).")
	for _, k := range keys {
		m.line("clusterforge_notify_outcomes_24h", map[string]string{"outcome": k}, float64(n.Outcomes[k]))
	}
}
