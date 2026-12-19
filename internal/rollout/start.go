package rollout

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// startWait is hoe lang de taak wacht tot de agent van een gestarte node
// verbonden is.
var startWait = 5 * time.Minute

// startPoll is hoe vaak de taak kijkt of de agent er al is.
var startPoll = 5 * time.Second

// startOffline start de Proxmox-gast van een node die uit stond (keuze
// Eerst starten in het plan) en wacht tot zijn agent verbonden is. Staat de
// agent intussen al verbonden, dan gebeurt er niets.
func (s *Service) startOffline(ctx context.Context, st *jobs.Step, n *PlanNode) error {
	if s.connected(ctx, n) {
		st.Logf("%s is intussen verbonden; niets te starten", n.Hostname)
		return nil
	}
	if s.PVE == nil {
		return fmt.Errorf("%s staat uit en ClusterForge kan hem niet starten zonder Proxmox-koppeling; start hem zelf en probeer opnieuw", n.Hostname)
	}
	row, err := s.q.GetNode(ctx, n.NodeID)
	if err != nil {
		return err
	}
	if row.Node.ProxmoxID == nil || row.Node.PveVmid == nil {
		ok, why, err := s.PVE.LinkNode(ctx, n.NodeID)
		if err == nil && ok {
			row, err = s.q.GetNode(ctx, n.NodeID)
		}
		if err != nil || !ok || row.Node.ProxmoxID == nil || row.Node.PveVmid == nil {
			if err != nil {
				why = err.Error()
			}
			return fmt.Errorf("%s staat uit en heeft geen Proxmox-gast (%s); start hem zelf en probeer opnieuw", n.Hostname, why)
		}
	}
	host, _, g, err := s.PVE.FindGuest(ctx, *row.Node.ProxmoxID, int(*row.Node.PveVmid))
	if err != nil {
		return fmt.Errorf("de gast van %s is niet gevonden in Proxmox: %w", n.Hostname, err)
	}
	if g.Status != "running" {
		st.Logf("%s: %s %d starten", n.Hostname, guestWord(g.Type), g.VMID)
		res, err := s.PVE.Do(ctx, st, &memState{}, host, protocol.PVERun{Action: protocol.PVEStart, Type: g.Type, VMID: g.VMID}, "starten")
		if err != nil {
			return fmt.Errorf("%s starten mislukte: %w", n.Hostname, err)
		}
		if res.State != protocol.RunOK {
			return fmt.Errorf("%s starten mislukte: %s", n.Hostname, noderun.Describe(res))
		}
	} else {
		st.Logf("%s: %s %d draait al; wachten op de agent", n.Hostname, guestWord(g.Type), g.VMID)
	}
	deadline := time.Now().Add(startWait)
	for !s.connected(ctx, n) {
		if time.Now().After(deadline) {
			return fmt.Errorf("de agent op %s meldde zich niet binnen %s na het starten", n.Hostname, startWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(startPoll):
		}
	}
	st.Logf("%s is gestart en de agent is verbonden", n.Hostname)
	return nil
}

// connected zegt of de agent van n nu verbonden is.
func (s *Service) connected(ctx context.Context, n *PlanNode) bool {
	rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{NodeID: &n.NodeID})
	if err != nil || len(rows) == 0 {
		return false
	}
	err = nodeUsable(rows[0], ModeChange)
	var ce *ConflictError
	return err == nil || !errors.As(err, &ce) || ce.Code != "agent_offline"
}

// OfflineNode is een node van een cluster waarvan de agent niet verbonden
// is. CanStart: ClusterForge kent zijn Proxmox-gast en kan hem starten.
type OfflineNode struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	CanStart bool      `json:"can_start"`
}

// OfflineNodes geeft de nodes van een cluster waarvan de agent niet
// verbonden is, zodat het plan dat meteen toont in plaats van pas bij
// Toepassen.
func (s *Service) OfflineNodes(ctx context.Context, clusterID uuid.UUID) ([]OfflineNode, error) {
	rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{ClusterID: &clusterID})
	if err != nil {
		return nil, err
	}
	out := []OfflineNode{}
	for _, r := range rows {
		var ce *ConflictError
		if err := nodeUsable(r, ModeChange); err == nil || !errors.As(err, &ce) || ce.Code != "agent_offline" {
			continue
		}
		on := OfflineNode{NodeID: r.ID, Hostname: r.Hostname}
		if s.PVE != nil {
			if row, err := s.q.GetNode(ctx, r.ID); err == nil && row.Node.ProxmoxID != nil && row.Node.PveVmid != nil {
				on.CanStart = true
			}
		}
		out = append(out, on)
	}
	return out, nil
}
