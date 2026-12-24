package monitor

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The lightweight monitoring agent (cf-monagent), for machines without the
// ClusterForge agent such as Windows servers and desktops. The host gets a
// key; with it the agent fetches the agent items of its host (keys with the
// macros filled in, approved scripts included) and sends the values back
// over HTTPS. The engine treats them like values read through a node agent:
// preprocessing, dependent items, triggers and discovery all apply.

const (
	EventAgentKeyCreated = "monitor.agent_key_created"
	EventAgentKeyDeleted = "monitor.agent_key_deleted"
)

// TemplateWindows is the shipped template for the Windows monitoring agent.
const TemplateWindows = "ClusterForge Windows"

// monAgentRefresh is how often the agent fetches its items again.
const monAgentRefresh = 60

// monAgentMinInterval is the shortest interval the agent reads a key at.
const monAgentMinInterval = 10

// AgentKey is the key of a host for the monitoring agent, without the key
// itself: that is shown once, when it is made.
type AgentKey struct {
	HostID       uuid.UUID  `json:"host_id"`
	Hint         string     `json:"hint"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	LastSeen     *time.Time `json:"last_seen"`
	LastAddress  string     `json:"last_address"`
	AgentVersion string     `json:"agent_version"`
	OS           string     `json:"os"`
	Hostname     string     `json:"hostname"`
}

// NewAgentKey is a key that was just made, with the key in full.
type NewAgentKey struct {
	AgentKey
	Key string `json:"key"`
}

func agentKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// AgentKeyOf gives the key of a host, or nil when it has none.
func (s *Service) AgentKeyOf(ctx context.Context, hostID uuid.UUID) (*AgentKey, error) {
	var k AgentKey
	err := s.pool.QueryRow(ctx, `SELECT host_id, key_hint, created_by, created_at, last_seen_at, last_address, agent_version, os, hostname
		FROM mon_agent_keys WHERE host_id = $1`, hostID).
		Scan(&k.HostID, &k.Hint, &k.CreatedBy, &k.CreatedAt, &k.LastSeen, &k.LastAddress, &k.AgentVersion, &k.OS, &k.Hostname)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

// CreateAgentKey makes a new key for a host; an older key stops working.
// Only hosts without the ClusterForge agent can have one.
func (s *Service) CreateAgentKey(ctx context.Context, actor events.Actor, hostID uuid.UUID) (NewAgentKey, error) {
	h, err := s.host(ctx, hostID)
	if err != nil {
		return NewAgentKey{}, err
	}
	if h.NodeID != nil {
		return NewAgentKey{}, invalid("deze host heeft de ClusterForge-agent al; de monitoringagent is voor machines zonder")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return NewAgentKey{}, err
	}
	key := protocol.MonAgentKeyPrefix + base64.RawURLEncoding.EncodeToString(buf)
	hint := key[:len(protocol.MonAgentKeyPrefix)+4] + "…"
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_agent_keys (host_id, key_hash, key_hint, created_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT (host_id) DO UPDATE SET key_hash = $2, key_hint = $3, created_by = $4, created_at = now(),
		last_seen_at = NULL, last_address = '', agent_version = '', os = '', hostname = ''`,
		hostID, agentKeyHash(key), hint, actor.ID); err != nil {
		return NewAgentKey{}, err
	}
	s.audit(ctx, actor, "mon_host", hostID, EventAgentKeyCreated, map[string]any{"host": h.Name})
	s.dropTrapConfig()
	k, err := s.AgentKeyOf(ctx, hostID)
	if err != nil || k == nil {
		return NewAgentKey{}, errors.Join(err, ErrNotFound)
	}
	return NewAgentKey{AgentKey: *k, Key: key}, nil
}

