package httpapi

import (
	"context"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// attentionRemind geeft de rode regels van Wat moet ik doen die al after
// onafgebroken openstaan en nog geen herinnering kregen (backlog 50), en
// zet ze in dezelfde stap op herinnerd. Wat weggezet is, telt niet.
func (s *Server) attentionRemind(ctx context.Context, after time.Duration, repeat bool) ([]notify.Reminder, error) {
	a, err := s.attention(ctx, auth.Principal{})
	if err != nil {
		return nil, err
	}
	var ids []string
	title := map[string]string{}
	for _, it := range a.Items {
		if it.Tone != gen.AttentionItemToneRed || it.Id == "totp-off" {
			continue
		}
		ids = append(ids, it.Id)
		title[it.Id] = it.Title
	}
	done, err := s.remindIDs(ctx, ids, after, repeat)
	if err != nil {
		return nil, err
	}
	var out []notify.Reminder
	var titles []string
	for _, id := range ids {
		if since, ok := done[id]; ok {
			out = append(out, notify.Reminder{Title: title[id], Since: since})
			titles = append(titles, title[id])
		}
	}
	// Backlog 73: in het logboek, zodat het weekrapport ze kan tellen.
	if len(out) > 0 {
		_ = s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "attention", SubjectID: "remind", Action: "attention.reminded",
			Payload: map[string]any{"titles": titles, "count": len(out), "hours": int(after.Hours())}})
	}
	return out, nil
}

// remindIDs zet van ids wat al after openstaat en nog geen herinnering
// had op herinnerd, en geeft die terug met sinds wanneer ze openstaan. Met repeat (backlog 86) telt ook
// een herinnering van meer dan 24 uur geleden als "nog geen".
func (s *Server) remindIDs(ctx context.Context, ids []string, after time.Duration, repeat bool) (map[string]time.Time, error) {
	done := map[string]time.Time{}
	if len(ids) == 0 {
		return done, nil
	}
	rows, err := s.pool.Query(ctx, `UPDATE attention_seen SET reminded_at = now()
		WHERE id = ANY($1::text[]) AND first_seen <= now() - $2::interval
		  AND (reminded_at IS NULL OR ($3 AND reminded_at <= now() - interval '24 hours'))
		RETURNING id, first_seen`, ids, after, repeat)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var since time.Time
		if err := rows.Scan(&id, &since); err != nil {
			rows.Close()
			return nil, err
		}
		done[id] = since
	}
	rows.Close()
	return done, rows.Err()
}
