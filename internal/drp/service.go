package drp

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Service reads the plan and keeps what an administrator chose.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	// World reads the infrastructure and the dependencies, as the what-if
	// does (risk.Service.World). Without it the plan knows no dependencies
	// and not where ClusterForge itself runs.
	World func(ctx context.Context) (risk.WhatIfWorld, error)
	Now   func() time.Time
}

// NewService makes the service.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	return &Service{pool: pool, ev: ev, log: log, Now: time.Now}
}

// AppsView is what the page of the apps shows.
type AppsView struct {
	Tiers []Tier `json:"tiers"`
	Apps  []App  `json:"apps"`
	// Open is how many apps still show a proposal nobody confirmed.
	Open int `json:"open"`
	// Unplanned are the guests in Proxmox that no app covers.
	Unplanned []Guest `json:"unplanned"`
	// Notes say what the plan could not read.
	Notes         []string `json:"notes"`
	MaxRTOMinutes int      `json:"max_rto_minutes"`
	MaxRPOHours   int      `json:"max_rpo_hours"`
}

// Guest is a VM or container in Proxmox that is not in the plan: no node of
// an app runs on it, so the plan cannot say how much it matters.
type Guest struct {
	Connection string `json:"connection"`
	VMID       int    `json:"vmid"`
	Name       string `json:"name"`
	Host       string `json:"host"`
	// Type is qemu (a VM) or lxc (a container).
	Type    string `json:"type"`
	Running bool   `json:"running"`
}

// noteNoWorld: the proposals then look at the environment only.
const noteNoWorld = "de afhankelijkheden waren niet te lezen: de voorstellen houden er geen rekening mee"

// Apps gives every app of the plan with its importance and targets.
func (s *Service) Apps(ctx context.Context) (AppsView, error) {
	w, notes := s.world(ctx)
	apps, err := s.plan(ctx, s.pool, w)
	if err != nil {
		return AppsView{}, err
	}
	return view(apps, w, notes), nil
}

// ScenariosView is the list of scenarios, each with the parts that can fail
// in it.
type ScenariosView struct {
	Scenarios []ScenarioInfo `json:"scenarios"`
	// Notes say why there is less to choose than expected.
	Notes []string `json:"notes"`
}

// Without the infrastructure only the scenarios that take everything can be
// worked out, and those do not know what runs outside the plan.
const (
	noteNoWorldList    = "De infrastructuur was niet te lezen: alleen de scenario's die alles treffen, zijn nu uit te werken."
	noteNoWorldOutcome = "De infrastructuur was niet te lezen: wat in Proxmox buiten het plan draait, staat er niet bij."
)

// Scenarios lists the scenarios of the plan with what can be chosen in each.
func (s *Service) Scenarios(ctx context.Context) (ScenariosView, error) {
	w, _ := s.world(ctx)
	apps, err := s.plan(ctx, s.pool, w)
	if err != nil {
		return ScenariosView{}, err
	}
	v := ScenariosView{Scenarios: ScenarioList(apps, w), Notes: []string{}}
	if w == nil {
		v.Notes = append(v.Notes, noteNoWorldList)
	}
	return v, nil
}

// Scenario works one scenario out: what fails and what keeps working when
// target fails, and the steps that bring back what failed. It reads and
// changes nothing outside the plan.
func (s *Service) Scenario(ctx context.Context, scenario, target string) (Outcome, error) {
	w, _ := s.world(ctx)
	apps, err := s.plan(ctx, s.pool, w)
	if err != nil {
		return Outcome{}, err
	}
	out, err := Predict(apps, w, scenario, target)
	if err != nil {
		return Outcome{}, err
	}
	if w == nil {
		out.Notes = append(out.Notes, noteNoWorldOutcome)
	}
	as, err := readAssumptions(ctx, s.pool)
	if err != nil {
		return Outcome{}, err
	}
	Recover(apps, w, &out, s.facts(ctx), as, s.Now())
	return out, nil
}

// Gaps works out what is missing for every app of the plan: backups that do
// not meet its target, no restore that was tested, no copy off-site, too
// much on one host. It reads and changes nothing outside the plan.
func (s *Service) Gaps(ctx context.Context) (GapsView, error) {
	w, _ := s.world(ctx)
	apps, err := s.plan(ctx, s.pool, w)
	if err != nil {
		return GapsView{}, err
	}
	return FindGaps(apps, w, s.facts(ctx), s.Now()), nil
}

