package monitor

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Outside watch: nodes that are not part of ClusterForge itself look every
// half minute whether it answers, and send the alarm themselves when it
// does not. This is the server side: which nodes keep watch, their
// configuration (kept up to date from the engine loop) and their status.
// What the nodes do is in internal/agent/watch.go.

// Watch events.
const (
	EventWatchSaved  = "monitor.watch_saved"
	EventWatchTested = "monitor.watch_tested"
)

const (
	watchKey      = "watch"
	watchSyncEach = time.Minute
	// watchFresh: a node that answered this recently counts as watching.
	watchFresh = 10 * time.Minute
	// engineStalled: without a round this long the monitoring stands still.
	engineStalled = 5 * time.Minute
	maxWatchNodes = 10
)

// WatchSettings are the settings of the outside watch.
type WatchSettings struct {
	AfterMinutes  int `json:"after_minutes"`
	RepeatMinutes int `json:"repeat_minutes"`
	// Channels are notification channel ids; empty is every channel.
	Channels []string `json:"channels"`
}

// DefaultWatchSettings are used until someone saves others.
var DefaultWatchSettings = WatchSettings{AfterMinutes: 5, RepeatMinutes: 60, Channels: []string{}}

// WatchNode is a node that keeps watch.
type WatchNode struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	// Current: the node has the configuration of now.
	Current   bool                  `json:"current"`
	Status    *protocol.WatchStatus `json:"status"`
	AnswerAt  *time.Time            `json:"answer_at"`
	Error     string                `json:"error"`
	PVEHost   string                `json:"pve_host"`
	SameHost  bool                  `json:"same_host"`
	lastHash  string
	isRemoved bool
}

// WatchCandidate is a node that can keep watch.
type WatchCandidate struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	PVEHost  string    `json:"pve_host"`
	// SameHost: runs on a Proxmox host that also carries ClusterForge.
	SameHost bool `json:"same_host"`
	// TooOld: the agent does not know the watch yet.
	TooOld bool `json:"too_old"`
}

// Watch is the settings with the nodes.
type Watch struct {
	Settings   WatchSettings    `json:"settings"`
	Nodes      []WatchNode      `json:"nodes"`
	Candidates []WatchCandidate `json:"candidates"`
	// Skipped are chosen channels that cannot be used: they need
	// ClusterForge itself to send.
	Skipped []string `json:"skipped"`
	// Error says why there is no configuration to give the nodes.
	Error string `json:"error"`
}

// WatchInput is what an administrator saves.
type WatchInput struct {
	WatchSettings
	Nodes []uuid.UUID `json:"nodes"`
}

// WatchAgentFunc asks the agent of a node about its watch.
type WatchAgentFunc func(ctx context.Context, node uuid.UUID, req protocol.WatchRequest) (protocol.WatchResponse, error)

// WatchMessagesFunc makes the ready-made messages for the channels
// (notify.Service.WatchMessages).
type WatchMessagesFunc func(ctx context.Context, channels []string) (protocol.WatchConfig, []string, error)

// SetWatch gives the way to the agents and the messages, and the slug of
// the cluster ClusterForge itself runs on ("" when it is not a cluster).
func (s *Service) SetWatch(ask WatchAgentFunc, messages WatchMessagesFunc, selfCluster string) {
	s.watchAsk, s.watchMessages, s.selfCluster = ask, messages, selfCluster
}

func (s *Service) watchSettings(ctx context.Context) (WatchSettings, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, watchKey).Scan(&raw)
	st := DefaultWatchSettings
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	unjs(raw, &st)
	if st.Channels == nil {
		st.Channels = []string{}
	}
	return st, nil
}

// watchConfig makes the configuration for the nodes.
func (s *Service) watchConfig(ctx context.Context, st WatchSettings) (*protocol.WatchConfig, []string, error) {
	if s.watchMessages == nil {
		return nil, nil, invalid("meldingen zijn niet beschikbaar")
	}
	cfg, skipped, err := s.watchMessages(ctx, st.Channels)
	if err != nil {
		return nil, skipped, err
	}
	if len(cfg.Down) == 0 {
		return nil, skipped, invalid("geen kanaal dat een node zelf kan gebruiken: voeg bij Meldingen ntfy, Telegram, Discord of een ander kanaal dan mail toe")
	}
	cfg.AfterMinutes, cfg.RepeatMinutes = st.AfterMinutes, st.RepeatMinutes
	return &cfg, skipped, nil
}

