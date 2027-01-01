package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
)

// Service keeps the monitoring configuration.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	px   proxyState
	// shared caches whether the shared proxy token is allowed; the
	// disconnect funcs close proxy connections (proxykeys.go).
	shared           sharedTokenFlag
	disconnectShared func()
	disconnectKey    func(nkey string)
	eng              engineState
	// enabled says whether the plugin is on; nil means on.
	enabled func() bool
	// zabbixInUse: see SetZabbixInUse.
	zabbixInUse func() bool
	// metrics and pbs answer the built-in items (builtin.go).
	metrics    *metrics.Client
	pbs        func(ctx context.Context, node uuid.UUID) (PBSStatus, error)
	certs      func(ctx context.Context) ([]CertInfo, error)
	dbDumps    func(ctx context.Context) ([]DBDump, error)
	neighbours func(ctx context.Context) ([]NetSet, error)
	logReader  LogReader
	// values, trendWrite and trends keep item values for graphs (trends.go).
	values     func([]byte)
	trendWrite func([]byte)
	trends     *metrics.Client
	// jobs, nodeRun and snap run remedies (remedy.go).
	jobs    *jobs.Runner
	nodeRun *noderun.Runner
	snap    SnapshotFunc
	// heartbeat is the dead man's switch (selfmon.go).
	heartbeat       HeartbeatFunc
	cancelHeartbeat func(ctx context.Context, seq string) error
	// busHealthy says whether the NATS of this server works (selfmon.go).
	busHealthy func() bool
	// trueNAS gives the last reading of a TrueNAS server (truenas.go).
	trueNAS func(node uuid.UUID) (TrueNASStatus, bool)
	// version is the version of this server (selfmon.go).
	version string
	// The outside watch (watch.go).
	watchAsk      WatchAgentFunc
	watchMessages WatchMessagesFunc
	selfCluster   string
	watchAt       time.Time
	watchBusy     atomic.Bool
	// agentItems reads agent items on the nodes (agentitems.go).
	agentItems AgentItemsFunc
	// acts caches the alert actions (actions.go).
	acts actionCache
	// zbxAPI reads Zabbix for the migration (zbxmigrate.go).
	zbxAPI ZabbixAPIFunc
	// pveAPI answers the Proxmox API items of Zabbix templates (pveapi.go).
	pveAPI ProxmoxAPIFunc
	opnAPI OPNsenseAPIFunc
	// bi caches the rows of the BI feed between its pages (bi.go).
	bi biCache
	// kinds caches the kinds of the nodes for links by kind (kinds.go).
	kinds kindCache
	// core follows the alerts of ClusterForge itself (core.go).
	core coreHook
	// causes hangs problems below the outage they follow from (cause.go).
	causes causeHook
	// autolink links the monitoring templates of a cluster template to its
	// clusters (autolink.go).
	autolink autolinkHook
	// pubs gives every publication a website check (publications.go).
	pubs publicationHook
	// drill is the weekly drill of the alert chain (drill.go).
	drill drillHook
}

// NewService makes the service; ev may be nil in tests.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, ev: ev, log: log, eng: engineState{
		history: map[uuid.UUID]map[string][]Sample{}, silent: map[itemRef]time.Time{}, na: map[itemRef]bool{}, due: map[itemRef]time.Time{},
	}}
}

func (s *Service) audit(ctx context.Context, actor events.Actor, subject string, id uuid.UUID, action string, payload map[string]any) {
	s.auditName(ctx, actor, subject, id.String(), action, payload)
}

// auditName writes an event about something that has a name, not an id.
func (s *Service) auditName(ctx context.Context, actor events.Actor, subject, id string, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: subject, SubjectID: id, Action: action, Payload: payload}); err != nil {
		s.log.Warn("monitor: audit", "action", action, "err", err)
	}
}

func js(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only plain structs and maps are marshalled here
	}
	return b
}

func unjs[T any](b []byte, dst *T) {
	if len(b) == 0 {
		return
	}
	_ = json.Unmarshal(b, dst)
}

// dbErr maps database errors to the errors of this package.
func dbErr(err error) error {
	var pe *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case errors.As(err, &pe) && pe.Code == "23505":
		return ErrConflict
	case errors.As(err, &pe) && pe.Code == "23503":
		return ErrNotFound
	}
	return err
}