// DeleteAgentKey takes the key of a host away; its agent can no longer
// sign in.
func (s *Service) DeleteAgentKey(ctx context.Context, actor events.Actor, hostID uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM mon_agent_keys WHERE host_id = $1`, hostID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.audit(ctx, actor, "mon_host", hostID, EventAgentKeyDeleted, nil)
	s.dropTrapConfig()
	return nil
}

// ErrBadAgentKey is a key that is not known.
var ErrBadAgentKey = errors.New("onbekende of ingetrokken sleutel van de monitoringagent")

// AgentKeyHost gives the host of a key.
func (s *Service) AgentKeyHost(ctx context.Context, key string) (uuid.UUID, error) {
	var id uuid.UUID
	if !strings.HasPrefix(key, protocol.MonAgentKeyPrefix) || len(key) > 128 {
		return id, ErrBadAgentKey
	}
	err := s.pool.QueryRow(ctx, `SELECT k.host_id FROM mon_agent_keys k JOIN mon_hosts h ON h.id = k.host_id
		WHERE k.key_hash = $1 AND h.enabled`, agentKeyHash(key)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, ErrBadAgentKey
	}
	return id, err
}

// dropTrapConfig makes the next sent value load the configuration again.
func (s *Service) dropTrapConfig() {
	s.eng.mu.Lock()
	s.eng.trapCfg = nil
	s.eng.mu.Unlock()
}

// monAgentHost finds the host in the configuration.
func (s *Service) monAgentHost(ctx context.Context, hostID uuid.UUID) (*engConfig, *engHost, error) {
	cfg, err := s.trapConfig(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range cfg.hosts {
		if h.id == hostID && !h.isCluster {
			if !h.monAgent {
				// The key was made after the configuration was cached.
				s.dropTrapConfig()
				if cfg, err = s.trapConfig(ctx); err != nil {
					return nil, nil, err
				}
				return s.findMonAgentHost(cfg, hostID)
			}
			return cfg, h, nil
		}
	}
	return nil, nil, ErrBadAgentKey
}

func (s *Service) findMonAgentHost(cfg *engConfig, hostID uuid.UUID) (*engConfig, *engHost, error) {
	for _, h := range cfg.hosts {
		if h.id == hostID && h.monAgent {
			return cfg, h, nil
		}
	}
	return nil, nil, ErrBadAgentKey
}

// MonAgentConfig gives the keys the monitoring agent of a host reads: the
// agent items that ClusterForge does not answer itself, and the discovery
// rules of type agent. In mode zabbix it reads nothing.
func (s *Service) MonAgentConfig(ctx context.Context, hostID uuid.UUID) (protocol.MonAgentConfig, error) {
	out := protocol.MonAgentConfig{Refresh: monAgentRefresh, Items: []protocol.MonAgentItem{}}
	cfg, h, err := s.monAgentHost(ctx, hostID)
	if err != nil {
		return out, err
	}
	out.Host = h.name
	if h.mode == "zabbix" {
		return out, nil
	}
	interval := func(d string) int {
		return max(int(cfg.delay(h, d).Seconds()), monAgentMinInterval)
	}
	now := time.Now()
	for _, it := range cfg.hostItems(h).byKey {
		if it.typ != "agent" || isBuiltin(it.typ, it.key) {
			continue
		}
		mi := protocol.MonAgentItem{ID: it.key, Key: cfg.expandKey(h, it.key), Interval: interval(it.delay)}
		if needsClusterVIP(mi.Key) {
			// A host outside a cluster has no VIP to ask.
			s.ingestNA(ctx, cfg, h, it.key, noClusterVIP, now, 0)
			continue
		}
		if name, _ := ParseKey(mi.Key); name == protocol.ScriptItemKey {
			q, err := s.scriptQuery(ctx, mi.Key)
			if err != nil {
				s.ingestValue(ctx, cfg, h, it.key, "", err.Error(), now)
				continue
			}
			mi.Script = q.Script
		}
		out.Items = append(out.Items, mi)
	}
	for _, r := range cfg.rules {
		if r.Type != "agent" || !applies(h, r.TemplateID, r.HostID) {
			continue
		}
		out.Items = append(out.Items, protocol.MonAgentItem{ID: lldDueKey(r.ID), Key: cfg.expandKey(h, r.Key), Interval: interval(r.Delay)})
	}
	return out, nil
}

// MonAgentValues keeps the values the monitoring agent of a host sent.
func (s *Service) MonAgentValues(ctx context.Context, hostID uuid.UUID, address string, in protocol.MonAgentValues) (protocol.MonAgentResult, error) {
	res := protocol.MonAgentResult{}
	if len(in.Values) > protocol.MaxMonAgentValues {
		return res, invalid("hoogstens %d waarden per keer", protocol.MaxMonAgentValues)
	}
	cfg, h, err := s.monAgentHost(ctx, hostID)
	if err != nil {
		return res, err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE mon_agent_keys SET last_seen_at = now(), last_address = $2, agent_version = $3, os = $4, hostname = $5
		WHERE host_id = $1`, hostID, clip(address, 64), clip(in.Version, 64), clip(in.OS, 128), clip(in.Hostname, 128))
	ctx, save := s.batchValues(ctx)
	defer save()
	hi := cfg.hostItems(h)
	now := time.Now()
	fail := func(v protocol.MonAgentValue, why string) {
		res.Rejected++
		if len(res.Errors) < 20 {
			res.Errors = append(res.Errors, v.ID+": "+why)
		}
	}
	for _, v := range in.Values {
		at := now
		if v.Clock > 0 {
			at = time.Unix(v.Clock, 0)
			if at.After(now.Add(trapFuture)) {
				fail(v, "tijd ligt in de toekomst")
				continue
			}
		}
		if len(v.Value) > maxTrapValue || len(v.Error) > maxTrapValue {
			fail(v, "waarde te lang")
			continue
		}
		if rest, ok := strings.CutPrefix(v.ID, "lld:"); ok {
			id, err := uuid.Parse(rest)
			if err != nil || !s.monAgentRule(cfg, h, id) {
				fail(v, "geen ontdekkingsregel van deze host")
				continue
			}
			s.eng.mu.Lock()
			if s.eng.lldSent == nil {
				s.eng.lldSent = map[itemRef]sentValue{}
			}
			s.eng.lldSent[itemRef{h.id, v.ID}] = sentValue{at: at, value: v.Value, err: v.Error}
			s.eng.mu.Unlock()
			res.Accepted++
			continue
		}
		it := hi.byKey[v.ID]
		if it == nil || it.typ != "agent" || isBuiltin(it.typ, it.key) {
			fail(v, "geen agent-item van deze host")
			continue
		}
		s.ingestValue(ctx, cfg, h, v.ID, v.Value, v.Error, at)
		res.Accepted++
	}
	return res, nil
}