func view(apps []App, w *risk.WhatIfWorld, notes []string) AppsView {
	v := AppsView{Tiers: Tiers, Apps: apps, Unplanned: unplanned(apps, w), Notes: notes, MaxRTOMinutes: MaxRTOMinutes, MaxRPOHours: MaxRPOHours}
	for _, a := range apps {
		if !a.Chosen.All() {
			v.Open++
		}
	}
	return v
}

// querier is the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// nodeRow is a node as the plan reads it.
type nodeRow struct {
	id        uuid.UUID
	hostname  string
	clusterID *uuid.UUID
	host      string
	// proxmox, pbs, opnsense and truenas say what the agent found on the
	// node.
	proxmox, pbs, opnsense, truenas bool
	tier                            *string
	rto, rpo                        *int
}

// world reads the infrastructure and the dependencies, once for a whole
// request and before its transaction. Nil when there is nothing to read or
// when reading failed; the note says the latter.
func (s *Service) world(ctx context.Context) (*risk.WhatIfWorld, []string) {
	notes := []string{}
	if s.World == nil {
		return nil, notes
	}
	w, err := s.World(ctx)
	if err != nil {
		s.log.Warn("disaster recovery plan: reading the dependencies failed", "err", err)
		return nil, append(notes, noteNoWorld)
	}
	return &w, notes
}

// plan reads the apps and works out the plan.
func (s *Service) plan(ctx context.Context, q querier, w *risk.WhatIfWorld) ([]App, error) {
	in, err := s.inputs(ctx, q, w)
	if err != nil {
		return nil, err
	}
	return Plan(in, needs(in, w)), nil
}

// inputs reads the clusters and the nodes without a cluster.
func (s *Service) inputs(ctx context.Context, q querier, w *risk.WhatIfWorld) ([]AppInput, error) {
	rows, err := q.Query(ctx, `SELECT n.id, n.hostname, n.cluster_id, coalesce(r.pve_node, ''),
			coalesce(f.facts->'proxmox'->>'node', '') <> '', coalesce(jsonb_typeof(f.facts->'pbs') = 'object', false),
			coalesce(jsonb_typeof(f.facts->'opnsense') = 'object', false), coalesce(jsonb_typeof(f.facts->'truenas') = 'object', false),
			a.tier, a.rto_minutes, a.rpo_hours
		FROM nodes n
		LEFT JOIN proxmox_resources r ON r.connection_id = n.proxmox_id AND r.vmid = n.pve_vmid AND r.type IN ('qemu', 'lxc')
		LEFT JOIN node_facts f ON f.node_id = n.id
		LEFT JOIN drp_apps a ON a.node_id = n.id
		WHERE n.lifecycle <> 'decommissioned'
		ORDER BY lower(n.hostname), n.id`)
	if err != nil {
		return nil, err
	}
	nodes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (nodeRow, error) {
		var n nodeRow
		err := r.Scan(&n.id, &n.hostname, &n.clusterID, &n.host, &n.proxmox, &n.pbs, &n.opnsense, &n.truenas, &n.tier, &n.rto, &n.rpo)
		return n, err
	})
	if err != nil {
		return nil, err
	}
	selfNode := selfNodeID(w)
	var selfCluster *uuid.UUID
	members := map[uuid.UUID][]AppNode{}
	for _, n := range nodes {
		if n.clusterID == nil {
			continue
		}
		members[*n.clusterID] = append(members[*n.clusterID], AppNode{ID: n.id, Hostname: n.hostname, Host: n.host})
		if selfNode != nil && n.id == *selfNode {
			selfCluster = n.clusterID
		}
	}

	rows, err = q.Query(ctx, `SELECT c.id, c.name, c.slug, c.environment::text, coalesce(c.template_name, ''),
			c.rto_target_minutes, c.rpo_target_hours, a.tier
		FROM clusters c LEFT JOIN drp_apps a ON a.cluster_id = c.id
		ORDER BY lower(c.name), c.id`)
	if err != nil {
		return nil, err
	}
	in, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AppInput, error) {
		a := AppInput{Kind: KindCluster}
		err := r.Scan(&a.ID, &a.Name, &a.Slug, &a.Environment, &a.Template, &a.RTOMinutes, &a.RPOHours, &a.Tier)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	for i := range in {
		a := &in[i]
		a.Nodes = members[a.ID]
		// The template says it, and so does the place where this server
		// runs: a ClusterForge that was installed by hand has no template.
		if a.Template == selfTemplate || (selfCluster != nil && a.ID == *selfCluster) {
			a.System = SystemSelf
		}
	}
	for _, n := range nodes {
		// A Proxmox host is not an app: how much it matters follows from
		// what runs on it, and the plan of a host that fails says that.
		if n.clusterID != nil || n.proxmox {
			continue
		}
		a := AppInput{Kind: KindNode, ID: n.id, Name: n.hostname, Nodes: []AppNode{{ID: n.id, Hostname: n.hostname, Host: n.host}},
			Tier: n.tier, RTOMinutes: n.rto, RPOHours: n.rpo}
		switch {
		case selfNode != nil && n.id == *selfNode:
			a.System = SystemSelf
		case n.opnsense:
			a.System = SystemFirewall
		case n.pbs:
			a.System = SystemBackup
		case n.truenas:
			a.System = SystemStorage
		}
		in = append(in, a)
	}
	return in, nil
}