// watchNodeSelect gives the nodes with their Proxmox host, and which of
// them (or of those hosts) carry ClusterForge itself.
const watchNodeSelect = `WITH own AS (
		SELECT n.id FROM nodes n JOIN clusters c ON c.id = n.cluster_id WHERE $1 <> '' AND c.slug = $1
		UNION SELECT n.id FROM nodes n JOIN mon_proxies p ON lower(p.hostname) = lower(n.hostname) WHERE $1 = ''
	), host AS (
		SELECT n.id, coalesce((SELECT r.pve_node FROM proxmox_resources r WHERE r.connection_id = n.proxmox_id AND r.vmid = n.pve_vmid LIMIT 1), '') AS pve FROM nodes n
	)
	SELECT n.id, n.hostname, h.pve, h.pve <> '' AND h.pve IN (SELECT o.pve FROM host o WHERE o.id IN (SELECT id FROM own)) AS same,
		coalesce(a.protocol_version, 0), n.id IN (SELECT id FROM own),
		w.node_id IS NOT NULL, coalesce(w.removed, false), coalesce(w.hash, ''), w.status, w.answer_at, coalesce(w.error, '')
	FROM nodes n JOIN host h ON h.id = n.id
	LEFT JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
	LEFT JOIN mon_watch_nodes w ON w.node_id = n.id
	WHERE (n.lifecycle::text <> 'decommissioned' AND a.id IS NOT NULL) OR w.node_id IS NOT NULL
	ORDER BY lower(n.hostname)`

func (s *Service) watchNodes(ctx context.Context) (nodes []WatchNode, cands []WatchCandidate, own map[uuid.UUID]bool, err error) {
	own = map[uuid.UUID]bool{}
	rows, err := s.pool.Query(ctx, watchNodeSelect, s.selfCluster)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n WatchNode
		var proto int
		var isOwn, watches bool
		var status []byte
		if err := rows.Scan(&n.NodeID, &n.Hostname, &n.PVEHost, &n.SameHost, &proto, &isOwn, &watches, &n.isRemoved, &n.lastHash, &status, &n.AnswerAt, &n.Error); err != nil {
			return nil, nil, nil, err
		}
		if len(status) > 0 {
			n.Status = &protocol.WatchStatus{}
			unjs(status, n.Status)
		}
		if isOwn {
			own[n.NodeID] = true
		} else {
			cands = append(cands, WatchCandidate{NodeID: n.NodeID, Hostname: n.Hostname, PVEHost: n.PVEHost, SameHost: n.SameHost, TooOld: proto < protocol.WatchSince})
		}
		if watches {
			nodes = append(nodes, n)
		}
	}
	return nodes, cands, own, rows.Err()
}

// Watch gives the outside watch for its page.
func (s *Service) Watch(ctx context.Context) (Watch, error) {
	out := Watch{Nodes: []WatchNode{}, Candidates: []WatchCandidate{}, Skipped: []string{}}
	var err error
	if out.Settings, err = s.watchSettings(ctx); err != nil {
		return out, err
	}
	nodes, cands, _, err := s.watchNodes(ctx)
	if err != nil {
		return out, err
	}
	cfg, skipped, err := s.watchConfig(ctx, out.Settings)
	if err != nil {
		out.Error = err.Error()
	}
	if skipped != nil {
		out.Skipped = skipped
	}
	if cands != nil {
		out.Candidates = cands
	}
	for _, n := range nodes {
		if n.isRemoved {
			continue
		}
		n.Current = cfg != nil && n.lastHash == cfg.Hash()
		out.Nodes = append(out.Nodes, n)
	}
	return out, nil
}

