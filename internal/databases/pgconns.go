package databases

// Verbindingen van PostgreSQL bewaken en zelf herstellen (backlog 368-369,
// opdracht Jonas 1/12). Authentik 2025.10+ houdt per node ~100 idle
// verbindingen open; max_connections (300) liep vol en Authentik gaf fout
// 500. Jonas loste het met de hand op met idle_session_timeout = 120s op
// de rol authentik. ClusterForge doet dat nu zelf, voor elke app met
// PostgreSQL, met dezelfde stand als het MariaDB-zelfherstel (db_selfheal:
// auto, notify, off):
//
//   - vanaf PGConnsHighPct van max_connections: idle verbindingen die
//     langer dan PGConnsIdleSeconds niets doen afbreken (auto), hoogstens
//     eens per PGConnsCooldown;
//   - een rol (geen superuser) die minstens PGConnsRoleSharePct van
//     max_connections idle houdt en geen idle_session_timeout heeft, krijgt
//     idle_session_timeout = PGConnsRoleTimeout op de primary (auto);
//   - blijft het vanaf PGConnsAlarmPct, dan een alarm (ook bij notify),
//     eens tot het onder PGConnsClearPct zakt.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	PGConnsHighPct      = 80
	PGConnsAlarmPct     = 90
	PGConnsClearPct     = 70
	PGConnsRoleSharePct = 30
	PGConnsIdleSeconds  = 300
	PGConnsRoleTimeout  = 120
	PGConnsCooldown     = 5 * time.Minute
)

type pgConnsState struct {
	mu    sync.Mutex
	nodes map[uuid.UUID]*pgConnsTrack
}

type pgConnsTrack struct {
	alarmed       bool
	lastTerminate time.Time
	roleTried     map[string]bool
}

type pgConnsObs struct {
	NodeID    uuid.UUID
	Hostname  string
	ClusterID *uuid.UUID
	Cluster   string
	Mode      string
	Res       *protocol.DBPGConnsResult
}

// pgConnsAction is één stap van pgConnsStep.
type pgConnsAction struct {
	Kind   string // terminate, role, alarm, resolved
	Role   string
	Reason string
}

// usable is max_connections zonder de plaatsen voor de superuser.
func usable(r *protocol.DBPGConnsResult) int {
	return max(r.MaxConnections-r.Reserved, 1)
}

// pgConnsStep beslist wat er moet gebeuren; t wordt bijgewerkt.
func pgConnsStep(t *pgConnsTrack, o pgConnsObs, now time.Time) []pgConnsAction {
	r := o.Res
	if r == nil || !r.Running || r.MaxConnections <= 0 {
		return nil
	}
	if t.roleTried == nil {
		t.roleTried = map[string]bool{}
	}
	u := usable(r)
	pct := r.Total * 100 / u
	var acts []pgConnsAction
	auto := o.Mode == SelfHealAuto
	if auto && r.Primary && r.Version >= 14 {
		for _, c := range r.Roles {
			if c.Superuser || c.IdleTimeout != "" || t.roleTried[c.Role] || c.Idle*100 < PGConnsRoleSharePct*r.MaxConnections {
				continue
			}
			t.roleTried[c.Role] = true
			acts = append(acts, pgConnsAction{Kind: "role", Role: c.Role,
				Reason: fmt.Sprintf("%s houdt %d idle verbindingen van de %d open", c.Role, c.Idle, r.MaxConnections)})
		}
	}
	if auto && pct >= PGConnsHighPct && now.Sub(t.lastTerminate) >= PGConnsCooldown {
		idleOld := false
		for _, c := range r.Roles {
			if !c.Superuser && c.Idle > 0 && c.OldestIdleSeconds > PGConnsIdleSeconds {
				idleOld = true
			}
		}
		if idleOld {
			t.lastTerminate = now
			acts = append(acts, pgConnsAction{Kind: "terminate",
				Reason: fmt.Sprintf("%d van %d verbindingen in gebruik (%d%%)", r.Total, u, pct)})
		}
	}
	switch {
	case !t.alarmed && pct >= PGConnsAlarmPct:
		t.alarmed = true
		acts = append(acts, pgConnsAction{Kind: "alarm", Reason: fmt.Sprintf("%d van %d verbindingen in gebruik (%d%%)%s", r.Total, u, pct, topRoles(r))})
	case t.alarmed && pct < PGConnsClearPct:
		t.alarmed = false
		acts = append(acts, pgConnsAction{Kind: "resolved", Reason: fmt.Sprintf("%d van %d verbindingen in gebruik (%d%%)", r.Total, u, pct)})
	}
	return acts
}