// selfTemplate is the template ClusterForge rolls itself out with.
const selfTemplate = "clusterforge"

// selfNodeID is the node of the guest this server runs on, when that is
// known.
func selfNodeID(w *risk.WhatIfWorld) *uuid.UUID {
	if w == nil || !w.Topo.Self.Found() {
		return nil
	}
	if g, ok := w.Topo.Guest(w.Topo.Self.Conn, w.Topo.Self.VMID); ok {
		return g.NodeID
	}
	return nil
}

// needs reads from the dependency graph which app does not work without
// which. Only what someone confirmed counts, and only a hard dependency:
// without a soft one an app keeps working.
func needs(in []AppInput, w *risk.WhatIfWorld) []Need {
	if w == nil || w.Graph == nil {
		return nil
	}
	g := w.Graph
	// A service belongs to the app of its cluster, or of its node when that
	// node is an app of its own.
	clusterOf := map[uuid.UUID]uuid.UUID{}
	for _, n := range g.Nodes {
		if n.ClusterID != nil {
			clusterOf[n.ID] = *n.ClusterID
		}
	}
	known := map[string]bool{}
	for _, a := range in {
		known[Key(a.Kind, a.ID)] = true
	}
	appOf := func(id uuid.UUID) string {
		sv, ok := g.Service(id)
		if !ok || sv.State != deps.StateConfirmed {
			return ""
		}
		key := ""
		switch {
		case sv.ClusterID != nil:
			key = Key(KindCluster, *sv.ClusterID)
		case sv.NodeID != nil:
			if c, ok := clusterOf[*sv.NodeID]; ok {
				key = Key(KindCluster, c)
			} else {
				key = Key(KindNode, *sv.NodeID)
			}
		}
		if !known[key] {
			return ""
		}
		return key
	}
	var out []Need
	for _, d := range g.Deps {
		if d.State != deps.StateConfirmed || d.Strength != deps.Hard {
			continue
		}
		from, to := appOf(d.From), appOf(d.To)
		if from == "" || to == "" || from == to {
			continue
		}
		if n := (Need{From: from, To: to}); !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// find gives the app with that kind and id.
func find(apps []App, kind string, id uuid.UUID) (App, bool) {
	key := Key(kind, id)
	i := slices.IndexFunc(apps, func(a App) bool { return a.Key == key })
	if i < 0 {
		return App{}, false
	}
	return apps[i], true
}

// Update is what an administrator chooses for an app.
type Update struct {
	Tier       string
	RTOMinutes int
	RPOHours   int
}

func (u Update) check() error {
	if _, ok := TierOf(u.Tier); !ok {
		return &FieldError{"kies het belang: kritiek, belangrijk of kan wachten"}
	}
	if u.RTOMinutes < 0 || u.RTOMinutes > MaxRTOMinutes {
		return &FieldError{"de hersteltijd (RTO) ligt tussen 0 en 10080 minuten (een week); 0 is geen doel"}
	}
	if u.RPOHours < 0 || u.RPOHours > MaxRPOHours {
		return &FieldError{"het dataverlies (RPO) ligt tussen 0 en 8760 uur (een jaar); 0 is geen doel"}
	}
	return nil
}

func userID(actor events.Actor) *uuid.UUID {
	if actor.Type != store.ActorTypeUser {
		return nil
	}
	if id, err := uuid.Parse(actor.ID); err == nil {
		return &id
	}
	return nil
}

// Set keeps the importance and the targets an administrator chose for an
// app. The targets of a cluster go to the cluster itself, where the DR
// rehearsal reads them too.
func (s *Service) Set(ctx context.Context, actor events.Actor, kind string, id uuid.UUID, u Update) (App, error) {
	if err := u.check(); err != nil {
		return App{}, err
	}
	w, _ := s.world(ctx)
	var out App
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := s.lock(ctx, tx, w, kind, id)
		if err != nil {
			return err
		}
		if err := write(ctx, tx, before, u, userID(actor)); err != nil {
			return err
		}
		apps, err := s.plan(ctx, tx, w)
		if err != nil {
			return err
		}
		var ok bool
		if out, ok = find(apps, kind, id); !ok {
			return ErrNotFound
		}
		changes := map[string]any{}
		change(changes, "tier", before.Tier, out.Tier)
		change(changes, "rto_minutes", before.RTOMinutes, out.RTOMinutes)
		change(changes, "rpo_hours", before.RPOHours, out.RPOHours)
		// Saving what was there already says nothing new, unless it confirms
		// a proposal.
		if len(changes) == 0 && before.Chosen.All() {
			return nil
		}
		p := map[string]any{"name": out.Name, "tier": out.Tier, "rto_minutes": out.RTOMinutes, "rpo_hours": out.RPOHours, "changes": changes}
		return s.ev.Write(ctx, store.New(tx), appEvent(actor, out, "drp.app_updated", p))
	})
	return out, err
}

