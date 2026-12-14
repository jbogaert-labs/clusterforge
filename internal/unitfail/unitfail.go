// Package unitfail meldt een dienst die langer dan een uur gefaald is
// (opdracht Jonas 6/12). HomeAssistant3 stond van 2/12 tot 6/12 met een
// gefaalde mariadb.service zonder dat er een melding kwam. Nu: elke
// gevolgde unit die in de heartbeat failed is, krijgt een begintijd; na
// After komt één event node.service_failed_long, dat de meldingen altijd
// versturen (ntfy). Werkt de unit weer, dan volgt node.service_failed_recovered.
//
// Een node in onderhoud telt niet, en een node waarvan de heartbeat oud is
// ook niet (dan weet ClusterForge niet hoe de unit er nu bij staat; de
// begintijd blijft staan).
package unitfail

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// After is hoe lang een unit gefaald moet zijn voor de melding.
const After = time.Hour

// Fresh: een oudere heartbeat telt niet.
const Fresh = 5 * time.Minute

// Crashlus (7/12: crowdsec-firewall-bouncer op elitedeskmini crashte steeds
// en had 103 min CPU-tijd, zonder melding): een unit die systemd binnen
// LoopWindow minstens LoopRestarts keer automatisch herstartte, geeft één
// event node.service_crashloop (de meldingen sturen het altijd); na een
// LoopWindow zonder herstart volgt node.service_crashloop_over.
const (
	LoopRestarts = 5
	LoopWindow   = time.Hour
)

type Service struct {
	// loops zijn de units in een crashlus waarvoor al een melding ging.
	loops    map[[2]string]bool
	pool     *pgxpool.Pool
	log      *slog.Logger
	Events   *events.Writer
	Interval time.Duration
	Now      func() time.Time
}

func NewService(pool *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, log: log, Interval: time.Minute, Now: time.Now, loops: map[[2]string]bool{}}
}

// Run kijkt elke Interval, tot ctx afloopt.
func (s *Service) Run(ctx context.Context) {
	if s.Interval <= 0 {
		return
	}
	t := time.NewTicker(s.Interval)
	defer t.Stop()
	for {
		if err := s.Check(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("gefaalde diensten bekijken mislukt", "err", err)
		}
		if err := s.CheckLoops(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("crashlussen bekijken mislukt", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type nodeUnits struct {
	ID        uuid.UUID
	Hostname  string
	ClusterID *uuid.UUID
	Fresh     bool
	Maint     bool
	Services  map[string]string
}

type row struct {
	since    time.Time
	notified *time.Time
}

// Check werkt de tabel unit_failed bij en schrijft de events.
func (s *Service) Check(ctx context.Context) error {
	now := s.Now()
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id, st.heartbeat_at > $1,
			n.lifecycle IN ('maintenance', 'draining', 'decommissioned'), st.services
		FROM nodes n JOIN node_status st ON st.node_id = n.id`, now.Add(-Fresh))
	if err != nil {
		return err
	}
	nodes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (nodeUnits, error) {
		var n nodeUnits
		var raw []byte
		if err := r.Scan(&n.ID, &n.Hostname, &n.ClusterID, &n.Fresh, &n.Maint, &raw); err != nil {
			return n, err
		}
		_ = json.Unmarshal(raw, &n.Services)
		return n, nil
	})
	if err != nil {
		return err
	}
	known := map[uuid.UUID]map[string]row{}
	rows, err = s.pool.Query(ctx, `SELECT node_id, unit, since, notified_at FROM unit_failed`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		var unit string
		var r row
		if err := rows.Scan(&id, &unit, &r.since, &r.notified); err != nil {
			rows.Close()
			return err
		}
		if known[id] == nil {
			known[id] = map[string]row{}
		}
		known[id][unit] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, n := range nodes {
		if !n.Fresh {
			continue
		}
		have := known[n.ID]
		for unit, r := range have {
			if n.Services[unit] == "failed" && !n.Maint {
				continue
			}
			if _, err := s.pool.Exec(ctx, `DELETE FROM unit_failed WHERE node_id = $1 AND unit = $2`, n.ID, unit); err != nil {
				return err
			}
			if r.notified != nil && n.Services[unit] != "failed" {
				s.event(ctx, n, unit, "node.service_failed_recovered", now.Sub(r.since), "")
			}
		}
		if n.Maint {
			continue
		}
		for unit, state := range n.Services {
			// Een mislukte cronjob meldt de pagina Cronjobs zelf (bug
			// 13/12: valse meldingen bij een uitgeschakelde peer).
			if state != "failed" || strings.HasPrefix(unit, "cf-cron-") {
				continue
			}
			r, ok := have[unit]
			if !ok {
				if _, err := s.pool.Exec(ctx, `INSERT INTO unit_failed (node_id, unit, since) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
					n.ID, unit, now); err != nil {
					return err
				}
				continue
			}
			if r.notified != nil || now.Sub(r.since) < After {
				continue
			}
			if _, err := s.pool.Exec(ctx, `UPDATE unit_failed SET notified_at = $3 WHERE node_id = $1 AND unit = $2`, n.ID, unit, now); err != nil {
				return err
			}
			s.event(ctx, n, unit, "node.service_failed_long", now.Sub(r.since), s.lastError(ctx, n.ID, unit))
		}
	}
	return nil
}

