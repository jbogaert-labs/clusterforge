package databases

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
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// stuckState is wat CheckStuck tussen de rondes onthoudt.
type stuckState struct {
	mu     sync.Mutex
	tracks map[uuid.UUID]*stuckTrack
	// upgrading: groepen waar mariadb-upgrade nu loopt (één node tegelijk).
	upgrading map[string]bool
}

// SelfHealMode geeft de stand van een cluster: auto zonder rij.
func SelfHealMode(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, clusterID uuid.UUID) (string, error) {
	var mode string
	err := q.QueryRow(ctx, `SELECT mode FROM db_selfheal WHERE cluster_id = $1`, clusterID).Scan(&mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return SelfHealAuto, nil
	}
	return mode, err
}

// SetSelfHealMode zet de stand van een cluster, met een event.
func (s *Service) SetSelfHealMode(ctx context.Context, actor events.Actor, clusterID uuid.UUID, mode string) error {
	if mode != SelfHealAuto && mode != SelfHealNotify && mode != SelfHealOff {
		return fmt.Errorf("stand %q bestaat niet; kies auto, notify of off", mode)
	}
	var by *uuid.UUID
	if id, err := uuid.Parse(actor.ID); err == nil && actor.Type == store.ActorTypeUser {
		by = &id
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `SELECT name FROM clusters WHERE id = $1`, clusterID).Scan(&name); err != nil {
			return err
		}
		old, err := SelfHealMode(ctx, tx, clusterID)
		if err != nil {
			return err
		}
		if old == mode {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO db_selfheal (cluster_id, mode, updated_by) VALUES ($1, $2, $3)
			ON CONFLICT (cluster_id) DO UPDATE SET mode = excluded.mode, updated_by = excluded.updated_by, updated_at = now()`,
			clusterID, mode, by); err != nil {
			return err
		}
		if s.Events == nil {
			return nil
		}
		payload := map[string]any{"name": name, "mode": mode, "old": old}
		if actor.Type == store.ActorTypeSystem {
			payload["via"] = "cli"
		}
		return s.Events.Write(ctx, store.New(tx), events.Event{
			Actor: actor, SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
			Action: "cluster.db_selfheal_changed", Payload: payload,
		})
	})
}

// CheckStuck bekijkt elke MariaDB op een node met agentprotocol StuckSince
// of later, en grijpt in waar dat moet (stuck.go). Een node die niet
// antwoordt, slaat de ronde over.
func (s *Service) CheckStuck(ctx context.Context) error {
	s.stuck.mu.Lock()
	if s.stuck.tracks == nil {
		s.stuck.tracks, s.stuck.upgrading = map[uuid.UUID]*stuckTrack{}, map[string]bool{}
	}
	s.stuck.mu.Unlock()
	rows, err := s.pool.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id, coalesce(c.name, ''), coalesce(h.mode, 'auto'),
			n.cluster_id IS NOT NULL AND EXISTS (SELECT 1 FROM jobs j WHERE j.cluster_id = n.cluster_id AND j.status IN ('queued', 'running')),
			a.protocol_version, n.lifecycle IN ('maintenance', 'draining', 'decommissioned')
		FROM db_servers d
		JOIN nodes n ON n.id = d.node_id
		JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		LEFT JOIN clusters c ON c.id = n.cluster_id
		LEFT JOIN db_selfheal h ON h.cluster_id = n.cluster_id
		WHERE d.engine = 'mariadb' AND a.protocol_version >= $1
		ORDER BY lower(n.hostname)`, protocol.StuckSince)
	if err != nil {
		return err
	}
	obs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (stuckObs, error) {
		var o stuckObs
		var proto int32
		err := r.Scan(&o.NodeID, &o.Hostname, &o.ClusterID, &o.Cluster, &o.Mode, &o.Busy, &proto, &o.Maint)
		o.Proto = int(proto)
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
			if res, err := s.stuckCall(ctx, obs[i].NodeID, protocol.StuckInspect, 0, s.Timeout); err == nil && res != nil {
				obs[i].Res = res
			}
		})
	}
	wg.Wait()
	now := s.Now()
	for key, group := range stuckGroups(obs) {
		s.stuck.mu.Lock()
		acts := stuckStep(s.stuck.tracks, group, now)
		s.stuck.mu.Unlock()
		for _, a := range acts {
			s.stuckDo(ctx, a)
		}
		s.stuckUpkeep(ctx, key, group, now)
	}
	// Een MariaDB die gefaald is bij het starten (startstep.go).
	for _, o := range obs {
		if o.Res == nil {
			continue
		}
		s.stuck.mu.Lock()
		t := s.stuck.tracks[o.NodeID]
		if t == nil {
			t = &stuckTrack{}
			s.stuck.tracks[o.NodeID] = t
		}
		acts := startStep(t, o, now)
		s.stuck.mu.Unlock()
		for _, a := range acts {
			s.stuckDo(ctx, a)
		}
	}
	return nil
}