// change notes a value that is no longer what it was.
func change[T comparable](p map[string]any, key string, from, to T) {
	if from != to {
		p[key] = map[string]any{"from": from, "to": to}
	}
}

func appEvent(actor events.Actor, a App, action string, payload map[string]any) events.Event {
	e := events.Event{Actor: actor, SubjectType: a.Kind, SubjectID: a.ID.String(), Action: action, Payload: payload}
	if a.Kind == KindCluster {
		id := a.ID
		e.ClusterID = &id
	}
	return e
}

// writing lets one request at a time change the plan. Without it,
// accepting every proposal could overwrite what someone chose for one app
// in the same moment, and two who accept at once would both say so in the
// log. The plan changes rarely, so nobody waits long.
func writing(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('drp.apps'))`)
	return err
}

// lock locks the row of the app and gives the app as it is now. The row
// lock keeps the targets of a cluster still while they are compared: the
// page of the cluster can change them too. A node only has to stay: its
// targets are the plan's own, and its agent keeps writing to its row.
func (s *Service) lock(ctx context.Context, tx pgx.Tx, w *risk.WhatIfWorld, kind string, id uuid.UUID) (App, error) {
	if err := writing(ctx, tx); err != nil {
		return App{}, err
	}
	var sql string
	switch kind {
	case KindCluster:
		sql = `SELECT id FROM clusters WHERE id = $1 FOR NO KEY UPDATE`
	case KindNode:
		sql = `SELECT id FROM nodes WHERE id = $1 FOR KEY SHARE`
	default:
		return App{}, ErrNotFound
	}
	var got uuid.UUID
	if err := tx.QueryRow(ctx, sql, id).Scan(&got); errors.Is(err, pgx.ErrNoRows) {
		return App{}, ErrNotFound
	} else if err != nil {
		return App{}, err
	}
	apps, err := s.plan(ctx, tx, w)
	if err != nil {
		return App{}, err
	}
	// A node in a cluster, or a Proxmox host, is not an app of its own.
	a, ok := find(apps, kind, id)
	if !ok {
		return App{}, ErrNotFound
	}
	return a, nil
}

// clusterTier stores the importance of a cluster.
func clusterTier(ctx context.Context, tx pgx.Tx, id uuid.UUID, tier string, by *uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO drp_apps (cluster_id, tier, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (cluster_id) DO UPDATE SET tier = EXCLUDED.tier, updated_by = EXCLUDED.updated_by, updated_at = now()`, id, tier, by)
	return err
}

