package crowdsec

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Blocking by the real visitor address behind a CDN (see the agent,
// crowdsec_edge.go). The server turns it on or off, gives each node with
// Nginx Proxy Manager what may never be blocked, and keeps the outcome per
// node. A proxy host only gets "if ($cf_blocked) { return 403; }" once
// every running NPM node has the variable (EdgeReady).

// Intervals: a new own detection reaches NPM after at least EdgeOwnEvery,
// a change in the blocklists after EdgeListsEvery. Every reload of nginx
// keeps long streams on an old worker, so the large lists change rarely.
const (
	EdgeEvery      = time.Minute
	EdgeOwnEvery   = 2 * time.Minute
	EdgeListsEvery = 30 * time.Minute
)

// EdgeNode is the outcome on one node with Nginx Proxy Manager.
type EdgeNode struct {
	NodeID    uuid.UUID  `json:"node_id"`
	Hostname  string     `json:"hostname"`
	Online    bool       `json:"online"`
	Supported bool       `json:"supported"`
	State     string     `json:"state"`
	Detail    string     `json:"detail"`
	Ready     bool       `json:"ready"`
	Own       int        `json:"own"`
	Lists     int        `json:"lists"`
	Dropped   int        `json:"dropped"`
	WrittenAt *time.Time `json:"written_at"`
	CheckedAt *time.Time `json:"checked_at"`
}

// EdgeView is the state for the CrowdSec page.
type EdgeView struct {
	Enabled bool `json:"enabled"`
	// Ready: every running NPM node has the variable, so a proxy host
	// may use it.
	Ready  bool       `json:"ready"`
	Reason string     `json:"reason,omitempty"`
	Nodes  []EdgeNode `json:"nodes"`
}

func (s *Service) edgeNodes(ctx context.Context) ([]Node, error) {
	if s.IsNPM == nil {
		return nil, nil
	}
	all, err := s.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	var out []Node
	for _, n := range all {
		if s.IsNPM(ctx, n.NodeID) {
			out = append(out, n)
		}
	}
	return out, nil
}

// Edge gives the state of blocking by real visitor address.
func (s *Service) Edge(ctx context.Context) (EdgeView, error) {
	v := EdgeView{Nodes: []EdgeNode{}}
	if err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT edge_enabled FROM crowdsec_settings), false)`).Scan(&v.Enabled); err != nil {
		return v, err
	}
	nodes, err := s.edgeNodes(ctx)
	if err != nil {
		return v, err
	}
	for _, n := range nodes {
		e := EdgeNode{NodeID: n.NodeID, Hostname: n.Hostname, Online: n.Online, Supported: n.Protocol >= protocol.CrowdSecEdgeSince}
		var written, checked *time.Time
		err := s.pool.QueryRow(ctx, `SELECT state, detail, ready, own, lists, dropped, written_at, checked_at FROM crowdsec_edge_nodes WHERE node_id = $1`, n.NodeID).
			Scan(&e.State, &e.Detail, &e.Ready, &e.Own, &e.Lists, &e.Dropped, &written, &checked)
		if err == nil {
			e.WrittenAt, e.CheckedAt = written, checked
		}
		v.Nodes = append(v.Nodes, e)
	}
	v.Ready, v.Reason = edgeReady(v)
	return v, nil
}

// edgeReady says whether a proxy host may use $cf_blocked.
func edgeReady(v EdgeView) (bool, string) {
	if !v.Enabled {
		return false, "off"
	}
	if len(v.Nodes) == 0 {
		return false, "no_npm"
	}
	running := 0
	for _, n := range v.Nodes {
		if !n.Supported {
			return false, "agent_update"
		}
		if n.State == "skip" {
			continue
		}
		running++
		if !n.Ready {
			return false, "not_ready"
		}
	}
	if running == 0 {
		return false, "not_ready"
	}
	return true, ""
}

// EdgeReady is for the publishing: may a proxy host use $cf_blocked now?
func (s *Service) EdgeReady(ctx context.Context) (bool, string) {
	v, err := s.Edge(ctx)
	if err != nil {
		return false, err.Error()
	}
	return edgeReady(v)
}

// SetEdge turns blocking by real visitor address on or off. Off is the
// emergency switch: every NPM node empties its block file at once.
func (s *Service) SetEdge(ctx context.Context, actor events.Actor, userID *uuid.UUID, on bool) (EdgeView, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE crowdsec_settings SET edge_enabled = $1, updated_at = now(), updated_by = $2`, on, userID)
	if err != nil {
		return EdgeView{}, err
	}
	if tag.RowsAffected() == 0 {
		return EdgeView{}, errors.New("no CrowdSec settings yet")
	}
	s.event(ctx, actor, nil, "crowdsec.edge_changed", map[string]any{"enabled": on})
	s.EdgeTick(ctx)
	return s.Edge(ctx)
}