// --- Templates ---------------------------------------------------------------

const templateCols = `t.id, t.name, t.description, t.source, t.version, t.macros, t.valuemaps, t.tags, t.linked, t.created_at, t.updated_at`

func scanTemplate(row pgx.Row, extra ...any) (Template, error) {
	var t Template
	var macros, vms, tags []byte
	dst := append([]any{&t.ID, &t.Name, &t.Description, &t.Source, &t.Version, &macros, &vms, &tags, &t.Linked, &t.CreatedAt, &t.UpdatedAt}, extra...)
	if err := row.Scan(dst...); err != nil {
		return t, err
	}
	t.Macros, t.ValueMaps, t.Tags = []Macro{}, []ValueMap{}, []Tag{}
	if t.Linked == nil {
		t.Linked = []string{}
	}
	unjsMacros(macros, &t.Macros)
	unjs(vms, &t.ValueMaps)
	unjs(tags, &t.Tags)
	return t, nil
}

// ListTemplates gives all templates with their counts, by name.
func (s *Service) ListTemplates(ctx context.Context) ([]Template, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+templateCols+`,
		(SELECT count(*) FROM mon_items i WHERE i.template_id = t.id),
		(SELECT count(*) FROM mon_triggers g WHERE g.template_id = t.id),
		(SELECT count(*) FROM mon_template_links l WHERE l.template_id = t.id)
		FROM mon_templates t ORDER BY lower(t.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Template{}
	for rows.Next() {
		var items, triggers, links int
		t, err := scanTemplate(rows, &items, &triggers, &links)
		if err != nil {
			return nil, err
		}
		t.Items, t.Triggers, t.Links = items, triggers, links
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTemplate gives a template with its items, triggers and links.
func (s *Service) GetTemplate(ctx context.Context, id uuid.UUID) (TemplateDetail, error) {
	t, err := scanTemplate(s.pool.QueryRow(ctx, `SELECT `+templateCols+` FROM mon_templates t WHERE t.id = $1`, id))
	if err != nil {
		return TemplateDetail{}, dbErr(err)
	}
	d := TemplateDetail{Template: t}
	if d.ItemList, err = s.items(ctx, `template_id = $1`, id); err != nil {
		return d, err
	}
	if d.TriggerList, err = s.triggers(ctx, `template_id = $1`, id); err != nil {
		return d, err
	}
	if d.LinkList, err = s.links(ctx, id); err != nil {
		return d, err
	}
	d.Items, d.Triggers, d.Links = len(d.ItemList), len(d.TriggerList), len(d.LinkList)
	return d, nil
}

// CreateTemplate makes a custom template.
func (s *Service) CreateTemplate(ctx context.Context, actor events.Actor, in TemplateInput) (Template, error) {
	return s.createTemplate(ctx, actor, in, "custom", "")
}

func (s *Service) createTemplate(ctx context.Context, actor events.Actor, in TemplateInput, source, version string) (Template, error) {
	if err := in.normalize(); err != nil {
		return Template{}, err
	}
	t, err := scanTemplate(s.pool.QueryRow(ctx, `INSERT INTO mon_templates AS t (name, description, source, version, macros, valuemaps, tags, linked)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+templateCols,
		in.Name, in.Description, source, version, jsMacros(in.Macros), js(in.ValueMaps), js(in.Tags), in.Linked))
	if err != nil {
		return t, dbErr(err)
	}
	s.audit(ctx, actor, "mon_template", t.ID, EventTemplateSaved, map[string]any{"name": t.Name, "new": true})
	return t, nil
}

// UpdateTemplate changes name, description, macros, value maps and tags.
func (s *Service) UpdateTemplate(ctx context.Context, actor events.Actor, id uuid.UUID, in TemplateInput) (Template, error) {
	if err := in.normalize(); err != nil {
		return Template{}, err
	}
	var oldMacros []byte
	if err := s.pool.QueryRow(ctx, `SELECT macros FROM mon_templates WHERE id = $1`, id).Scan(&oldMacros); err != nil {
		return Template{}, dbErr(err)
	}
	var stored []Macro
	unjsMacros(oldMacros, &stored)
	in.Macros = keepSecretMacros(stored, in.Macros)
	t, err := scanTemplate(s.pool.QueryRow(ctx, `UPDATE mon_templates t SET name = $2, description = $3, macros = $4, valuemaps = $5, tags = $6, linked = $7, updated_at = now()
		WHERE id = $1 RETURNING `+templateCols,
		id, in.Name, in.Description, jsMacros(in.Macros), js(in.ValueMaps), js(in.Tags), in.Linked))
	if err != nil {
		return t, dbErr(err)
	}
	s.audit(ctx, actor, "mon_template", id, EventTemplateSaved, map[string]any{"name": t.Name})
	return t, nil
}