// SaveWatch changes the settings and the nodes that keep watch, and tells
// the nodes at once.
func (s *Service) SaveWatch(ctx context.Context, actor events.Actor, in WatchInput) (Watch, error) {
	if in.AfterMinutes < 2 || in.AfterMinutes > 60 {
		return Watch{}, invalid("alarm na: 2 tot 60 minuten")
	}
	if in.RepeatMinutes != 0 && (in.RepeatMinutes < 15 || in.RepeatMinutes > 1440) {
		return Watch{}, invalid("herhalen: 0 (uit) of 15 tot 1440 minuten")
	}
	if len(in.Nodes) > maxWatchNodes {
		return Watch{}, invalid("hoogstens %d nodes houden de wacht", maxWatchNodes)
	}
	in.Channels = dedupStrings(in.Channels)
	if in.Channels == nil {
		in.Channels = []string{}
	}
	if len(in.Nodes) > 0 {
		if _, _, err := s.watchConfig(ctx, in.WatchSettings); err != nil {
			return Watch{}, err
		}
	}
	have, cands, own, err := s.watchNodes(ctx)
	if err != nil {
		return Watch{}, err
	}
	names := []string{}
	for _, id := range in.Nodes {
		if own[id] {
			return Watch{}, invalid("een node van ClusterForge zelf kan niet de wacht houden: ligt ClusterForge plat, dan ligt hij vaak mee plat")
		}
		i := slices.IndexFunc(cands, func(c WatchCandidate) bool { return c.NodeID == id })
		if i < 0 {
			return Watch{}, ErrNotFound
		}
		keeps := slices.ContainsFunc(have, func(n WatchNode) bool { return n.NodeID == id && !n.isRemoved })
		if cands[i].TooOld && !keeps {
			return Watch{}, invalid("de agent van %s is te oud (wacht houden vanaf agentprotocol %d); werk hem bij", cands[i].Hostname, protocol.WatchSince)
		}
		names = append(names, cands[i].Hostname)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Watch{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		watchKey, js(in.WatchSettings)); err != nil {
		return Watch{}, err
	}
	// A removed node stays until its agent confirmed that it stopped.
	if _, err := tx.Exec(ctx, `UPDATE mon_watch_nodes SET removed = true WHERE NOT node_id = ANY($1)`, in.Nodes); err != nil {
		return Watch{}, err
	}
	for _, id := range in.Nodes {
		if _, err := tx.Exec(ctx, `INSERT INTO mon_watch_nodes (node_id) VALUES ($1) ON CONFLICT (node_id) DO UPDATE SET removed = false`, id); err != nil {
			return Watch{}, dbErr(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Watch{}, err
	}
	s.auditName(ctx, actor, "mon_settings", watchKey, EventWatchSaved, map[string]any{"nodes": names, "after_minutes": in.AfterMinutes, "repeat_minutes": in.RepeatMinutes})
	if err := s.SyncWatch(ctx); err != nil {
		s.log.Warn("monitoring: wacht buiten ClusterForge bijwerken mislukt", "err", err)
	}
	return s.Watch(ctx)
}

// SyncWatch brings every node up to date and reads its status.
func (s *Service) SyncWatch(ctx context.Context) error {
	if s.watchAsk == nil {
		return nil
	}
	nodes, _, _, err := s.watchNodes(ctx)
	if err != nil || len(nodes) == 0 {
		return err
	}
	st, err := s.watchSettings(ctx)
	if err != nil {
		return err
	}
	cfg, _, cfgErr := s.watchConfig(ctx, st)
	done := make(chan error, len(nodes))
	for _, n := range nodes {
		go func() { done <- s.syncWatchNode(ctx, n, cfg, cfgErr) }()
	}
	var errs []error
	for range nodes {
		errs = append(errs, <-done)
	}
	return errors.Join(errs...)
}

func (s *Service) syncWatchNode(ctx context.Context, n WatchNode, cfg *protocol.WatchConfig, cfgErr error) error {
	ask := func(req protocol.WatchRequest) (protocol.WatchResponse, error) {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		r, err := s.watchAsk(c, n.NodeID, req)
		if err == nil && r.Error != "" {
			err = errors.New(r.Error)
		}
		return r, err
	}
	if n.isRemoved {
		if _, err := ask(protocol.WatchRequest{Op: protocol.WatchOpClear}); err != nil {
			return nil // offline: the next round tries again
		}
		_, err := s.pool.Exec(ctx, `DELETE FROM mon_watch_nodes WHERE node_id = $1 AND removed`, n.NodeID)
		return err
	}
	res, err := ask(protocol.WatchRequest{Op: protocol.WatchOpStatus})
	switch {
	case err != nil:
	case cfg == nil:
		// Unreadable channels: the node keeps what it has.
		err = cfgErr
	case res.Status.Hash != cfg.Hash():
		res, err = ask(protocol.WatchRequest{Op: protocol.WatchOpSet, Config: cfg})
	}
	if err != nil {
		if errors.Is(err, ErrAgentUnreachable) {
			err = errors.New("agent offline of te oud")
		}
		_, dberr := s.pool.Exec(ctx, `UPDATE mon_watch_nodes SET error = $2 WHERE node_id = $1`, n.NodeID, err.Error())
		return dberr
	}
	_, err = s.pool.Exec(ctx, `UPDATE mon_watch_nodes SET hash = $2, status = $3, answer_at = now(), error = '' WHERE node_id = $1`,
		n.NodeID, res.Status.Hash, js(res.Status))
	return err
}

// maybeSyncWatch runs SyncWatch once a minute next to the engine rounds.
func (s *Service) maybeSyncWatch(ctx context.Context, now time.Time) {
	if s.watchAsk == nil || now.Sub(s.watchAt) < watchSyncEach || !s.watchBusy.CompareAndSwap(false, true) {
		return
	}
	s.watchAt = now
	go func() {
		defer s.watchBusy.Store(false)
		if err := s.SyncWatch(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("monitoring: wacht buiten ClusterForge bijwerken mislukt", "err", err)
		}
	}()
}

// stopWatch tells the nodes to stop: the plugin was turned off. The choice
// of nodes stays, so turning it on again starts them.
func (s *Service) stopWatch(ctx context.Context) {
	if s.watchAsk == nil {
		return
	}
	nodes, _, _, err := s.watchNodes(ctx)
	if err != nil {
		return
	}
	for _, n := range nodes {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		if _, err := s.watchAsk(c, n.NodeID, protocol.WatchRequest{Op: protocol.WatchOpClear}); err != nil {
			s.log.Warn("monitoring: wacht buiten ClusterForge stoppen mislukt", "node", n.Hostname, "err", err)
		}
		cancel()
	}
}

// WatchTest is the outcome of a test from a node.
type WatchTest struct {
	Status     protocol.WatchStatus     `json:"status"`
	Deliveries []protocol.WatchDelivery `json:"deliveries"`
}

// TestWatch lets a node check ClusterForge and send a test message to every
// channel, the way it would send the alarm.
func (s *Service) TestWatch(ctx context.Context, actor events.Actor, node uuid.UUID) (WatchTest, error) {
	out := WatchTest{Deliveries: []protocol.WatchDelivery{}}
	nodes, _, _, err := s.watchNodes(ctx)
	if err != nil {
		return out, err
	}
	i := slices.IndexFunc(nodes, func(n WatchNode) bool { return n.NodeID == node && !n.isRemoved })
	if i < 0 || s.watchAsk == nil {
		return out, ErrNotFound
	}
	st, err := s.watchSettings(ctx)
	if err != nil {
		return out, err
	}
	cfg, _, cfgErr := s.watchConfig(ctx, st)
	if cfgErr != nil {
		return out, cfgErr
	}
	// First the newest configuration, so the test shows what would go out.
	if err := s.syncWatchNode(ctx, nodes[i], cfg, nil); err != nil {
		return out, err
	}
	c, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	r, err := s.watchAsk(c, node, protocol.WatchRequest{Op: protocol.WatchOpTest})
	switch {
	case errors.Is(err, ErrAgentUnreachable):
		return out, invalid("de agent van %s is offline of te oud", nodes[i].Hostname)
	case err != nil:
		return out, invalid("%s antwoordde niet: %v", nodes[i].Hostname, err)
	case r.Error != "":
		return out, invalid("%s: %s", nodes[i].Hostname, r.Error)
	}
	out.Status = r.Status
	if _, err := s.pool.Exec(ctx, `UPDATE mon_watch_nodes SET status = $2, answer_at = now(), error = '' WHERE node_id = $1`, node, js(r.Status)); err != nil {
		return out, err
	}
	failed := 0
	if r.Deliveries != nil {
		out.Deliveries = r.Deliveries
	}
	for _, d := range out.Deliveries {
		if !d.OK {
			failed++
		}
	}
	s.auditName(ctx, actor, "node", node.String(), EventWatchTested, map[string]any{"hostname": nodes[i].Hostname, "channels": len(out.Deliveries), "failed": failed})
	return out, nil
}

// MonitoringState is what the outside watch reads: "ok", "stalled" when no
// server runs rounds any more, or "off" with the plugin off.
func (s *Service) MonitoringState(ctx context.Context) (string, error) {
	if s.enabled != nil && !s.enabled() {
		return "off", nil
	}
	h, err := s.engineHealth(ctx)
	if err != nil {
		return "", err
	}
	if h != nil && time.Since(h.LastRound) > engineStalled {
		return protocol.WatchStalled, nil
	}
	return "ok", nil
}

// watchPaths counts the ways an alarm about ClusterForge itself can go out:
// nodes that keep watch and answered lately, and the ntfy channels that
// took the dead man's switch.
func watchPaths(r *builtinRun, _ *engHost, _ []string) (string, error) {
	var n int
	if err := r.s.pool.QueryRow(r.ctx, `SELECT count(*) FROM mon_watch_nodes WHERE NOT removed AND error = '' AND answer_at > $1`,
		r.now.Add(-watchFresh)).Scan(&n); err != nil {
		return "", err
	}
	st, err := r.s.Settings(r.ctx)
	if err != nil {
		return "", err
	}
	if h, err := r.s.engineHealth(r.ctx); err != nil {
		return "", err
	} else if h != nil && st.DeadmanMinutes > 0 && h.HeartbeatError == "" {
		n += h.HeartbeatChannels
	}
	return itoa(n), nil
}

func init() {
	addBuiltin("cf.watch.paths", "cf.watch.paths", "zelfbewaking",
		"Langs hoeveel wegen je hoort dat ClusterForge zelf plat ligt: nodes die de wacht houden en ntfy-kanalen met de dead man's switch", "", "unsigned", watchPaths)
}