// write stores what was chosen for an app.
func write(ctx context.Context, tx pgx.Tx, a App, u Update, by *uuid.UUID) error {
	if a.Kind == KindCluster {
		if err := clusterTier(ctx, tx, a.ID, u.Tier, by); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE clusters SET rto_target_minutes = $2, rpo_target_hours = $3, updated_at = now()
			WHERE id = $1 AND (rto_target_minutes, rpo_target_hours) IS DISTINCT FROM ($2::integer, $3::integer)`, a.ID, u.RTOMinutes, u.RPOHours)
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO drp_apps (node_id, tier, rto_minutes, rpo_hours, updated_by) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (node_id) DO UPDATE SET tier = EXCLUDED.tier, rto_minutes = EXCLUDED.rto_minutes,
			rpo_hours = EXCLUDED.rpo_hours, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		a.ID, u.Tier, u.RTOMinutes, u.RPOHours, by)
	return err
}

// confirm stores what counts now for an app that still shows a proposal:
// the chosen value where there is one, and the proposal elsewhere. The
// targets of a cluster can change on the page of the cluster in the same
// moment, which does not wait for the plan: a target that is there stays,
// only an empty one gets the proposal.
func confirm(ctx context.Context, tx pgx.Tx, a App, by *uuid.UUID) error {
	if a.Kind != KindCluster {
		return write(ctx, tx, a, Update{Tier: a.Tier, RTOMinutes: a.RTOMinutes, RPOHours: a.RPOHours}, by)
	}
	if err := clusterTier(ctx, tx, a.ID, a.Tier, by); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE clusters SET rto_target_minutes = coalesce(rto_target_minutes, $2),
			rpo_target_hours = coalesce(rpo_target_hours, $3), updated_at = now()
		WHERE id = $1 AND (rto_target_minutes IS NULL OR rpo_target_hours IS NULL)`, a.ID, a.RTOMinutes, a.RPOHours)
	return err
}

// Reset forgets what was chosen for an app, so it shows the proposal again.
// A cluster falls back to the targets of its environment everywhere else.
func (s *Service) Reset(ctx context.Context, actor events.Actor, kind string, id uuid.UUID) (App, error) {
	w, _ := s.world(ctx)
	var out App
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := s.lock(ctx, tx, w, kind, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM drp_apps WHERE cluster_id = $1 OR node_id = $1`, id); err != nil {
			return err
		}
		if kind == KindCluster {
			if _, err := tx.Exec(ctx, `UPDATE clusters SET rto_target_minutes = NULL, rpo_target_hours = NULL, updated_at = now()
				WHERE id = $1 AND (rto_target_minutes IS NOT NULL OR rpo_target_hours IS NOT NULL)`, id); err != nil {
				return err
			}
		}
		apps, err := s.plan(ctx, tx, w)
		if err != nil {
			return err
		}
		var ok bool
		if out, ok = find(apps, kind, id); !ok {
			return ErrNotFound
		}
		if before.Chosen == (Chosen{}) {
			return nil
		}
		return s.ev.Write(ctx, store.New(tx), appEvent(actor, out, "drp.app_reset", map[string]any{"name": before.Name}))
	})
	return out, err
}

// Accept confirms every proposal that is still open: the proposed
// importance, and the proposed targets where none were chosen. What an
// administrator chose before stays as it is.
//
// It refuses when the dependencies could not be read: the proposals would
// then be other ones than the page showed, and nobody would see that.
func (s *Service) Accept(ctx context.Context, actor events.Actor) (AppsView, error) {
	w, notes := s.world(ctx)
	if len(notes) > 0 {
		return AppsView{}, ErrUnavailable
	}
	var apps []App
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := writing(ctx, tx); err != nil {
			return err
		}
		before, err := s.plan(ctx, tx, w)
		if err != nil {
			return err
		}
		var accepted []string
		by := userID(actor)
		for _, a := range before {
			if a.Chosen.All() {
				continue
			}
			if err := confirm(ctx, tx, a, by); err != nil {
				return err
			}
			accepted = append(accepted, a.Name)
		}
		if apps, err = s.plan(ctx, tx, w); err != nil {
			return err
		}
		if len(accepted) == 0 {
			return nil
		}
		return s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "drp", SubjectID: "apps", Action: "drp.proposals_accepted",
			Payload: map[string]any{"apps": len(accepted), "names": accepted}})
	})
	if err != nil {
		return AppsView{}, err
	}
	return view(apps, w, notes), nil
}