// DeleteTemplate removes a template with its items, triggers and links.
// Built-in templates stay; unlink them instead.
func (s *Service) DeleteTemplate(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name, source string
	if err := s.pool.QueryRow(ctx, `SELECT name, source FROM mon_templates WHERE id = $1`, id).Scan(&name, &source); err != nil {
		return dbErr(err)
	}
	if source == "builtin" {
		return ErrBuiltin
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_templates WHERE id = $1`, id); err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_template", id, EventTemplateDeleted, map[string]any{"name": name})
	return nil
}

func (s *Service) touch(ctx context.Context, templateID *uuid.UUID) {
	if templateID != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE mon_templates SET updated_at = now() WHERE id = $1`, *templateID)
	}
}

// --- Items -------------------------------------------------------------------

const itemCols = `id, template_id, host_id, key, name, type, value_type, delay, history, trends, units, master_key, params, preprocessing, valuemap, tags, description, enabled`

func scanItem(row pgx.Row) (Item, error) {
	var it Item
	var params, pre, tags []byte
	if err := row.Scan(&it.ID, &it.TemplateID, &it.HostID, &it.Key, &it.Name, &it.Type, &it.ValueType, &it.Delay, &it.History, &it.Trends,
		&it.Units, &it.MasterKey, &params, &pre, &it.ValueMap, &tags, &it.Description, &it.Enabled); err != nil {
		return it, err
	}
	it.Params, it.Preprocessing, it.Tags = map[string]any{}, []Step{}, []Tag{}
	unjsParams(params, &it.Params)
	unjs(pre, &it.Preprocessing)
	unjs(tags, &it.Tags)
	return it, nil
}

func (s *Service) items(ctx context.Context, where string, args ...any) ([]Item, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+itemCols+` FROM mon_items WHERE `+where+` ORDER BY key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// checkMaster: the master of a dependent item must exist in the same
// template, and an item cannot be removed while others depend on it.
func (s *Service) checkMaster(ctx context.Context, templateID uuid.UUID, in ItemInput) error {
	if in.MasterKey == "" {
		return nil
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM mon_items WHERE template_id = $1 AND key = $2`, templateID, in.MasterKey).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("master_key %q: geen item met die sleutel in deze template", in.MasterKey)
	}
	return nil
}

