package security

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// HA 6/12, punt 6: een bulkactie op de pagina Tools (AIDE, ClamAV, ... op
// ~60 nodes) startte 2/12 alles tegelijk; aideinit in alle CT's zette elke
// Proxmox-host op 100 % CPU en IO en ClusterForge viel weg. Zware acties
// gaan daarom via een wachtrij en ClusterForge start ze gespreid.
var (
	// QueueGlobal is hoeveel zware toolacties er tegelijk lopen.
	QueueGlobal = 5
	// QueuePerHost is hoeveel er tegelijk lopen op nodes van dezelfde
	// Proxmox-host.
	QueuePerHost = 2
	// QueueStartedGrace: zo lang telt een net gestarte actie als bezig, ook
	// als de agent nog niet meldde dat ze loopt.
	QueueStartedGrace = 3 * time.Minute
	// AIDENight is het venster (lokale uren, van-tot) waarin een AIDE-
	// basislijn (installeren of opnieuw) mag starten.
	AIDENight = [2]int{1, 6}
)

// queued zegt of een actie via de wachtrij gaat: alles behalve verwijderen
// en de stand vragen.
func queued(action string) bool {
	return action == protocol.ToolInstall || action == protocol.ToolRun || action == protocol.ToolBaseline
}

// aideInit: een AIDE-basislijn (aideinit) leest de hele schijf.
func aideInit(tool, action string) bool {
	return tool == protocol.ToolAIDE && (action == protocol.ToolInstall || action == protocol.ToolBaseline)
}

// QueuedError zegt dat een actie in de wachtrij staat; ze start zodra het
// kan.
type QueuedError struct{ Msg string }

func (e *QueuedError) Error() string { return e.Msg }

// enqueueTool zet een zware actie in de wachtrij en probeert meteen te
// starten wat kan.
func (s *Service) enqueueTool(ctx context.Context, actor events.Actor, n Node, tool, action string) error {
	var user *uuid.UUID
	if actor.Type == store.ActorTypeUser {
		if id, err := uuid.Parse(actor.ID); err == nil {
			user = &id
		}
	}
	var busy bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tool_queue WHERE node_id = $1 AND tool = $2 AND started_at IS NOT NULL)
    OR EXISTS (SELECT 1 FROM security_tools WHERE node_id = $1 AND tool = $2 AND running <> '')`, n.NodeID, tool).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrToolBusy
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO tool_queue (node_id, tool, action, requested_by) VALUES ($1, $2, $3, $4)
ON CONFLICT (node_id, tool) DO UPDATE SET action = EXCLUDED.action, requested_by = EXCLUDED.requested_by
WHERE tool_queue.started_at IS NULL`, n.NodeID, tool, action, user); err != nil {
		return err
	}
	s.event(ctx, actor, "node", n.NodeID.String(), n.ClusterID, "security.tool_queued", map[string]any{"hostname": n.Hostname, "tool": tool, "action": action})
	if err := s.dispatchTools(ctx); err != nil {
		s.log.Warn("wachtrij van de tools", "err", err)
	}
	return nil
}

type queueRow struct {
	node        uuid.UUID
	hostname    string
	tool        string
	action      string
	queuedAt    time.Time
	startedAt   *time.Time
	cluster     *uuid.UUID
	clusterSlug string
	host        string
	vip         bool
	online      bool
}

// queueKey is de Proxmox-host van een node, of de node zelf als ClusterForge
// de host niet kent.
func (r queueRow) hostKey() string {
	if r.host != "" {
		return "host:" + r.host
	}
	return "node:" + r.node.String()
}

