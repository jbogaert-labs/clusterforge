package zabbixpacks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Kind is de taak die een pakket op een node zet of weghaalt.
const Kind = "zabbixpacks.apply"

// RetryFailed is hoe lang een mislukte automatische toepassing wacht.
const RetryFailed = time.Hour

// Agents is wat het pakket van Zabbix-agents nodig heeft.
type Agents interface {
	Settings(ctx context.Context) (zabbixagent.Settings, error)
	Nodes(ctx context.Context) ([]zabbixagent.Node, error)
	APIClient(ctx context.Context) (*zabbixagent.Client, string, error)
}

// Service rolt de pakketten uit.
type Service struct {
	pool      *pgxpool.Pool
	ev        *events.Writer
	runner    *jobs.Runner
	log       *slog.Logger
	Run       *noderun.Runner
	Agents    Agents
	Now       func() time.Time
	PollEvery time.Duration
	tick      sync.Mutex
	// Freeze holds the rounds of the loop back during a change freeze (plugin
	// wijzigingsstop). The zero value holds nothing. Nu
	// toepassen by hand still goes.
	Freeze freeze.Gate
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, runner *jobs.Runner, bus noderun.Bus, agents Agents, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{pool: pool, ev: ev, runner: runner, log: log, Run: &noderun.Runner{Bus: bus}, Agents: agents,
		Now: time.Now, PollEvery: time.Minute}
	if runner != nil {
		runner.Register(Kind, s.apply)
	}
	return s
}

func (s *Service) event(ctx context.Context, actor events.Actor, key string, nodeID *uuid.UUID, clusterID *uuid.UUID, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["pack"] = key
	e := events.Event{Actor: actor, SubjectType: "zabbixpack", SubjectID: key, Action: action, Payload: payload, ClusterID: clusterID}
	if nodeID != nil {
		e.SubjectType, e.SubjectID = "node", nodeID.String()
	}
	if err := s.ev.Write(ctx, nil, e); err != nil {
		s.log.Warn("writing an event failed", "action", action, "err", err)
	}
}

// target is een node die (een deel van) een pakket krijgt.
type target struct {
	Node    zabbixagent.Node
	Cluster Cluster
	Payload Payload
}

// world is alles wat een ronde nodig heeft.
type world struct {
	set      zabbixagent.Settings
	nodes    []zabbixagent.Node
	clusters map[uuid.UUID]Cluster
}

func (s *Service) world(ctx context.Context) (world, error) {
	var w world
	var err error
	if w.set, err = s.Agents.Settings(ctx); err != nil {
		return w, err
	}
	if w.nodes, err = s.Agents.Nodes(ctx); err != nil {
		return w, err
	}
	w.clusters, err = s.clusters(ctx)
	return w, err
}

// hasAgent: zabbix-agent2 staat op de node (door ClusterForge of zelf).
// A node from which the agent is (being) removed has none: its templates
// go with the agent.
func hasAgent(n zabbixagent.Node) bool {
	if n.RemoveRequested {
		return false
	}
	return n.AppliedAt != nil || n.AgentService == "active"
}

func (p Pack) matches(n zabbixagent.Node, c Cluster) bool {
	if p.MatchAll {
		return true
	}
	if n.ClusterID == nil {
		return false
	}
	return slices.Contains(p.MatchTemplates, c.Template) || slices.Contains(p.MatchClusters, *n.ClusterID)
}