// CreateItem adds an item to a template.
func (s *Service) CreateItem(ctx context.Context, actor events.Actor, templateID uuid.UUID, in ItemInput) (Item, error) {
	if err := in.normalize(); err != nil {
		return Item{}, err
	}
	if err := s.checkMaster(ctx, templateID, in); err != nil {
		return Item{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	it, err := scanItem(s.pool.QueryRow(ctx, `INSERT INTO mon_items (template_id, key, name, type, value_type, delay, history, trends, units, master_key, params, preprocessing, valuemap, tags, description, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16) RETURNING `+itemCols,
		templateID, in.Key, in.Name, in.Type, in.ValueType, in.Delay, in.History, in.Trends, in.Units, in.MasterKey,
		jsParams(in.Params), js(in.Preprocessing), in.ValueMap, js(in.Tags), in.Description, enabled))
	if err != nil {
		return it, dbErr(err)
	}
	s.touch(ctx, &templateID)
	s.audit(ctx, actor, "mon_item", it.ID, EventItemSaved, map[string]any{"key": it.Key, "new": true})
	return it, nil
}

// UpdateItem changes an item. The key of an item that others depend on
// cannot change.
func (s *Service) UpdateItem(ctx context.Context, actor events.Actor, id uuid.UUID, in ItemInput) (Item, error) {
	if err := in.normalize(); err != nil {
		return Item{}, err
	}
	old, err := scanItem(s.pool.QueryRow(ctx, `SELECT `+itemCols+` FROM mon_items WHERE id = $1`, id))
	if err != nil {
		return old, dbErr(err)
	}
	if old.TemplateID != nil {
		if err := s.checkMaster(ctx, *old.TemplateID, in); err != nil {
			return old, err
		}
		if old.Key != in.Key {
			if n, err := s.dependents(ctx, *old.TemplateID, old.Key); err != nil {
				return old, err
			} else if n > 0 {
				return old, invalid("%d afhankelijke items gebruiken %s als master; pas die eerst aan", n, old.Key)
			}
		}
	}
	in.Params = keepSecretParams(old.Params, in.Params)
	enabled := in.Enabled == nil || *in.Enabled
	it, err := scanItem(s.pool.QueryRow(ctx, `UPDATE mon_items SET key = $2, name = $3, type = $4, value_type = $5, delay = $6, history = $7, trends = $8, units = $9,
		master_key = $10, params = $11, preprocessing = $12, valuemap = $13, tags = $14, description = $15, enabled = $16
		WHERE id = $1 RETURNING `+itemCols,
		id, in.Key, in.Name, in.Type, in.ValueType, in.Delay, in.History, in.Trends, in.Units, in.MasterKey,
		jsParams(in.Params), js(in.Preprocessing), in.ValueMap, js(in.Tags), in.Description, enabled))
	if err != nil {
		return it, dbErr(err)
	}
	s.touch(ctx, it.TemplateID)
	s.audit(ctx, actor, "mon_item", id, EventItemSaved, map[string]any{"key": it.Key})
	return it, nil
}

func (s *Service) dependents(ctx context.Context, templateID uuid.UUID, key string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM mon_items WHERE template_id = $1 AND master_key = $2`, templateID, key).Scan(&n)
	return n, err
}

// DeleteItem removes an item, unless dependent items still use it.
func (s *Service) DeleteItem(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := scanItem(s.pool.QueryRow(ctx, `SELECT `+itemCols+` FROM mon_items WHERE id = $1`, id))
	if err != nil {
		return dbErr(err)
	}
	if old.TemplateID != nil {
		if n, err := s.dependents(ctx, *old.TemplateID, old.Key); err != nil {
			return err
		} else if n > 0 {
			return invalid("%d afhankelijke items gebruiken %s als master; verwijder die eerst", n, old.Key)
		}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_items WHERE id = $1`, id); err != nil {
		return err
	}
	s.touch(ctx, old.TemplateID)
	s.audit(ctx, actor, "mon_item", id, EventItemDeleted, map[string]any{"key": old.Key})
	return nil
}

// --- Triggers ----------------------------------------------------------------

const triggerCols = `id, template_id, host_id, name, expression, recovery_expression, severity, scope, depends_on, manual_close, tags, description, enabled`

func scanTrigger(row pgx.Row) (Trigger, error) {
	var t Trigger
	var deps, tags []byte
	var sev int16
	if err := row.Scan(&t.ID, &t.TemplateID, &t.HostID, &t.Name, &t.Expression, &t.RecoveryExpression, &sev, &t.Scope, &deps,
		&t.ManualClose, &tags, &t.Description, &t.Enabled); err != nil {
		return t, err
	}
	t.Severity = int(sev)
	t.DependsOn, t.Tags = []string{}, []Tag{}
	unjs(deps, &t.DependsOn)
	unjs(tags, &t.Tags)
	return t, nil
}

func (s *Service) triggers(ctx context.Context, where string, args ...any) ([]Trigger, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+triggerCols+` FROM mon_triggers WHERE `+where+` ORDER BY severity DESC, name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Trigger{}
	for rows.Next() {
		t, err := scanTrigger(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) checkDeps(ctx context.Context, templateID uuid.UUID, in TriggerInput) error {
	for _, d := range in.DependsOn {
		var n int
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM mon_triggers WHERE template_id = $1 AND name = $2`, templateID, d).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return invalid("afhankelijk van %q: geen trigger met die naam in deze template", d)
		}
	}
	return nil
}