// stuckGroups deelt de nodes op per Galera-cluster (op wsrep_cluster_state_uuid);
// een losse MariaDB of een node die niet antwoordt is een groep op zich.
func stuckGroups(obs []stuckObs) map[string][]stuckObs {
	out := map[string][]stuckObs{}
	for _, o := range obs {
		key := "node:" + o.NodeID.String()
		if r := o.Res; r != nil && r.Galera && r.ClusterUUID != "" {
			key = "galera:" + r.ClusterUUID
		}
		out[key] = append(out[key], o)
	}
	return out
}

func (s *Service) stuckCall(ctx context.Context, node uuid.UUID, action string, thread int64, timeout time.Duration) (*protocol.DBStuckResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := s.bus.DB(ctx, node, protocol.DBRequest{Op: protocol.DBStuck, Stuck: &protocol.DBStuckRequest{Action: action, ThreadID: thread}})
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return res.Stuck, errors.New(res.Error)
	}
	return res.Stuck, nil
}

func (s *Service) stuckEvent(ctx context.Context, o stuckObs, action string, payload map[string]any) {
	if s.Events == nil {
		return
	}
	payload["hostname"], payload["name"] = o.Hostname, o.Cluster
	if err := s.Events.Write(ctx, nil, events.Event{
		Actor: events.System(), SubjectType: "node", SubjectID: o.NodeID.String(), ClusterID: o.ClusterID, Action: action, Payload: payload,
	}); err != nil {
		s.log.Warn("writing an event failed", "action", action, "err", err)
	}
}