func (s *Service) monAgentRule(cfg *engConfig, h *engHost, id uuid.UUID) bool {
	for _, r := range cfg.rules {
		if r.ID == id && r.Type == "agent" && applies(h, r.TemplateID, r.HostID) {
			return true
		}
	}
	return false
}

// sentDiscovery gives the discovery value the monitoring agent sent for a
// rule, once: errNoNewValue until a newer one comes in.
func (s *Service) sentDiscovery(hostID, ruleID uuid.UUID) (string, error) {
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	key := lldDueKey(ruleID)
	v, ok := s.eng.lldSent[itemRef{hostID, key}]
	seenRef := itemRef{hostID, "lldsent:" + ruleID.String()}
	if !ok || !v.at.After(s.eng.due[seenRef]) {
		return "", errNoNewValue
	}
	s.eng.due[seenRef] = v.at
	if v.err != "" {
		return "", errors.New(v.err)
	}
	return v.value, nil
}

// sentValue is a discovery value the monitoring agent sent.
type sentValue struct {
	at         time.Time
	value, err string
}

// clip shortens what an agent says about itself.
func clip(v string, n int) string {
	return textcut.At(strings.TrimSpace(v), n)
}

func init() {
	const c = "clusterforge"
	addBuiltin("cf.monagent.age", "cf.monagent.age", c, "Seconden sinds de monitoringagent van de host (Windows) zich meldde", "s", "float",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			k, err := r.s.AgentKeyOf(r.ctx, h.id)
			switch {
			case err != nil:
				return "", err
			case k == nil:
				return "", errors.New("deze host heeft geen sleutel voor de monitoringagent")
			case k.LastSeen == nil:
				// Never seen: as old as the key, so a key that was never
				// used raises the problem too.
				return strconv.FormatFloat(r.now.Sub(k.CreatedAt).Seconds(), 'f', 0, 64), nil
			}
			return strconv.FormatFloat(max(r.now.Sub(*k.LastSeen).Seconds(), 0), 'f', 0, 64), nil
		})
	addBuiltin("cf.monagent.version", "cf.monagent.version", c, "Versie van de monitoringagent van de host", "", "char",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			k, err := r.s.AgentKeyOf(r.ctx, h.id)
			if err != nil || k == nil {
				return "", errors.Join(err, errors.New("deze host heeft geen sleutel voor de monitoringagent"))
			}
			return k.AgentVersion, nil
		})
}
