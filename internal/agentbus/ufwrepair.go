package agentbus

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// UFW-zelfherstel van de agent (incident 9/12): de agent stuurt zijn
// laatste herstel een dag lang mee in de heartbeat; de server schrijft er
// één event van per ID. node.ufw_repair_failed opent een probleem (ufw:
// <node>), node.ufw_repaired sluit het; beide gaan altijd naar ntfy.
const (
	EventUFWRepaired     = "node.ufw_repaired"
	EventUFWRepairFailed = "node.ufw_repair_failed"
)

// ufwSeen onthoudt per node het laatste ID dat al een event kreeg, zodat
// niet elke heartbeat de database vraagt.
type ufwSeen struct {
	mu   sync.Mutex
	last map[uuid.UUID]string
}

func (s *ufwSeen) seen(node uuid.UUID, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last[node] == id
}

func (s *ufwSeen) mark(node uuid.UUID, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		s.last = map[uuid.UUID]string{}
	}
	s.last[node] = id
}

// ufwRepairEvent schrijft het event van een herstel, één keer per ID.
func (b *Bus) ufwRepairEvent(ctx context.Context, nodeID uuid.UUID, r *protocol.UFWRepair) error {
	if r == nil || r.ID == "" || len(r.ID) > 40 || b.ufw.seen(nodeID, r.ID) {
		return nil
	}
	var exists bool
	if err := b.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE subject_type = 'node' AND subject_id = $1
		AND action IN ($2, $3) AND payload->>'repair_id' = $4)`, nodeID.String(), EventUFWRepaired, EventUFWRepairFailed, r.ID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		b.ufw.mark(nodeID, r.ID)
		return nil
	}
	ref, err := b.q.GetNodeRef(ctx, nodeID)
	if errors.Is(err, pgx.ErrNoRows) {
		b.ufw.mark(nodeID, r.ID)
		return nil
	}
	if err != nil {
		return err
	}
	action := EventUFWRepaired
	if !r.OK {
		action = EventUFWRepairFailed
	}
	missing := make([]string, 0, len(r.Missing))
	for _, m := range r.Missing {
		if len(missing) < 20 {
			missing = append(missing, limit(m, 40))
		}
	}
	p := map[string]any{
		"hostname": ref.Hostname, "repair_id": r.ID, "reason": limit(r.Reason, 200), "at": r.At,
		"open": r.Open, "missing": missing, "docker_restarted": r.DockerRestarted,
	}
	if r.Error != "" {
		p["error"] = limit(strings.TrimSpace(r.Error), 600)
	}
	if err := b.ev.Write(ctx, nil, events.Event{
		Actor: events.Actor{Type: store.ActorTypeAgent, ID: nodeID.String()}, SubjectType: "node",
		SubjectID: nodeID.String(), ClusterID: ref.ClusterID, Action: action, Payload: p,
	}); err != nil {
		return err
	}
	b.ufw.mark(nodeID, r.ID)
	return nil
}
