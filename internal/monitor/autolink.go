package monitor

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// TemplatePlugin is the plugin that links the monitoring templates a cluster
// template names to every cluster rolled out from that template, and the
// database template to every cluster with a database of ClusterForge.
const TemplatePlugin = "sjabloonmonitoring"

// TemplateDatabase is the shipped template for MariaDB (Galera) and
// PostgreSQL (Patroni).
const TemplateDatabase = "ClusterForge database"

// autolinkEvery is how often the engine looks for clusters to link. With
// the round of the engine on top, a cluster is linked within a minute after
// its rollout.
const autolinkEvery = 30 * time.Second

// autolinkHook is what the plugin needs from outside the monitoring.
type autolinkHook struct {
	mu sync.Mutex
	// on says whether the plugin is on; nil is off.
	on func() bool
	// names gives the monitoring templates that a cluster template names.
	names func(template, version string) []string
	// at is when the engine last looked.
	at time.Time
}

// SetClusterTemplates sets whether the plugin is on, and how to read which
// monitoring templates a cluster template names.
func (s *Service) SetClusterTemplates(on func() bool, names func(template, version string) []string) {
	s.autolink.mu.Lock()
	defer s.autolink.mu.Unlock()
	s.autolink.on, s.autolink.names = on, names
}

// autolinkStep links the clusters that are due, at most once every
// autolinkEvery, while the plugin is on.
func (s *Service) autolinkStep(ctx context.Context, now time.Time) error {
	s.autolink.mu.Lock()
	on, names := s.autolink.on, s.autolink.names
	// A clock that was set back does not make the engine wait for it.
	since := now.Sub(s.autolink.at)
	due := on != nil && names != nil && on() && (since >= autolinkEvery || since < 0)
	if due {
		s.autolink.at = now
	}
	s.autolink.mu.Unlock()
	if !due {
		return nil
	}
	_, err := s.LinkClusterTemplates(ctx, names)
	return err
}