func confLines(p Pack, n zabbixagent.Node, c Cluster) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CF_PACK=%s\nCF_NODE=%s\nCF_NODE_IP=%s\nCF_CLUSTER=%s\n", p.Key, n.Hostname, n.IP, c.Slug)
	var keys []string
	for k := range c.IPs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "PARAM_%s=%s\n", envName(k), c.IPs[k])
	}
	var al []string
	for k := range p.confAlias {
		al = append(al, k)
	}
	sort.Strings(al)
	for _, k := range al {
		if v, ok := c.IPs[p.confAlias[k]]; ok {
			fmt.Fprintf(&b, "%s=%s\n", k, v)
		}
	}
	if p.Conf != "" {
		b.WriteString(p.Conf + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func envName(k string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(k) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// plan geeft per node wat er van het pakket moet staan.
func (w world) plan(p Entry) map[uuid.UUID]target {
	out := map[uuid.UUID]target{}
	if !p.Enabled || p.Deleted {
		return out
	}
	server := p.ServerFiles()
	for _, n := range w.nodes {
		if !n.Supported {
			continue
		}
		var c Cluster
		if n.ClusterID != nil {
			c = w.clusters[*n.ClusterID]
		}
		pl := Payload{Key: p.Key}
		if hasAgent(n) && p.matches(n, c) {
			pl.Agent, pl.UserParams, pl.Files, pl.Collector, pl.CollectEvery = true, p.UserParams, p.AgentFiles(), p.Collector, p.CollectEvery
			pl.Conf, pl.LegacyUnits = confLines(p.Pack, n, c), p.legacyUnits
		}
		if len(server) > 0 && c.Template == ZabbixServerTemplate {
			pl.ServerFiles = server
		}
		if pl.Agent || len(pl.ServerFiles) > 0 {
			out[n.NodeID] = target{Node: n, Cluster: c, Payload: pl}
		}
	}
	return out
}

// Overview geeft alle pakketten met hun stand per node en per cluster.
func (s *Service) Overview(ctx context.Context) ([]Entry, bool, error) {
	entries, err := s.load(ctx)
	if err != nil {
		return nil, false, err
	}
	w, err := s.world(ctx)
	if err != nil {
		return nil, false, err
	}
	ns, err := s.nodeStates(ctx)
	if err != nil {
		return nil, false, err
	}
	hs, err := s.hostStates(ctx)
	if err != nil {
		return nil, false, err
	}
	var out []Entry
	for _, e := range entries {
		if e.Deleted && len(ns[e.Key]) == 0 {
			continue
		}
		want := w.plan(e)
		have := map[uuid.UUID]bool{}
		for _, n := range ns[e.Key] {
			have[n.NodeID] = true
			t, ok := want[n.NodeID]
			n.Wanted = ok
			n.Pending = !ok || t.Payload.Hash() != n.AppliedHash || (t.Payload.Agent && !sameSet(n.Templates, e.NodeTemplates()))
			e.Nodes = append(e.Nodes, n)
		}
		for id, t := range want {
			if have[id] {
				continue
			}
			e.Nodes = append(e.Nodes, NodeState{NodeID: id, Hostname: t.Node.Hostname, ClusterName: t.Node.ClusterName,
				Agent: t.Payload.Agent, Wanted: true, Pending: true, ServerFiles: []string{}, Templates: []string{}})
		}
		sort.Slice(e.Nodes, func(i, j int) bool {
			return strings.ToLower(e.Nodes[i].Hostname) < strings.ToLower(e.Nodes[j].Hostname)
		})
		if e.Nodes == nil {
			e.Nodes = []NodeState{}
		}
		e.Hosts = hs[e.Key]
		if e.Hosts == nil {
			e.Hosts = []HostState{}
		}
		out = append(out, e)
	}
	return out, w.set.APIURL != "" && w.set.TokenSet, nil
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range b {
		if !slices.Contains(a, x) {
			return false
		}
	}
	return true
}

// Save bewaart een pakket. Een ingebouwd pakket: alleen aan/uit, op welke
// nodes (niets gekozen = de standaard) en de variabelen.
func (s *Service) Save(ctx context.Context, actor events.Actor, userID *uuid.UUID, p Pack) (Pack, error) {
	if b, ok := builtinPack(p.Key); ok {
		b.Enabled, b.Conf = p.Enabled, p.Conf
		if p.hasMatch() && (p.MatchAll != b.MatchAll || !slices.Equal(p.MatchTemplates, b.MatchTemplates) ||
			!slices.Equal(p.MatchClusters, b.MatchClusters)) {
			b.MatchAll, b.MatchTemplates, b.MatchClusters = p.MatchAll, p.MatchTemplates, p.MatchClusters
			b.matchOverride = true
		}
		p = b
	}
	if err := p.Normalize(); err != nil {
		return Pack{}, err
	}
	if err := s.save(ctx, p, userID); err != nil {
		return Pack{}, err
	}
	s.event(ctx, actor, p.Key, nil, nil, "zabbixpacks.saved", map[string]any{"enabled": p.Enabled, "templates": p.Templates})
	return p, nil
}

// Delete haalt een eigen pakket weg: eerst van de nodes (volgende ronde),
// dan uit de lijst.
func (s *Service) Delete(ctx context.Context, actor events.Actor, key string) error {
	if _, ok := builtinPack(key); ok {
		return &FieldError{"een ingebouwd pakket kun je alleen uitzetten"}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE zabbix_packs SET deleted = true, enabled = false, updated_at = now() WHERE key = $1`, key)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.event(ctx, actor, key, nil, nil, "zabbixpacks.deleted", nil)
	return nil
}

// Loop draait elke PollEvery een ronde zolang on() waar is.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(s.PollEvery)
	defer t.Stop()
	for {
		if err := s.Tick(ctx, false, ""); err != nil && ctx.Err() == nil && !errors.Is(err, zabbixagent.ErrNotConfigured) {
			s.log.Warn("Zabbix templates round failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick is één ronde: templates importeren, hulphosts bijwerken en taken
// starten voor nodes die iets moeten krijgen of kwijt moeten. Met force
// (knop Nu toepassen, voor pakket only) ook op productie en zonder wachten
// na een fout. Geeft ErrNotConfigured als de Zabbix-API niet ingesteld is.
func (s *Service) Tick(ctx context.Context, force bool, only string) error {
	s.tick.Lock()
	defer s.tick.Unlock()
	api, _, err := s.Agents.APIClient(ctx)
	if err != nil {
		return err
	}
	entries, err := s.load(ctx)
	if err != nil {
		return err
	}
	w, err := s.world(ctx)
	if err != nil {
		return err
	}
	ns, err := s.nodeStates(ctx)
	if err != nil {
		return err
	}
	hs, err := s.hostStates(ctx)
	if err != nil {
		return err
	}
	now := s.Now()
	var errs []error
	for _, e := range entries {
		if only != "" && e.Key != only {
			continue
		}
		f := force && e.Key == only
		want := w.plan(e)
		active := e.Enabled && !e.Deleted
		if active && !e.Imported && len(want) > 0 {
			if err := s.importTemplate(ctx, api, &e); err != nil {
				errs = append(errs, err)
			}
		}
		rows := map[uuid.UUID]NodeState{}
		for _, n := range ns[e.Key] {
			rows[n.NodeID] = n
		}
		byID := map[uuid.UUID]zabbixagent.Node{}
		for _, n := range w.nodes {
			byID[n.NodeID] = n
		}
		for id, t := range want {
			r, ok := rows[id]
			if ok && r.Running {
				continue
			}
			if t.Payload.Agent && len(e.NodeTemplates()) > 0 && !e.Imported {
				continue // eerst de template in Zabbix
			}
			if ok && r.AppliedHash == t.Payload.Hash() && (!t.Payload.Agent || sameSet(r.Templates, e.NodeTemplates())) && r.Error == "" {
				continue
			}
			if !f && (!t.Node.Online || (t.Node.Prod() && !w.set.AutoProd) || (ok && r.FailedAt != nil && now.Sub(*r.FailedAt) < RetryFailed)) {
				continue
			}
			if !f && s.Freeze.Hold(ctx, t.Node.Hostname) != "" {
				continue
			}
			if err := s.enqueue(ctx, e.Key, t.Node, false); err != nil {
				errs = append(errs, err)
			}
		}
		for id, r := range rows {
			if _, ok := want[id]; ok || r.Running {
				continue
			}
			n, ok := byID[id]
			if ok && n.RemoveRequested {
				// The removal of the agent takes the files of every template.
				continue
			}
			if !ok || !n.Online {
				if !ok {
					// Node zonder agent: niets meer weg te halen.
					_, _ = s.pool.Exec(ctx, `DELETE FROM zabbix_pack_nodes WHERE pack_key = $1 AND node_id = $2`, e.Key, id)
				}
				continue
			}
			if !f && r.FailedAt != nil && now.Sub(*r.FailedAt) < RetryFailed {
				continue
			}
			if !f && s.Freeze.Hold(ctx, n.Hostname) != "" {
				continue
			}
			if err := s.enqueue(ctx, e.Key, n, true); err != nil {
				errs = append(errs, err)
			}
		}
		if err := s.syncHosts(ctx, api, w, e, want, hs[e.Key]); err != nil {
			errs = append(errs, err)
		}
		if e.Deleted && len(rows) == 0 {
			if _, err := s.pool.Exec(ctx, `DELETE FROM zabbix_packs WHERE key = $1 AND deleted AND NOT EXISTS (SELECT 1 FROM zabbix_pack_nodes WHERE pack_key = $1)`, e.Key); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// ApplyNow importeert de template en past het pakket meteen toe op al zijn
// nodes, ook op productie.
func (s *Service) ApplyNow(ctx context.Context, actor events.Actor, key string) error {
	es, err := s.load(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(es, func(e Entry) bool { return e.Key == key && !e.Deleted })
	if i < 0 {
		return ErrNotFound
	}
	if !es[i].Enabled {
		return &FieldError{"zet het pakket eerst aan"}
	}
	// Opnieuw importeren en alle nodes opnieuw.
	if _, err := s.pool.Exec(ctx, `UPDATE zabbix_packs SET imported_hash = '' WHERE key = $1`, key); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE zabbix_pack_nodes SET applied_hash = '' WHERE pack_key = $1`, key); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE zabbix_pack_hosts SET applied_hash = '' WHERE pack_key = $1`, key); err != nil {
		return err
	}
	s.event(ctx, actor, key, nil, nil, "zabbixpacks.apply_requested", nil)
	return s.Tick(ctx, true, key)
}

func (s *Service) importTemplate(ctx context.Context, api *zabbixagent.Client, e *Entry) error {
	if err := s.ensureRow(ctx, e.Key); err != nil {
		return err
	}
	err := importYAML(ctx, api, FixUUIDs(e.TemplateYAML))
	bg := context.WithoutCancel(ctx)
	if err != nil {
		_, _ = s.pool.Exec(bg, `UPDATE zabbix_packs SET import_error = $2 WHERE key = $1`, e.Key, err.Error())
		if e.ImportError != err.Error() {
			s.event(bg, events.System(), e.Key, nil, nil, "zabbixpacks.import_failed", map[string]any{"error": err.Error()})
		}
		return fmt.Errorf("%s: %w", e.Key, err)
	}
	h := e.TemplateHash()
	if _, err := s.pool.Exec(bg, `UPDATE zabbix_packs SET imported_hash = $2, imported_at = now(), import_error = '' WHERE key = $1`, e.Key, h); err != nil {
		return err
	}
	e.ImportedHash, e.Imported, e.ImportError = h, true, ""
	s.event(bg, events.System(), e.Key, nil, nil, "zabbixpacks.imported", map[string]any{"templates": e.Templates})
	return nil
}

type applyParams struct {
	Pack   string    `json:"pack"`
	NodeID uuid.UUID `json:"node_id"`
	Remove bool      `json:"remove"`
}

func (s *Service) enqueue(ctx context.Context, key string, n zabbixagent.Node, remove bool) error {
	if err := s.ensureRow(ctx, key); err != nil {
		return err
	}
	title := "Zabbix-template " + key + " op " + n.Hostname
	if remove {
		title = "Zabbix-template " + key + " weghalen van " + n.Hostname
	}
	j, err := s.runner.Enqueue(ctx, jobs.Spec{Kind: Kind, Title: title, NodeID: &n.NodeID, ClusterID: n.ClusterID,
		Actor: events.System(), Params: applyParams{Pack: key, NodeID: n.NodeID, Remove: remove}})
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO zabbix_pack_nodes (pack_key, node_id, job_id) VALUES ($1, $2, $3)
		ON CONFLICT (pack_key, node_id) DO UPDATE SET job_id = $3`, key, n.NodeID, j.ID)
	return err
}

func (s *Service) apply(ctx context.Context, j *jobs.Job) error {
	var p applyParams
	if err := j.Decode(&p); err != nil {
		return err
	}
	clusterID, err := s.applySteps(ctx, j, p)
	bg := context.WithoutCancel(ctx)
	action := "zabbixpacks.applied"
	if p.Remove {
		action = "zabbixpacks.removed"
	}
	if err != nil {
		_, _ = s.pool.Exec(bg, `UPDATE zabbix_pack_nodes SET error = $3, failed_at = now() WHERE pack_key = $1 AND node_id = $2`,
			p.Pack, p.NodeID, err.Error())
		s.event(bg, events.System(), p.Pack, &p.NodeID, clusterID, "zabbixpacks.apply_failed",
			map[string]any{"job_id": j.ID.String(), "error": err.Error(), "remove": p.Remove})
		return err
	}
	s.event(bg, events.System(), p.Pack, &p.NodeID, clusterID, action, map[string]any{"job_id": j.ID.String()})
	return nil
}

func (s *Service) runScripts(ctx context.Context, st *jobs.Step, j *jobs.Job, nodeID uuid.UUID, scripts []string) error {
	for i, sc := range scripts {
		spec := protocol.RunSpec{ID: fmt.Sprintf("zbxpack-%s-%d", j.ID, i), Kind: protocol.RunScript, Title: j.Title,
			TimeoutSeconds: 600, Script: sc}
		res, err := s.Run.Do(ctx, st, nodeID, spec)
		if err != nil {
			return err
		}
		if res.State != protocol.RunOK {
			return errors.New(noderun.Describe(res))
		}
	}
	return nil
}

func (s *Service) applySteps(ctx context.Context, j *jobs.Job, p applyParams) (*uuid.UUID, error) {
	entries, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.Key == p.Pack })
	if i < 0 {
		return nil, ErrNotFound
	}
	e := entries[i]
	w, err := s.world(ctx)
	if err != nil {
		return nil, err
	}
	ni := slices.IndexFunc(w.nodes, func(n zabbixagent.Node) bool { return n.NodeID == p.NodeID })
	if ni < 0 {
		return nil, zabbixagent.ErrNotFound
	}
	n := w.nodes[ni]
	var prev NodeState
	if err := s.pool.QueryRow(ctx, `SELECT server_files, templates FROM zabbix_pack_nodes WHERE pack_key = $1 AND node_id = $2`,
		p.Pack, p.NodeID).Scan(&prev.ServerFiles, &prev.Templates); err != nil && !errors.Is(err, errNoRows) {
		return n.ClusterID, err
	}
	t, wanted := w.plan(e)[p.NodeID]
	if p.Remove || !wanted {
		t = target{Node: n, Payload: Payload{Key: e.Key}}
	}
	pl := t.Payload
	api, _, err := s.Agents.APIClient(ctx)
	if err != nil {
		return n.ClusterID, err
	}
	// Eerst Zabbix nakijken: bestaat de host?
	hostID := n.ZabbixHostID
	needLink := pl.Agent && len(e.NodeTemplates()) > 0
	if needLink || len(prev.Templates) > 0 {
		if err := j.Step(ctx, "Zabbix: host opzoeken", func(ctx context.Context, st *jobs.Step) error {
			id, err := api.HostID(ctx, n.Hostname)
			if err != nil {
				return err
			}
			if id == "" && needLink {
				return fmt.Errorf("host %s bestaat niet in Zabbix: pas eerst Zabbix-agents toe op deze node", n.Hostname)
			}
			hostID = id
			st.Logf("Host %s: hostid %s", n.Hostname, cmpOr(id, "(geen)"))
			return st.SetState(ctx, map[string]string{"host_id": id})
		}); err != nil {
			return n.ClusterID, err
		}
		var hs struct {
			HostID string `json:"host_id"`
		}
		if j.Done("Zabbix: host opzoeken", &hs) && hs.HostID != "" {
			hostID = hs.HostID
		}
	}
	if err := j.Step(ctx, n.Hostname+": bestanden en UserParameters", func(ctx context.Context, st *jobs.Step) error {
		if !pl.Agent && len(pl.ServerFiles) == 0 {
			st.Logf("Pakket %s weghalen (scripts, collector, UserParameters, serverbestanden).", e.Key)
			return s.runScripts(ctx, st, j, n.NodeID, []string{RemoveScript(e.Key, prev.ServerFiles)})
		}
		st.Logf("Pakket %s: %d bestand(en) in %s, %d voor de Zabbix-server, collector %s.", e.Key, len(pl.Files),
			ScriptsDir(e.Key), len(pl.ServerFiles), cmpOr(pl.Collector, "geen"))
		scripts := Scripts(pl)
		// Serverbestanden die niet meer in het pakket staan.
		var gone []string
		for _, f := range prev.ServerFiles {
			if !slices.Contains(pl.ServerNames(), f) {
				gone = append(gone, f)
			}
		}
		if len(gone) > 0 {
			rm := RemoveScript(e.Key, gone)
			if pl.Agent {
				// Alleen de serverbestanden, niet het agentdeel.
				rm = "#!/bin/bash\nset -euo pipefail\n" + strings.Join(serverRemoveLines(gone), "")
			}
			scripts = append(scripts, rm)
		}
		return s.runScripts(ctx, st, j, n.NodeID, scripts)
	}); err != nil {
		return n.ClusterID, err
	}
	linked := []string{}
	if hostID != "" && (needLink || len(prev.Templates) > 0) {
		if err := j.Step(ctx, "Zabbix: template koppelen", func(ctx context.Context, st *jobs.Step) error {
			want := []string{}
			if pl.Agent {
				want = e.NodeTemplates()
			}
			var drop []string
			for _, t := range prev.Templates {
				if !slices.Contains(want, t) {
					drop = append(drop, t)
				}
			}
			if len(drop) > 0 {
				if err := unlinkTemplates(ctx, api, hostID, drop); err != nil {
					return err
				}
				st.Logf("Ontkoppeld (met items): %s", strings.Join(drop, ", "))
			}
			if len(want) > 0 {
				group := ""
				if pl.Agent {
					group = e.HostGroup
				}
				if err := linkTemplates(ctx, api, hostID, want, group); err != nil {
					return err
				}
				st.Logf("Gekoppeld aan %s: %s%s", n.Hostname, strings.Join(want, ", "), map[bool]string{true: " (hostgroep " + group + ")", false: ""}[group != ""])
			}
			return nil
		}); err != nil {
			return n.ClusterID, err
		}
		if pl.Agent {
			linked = e.NodeTemplates()
		}
	}
	bg := context.WithoutCancel(ctx)
	if !pl.Agent && len(pl.ServerFiles) == 0 {
		_, err = s.pool.Exec(bg, `DELETE FROM zabbix_pack_nodes WHERE pack_key = $1 AND node_id = $2`, e.Key, n.NodeID)
		return n.ClusterID, err
	}
	_, err = s.pool.Exec(bg, `INSERT INTO zabbix_pack_nodes (pack_key, node_id, applied_hash, applied_at, agent, server_files, templates, job_id)
		VALUES ($1, $2, $3, now(), $4, $5, $6, $7)
		ON CONFLICT (pack_key, node_id) DO UPDATE SET applied_hash = $3, applied_at = now(), agent = $4, server_files = $5,
		templates = $6, error = '', failed_at = NULL`, e.Key, n.NodeID, pl.Hash(), pl.Agent, pl.ServerNames(), linked, j.ID)
	return n.ClusterID, err
}