// stuckDo voert een stap van stuckStep uit en zet hem in het logboek.
func (s *Service) stuckDo(ctx context.Context, a stuckAction) {
	o := a.Node
	switch a.Kind {
	case stuckDetected:
		s.stuckEvent(ctx, o, "cluster.database_stuck", map[string]any{"reason": a.Reason, "mode": o.Mode})
	case stuckKill:
		p := map[string]any{"reason": a.Reason, "thread": a.Thread.ID, "user": a.Thread.User, "seconds": a.Thread.Time,
			"state": a.Thread.State, "query": queryText(a.Thread.Info, 200)}
		if _, err := s.stuckCall(ctx, o.NodeID, protocol.StuckKill, a.Thread.ID, s.Timeout); err != nil {
			p["error"] = err.Error()
		}
		s.stuckEvent(ctx, o, "cluster.database_stuck_killed", p)
	case stuckRestart:
		// Een herstart met IST kan minuten duren: de bewaking wacht niet.
		s.stuckEvent(ctx, o, "cluster.database_stuck_restarted", map[string]any{"reason": a.Reason})
		go func(ctx context.Context) {
			if _, err := s.stuckCall(ctx, o.NodeID, protocol.StuckRestart, 0, protocol.StuckTimeout); err != nil {
				s.stuckEvent(ctx, o, "cluster.database_stuck_alarm", map[string]any{"reason": a.Reason + "; de herstart mislukte: " + err.Error()})
			}
		}(context.WithoutCancel(ctx))
	case stuckAlarm:
		s.stuckEvent(ctx, o, "cluster.database_stuck_alarm", map[string]any{"reason": a.Reason, "did": strings.Join(a.Did, ", ")})
	case stuckResolved:
		s.stuckEvent(ctx, o, "cluster.database_stuck_resolved", map[string]any{"reason": a.Reason, "did": strings.Join(a.Did, ", ")})
	case startDetected:
		s.stuckEvent(ctx, o, "cluster.database_start_failed", map[string]any{"reason": a.Reason, "cause": a.Cause, "cause_text": causeText(a.Cause), "mode": o.Mode})
	case startFix:
		// Starten kan met een SST minuten duren: de bewaking wacht niet.
		// Lukt het niet, dan ziet de volgende ronde de unit weer gefaald
		// en geeft alarm.
		go func(ctx context.Context) {
			p := map[string]any{"reason": a.Reason, "cause": a.Cause, "cause_text": causeText(a.Cause)}
			res, err := s.stuckCall(ctx, o.NodeID, protocol.StuckFixStart, 0, protocol.StuckTimeout)
			if res != nil {
				p["done"] = res.Done
			}
			if err != nil {
				p["error"] = err.Error()
			}
			s.stuckEvent(ctx, o, "cluster.database_start_fixed", p)
		}(context.WithoutCancel(ctx))
	case startAlarm:
		s.stuckEvent(ctx, o, "cluster.database_start_alarm", map[string]any{"reason": a.Reason, "cause": a.Cause, "cause_text": causeText(a.Cause)})
	case startResolved:
		s.stuckEvent(ctx, o, "cluster.database_start_resolved", map[string]any{"reason": a.Reason, "did": strings.Join(a.Did, ", ")})
	}
}

// stuckUpkeep zet de automatische mariadb-upgrade bij het starten uit en
// draait mariadb-upgrade zelf: na een start, op een Synced node, één node
// van een groep tegelijk, met een timeout. Alleen met de stand auto.
func (s *Service) stuckUpkeep(ctx context.Context, key string, group []stuckObs, now time.Time) {
	for _, o := range group {
		if o.Mode != SelfHealAuto || !o.running() {
			continue
		}
		s.stuck.mu.Lock()
		t := s.stuck.tracks[o.NodeID]
		dropIn := t != nil && o.Res.AutoUpgrade && !t.dropInTried
		if dropIn {
			t.dropInTried = true
		}
		root := t != nil && o.Res.RootDropIn && !t.rootTried && o.Proto >= protocol.StuckStartSince
		if root {
			t.rootTried = true
		}
		s.stuck.mu.Unlock()
		if root {
			// De regels met systemctl als root, voor de volgende start
			// (6/12): anders faalt MariaDB in een unprivileged LXC.
			p := map[string]any{"unit": o.Res.Unit}
			if res, err := s.stuckCall(ctx, o.NodeID, protocol.StuckRootDropIn, 0, s.Timeout); err != nil {
				p["error"] = err.Error()
			} else if res != nil {
				p["done"] = res.Done
			}
			s.stuckEvent(ctx, o, "cluster.database_root_dropin", p)
		}
		if !dropIn {
			continue
		}
		p := map[string]any{"unit": o.Res.Unit}
		if _, err := s.stuckCall(ctx, o.NodeID, protocol.StuckNoAutoUpgrade, 0, s.Timeout); err != nil {
			p["error"] = err.Error()
		}
		s.stuckEvent(ctx, o, "cluster.database_auto_upgrade_off", p)
	}
	s.stuck.mu.Lock()
	defer s.stuck.mu.Unlock()
	if s.stuck.upgrading[key] {
		return
	}
	// Niet terwijl een node van de groep vastzit of niet Synced is: de DDL
	// van mariadb-upgrade gaat bij Galera naar alle nodes.
	for _, o := range group {
		if t := s.stuck.tracks[o.NodeID]; !o.synced() || t != nil && !t.since.IsZero() {
			return
		}
	}
	for _, o := range group {
		t := s.stuck.tracks[o.NodeID]
		if !upgradeDue(t, o, now) {
			continue
		}
		t.upgradedStart = now.Add(-time.Duration(o.Res.UptimeSeconds) * time.Second)
		s.stuck.upgrading[key] = true
		go s.stuckUpgrade(context.WithoutCancel(ctx), key, o)
		return
	}
}