// edgeNever is what node n may never block: the whitelist (with the CDN
// ranges), the addresses of the own nodes and the special networks.
func (s *Service) edgeNever(ctx context.Context, n Node, whitelist []string) ([]string, error) {
	never := slices.Clone(s.whitelistFor(ctx, n, whitelist))
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT host(unnest(addresses)::inet) FROM node_status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		never = append(never, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	never = append(never, neverBlock...)
	slices.Sort(never)
	never = slices.Compact(never)
	var out []string
	for _, v := range never {
		if _, _, err := protocol.ListValue(v); err == nil {
			out = append(out, v)
		}
	}
	if len(out) > protocol.MaxCrowdSecEdgeNever {
		return nil, errors.New("too many addresses that may never be blocked")
	}
	return out, nil
}

// EdgeLoop keeps the block files up to date.
func (s *Service) EdgeLoop(ctx context.Context) {
	t := time.NewTicker(EdgeEvery)
	defer t.Stop()
	for {
		s.EdgeTick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// EdgeTick is one round over the NPM nodes.
func (s *Service) EdgeTick(ctx context.Context) {
	s.edgeMu.Lock()
	defer s.edgeMu.Unlock()
	set, err := s.Settings(ctx)
	if err != nil {
		return
	}
	var on bool
	_ = s.pool.QueryRow(ctx, `SELECT coalesce((SELECT edge_enabled FROM crowdsec_settings), false)`).Scan(&on)
	nodes, err := s.edgeNodes(ctx)
	if err != nil {
		s.log.Warn("crowdsec: NPM nodes for the block file", "err", err)
		return
	}
	for _, n := range nodes {
		var prev string
		_ = s.pool.QueryRow(ctx, `SELECT state FROM crowdsec_edge_nodes WHERE node_id = $1`, n.NodeID).Scan(&prev)
		if !on && (prev == "" || prev == "off") {
			continue // never on here, or already emptied
		}
		if !n.Online || n.Protocol < protocol.CrowdSecEdgeSince {
			if on {
				state, detail := "offline", "the agent is offline"
				if n.Online {
					state, detail = "agent_update", "update the agent of this node"
				}
				s.saveEdge(ctx, n.NodeID, protocol.CrowdSecEdgeResult{State: state, Detail: detail})
			}
			continue
		}
		req := protocol.CrowdSecEdge{Off: !on, OwnEvery: int(EdgeOwnEvery / time.Second), ListsEvery: int(EdgeListsEvery / time.Second)}
		if on {
			if req.Never, err = s.edgeNever(ctx, n, set.Whitelist); err != nil {
				s.saveEdge(ctx, n.NodeID, protocol.CrowdSecEdgeResult{State: "error", Detail: err.Error()})
				continue
			}
		}
		res, err := s.request(ctx, n, protocol.CrowdSecRequest{Op: protocol.CrowdSecOpEdge, Edge: &req})
		r := protocol.CrowdSecEdgeResult{}
		switch {
		case err != nil:
			r = protocol.CrowdSecEdgeResult{State: "error", Detail: err.Error()}
		case res.Edge != nil:
			r = *res.Edge
		}
		if !on && r.State == "ok" {
			r.State = "off"
		}
		if r.State == "error" && prev != "error" {
			s.event(ctx, events.System(), &n, "crowdsec.edge_failed", map[string]any{"error": r.Detail})
		}
		s.saveEdge(ctx, n.NodeID, r)
	}
}

func (s *Service) saveEdge(ctx context.Context, node uuid.UUID, r protocol.CrowdSecEdgeResult) {
	var written *time.Time
	if !r.WrittenAt.IsZero() {
		written = &r.WrittenAt
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO crowdsec_edge_nodes (node_id, state, detail, ready, own, lists, dropped, written_at, checked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (node_id) DO UPDATE SET state = $2, detail = $3, ready = $4, own = $5, lists = $6, dropped = $7,
			written_at = coalesce($8, crowdsec_edge_nodes.written_at), checked_at = now()`,
		node, r.State, r.Detail, r.Ready, r.Own, r.Lists, r.Dropped, written); err != nil {
		s.log.Warn("crowdsec: saving the block file state", "err", err)
	}
}
