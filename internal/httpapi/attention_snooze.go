package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Backlog 17: een regel van Wat moet ik doen tijdelijk wegzetten, met een
// reden. Ze komt vanzelf terug na de gekozen tijd, of eerder als er meer
// bij komt (een tweede schijf, een extra node).

type attentionSnooze struct {
	ItemID    string    `json:"item_id"`
	Title     string    `json:"title"`
	Count     int       `json:"count"`
	Reason    string    `json:"reason"`
	Until     time.Time `json:"until"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// snoozes geeft de regels die nu weggezet zijn.
func (s *Server) snoozes(ctx context.Context) ([]attentionSnooze, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.item_id, a.title, a.count, a.reason, a.until, coalesce(u.username, ''), a.created_at
		FROM attention_snoozes a LEFT JOIN users u ON u.id = a.created_by
		WHERE a.until > now() ORDER BY a.until`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []attentionSnooze{}
	for rows.Next() {
		var a attentionSnooze
		if err := rows.Scan(&a.ItemID, &a.Title, &a.Count, &a.Reason, &a.Until, &a.CreatedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// withoutSnoozed haalt de weggezette regels uit de lijst, behalve als er
// intussen meer bij kwam.
func withoutSnoozed(items []gen.AttentionItem, snoozed []attentionSnooze) []gen.AttentionItem {
	if len(snoozed) == 0 {
		return items
	}
	limit := map[string]int{}
	for _, z := range snoozed {
		limit[z.ItemID] = z.Count
	}
	out := items[:0]
	for _, it := range items {
		if c, ok := limit[it.Id]; ok && it.Count <= c {
			continue
		}
		out = append(out, it)
	}
	return out
}

func (s *Server) ListAttentionSnoozes(w http.ResponseWriter, r *http.Request) {
	list, err := s.snoozes(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Server) SnoozeAttention(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		ID     string `json:"id"`
		Days   int    `json:"days"`
		Reason string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	switch {
	case in.Days != 1 && in.Days != 7:
		writeError(w, http.StatusBadRequest, "validation", "wegzetten kan voor 1 dag of 1 week")
		return
	case in.Reason == "":
		writeError(w, http.StatusBadRequest, "validation", "geef een reden, zodat anderen weten waarom de regel weg is")
		return
	case len(in.Reason) > 200:
		writeError(w, http.StatusBadRequest, "validation", "de reden is te lang (hoogstens 200 tekens)")
		return
	}
	ctx := r.Context()
	// De regel moet nu in de lijst staan; titel en aantal komen van daar.
	a, err := s.attention(ctx, p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var item *gen.AttentionItem
	for i := range a.Items {
		if a.Items[i].Id == in.ID {
			item = &a.Items[i]
		}
	}
	if item == nil {
		writeError(w, http.StatusNotFound, "not_found", "deze regel staat niet (meer) in Wat moet ik doen")
		return
	}
	until := time.Now().Add(time.Duration(in.Days) * 24 * time.Hour)
	if _, err := s.pool.Exec(ctx, `INSERT INTO attention_snoozes (item_id, title, count, reason, until, created_by) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (item_id) DO UPDATE SET title = $2, count = $3, reason = $4, until = $5, created_by = $6, created_at = now()`,
		item.Id, item.Title, item.Count, in.Reason, until, p.User.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.ev.Write(ctx, nil, events.Event{Actor: events.User(p.User.ID), SubjectType: "attention", SubjectID: item.Id, Action: "attention.snoozed",
		Payload: map[string]any{"title": item.Title, "days": in.Days, "reason": in.Reason, "count": item.Count}})
	s.attnCache.clear()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) UnsnoozeAttention(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var title string
	err := s.pool.QueryRow(r.Context(), `DELETE FROM attention_snoozes WHERE item_id = $1 RETURNING title`, id).Scan(&title)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "deze regel is niet weggezet")
		return
	}
	_ = s.ev.Write(r.Context(), nil, events.Event{Actor: events.User(p.User.ID), SubjectType: "attention", SubjectID: id, Action: "attention.unsnoozed",
		Payload: map[string]any{"title": title}})
	w.WriteHeader(http.StatusNoContent)
}