// CreateTrigger adds a trigger to a template.
func (s *Service) CreateTrigger(ctx context.Context, actor events.Actor, templateID uuid.UUID, in TriggerInput) (Trigger, error) {
	if err := in.normalize(); err != nil {
		return Trigger{}, err
	}
	if err := s.checkDeps(ctx, templateID, in); err != nil {
		return Trigger{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	t, err := scanTrigger(s.pool.QueryRow(ctx, `INSERT INTO mon_triggers (template_id, name, expression, recovery_expression, severity, scope, depends_on, manual_close, tags, description, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING `+triggerCols,
		templateID, in.Name, in.Expression, in.RecoveryExpression, *in.Severity, in.Scope, js(in.DependsOn), in.ManualClose, js(in.Tags), in.Description, enabled))
	if err != nil {
		return t, dbErr(err)
	}
	s.touch(ctx, &templateID)
	s.audit(ctx, actor, "mon_trigger", t.ID, EventTriggerSaved, map[string]any{"name": t.Name, "new": true})
	return t, nil
}

// UpdateTrigger changes a trigger.
func (s *Service) UpdateTrigger(ctx context.Context, actor events.Actor, id uuid.UUID, in TriggerInput) (Trigger, error) {
	if err := in.normalize(); err != nil {
		return Trigger{}, err
	}
	old, err := scanTrigger(s.pool.QueryRow(ctx, `SELECT `+triggerCols+` FROM mon_triggers WHERE id = $1`, id))
	if err != nil {
		return old, dbErr(err)
	}
	if old.TemplateID != nil {
		if err := s.checkDeps(ctx, *old.TemplateID, in); err != nil {
			return old, err
		}
	}
	enabled := in.Enabled == nil || *in.Enabled
	t, err := scanTrigger(s.pool.QueryRow(ctx, `UPDATE mon_triggers SET name = $2, expression = $3, recovery_expression = $4, severity = $5, scope = $6,
		depends_on = $7, manual_close = $8, tags = $9, description = $10, enabled = $11 WHERE id = $1 RETURNING `+triggerCols,
		id, in.Name, in.Expression, in.RecoveryExpression, *in.Severity, in.Scope, js(in.DependsOn), in.ManualClose, js(in.Tags), in.Description, enabled))
	if err != nil {
		return t, dbErr(err)
	}
	if old.TemplateID != nil && old.Name != t.Name {
		// Keep dependencies on the renamed trigger.
		_, _ = s.pool.Exec(ctx, `UPDATE mon_triggers SET depends_on = (
			SELECT coalesce(jsonb_agg(CASE WHEN d = to_jsonb($2::text) THEN to_jsonb($3::text) ELSE d END), '[]') FROM jsonb_array_elements(depends_on) d)
			WHERE template_id = $1 AND depends_on ? $2`, *old.TemplateID, old.Name, t.Name)
	}
	s.touch(ctx, t.TemplateID)
	s.audit(ctx, actor, "mon_trigger", id, EventTriggerSaved, map[string]any{"name": t.Name})
	return t, nil
}

// DeleteTrigger removes a trigger and the dependencies on it.
func (s *Service) DeleteTrigger(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := scanTrigger(s.pool.QueryRow(ctx, `SELECT `+triggerCols+` FROM mon_triggers WHERE id = $1`, id))
	if err != nil {
		return dbErr(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_triggers WHERE id = $1`, id); err != nil {
		return err
	}
	if old.TemplateID != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE mon_triggers SET depends_on = depends_on - $2 WHERE template_id = $1 AND depends_on ? $2`, *old.TemplateID, old.Name)
	}
	s.touch(ctx, old.TemplateID)
	s.audit(ctx, actor, "mon_trigger", id, EventTriggerDeleted, map[string]any{"name": old.Name})
	return nil
}

// --- Links -------------------------------------------------------------------

func (s *Service) links(ctx context.Context, templateID uuid.UUID) ([]Link, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.id, l.template_id, l.host_id, l.cluster_id, l.role, l.node_kind,
		coalesce(h.name, c.name, l.role, l.node_kind, '')
		FROM mon_template_links l
		LEFT JOIN mon_hosts h ON h.id = l.host_id
		LEFT JOIN clusters c ON c.id = l.cluster_id
		WHERE l.template_id = $1 ORDER BY 7`, templateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.ID, &l.TemplateID, &l.HostID, &l.ClusterID, &l.Role, &l.NodeKind, &l.Target); err != nil {
			return nil, err
		}
		if l.NodeKind != nil {
			l.Target = kindName(*l.NodeKind)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// CreateLink applies a template to a host, a cluster, a role or a kind of
// node.
func (s *Service) CreateLink(ctx context.Context, actor events.Actor, templateID uuid.UUID, in LinkInput) (Link, error) {
	n := 0
	for _, set := range []bool{in.HostID != nil, in.ClusterID != nil, in.Role != nil && *in.Role != "", in.NodeKind != nil && *in.NodeKind != ""} {
		if set {
			n++
		}
	}
	if n != 1 {
		return Link{}, invalid("kies precies één: een host, een cluster, een rol of een soort node")
	}
	if in.Role != nil && *in.Role == "" {
		in.Role = nil
	}
	if in.NodeKind != nil && *in.NodeKind == "" {
		in.NodeKind = nil
	}
	if in.NodeKind != nil && !slices.ContainsFunc(NodeKinds(), func(k NodeKind) bool { return k.Kind == *in.NodeKind }) {
		return Link{}, invalid("onbekende soort node %q", *in.NodeKind)
	}
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO mon_template_links (template_id, host_id, cluster_id, role, node_kind) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		templateID, in.HostID, in.ClusterID, in.Role, in.NodeKind).Scan(&id)
	if err != nil {
		return Link{}, dbErr(err)
	}
	s.forgetKinds()
	ls, err := s.links(ctx, templateID)
	if err != nil {
		return Link{}, err
	}
	for _, l := range ls {
		if l.ID == id {
			s.audit(ctx, actor, "mon_template", templateID, EventLinkSaved, map[string]any{"target": l.Target})
			return l, nil
		}
	}
	return Link{}, ErrNotFound
}

// DeleteLink removes a link.
func (s *Service) DeleteLink(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var templateID uuid.UUID
	if err := s.pool.QueryRow(ctx, `DELETE FROM mon_template_links WHERE id = $1 RETURNING template_id`, id).Scan(&templateID); err != nil {
		return dbErr(err)
	}
	s.audit(ctx, actor, "mon_template", templateID, EventLinkDeleted, map[string]any{"link": id.String()})
	return nil
}

// --- Hosts -------------------------------------------------------------------

// SyncNodes makes a host for every node that has none. Node hosts go away
// with their node (ON DELETE CASCADE).
func (s *Service) SyncNodes(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO mon_hosts (node_id, name, address, kind, mode)
		SELECT n.id, n.hostname, '', 'node', $1 FROM nodes n
		WHERE NOT EXISTS (SELECT 1 FROM mon_hosts h WHERE h.node_id = n.id)
		  AND NOT EXISTS (SELECT 1 FROM mon_hosts h WHERE h.name = n.hostname)
		ON CONFLICT DO NOTHING`, s.DefaultMode(ctx))
	return err
}

const hostCols = `h.id, h.node_id, h.name, h.address, h.kind, h.mode, h.macros, h.tags, h.enabled, h.created_at, n.cluster_id, coalesce(c.name, ''), coalesce(h.proxy, ''), h.proxy_fixed, h.proxy_network`

func scanHost(row pgx.Row) (Host, error) {
	var h Host
	var macros, tags []byte
	if err := row.Scan(&h.ID, &h.NodeID, &h.Name, &h.Address, &h.Kind, &h.Mode, &macros, &tags, &h.Enabled, &h.CreatedAt, &h.ClusterID, &h.ClusterName, &h.Proxy, &h.ProxyFixed, &h.ProxyNetwork); err != nil {
		return h, err
	}
	h.Macros, h.Tags, h.Templates = []Macro{}, []Tag{}, []string{}
	unjsMacros(macros, &h.Macros)
	unjs(tags, &h.Tags)
	return h, nil
}

const hostFrom = ` FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id LEFT JOIN clusters c ON c.id = n.cluster_id`

// ListHosts gives all hosts with the templates that apply to them, after
// adding the nodes that have no host yet.
func (s *Service) ListHosts(ctx context.Context) ([]Host, error) {
	if err := s.SyncNodes(ctx); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+hostCols+hostFrom+` ORDER BY c.name NULLS LAST, h.name`)
	if err != nil {
		return nil, err
	}
	hosts := []Host{}
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		hosts = append(hosts, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	applied, err := s.appliedTemplates(ctx)
	if err != nil {
		return nil, err
	}
	for i := range hosts {
		hosts[i].Templates = applied[hosts[i].ID]
		if hosts[i].Templates == nil {
			hosts[i].Templates = []string{}
		}
	}
	return hosts, nil
}

// appliedTemplates gives per host the names of the templates that apply:
// linked to the host, to its cluster, to the role of its node or to its kind.
func (s *Service) appliedTemplates(ctx context.Context) (map[uuid.UUID][]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT h.id, t.name
		FROM mon_hosts h
		LEFT JOIN nodes n ON n.id = h.node_id
		JOIN mon_template_links l ON l.host_id = h.id
			OR (l.cluster_id IS NOT NULL AND l.cluster_id = n.cluster_id)
			OR (l.role IS NOT NULL AND l.role = n.role)
		JOIN mon_templates t ON t.id = l.template_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byKind, err := s.kindTemplates(ctx)
	if err != nil {
		return nil, err
	}
	if len(byKind) > 0 {
		kinds, err := s.hostKinds(ctx)
		if err != nil {
			return nil, err
		}
		for id, ks := range kinds {
			for _, k := range ks {
				for _, name := range byKind[k] {
					if !slices.Contains(out[id], name) {
						out[id] = append(out[id], name)
					}
				}
			}
		}
	}
	for _, v := range out {
		sort.Strings(v)
	}
	return out, nil
}

// kindTemplates gives per kind of node the names of the templates linked
// to it.
func (s *Service) kindTemplates(ctx context.Context) (map[string][]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.node_kind, t.name FROM mon_template_links l
		JOIN mon_templates t ON t.id = l.template_id WHERE l.node_kind IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var kind, name string
		if err := rows.Scan(&kind, &name); err != nil {
			return nil, err
		}
		out[kind] = append(out[kind], name)
	}
	return out, rows.Err()
}