func serverRemoveLines(files []string) []string {
	var out []string
	for _, f := range files {
		target, name, ok := strings.Cut(f, "/")
		if !ok || (target != TargetExternal && target != TargetAlert) || !fileRe.MatchString(name) {
			continue
		}
		out = append(out, "rm -f "+q(ServerDir(target)+"/"+name)+"\n")
	}
	return out
}

func cmpOr(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

// syncHosts houdt de hulphosts per cluster bij voor de clustertemplates.
func (s *Service) syncHosts(ctx context.Context, api *zabbixagent.Client, w world, e Entry, want map[uuid.UUID]target, rows []HostState) error {
	clusters := map[uuid.UUID]int{}
	if e.Enabled && !e.Deleted && len(e.ClusterTemplates) > 0 && e.Imported {
		for _, t := range want {
			if t.Payload.Agent && t.Node.ClusterID != nil {
				clusters[*t.Node.ClusterID]++
			}
		}
	}
	have := map[uuid.UUID]HostState{}
	for _, r := range rows {
		have[r.ClusterID] = r
	}
	var errs []error
	group := cmpOr(e.HostGroup, w.set.HostGroup)
	for cid, count := range clusters {
		c := w.clusters[cid]
		host := c.Slug + "-cluster"
		macros := map[string]string{"{$CF.NODES.MIN}": strconv.Itoa(count)}
		for k, v := range c.IPs {
			macros["{$CF.PARAM."+envName(k)+"}"] = v
		}
		for m, tpl := range e.macros {
			if v, ok := expandMacro(tpl, c.IPs, count); ok {
				macros[m] = v
			}
		}
		h := hostHash(host, group, e.ClusterTemplates, macros, e.ImportedHash)
		if r, ok := have[cid]; ok && r.AppliedHash == h && r.HostID != "" {
			continue
		}
		id, err := ensureClusterHost(ctx, api, host, c.Name+" (cluster)", group, e.ClusterTemplates, macros)
		msg := ""
		if err != nil {
			msg = err.Error()
			errs = append(errs, fmt.Errorf("%s/%s: %w", e.Key, host, err))
			h = ""
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO zabbix_pack_hosts (pack_key, cluster_id, host, host_id, applied_hash, error, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, now()) ON CONFLICT (pack_key, cluster_id) DO UPDATE SET host = $3,
			host_id = coalesce(nullif($4, ''), zabbix_pack_hosts.host_id), applied_hash = $5, error = $6, updated_at = now()`,
			e.Key, cid, host, id, h, msg); err != nil {
			errs = append(errs, err)
		}
		if err == nil && msg == "" {
			s.event(ctx, events.System(), e.Key, nil, &cid, "zabbixpacks.cluster_host", map[string]any{"host": host, "templates": e.ClusterTemplates})
		}
	}
	// Hulphosts die niet meer nodig zijn: template eraf (de host zelf
	// blijft, met zijn geschiedenis).
	for cid, r := range have {
		if _, ok := clusters[cid]; ok {
			continue
		}
		if r.HostID != "" {
			if err := unlinkTemplates(ctx, api, r.HostID, e.ClusterTemplates); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM zabbix_pack_hosts WHERE pack_key = $1 AND cluster_id = $2`, e.Key, cid); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func hostHash(host, group string, tpls []string, macros map[string]string, imported string) string {
	var keys []string
	for k := range macros {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", host, group, strings.Join(tpls, ","), imported)
	for _, k := range keys {
		_, _ = fmt.Fprintf(h, "\x00%s=%s", k, macros[k])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// expandMacro vult {param} met parameters van het cluster en {nodes} met
// het aantal nodes; ok is false als een parameter ontbreekt of leeg is.
func expandMacro(tpl string, params map[string]string, nodes int) (string, bool) {
	var b strings.Builder
	for {
		i := strings.IndexByte(tpl, '{')
		if i < 0 {
			b.WriteString(tpl)
			return b.String(), true
		}
		j := strings.IndexByte(tpl[i:], '}')
		if j < 0 {
			b.WriteString(tpl)
			return b.String(), true
		}
		name := tpl[i+1 : i+j]
		b.WriteString(tpl[:i])
		switch v, ok := params[name]; {
		case name == "nodes":
			b.WriteString(strconv.Itoa(nodes))
		case ok && v != "":
			b.WriteString(v)
		default:
			return "", false
		}
		tpl = tpl[i+j+1:]
	}
}
