package monitor

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Agent items (step 16). Items of type agent that ClusterForge does not
// answer from its own data are read by the ClusterForge agent on the node:
// native Zabbix keys (proc.num, net.tcp.listen, vfs.file.*, ...) and the
// UserParameters of the Zabbix agent configuration there. This only runs
// for hosts that are a ClusterForge node and that ClusterForge checks
// itself (mode cf or both); in mode zabbix the Zabbix agent still reads
// them.

// AgentItemsFunc asks the agent of a node for a batch of keys.
type AgentItemsFunc func(ctx context.Context, node uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error)

// errAgentTooOld is what an item shows when the agent of its node does
// not answer item requests.
var errAgentTooOld = errors.New("agent te oud of offline (items vanaf agentprotocol 72); werk de agent bij")

// SetAgentItems gives the way to ask the agents for items.
func (s *Service) SetAgentItems(f AgentItemsFunc) { s.agentItems = f }

// agentItemsTimeout bounds one batch.
const agentItemsTimeout = 20 * time.Second

// collectAgent reads the due agent items through the agents, one batch per
// node, the nodes at the same time.
func (s *Service) collectAgent(ctx context.Context, cfg *engConfig, now time.Time) {
	if s.agentItems == nil {
		return
	}
	type job struct {
		h     *engHost
		key   string // as in the item: the values are kept under it
		query string // with the macros filled in
	}
	perNode := map[uuid.UUID][]job{}
	// noVIP: items about the VIP of a cluster that has none.
	var noVIP []job
	s.eng.mu.Lock()
	for _, h := range cfg.hosts {
		if h.nodeID == nil || h.mode == "zabbix" || h.isCluster {
			continue
		}
		for _, it := range cfg.items {
			if it.typ != "agent" || isBuiltin(it.typ, it.key) || !applies(h, it.templateID, it.hostID) {
				continue
			}
			ref := itemRef{h.id, it.key}
			if d, ok := s.eng.due[ref]; ok && now.Before(d) {
				continue
			}
			s.eng.due[ref] = now.Add(cfg.delay(h, it.delay))
			query := cfg.expandKey(h, it.key)
			if needsClusterVIP(query) {
				noVIP = append(noVIP, job{h, it.key, query})
				continue
			}
			perNode[*h.nodeID] = append(perNode[*h.nodeID], job{h, it.key, query})
		}
	}
	s.eng.mu.Unlock()
	for _, j := range noVIP {
		s.ingestNA(ctx, cfg, j.h, j.key, noClusterVIP, now, 0)
	}
	if len(perNode) == 0 {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	// Script items go one per request, with the time the script may take.
	for node, jobs := range perNode {
		var plain []job
		for _, j := range jobs {
			if name, _ := ParseKey(j.query); name != protocol.ScriptItemKey {
				plain = append(plain, j)
				continue
			}
			q, err := s.scriptQuery(ctx, j.query)
			if err != nil {
				s.ingestValue(ctx, cfg, j.h, j.key, "", err.Error(), now)
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(node uuid.UUID, j job, q protocol.ItemQuery) {
				defer wg.Done()
				defer func() { <-sem }()
				c, cancel := context.WithTimeout(ctx, time.Duration(q.Script.Timeout+10)*time.Second)
				res, err := s.agentItems(c, node, protocol.ItemsRequest{Items: []protocol.ItemQuery{q}})
				cancel()
				v, errText := "", ""
				switch {
				case err != nil:
					errText = agentItemsError(err).Error()
				case res.Error != "":
					errText = res.Error
				case len(res.Results) == 1:
					v, errText = res.Results[0].Value, scriptAgentError(res.Results[0].Error)
				default:
					errText = "geen antwoord voor dit item"
				}
				s.ingestValue(ctx, cfg, j.h, j.key, v, errText, now)
			}(node, j, q)
		}
		perNode[node] = plain
	}
	for node, jobs := range perNode {
		for start := 0; start < len(jobs); start += protocol.MaxItemsPerRequest {
			batch := jobs[start:min(start+protocol.MaxItemsPerRequest, len(jobs))]
			wg.Add(1)
			sem <- struct{}{}
			go func(node uuid.UUID, batch []job) {
				defer wg.Done()
				defer func() { <-sem }()
				req := protocol.ItemsRequest{}
				for _, j := range batch {
					req.Items = append(req.Items, protocol.ItemQuery{Key: j.query})
				}
				c, cancel := context.WithTimeout(ctx, agentItemsTimeout)
				res, err := s.agentItems(c, node, req)
				cancel()
				for i, j := range batch {
					if err == nil && res.Error == "" && i < len(res.Results) {
						if why := agentNA(j.query, res.Results[i]); why != "" {
							s.ingestNA(ctx, cfg, j.h, j.key, why, now, 0)
							continue
						}
					}
					v, errText := "", ""
					switch {
					case err != nil:
						errText = agentItemsError(err).Error()
						s.retrySoon(itemRef{j.h.id, j.key}, now)
					case res.Error != "":
						errText = res.Error
					case i < len(res.Results):
						v, errText = res.Results[i].Value, res.Results[i].Error
					default:
						errText = "geen antwoord voor dit item"
					}
					s.ingestValue(ctx, cfg, j.h, j.key, v, errText, now)
				}
			}(node, batch)
		}
	}
	wg.Wait()
}

// agentNA gives why an item of an agent does not apply to its node, or "".
// A key of ClusterForge itself that an older agent does not know yet counts
// too: the agent gets it with its next update.
func agentNA(key string, v protocol.ItemValue) string {
	switch {
	case v.NotApplicable:
		return v.Error
	case strings.HasPrefix(key, "cf.") && strings.Contains(v.Error, "niet ondersteund"):
		return "vraagt een nieuwere agent; werk de agent bij"
	}
	return ""
}

// agentItemsError explains a failed request; an agent that does not know
// the subject answers nothing at all, so no responders means too old or
// offline.
func agentItemsError(err error) error {
	if errors.Is(err, ErrAgentUnreachable) {
		return errAgentTooOld
	}
	return err
}

// ErrAgentUnreachable is what an AgentItemsFunc returns when no agent
// answers the subject. main maps agentbus.ErrAgentOffline to it.
var ErrAgentUnreachable = errors.New("agent onbereikbaar")
