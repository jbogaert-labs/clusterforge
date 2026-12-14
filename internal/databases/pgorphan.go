package databases

// Een achtergebleven postmaster onder Patroni zelf herstellen (incident
// 6/12 op clusterforge-02). Patroni werd hard gestopt; de oude postmaster
// bleef hangen in "shutting down" en de nieuwe Patroni bleef "starting as
// standby", zonder leader. pg_ctl stop -m fast faalde, -m immediate werkte.
// ClusterForge doet dat nu zelf: ziet de agent dezelfde achtergebleven
// postmaster PGOrphanAfter lang, dan stopt hij hem met immediate (stand
// auto) of komt er een alarm (stand notify). Altijd een melding.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// PGOrphanAfter is hoe lang een postmaster achtergebleven moet zijn voor
// ClusterForge ingrijpt.
const PGOrphanAfter = 2 * time.Minute

type pgOrphanState struct {
	mu    sync.Mutex
	nodes map[uuid.UUID]*pgOrphanTrack
}

type pgOrphanTrack struct {
	pid     int
	since   time.Time
	alarmed bool
	stopped bool
}

type pgOrphanObs struct {
	NodeID    uuid.UUID
	Hostname  string
	ClusterID *uuid.UUID
	Cluster   string
	Mode      string
	Res       *protocol.DBPGOrphanResult
}

// pgOrphanStep zegt wat er moet gebeuren: "stop", "alarm" of "".
func pgOrphanStep(t *pgOrphanTrack, o pgOrphanObs, now time.Time) string {
	r := o.Res
	// Ook bij een oudere agent die alleen op de ouder let:
	// beheert Patroni de postmaster (running of primary), dan niets doen
	// (bug 8/12: de gezonde primary van CF-HA werd gestopt).
	if !r.Stuck() {
		*t = pgOrphanTrack{}
		return ""
	}
	if t.pid != r.PostmasterPID {
		*t = pgOrphanTrack{pid: r.PostmasterPID, since: now}
	}
	if now.Sub(t.since) < PGOrphanAfter {
		return ""
	}
	switch {
	case o.Mode == SelfHealAuto && !t.stopped:
		t.stopped = true
		return "stop"
	case o.Mode != SelfHealAuto && !t.alarmed:
		t.alarmed = true
		return "alarm"
	}
	return ""
}

// CheckPGOrphan bekijkt Patroni op elke node met agentprotocol
// PGOrphanSince of later.
func (s *Service) CheckPGOrphan(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id, coalesce(c.name, ''), coalesce(h.mode, 'auto')
		FROM db_servers d
		JOIN nodes n ON n.id = d.node_id
		JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		LEFT JOIN clusters c ON c.id = n.cluster_id
		LEFT JOIN db_selfheal h ON h.cluster_id = n.cluster_id
		WHERE d.engine = 'postgresql' AND d.status ? 'patroni' AND a.protocol_version >= $1
		ORDER BY lower(n.hostname)`, protocol.PGOrphanSince)
	if err != nil {
		return err
	}
	obs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pgOrphanObs, error) {
		var o pgOrphanObs
		err := r.Scan(&o.NodeID, &o.Hostname, &o.ClusterID, &o.Cluster, &o.Mode)
		return o, err
	})
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for i := range obs {
		if obs[i].Mode == SelfHealOff {
			continue
		}
		wg.Go(func() {
			if res, err := s.pgOrphanCall(ctx, obs[i].NodeID, protocol.DBPGOrphanRequest{Action: protocol.PGOrphanInspect}); err == nil {
				obs[i].Res = res
			}
		})
	}
	wg.Wait()
	now := s.Now()
	for _, o := range obs {
		if o.Res == nil {
			continue
		}
		s.pgo.mu.Lock()
		if s.pgo.nodes == nil {
			s.pgo.nodes = map[uuid.UUID]*pgOrphanTrack{}
		}
		t := s.pgo.nodes[o.NodeID]
		if t == nil {
			t = &pgOrphanTrack{}
			s.pgo.nodes[o.NodeID] = t
		}
		act := pgOrphanStep(t, o, now)
		s.pgo.mu.Unlock()
		if act != "" {
			s.pgOrphanDo(ctx, o, act)
		}
	}
	return nil
}

func (s *Service) pgOrphanCall(ctx context.Context, node uuid.UUID, req protocol.DBPGOrphanRequest) (*protocol.DBPGOrphanResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout+time.Minute)
	defer cancel()
	res, err := s.bus.DB(ctx, node, protocol.DBRequest{ID: uuid.NewString(), Op: protocol.DBPGOrphan, Engine: protocol.DBPostgreSQL, PGOrphan: &req,
		Deadline: time.Now().Add(s.Timeout + time.Minute)})
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return res.PGOrphan, errors.New(res.Error)
	}
	return res.PGOrphan, nil
}

func (s *Service) pgOrphanDo(ctx context.Context, o pgOrphanObs, act string) {
	r := o.Res
	reason := fmt.Sprintf("postmaster %d draait al %s zonder Patroni als ouder (Patroni %s, pid %d)", r.PostmasterPID,
		(time.Duration(r.AgeSeconds) * time.Second).String(), orDash(r.PatroniState), r.PatroniPID)
	if len(r.Processes) > 0 {
		reason += "; nog over: " + strings.Join(r.Processes, ", ")
	}
	p := map[string]any{"hostname": o.Hostname, "name": o.Cluster, "reason": reason, "pid": r.PostmasterPID, "mode": o.Mode}
	action := "cluster.database_orphan_alarm"
	if act == "stop" {
		// Vlak voor het stoppen opnieuw kijken: is de postmaster intussen
		// van Patroni (of is Patroni niet bereikbaar), dan niets stoppen.
		now, err := s.pgOrphanCall(ctx, o.NodeID, protocol.DBPGOrphanRequest{Action: protocol.PGOrphanInspect})
		if err != nil || !now.Stuck() || now.PostmasterPID != r.PostmasterPID {
			return
		}
		action = "cluster.database_orphan_stopped"
		if _, err := s.pgOrphanCall(ctx, o.NodeID, protocol.DBPGOrphanRequest{Action: protocol.PGOrphanStop, PID: r.PostmasterPID}); err != nil {
			p["error"] = err.Error()
		}
	}
	s.writeNodeEvent(ctx, o.NodeID, o.ClusterID, action, p)
}

func (s *Service) writeNodeEvent(ctx context.Context, node uuid.UUID, cluster *uuid.UUID, action string, p map[string]any) {
	if s.Events == nil {
		return
	}
	if err := s.Events.Write(ctx, nil, events.Event{
		Actor: events.System(), SubjectType: "node", SubjectID: node.String(), ClusterID: cluster, Action: action, Payload: p,
	}); err != nil {
		s.log.Warn("event schrijven mislukt", "action", action, "err", err)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