// LinkClusterTemplates links the monitoring templates that belong to a
// cluster to that cluster, and gives the links it made:
//
//   - what the cluster template of the cluster names (names reads it), once
//     the rollout of the cluster succeeded;
//   - TemplateDatabase for a cluster with a database that ClusterForge put
//     there, whichever way it came: with the cluster template, with the
//     rollout or later.
//
// A cluster counts once its rollout succeeded: the checks of an application
// say nothing useful about nodes that are still being built, and a rollout
// that failed halfway would raise an alarm for an application that was never
// there.
//
// It links once per cluster and template, and remembers that it did: a link
// that an administrator removed afterwards stays away, and so does one for a
// template that was linked by hand before. A monitoring template that does
// not exist yet is tried again the next time. A template that another
// template on the cluster brings along is not linked a second time; it is
// when that other link goes, so a database stays watched.
func (s *Service) LinkClusterTemplates(ctx context.Context, names func(template, version string) []string) ([]Link, error) {
	type cluster struct {
		id                uuid.UUID
		name              string
		template, version string
		rolledOut, hasDB  bool
	}
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.name, coalesce(c.template_name, ''), coalesce(c.template_version, ''), c.applied_revision > 0,
		EXISTS (SELECT 1 FROM cluster_components k WHERE k.cluster_id = c.id AND k.engine IN ('mariadb', 'postgresql') AND k.applied_revision IS NOT NULL)
		FROM clusters c ORDER BY c.name, c.id`)
	if err != nil {
		return nil, err
	}
	var clusters []cluster
	for rows.Next() {
		var c cluster
		if err := rows.Scan(&c.id, &c.name, &c.template, &c.version, &c.rolledOut, &c.hasDB); err != nil {
			rows.Close()
			return nil, err
		}
		clusters = append(clusters, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var st *autolinkState
	out := []Link{}
	for _, c := range clusters {
		// A cluster without a template was not rolled out by ClusterForge;
		// its database was, and only that counts there.
		if c.template != "" && !c.rolledOut {
			continue
		}
		var wanted []string
		if c.template != "" {
			wanted = names(c.template, c.version)
		}
		if c.hasDB && !slices.Contains(wanted, TemplateDatabase) {
			// After the names of the cluster template: the template of the
			// application usually brings the database along.
			wanted = append(slices.Clone(wanted), TemplateDatabase)
		}
		if len(wanted) == 0 {
			continue
		}
		if st == nil {
			// Only read when a cluster wants a template: on an installation
			// without such clusters every round ends before this.
			if st, err = s.autolinkState(ctx); err != nil {
				return nil, err
			}
		}
		for _, name := range wanted {
			tpl, ok := st.byName[name]
			if !ok || st.handled[autolinkPair{c.id, tpl}] || st.brought(c.id, name) {
				continue
			}
			l, made, err := s.autolinkOne(ctx, c.id, tpl)
			if err != nil {
				return nil, err
			}
			st.handled[autolinkPair{c.id, tpl}] = true
			st.linked[c.id] = append(st.linked[c.id], name)
			if !made {
				continue
			}
			l.Target = c.name
			if s.ev != nil {
				id := c.id
				payload := map[string]any{"target": c.name, "template": name}
				if c.template != "" {
					payload["cluster_template"] = c.template
				}
				if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "mon_template", SubjectID: tpl.String(),
					ClusterID: &id, Action: EventLinkSaved, Payload: payload}); err != nil {
					s.log.Warn("monitor: audit", "action", EventLinkSaved, "err", err)
				}
			}
			out = append(out, l)
		}
	}
	return out, nil
}

type autolinkPair struct{ cluster, template uuid.UUID }

// autolinkState is what a round of linking knows about the monitoring.
type autolinkState struct {
	// handled: the cluster got this template before.
	handled map[autolinkPair]bool
	// byName: the monitoring templates by name.
	byName map[string]uuid.UUID
	// brings: the templates a template brings along, by name.
	brings map[string][]string
	// linked: the names of the templates linked to a cluster now.
	linked map[uuid.UUID][]string
}

// brought says whether a template that is linked to the cluster now brings
// the template with this name along, directly or through another one.
func (st *autolinkState) brought(cluster uuid.UUID, name string) bool {
	seen := map[string]bool{}
	var has func(from string) bool
	has = func(from string) bool {
		if seen[from] {
			return false
		}
		seen[from] = true
		for _, n := range st.brings[from] {
			if n == name || has(n) {
				return true
			}
		}
		return false
	}
	return slices.ContainsFunc(st.linked[cluster], has)
}

// autolinkState reads which cluster and template were handled before, the
// monitoring templates with what they bring along, and the templates that
// are linked to a cluster now.
func (s *Service) autolinkState(ctx context.Context) (*autolinkState, error) {
	st := &autolinkState{handled: map[autolinkPair]bool{}, byName: map[string]uuid.UUID{}, brings: map[string][]string{}, linked: map[uuid.UUID][]string{}}
	rows, err := s.pool.Query(ctx, `SELECT cluster_id, template_id FROM mon_cluster_autolinks`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p autolinkPair
		if err := rows.Scan(&p.cluster, &p.template); err != nil {
			rows.Close()
			return nil, err
		}
		st.handled[p] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT name, id, linked FROM mon_templates`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var id uuid.UUID
		var linked []string
		if err := rows.Scan(&name, &id, &linked); err != nil {
			rows.Close()
			return nil, err
		}
		st.byName[name], st.brings[name] = id, linked
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT l.cluster_id, t.name FROM mon_template_links l JOIN mon_templates t ON t.id = l.template_id WHERE l.cluster_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cluster uuid.UUID
		var name string
		if err := rows.Scan(&cluster, &name); err != nil {
			return nil, err
		}
		st.linked[cluster] = append(st.linked[cluster], name)
	}
	return st, rows.Err()
}

// autolinkOne remembers that a cluster got a template and links the two. It
// says whether it made the link: not when another server was first, and not
// when the template was linked to the cluster already.
func (s *Service) autolinkOne(ctx context.Context, cluster, template uuid.UUID) (Link, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Link{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `INSERT INTO mon_cluster_autolinks (cluster_id, template_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, cluster, template)
	if err != nil {
		return Link{}, false, err
	}
	if tag.RowsAffected() == 0 {
		return Link{}, false, nil
	}
	l := Link{TemplateID: template, ClusterID: &cluster}
	made := true
	err = tx.QueryRow(ctx, `INSERT INTO mon_template_links (template_id, cluster_id) VALUES ($1, $2) ON CONFLICT DO NOTHING RETURNING id`,
		template, cluster).Scan(&l.ID)
	if err != nil {
		if dbErr(err) != ErrNotFound {
			return Link{}, false, err
		}
		made = false
	}
	if err := tx.Commit(ctx); err != nil {
		return Link{}, false, err
	}
	return l, made, nil
}
