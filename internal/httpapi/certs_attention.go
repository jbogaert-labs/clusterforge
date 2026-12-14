package httpapi

import (
	"context"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/autobrake"
	"github.com/Jonasz1996/clusterforge/internal/certs"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// certAttention zet certificaten in "Wat moet ik doen": verlopen is rood,
// binnen een week amber. Wat Let's Encrypt zelf vernieuwt en nog niet
// verlopen is, telt niet mee: dat lost zichzelf op.
func (s *Server) certAttention(ctx context.Context, add func(id string, tone gen.AttentionItemTone, title, detail, href string, count int)) {
	src, err := certs.Read(ctx, s.q, s.publish)
	if err != nil {
		s.log.WarnContext(ctx, "certificaten voor aandacht lezen", "err", err)
		return
	}
	var expired, urgent, stuck []string
	for _, it := range certs.Build(src, time.Now()).Items {
		label := it.Name
		if it.Where != "" {
			label += " (" + it.Where + ")"
		}
		switch {
		case it.Status == certs.StatusExpired:
			expired = append(expired, label)
		case it.Status == certs.StatusUrgent && !it.LetsEncrypt:
			urgent = append(urgent, label)
		case it.Status == certs.StatusUrgent:
			// Backlog 53: Let's Encrypt vernieuwt 30 dagen vooraf; nog
			// minder dan een week betekent dat vernieuwen vastloopt.
			stuck = append(stuck, label)
		}
	}
	add("certs-expired", gen.AttentionItemToneRed, plural(len(expired), "certificaat is", "certificaten zijn")+" verlopen", names(expired), "/certificaten", len(expired))
	add("certs-urgent", gen.AttentionItemToneAmber, plural(len(urgent), "certificaat verloopt", "certificaten verlopen")+" binnen een week", names(urgent), "/certificaten", len(urgent))
	add("certs-renew-stuck", gen.AttentionItemToneAmber, plural(len(stuck), "Let's Encrypt-certificaat vernieuwt", "Let's Encrypt-certificaten vernieuwen")+" niet (verloopt binnen een week)", names(stuck), "/certificaten", len(stuck))
}

// brakeAttention zet automatische acties die stilstaan na herhaalde
// pogingen in "Wat moet ik doen" (testronde 30/11, punt 2).
func (s *Server) brakeAttention(ctx context.Context, add func(id string, tone gen.AttentionItemTone, title, detail, href string, count int)) {
	stops, err := autobrake.New(s.pool, s.ev).List(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "gestopte automatische acties lezen", "err", err)
		return
	}
	var list []string
	for _, st := range stops {
		list = append(list, st.Label+" op "+st.TargetName+" ("+st.Reason+")")
	}
	add("auto-stopped", gen.AttentionItemToneAmber, plural(len(list), "automatische actie staat", "automatische acties staan")+" stil na herhaalde pogingen", names(list), "/#vanzelf", len(list))
}