// CheckLoops zoekt units in een crashlus.
func (s *Service) CheckLoops(ctx context.Context) error {
	now := s.Now()
	if s.loops == nil {
		s.loops = map[[2]string]bool{}
	}
	rows, err := s.pool.Query(ctx, `SELECT c.node_id, n.hostname, n.cluster_id, c.subject, count(*)
		FROM node_changes c JOIN nodes n ON n.id = c.node_id
		WHERE c.kind = 'service' AND c.action = 'auto_restarted' AND c.ts > $1
			AND n.lifecycle NOT IN ('maintenance', 'draining', 'decommissioned')
		GROUP BY c.node_id, n.hostname, n.cluster_id, c.subject`, now.Add(-LoopWindow))
	if err != nil {
		return err
	}
	type hit struct {
		n     nodeUnits
		unit  string
		count int
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if err := rows.Scan(&h.n.ID, &h.n.Hostname, &h.n.ClusterID, &h.unit, &h.count); err != nil {
			rows.Close()
			return err
		}
		hits = append(hits, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	seen := map[[2]string]bool{}
	for _, h := range hits {
		k := [2]string{h.n.ID.String(), h.unit}
		seen[k] = true
		if h.count < LoopRestarts || s.loops[k] {
			continue
		}
		s.loops[k] = true
		if s.Events != nil {
			p := map[string]any{"hostname": h.n.Hostname, "unit": h.unit, "restarts": h.count}
			if r := s.lastError(ctx, h.n.ID, h.unit); r != "" {
				p["reason"] = r
			}
			if err := s.Events.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: h.n.ID.String(),
				ClusterID: h.n.ClusterID, Action: "node.service_crashloop", Payload: p}); err != nil {
				s.log.Warn("event schrijven mislukt", "err", err)
			}
		}
	}
	for k := range s.loops {
		if seen[k] {
			continue
		}
		delete(s.loops, k)
		id, _ := uuid.Parse(k[0])
		var host string
		var cluster *uuid.UUID
		_ = s.pool.QueryRow(ctx, `SELECT hostname, cluster_id FROM nodes WHERE id = $1`, id).Scan(&host, &cluster)
		if s.Events != nil {
			_ = s.Events.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: k[0], ClusterID: cluster,
				Action: "node.service_crashloop_over", Payload: map[string]any{"hostname": host, "unit": k[1]}})
		}
	}
	return nil
}

// lastError is de laatste fout van de unit die de agent uit de journal
// doorgaf (node_changes), of leeg.
func (s *Service) lastError(ctx context.Context, node uuid.UUID, unit string) string {
	var sum string
	_ = s.pool.QueryRow(ctx, `SELECT summary FROM node_changes WHERE node_id = $1 AND kind = 'service' AND subject = $2 AND action = 'failed'
		ORDER BY ts DESC LIMIT 1`, node, unit).Scan(&sum)
	return sum
}

func (s *Service) event(ctx context.Context, n nodeUnits, unit, action string, d time.Duration, reason string) {
	if s.Events == nil {
		return
	}
	p := map[string]any{"hostname": n.Hostname, "unit": unit, "for": duration(d), "since_seconds": int64(d / time.Second)}
	if reason != "" {
		p["reason"] = reason
	}
	if err := s.Events.Write(ctx, nil, events.Event{
		Actor: events.System(), SubjectType: "node", SubjectID: n.ID.String(), ClusterID: n.ClusterID, Action: action, Payload: p,
	}); err != nil {
		s.log.Warn("event schrijven mislukt", "action", action, "err", err)
	}
}

func duration(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("%d u %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d dagen", int(d.Hours()/24))
}