func topRoles(r *protocol.DBPGConnsResult) string {
	out := ""
	for i, c := range r.Roles {
		if i == 3 {
			break
		}
		out += fmt.Sprintf("; %s %d (%d idle)", c.Role, c.Total, c.Idle)
	}
	return out
}

// CheckPGConns bekijkt elke PostgreSQL op een node met agentprotocol
// PGConnsSince of later.
func (s *Service) CheckPGConns(ctx context.Context) error {
	s.pgc.mu.Lock()
	if s.pgc.nodes == nil {
		s.pgc.nodes = map[uuid.UUID]*pgConnsTrack{}
	}
	s.pgc.mu.Unlock()
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id, coalesce(c.name, ''), coalesce(h.mode, 'auto')
		FROM db_servers d
		JOIN nodes n ON n.id = d.node_id
		JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		LEFT JOIN clusters c ON c.id = n.cluster_id
		LEFT JOIN db_selfheal h ON h.cluster_id = n.cluster_id
		WHERE d.engine = 'postgresql' AND a.protocol_version >= $1
		ORDER BY lower(n.hostname)`, protocol.PGConnsSince)
	if err != nil {
		return err
	}
	obs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pgConnsObs, error) {
		var o pgConnsObs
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
			if res, err := s.pgConnsCall(ctx, obs[i].NodeID, protocol.DBPGConnsRequest{Action: protocol.PGConnsInspect}); err == nil {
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
		s.pgc.mu.Lock()
		t := s.pgc.nodes[o.NodeID]
		if t == nil {
			t = &pgConnsTrack{}
			s.pgc.nodes[o.NodeID] = t
		}
		acts := pgConnsStep(t, o, now)
		s.pgc.mu.Unlock()
		for _, a := range acts {
			s.pgConnsDo(ctx, o, a)
		}
	}
	return nil
}

func (s *Service) pgConnsCall(ctx context.Context, node uuid.UUID, req protocol.DBPGConnsRequest) (*protocol.DBPGConnsResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	res, err := s.bus.DB(ctx, node, protocol.DBRequest{Op: protocol.DBPGConns, Engine: protocol.DBPostgreSQL, PGConns: &req})
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return res.PGConns, errors.New(res.Error)
	}
	return res.PGConns, nil
}

func (s *Service) pgConnsDo(ctx context.Context, o pgConnsObs, a pgConnsAction) {
	ev := func(action string, p map[string]any) {
		if s.Events == nil {
			return
		}
		p["hostname"], p["name"], p["reason"] = o.Hostname, o.Cluster, a.Reason
		if err := s.Events.Write(ctx, nil, events.Event{
			Actor: events.System(), SubjectType: "node", SubjectID: o.NodeID.String(), ClusterID: o.ClusterID, Action: action, Payload: p,
		}); err != nil {
			s.log.Warn("event schrijven mislukt", "action", action, "err", err)
		}
	}
	switch a.Kind {
	case "terminate":
		p := map[string]any{"idle_seconds": PGConnsIdleSeconds}
		res, err := s.pgConnsCall(ctx, o.NodeID, protocol.DBPGConnsRequest{Action: protocol.PGConnsTerminateIdle, MinIdleSeconds: PGConnsIdleSeconds})
		if err != nil {
			p["error"] = err.Error()
		} else if res != nil {
			p["terminated"] = res.Terminated
		}
		ev("cluster.database_conns_freed", p)
	case "role":
		p := map[string]any{"role": a.Role, "seconds": PGConnsRoleTimeout}
		if _, err := s.pgConnsCall(ctx, o.NodeID, protocol.DBPGConnsRequest{Action: protocol.PGConnsRoleTimeout, Role: a.Role, Seconds: PGConnsRoleTimeout}); err != nil {
			p["error"] = err.Error()
		}
		ev("cluster.database_conns_role_timeout", p)
	case "alarm":
		ev("cluster.database_conns_alarm", map[string]any{"mode": o.Mode})
	case "resolved":
		ev("cluster.database_conns_resolved", map[string]any{})
	}
}
