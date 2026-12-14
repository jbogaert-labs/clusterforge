package httpapi

import (
	"context"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Backlog 193: een cluster met back-ups waarvan al vijf weken geen
// back-upcontrole gelukt of mislukt is. Een back-up die niemand terugzet,
// is een hoop, geen herstel.

// verifyStaleAttention geeft één regel met de clusters waarvan minstens één
// node back-ups heeft en de laatste back-upcontrole ouder is dan
// weekVerifyOld (of er nooit een was).
func (s *Server) verifyStaleAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.pool.Query(ctx, `SELECT c.name,
			(SELECT max(r.finished_at) FROM test_runs r WHERE r.cluster_id = c.id AND r.kind = 'backup.verify'
				AND r.finished_at IS NOT NULL AND r.result IN ('pass', 'warning', 'fail')) AS last
		FROM clusters c
		WHERE EXISTS (SELECT 1 FROM nodes n JOIN proxmox_backups b ON b.connection_id = n.proxmox_id AND b.vmid = n.pve_vmid
			WHERE n.cluster_id = c.id)
		ORDER BY lower(c.name)`)
	if err != nil {
		s.log.WarnContext(ctx, "back-upcontroles per cluster lezen", "err", err)
		return nil
	}
	defer rows.Close()
	var list []string
	now := time.Now()
	for rows.Next() {
		var name string
		var last *time.Time
		if err := rows.Scan(&name, &last); err != nil {
			s.log.WarnContext(ctx, "back-upcontroles per cluster lezen", "err", err)
			return nil
		}
		switch {
		case last == nil:
			list = append(list, name+" (nog nooit)")
		case now.Sub(*last) > weekVerifyOld:
			list = append(list, name+" (laatste "+last.Format("02/01")+")")
		}
	}
	if rows.Err() != nil || len(list) == 0 {
		return nil
	}
	help := "Een back-upcontrole zet de nieuwste back-up van een node terug in een afgeschermde testomgeving en kijkt of hij start. " +
		"Zonder recente controle weet je niet of je back-ups bruikbaar zijn. Start er een op Back-ups met Nu controleren bij een node, of plan ze in het back-upbeleid van het cluster."
	return []gen.AttentionItem{{Id: "verify-stale", Tone: gen.AttentionItemToneAmber, Count: len(list), Href: "/back-ups",
		Title: plural(len(list), "cluster heeft", "clusters hebben") + " al vijf weken geen back-upcontrole", Detail: names(list), Help: &help}}
}