func (s *Service) stuckUpgrade(ctx context.Context, key string, o stuckObs) {
	defer func() {
		s.stuck.mu.Lock()
		delete(s.stuck.upgrading, key)
		s.stuck.mu.Unlock()
	}()
	res, err := s.stuckCall(ctx, o.NodeID, protocol.StuckUpgrade, 0, protocol.StuckTimeout)
	out := ""
	if res != nil {
		out = res.Output
	}
	if err != nil {
		s.stuckEvent(ctx, o, "cluster.database_upgrade_failed", map[string]any{"error": err.Error(), "output": out})
		return
	}
	// Niets te doen: geen event, behalve als de vorige keer mislukte: dan
	// verdwijnt die uit Wat moet ik doen (backlog 359).
	if strings.Contains(out, "already upgraded") || strings.Contains(out, "no need to run") {
		var last string
		_ = s.pool.QueryRow(ctx, `SELECT action FROM events WHERE subject_type = 'node' AND subject_id = $1
			AND action IN ('cluster.database_upgrade_ran', 'cluster.database_upgrade_failed') ORDER BY ts DESC, id DESC LIMIT 1`, o.NodeID.String()).Scan(&last)
		if last != "cluster.database_upgrade_failed" {
			return
		}
	}
	s.stuckEvent(ctx, o, "cluster.database_upgrade_ran", map[string]any{"output": out})
}

// StuckNode is een MariaDB-node die nu vastzit: sinds wanneer en waarom.
type StuckNode struct {
	Since  time.Time
	Reason string
}

// StuckNow geeft de nodes die nu vastzitten (backlog 356). Na een herstart
// van ClusterForge is de lijst leeg tot de bewaking ze opnieuw ziet.
func (s *Service) StuckNow() map[uuid.UUID]StuckNode {
	s.stuck.mu.Lock()
	defer s.stuck.mu.Unlock()
	out := map[uuid.UUID]StuckNode{}
	for id, t := range s.stuck.tracks {
		if !t.since.IsZero() {
			out[id] = StuckNode{Since: t.since, Reason: t.reason}
		}
	}
	return out
}

// SelfHealRow is een cluster met MariaDB en zijn stand (backlog 363).
type SelfHealRow struct {
	ID    uuid.UUID
	Slug  string
	Name  string
	Mode  string
	Nodes int
}

// SelfHealList geeft elk cluster met MariaDB en de stand van het
// zelfherstel, voor de CLI.
func (s *Service) SelfHealList(ctx context.Context) ([]SelfHealRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.slug, c.name, coalesce(h.mode, 'auto'), count(*)::int
		FROM db_servers d JOIN nodes n ON n.id = d.node_id JOIN clusters c ON c.id = n.cluster_id
		LEFT JOIN db_selfheal h ON h.cluster_id = c.id
		WHERE d.engine = 'mariadb' GROUP BY c.id, c.slug, c.name, h.mode ORDER BY lower(c.name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SelfHealRow, error) {
		var x SelfHealRow
		err := r.Scan(&x.ID, &x.Slug, &x.Name, &x.Mode, &x.Nodes)
		return x, err
	})
}

// ClusterBySlug zoekt een cluster op slug of naam (hoofdletters maken niet uit).
func (s *Service) ClusterBySlug(ctx context.Context, key string) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM clusters WHERE slug = $1 OR lower(name) = lower($1) ORDER BY slug = $1 DESC LIMIT 1`, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, fmt.Errorf("cluster %q niet gevonden", key)
	}
	return id, err
}