// QueueEntry is een wachtende of net gestarte actie, voor de pagina Tools.
type QueueEntry struct {
	NodeID    uuid.UUID  `json:"node_id"`
	Hostname  string     `json:"hostname"`
	Tool      string     `json:"tool"`
	Action    string     `json:"action"`
	QueuedAt  time.Time  `json:"queued_at"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	Host      string     `json:"host,omitempty"`
	// Why zegt waarom een wachtende actie nog niet start.
	Why string `json:"why,omitempty"`
}

const queueSQL = `
SELECT q.node_id, n.hostname, q.tool, q.action, q.queued_at, q.started_at, n.cluster_id, coalesce(c.slug, ''),
       coalesce((SELECT r.pve_node FROM proxmox_resources r WHERE r.connection_id = n.proxmox_id AND r.vmid = n.pve_vmid
                 AND r.type IN ('qemu', 'lxc') LIMIT 1),
                -- De Proxmox-host zelf (bugs 7/12: AIDE op de host en in zijn CT's tegelijk).
                (SELECT f.facts -> 'proxmox' ->> 'node' FROM node_facts f WHERE f.node_id = n.id AND jsonb_typeof(f.facts -> 'proxmox') = 'object'),
                ''),
       EXISTS (SELECT 1 FROM vips v WHERE v.owner_node_id = n.id),
       s.heartbeat_at
FROM tool_queue q
JOIN nodes n ON n.id = q.node_id
LEFT JOIN clusters c ON c.id = n.cluster_id
LEFT JOIN node_status s ON s.node_id = n.id
ORDER BY q.queued_at, n.hostname`

func (s *Service) queueRows(ctx context.Context) ([]queueRow, error) {
	rows, err := s.pool.Query(ctx, queueSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []queueRow
	now := s.Now()
	for rows.Next() {
		var r queueRow
		var hb *time.Time
		if err := rows.Scan(&r.node, &r.hostname, &r.tool, &r.action, &r.queuedAt, &r.startedAt, &r.cluster, &r.clusterSlug, &r.host, &r.vip, &hb); err != nil {
			return nil, err
		}
		r.online = hb != nil && now.Sub(*hb) <= status.HeartbeatLate
		out = append(out, r)
	}
	return out, rows.Err()
}

// running zijn de tools die volgens de agents nu lopen, per node.
func (s *Service) runningTools(ctx context.Context) (map[uuid.UUID][]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT node_id, tool FROM security_tools WHERE running <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var id uuid.UUID
		var tool string
		if err := rows.Scan(&id, &tool); err != nil {
			return nil, err
		}
		out[id] = append(out[id], tool)
	}
	return out, rows.Err()
}

// plan beslist welke wachtende acties nu mogen starten, en waarom de rest
// wacht. busy zijn de acties die lopen (gestart of volgens de agent).
func (s *Service) planQueue(rows []queueRow, running map[uuid.UUID][]string, now time.Time) (start []queueRow, why map[[2]string]string, done []queueRow) {
	why = map[[2]string]string{}
	global := 0
	perHost := map[string]int{}
	aideHost := map[string]bool{}
	perCluster := map[uuid.UUID]int{}
	selfBusy := false
	count := func(r queueRow) {
		global++
		perHost[r.hostKey()]++
		if r.tool == protocol.ToolAIDE {
			aideHost[r.hostKey()] = true
		}
		if r.cluster != nil {
			perCluster[*r.cluster]++
		}
		if s.SelfCluster != "" && r.clusterSlug == s.SelfCluster {
			selfBusy = true
		}
	}
	var waiting []queueRow
	for _, r := range rows {
		if r.startedAt == nil {
			waiting = append(waiting, r)
			continue
		}
		if slices.Contains(running[r.node], r.tool) || now.Sub(*r.startedAt) < QueueStartedGrace {
			count(r)
			continue
		}
		done = append(done, r)
	}
	// Wat een agent zelf meldt en niet uit de wachtrij kwam (bv. een
	// eerdere actie), telt ook mee.
	inQueue := map[[2]string]bool{}
	for _, r := range rows {
		if r.startedAt != nil {
			inQueue[[2]string{r.node.String(), r.tool}] = true
		}
	}
	byNode := map[uuid.UUID]queueRow{}
	for _, r := range rows {
		byNode[r.node] = r
	}
	for id, tools := range running {
		for _, t := range tools {
			if inQueue[[2]string{id.String(), t}] {
				continue
			}
			r := byNode[id]
			r.node, r.tool = id, t
			count(r)
		}
	}
	self := func(r queueRow) bool { return s.SelfCluster != "" && r.clusterSlug == s.SelfCluster }
	// De nodes van ClusterForge zelf als laatste, en daarin de VIP-houder.
	slices.SortStableFunc(waiting, func(a, b queueRow) int {
		ka, kb := 0, 0
		if self(a) {
			ka = 1
			if a.vip {
				ka = 2
			}
		}
		if self(b) {
			kb = 1
			if b.vip {
				kb = 2
			}
		}
		return ka - kb
	})
	othersLeft := slices.ContainsFunc(rows, func(r queueRow) bool { return !self(r) && !slices.Contains(done, r) })
	hour := now.Local().Hour()
	night := hour >= AIDENight[0] && hour < AIDENight[1]
	for _, r := range waiting {
		key := [2]string{r.node.String(), r.tool}
		switch {
		case !r.online:
			why[key] = "node offline"
		case slices.Contains(running[r.node], r.tool):
			why[key] = "loopt al op deze node"
		case aideInit(r.tool, r.action) && !night:
			why[key] = fmt.Sprintf("AIDE-basislijn alleen 's nachts (%02d:00-%02d:00)", AIDENight[0], AIDENight[1])
		case r.tool == protocol.ToolAIDE && aideHost[r.hostKey()]:
			why[key] = "AIDE loopt al op deze Proxmox-host (één tegelijk)"
		case global >= QueueGlobal:
			why[key] = fmt.Sprintf("al %d acties bezig (hoogstens %d)", global, QueueGlobal)
		case perHost[r.hostKey()] >= QueuePerHost:
			why[key] = fmt.Sprintf("al %d acties op deze Proxmox-host (hoogstens %d)", perHost[r.hostKey()], QueuePerHost)
		case r.cluster != nil && perCluster[*r.cluster] >= 1:
			why[key] = "een andere node van dit cluster is bezig (één node per cluster)"
		case self(r) && (othersLeft || selfBusy):
			why[key] = "ClusterForge zelf komt als laatste, één node tegelijk"
		default:
			start = append(start, r)
			count(r)
			continue
		}
	}
	return start, why, done
}

// dispatchTools start wat uit de wachtrij nu mag starten.
func (s *Service) dispatchTools(ctx context.Context) error {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	rows, err := s.queueRows(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	running, err := s.runningTools(ctx)
	if err != nil {
		return err
	}
	// Een tool die intussen uit staat (7/12): de wachtende actie vervalt.
	offs, err := s.toolOffs(ctx)
	if err != nil {
		return err
	}
	kept := rows[:0]
	for _, r := range rows {
		if r.startedAt == nil && offReason(offs, r.tool, r.node, r.cluster) != "" {
			if _, err := s.pool.Exec(ctx, `DELETE FROM tool_queue WHERE node_id = $1 AND tool = $2 AND started_at IS NULL`, r.node, r.tool); err != nil {
				return err
			}
			continue
		}
		kept = append(kept, r)
	}
	rows = kept
	start, _, done := s.planQueue(rows, running, s.Now())
	for _, r := range done {
		if _, err := s.pool.Exec(ctx, `DELETE FROM tool_queue WHERE node_id = $1 AND tool = $2 AND started_at IS NOT NULL`, r.node, r.tool); err != nil {
			return err
		}
	}
	for _, r := range start {
		n, err := s.toolNode(ctx, r.node)
		if err != nil {
			// Offline of te oud: laten wachten.
			continue
		}
		err = s.toolRequest(ctx, n, &protocol.ToolsSpec{Action: r.action, Tool: r.tool})
		switch {
		case err != nil && strings.Contains(err.Error(), "al bezig"):
			// Telt bij de volgende ronde als lopend.
			_, _ = s.pool.Exec(ctx, `UPDATE tool_queue SET started_at = now() WHERE node_id = $1 AND tool = $2`, r.node, r.tool)
		case err != nil:
			s.log.Warn("tool uit de wachtrij starten mislukt", "node", r.hostname, "tool", r.tool, "action", r.action, "err", err)
			_, _ = s.pool.Exec(ctx, `DELETE FROM tool_queue WHERE node_id = $1 AND tool = $2`, r.node, r.tool)
			s.event(ctx, events.System(), "node", r.node.String(), r.cluster, "security.tool_failed", map[string]any{"hostname": r.hostname, "tool": r.tool, "action": r.action, "error": err.Error()})
		default:
			if _, err := s.pool.Exec(ctx, `UPDATE tool_queue SET started_at = now() WHERE node_id = $1 AND tool = $2`, r.node, r.tool); err != nil {
				return err
			}
			s.event(ctx, events.System(), "node", r.node.String(), r.cluster, "security.tool_"+r.action, map[string]any{"hostname": r.hostname, "tool": r.tool, "uit_wachtrij": true})
		}
	}
	return nil
}

// ToolQueue geeft de wachtrij met per wachtende actie de reden.
func (s *Service) ToolQueue(ctx context.Context) ([]QueueEntry, error) {
	rows, err := s.queueRows(ctx)
	if err != nil {
		return nil, err
	}
	running, err := s.runningTools(ctx)
	if err != nil {
		return nil, err
	}
	_, why, _ := s.planQueue(rows, running, s.Now())
	out := []QueueEntry{}
	for _, r := range rows {
		out = append(out, QueueEntry{NodeID: r.node, Hostname: r.hostname, Tool: r.tool, Action: r.action, QueuedAt: r.queuedAt,
			StartedAt: r.startedAt, Host: r.host, Why: why[[2]string{r.node.String(), r.tool}]})
	}
	return out, nil
}