func (s *Service) host(ctx context.Context, id uuid.UUID) (Host, error) {
	h, err := scanHost(s.pool.QueryRow(ctx, `SELECT `+hostCols+hostFrom+` WHERE h.id = $1`, id))
	return h, dbErr(err)
}

// CreateHost adds a device without an agent.
func (s *Service) CreateHost(ctx context.Context, actor events.Actor, in HostInput) (Host, error) {
	if in.Mode == "" {
		in.Mode = s.DefaultMode(ctx)
	}
	if err := in.normalize(true); err != nil {
		return Host{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO mon_hosts (name, address, kind, mode, macros, tags, enabled) VALUES ($1, $2, 'device', $3, $4, $5, $6) RETURNING id`,
		in.Name, in.Address, in.Mode, jsMacros(in.Macros), js(in.Tags), enabled).Scan(&id)
	if err != nil {
		return Host{}, dbErr(err)
	}
	if in.Proxy != nil && *in.Proxy != "" {
		if err := s.setProxy(ctx, id, *in.Proxy); err != nil {
			return Host{}, err
		}
	}
	s.audit(ctx, actor, "mon_host", id, EventHostSaved, map[string]any{"name": in.Name, "new": true})
	return s.host(ctx, id)
}

// UpdateHost changes a host. A node host keeps its name and address (they
// come from the node).
func (s *Service) UpdateHost(ctx context.Context, actor events.Actor, id uuid.UUID, in HostInput) (Host, error) {
	old, err := s.host(ctx, id)
	if err != nil {
		return old, err
	}
	device := old.Kind == "device"
	if in.Mode == "" {
		in.Mode = old.Mode
	}
	if err := in.normalize(device); err != nil {
		return old, err
	}
	if !device {
		in.Name, in.Address = old.Name, old.Address
	}
	in.Macros = keepSecretMacros(old.Macros, in.Macros)
	enabled := in.Enabled == nil || *in.Enabled
	if _, err := s.pool.Exec(ctx, `UPDATE mon_hosts SET name = $2, address = $3, mode = $4, macros = $5, tags = $6, enabled = $7 WHERE id = $1`,
		id, in.Name, in.Address, in.Mode, jsMacros(in.Macros), js(in.Tags), enabled); err != nil {
		return old, dbErr(err)
	}
	if enabled != old.Enabled {
		// An admin chose the state: a subnet rule no longer switches it
		// back, and neither does the check of a publication.
		_, _ = s.pool.Exec(ctx, `UPDATE mon_subnet_found SET disabled_by_rule = false WHERE host_id = $1`, id)
		_, _ = s.pool.Exec(ctx, `UPDATE mon_publication_checks SET switched_off = false WHERE host_id = $1`, id)
	}
	payload := map[string]any{"name": in.Name}
	if old.Mode != in.Mode {
		payload["mode"] = in.Mode
	}
	if in.Proxy != nil && (*in.Proxy != old.Proxy || (*in.Proxy != "") != old.ProxyFixed) {
		if err := s.setProxy(ctx, id, *in.Proxy); err != nil {
			return old, err
		}
		payload["proxy"] = *in.Proxy
	}
	s.audit(ctx, actor, "mon_host", id, EventHostSaved, payload)
	return s.host(ctx, id)
}

// DeleteHost removes a device; node hosts go with their node.
func (s *Service) DeleteHost(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	old, err := s.host(ctx, id)
	if err != nil {
		return err
	}
	if old.Kind != "device" {
		return ErrBuiltin
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_hosts WHERE id = $1`, id); err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_host", id, EventHostDeleted, map[string]any{"name": old.Name})
	return nil
}

// --- Problems ----------------------------------------------------------------

// ListProblems gives the open problems, or with resolved also those
// resolved in the last 7 days; newest first, at most limit.
func (s *Service) ListProblems(ctx context.Context, resolved bool, limit int) ([]Problem, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	where := `p.resolved_at IS NULL`
	if resolved {
		where = `(p.resolved_at IS NULL OR p.resolved_at > now() - interval '7 days')`
	}
	return s.listProblems(ctx, where+` ORDER BY p.resolved_at IS NOT NULL, p.severity DESC, p.opened_at DESC LIMIT $1`, limit)
}

func (s *Service) listProblems(ctx context.Context, where string, args ...any) ([]Problem, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.trigger_id, p.host_id, coalesce(h.name, ''), coalesce(p.cluster_id, n.cluster_id), coalesce(c.name, ''),
		p.name, p.severity, p.opened_at, p.resolved_at, p.acknowledged_at, coalesce(u.username, ''), p.suppressed, p.last_value, p.comments,
		coalesce(t.manual_close, p.source NOT IN ('', '`+SourceCause+`')), coalesce(h.tags, '[]'::jsonb), coalesce(n.role, ''), coalesce(c.environment::text, ''), p.source, p.no_end, p.source_key, p.snoozed_until,
		p.cause_id, (SELECT count(*) FROM mon_problems k WHERE k.cause_id = p.id)
		FROM mon_problems p
		LEFT JOIN mon_hosts h ON h.id = p.host_id
		LEFT JOIN nodes n ON n.id = h.node_id
		LEFT JOIN clusters c ON c.id = coalesce(p.cluster_id, n.cluster_id)
		LEFT JOIN users u ON u.id = p.acknowledged_by
		LEFT JOIN mon_triggers t ON t.id = p.trigger_id
		WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Problem{}
	for rows.Next() {
		var p Problem
		var sev int16
		var comments, tags []byte
		h := &engHost{}
		if err := rows.Scan(&p.ID, &p.TriggerID, &p.HostID, &p.HostName, &p.ClusterID, &p.ClusterName, &p.Name, &sev,
			&p.OpenedAt, &p.ResolvedAt, &p.AcknowledgedAt, &p.AcknowledgedBy, &p.Suppressed, &p.LastValue, &comments, &p.ManualClose,
			&tags, &h.role, &h.env, &p.Source, &p.noEnd, &p.sourceKey, &p.SnoozedUntil, &p.CauseID, &p.Consequences); err != nil {
			return nil, err
		}
		unjs(tags, &h.tags)
		h.clusterName = p.ClusterName
		p.Tags = h.allTags()
		p.Severity = int(sev)
		p.Comments = []ProblemComment{}
		unjs(comments, &p.Comments)
		out = append(out, p)
	}
	return out, rows.Err()
}
