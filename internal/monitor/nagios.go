package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Import from Nagios: the object configuration of a Nagios (or Nagios
// compatible) server becomes hosts, templates, triggers and alert actions.
// Nothing of Nagios is shipped; the admin pastes their own configuration.
//
//   - Hosts match a ClusterForge node or device by name or address; the
//     rest become devices. Host groups and contact groups become tags,
//     custom variables (_NAME) user macros {$NAME}.
//   - Services that apply to a whole host group go into one template per
//     group, linked to every host of the group; other services and the
//     host check into a template per host. Nagios templates (use) are
//     resolved first, so inherited settings count.
//   - Every check is translated into items and triggers (nagios_checks.go)
//     or reported as skipped with the reason.
//   - Contact groups become alert actions, switched off, with the mail
//     addresses of their contacts in the report: a mail channel with those
//     addresses is chosen in the action before it is switched on.

// NagiosTemplatePrefix starts the name of every template the import makes.
const NagiosTemplatePrefix = "Nagios-import: "

// NagiosInput is what POST /monitor/import/nagios takes.
type NagiosInput struct {
	Content string `json:"content"`
	DryRun  bool   `json:"dry_run"`
	// Replace renews templates from an earlier Nagios import.
	Replace bool `json:"replace"`
	// Mode of the hosts that are created; existing hosts keep theirs.
	Mode string `json:"mode"`
}

// NagiosReport says what came over and what did not.
type NagiosReport struct {
	DryRun    bool           `json:"dry_run"`
	Templates ImportReport   `json:"templates"`
	Hosts     []MigrateHost  `json:"hosts"`
	Actions   []NagiosAction `json:"actions"`
	// Unsupported counts object types the import does not read.
	Unsupported map[string]int `json:"unsupported"`
}

// NagiosAction is the alert action for one contact group.
type NagiosAction struct {
	Name         string     `json:"name"`
	ContactGroup string     `json:"contact_group"`
	Action       string     `json:"action"` // created, exists
	ID           *uuid.UUID `json:"id,omitempty"`
	Emails       []string   `json:"emails"`
	Contacts     []string   `json:"contacts"`
}

// nagHostPlan is one Nagios host with its templates.
type nagHostPlan struct {
	obj       *nagObject
	name      string
	address   string
	groups    []string
	contacts  []string
	macros    []Macro
	templates []string
	enabled   bool
}

// nagPlan is the whole import before it is written.
type nagPlan struct {
	templates []plannedTemplate
	hosts     []nagHostPlan
	contacts  []NagiosAction
	// agentOnly names the host templates with checks that need the agent.
	agentOnly map[string]bool
}

func nagTemplateName(s string) string {
	return NagiosTemplatePrefix + strings.ReplaceAll(s, "/", "-")
}

// nagDelay reads check_interval (minutes, the default interval_length).
func nagDelay(o *nagObject) string {
	v := orDef(o.get("check_interval"), o.get("normal_check_interval"))
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 {
		return "5m"
	}
	if f < 1 {
		return "1m"
	}
	return strconv.Itoa(int(f+0.5)) + "m"
}

func nagAttempts(o *nagObject) int {
	n, err := strconv.Atoi(o.get("max_check_attempts"))
	if err != nil || n < 1 {
		return 3
	}
	return min(n, 10)
}

// planNagios turns the parsed configuration into templates and hosts.
func planNagios(cfg *nagConfig) nagPlan {
	plan := nagPlan{agentOnly: map[string]bool{}}
	byName := map[string]*plannedTemplate{}
	tplFor := func(name, desc string) *plannedTemplate {
		if p, ok := byName[name]; ok {
			return p
		}
		plan.templates = append(plan.templates, plannedTemplate{
			report: TemplateReport{Name: name, Skipped: []SkipEntry{}, Unread: []SkipEntry{}},
			input:  TemplateInput{Name: name, Description: desc, Macros: []Macro{}, ValueMaps: []ValueMap{}, Tags: []Tag{{Tag: "source", Value: "nagios"}}, Linked: []string{}},
			source: "nagios", version: "1",
		})
		p := &plan.templates[len(plan.templates)-1]
		byName[name] = p
		return p
	}
	add := func(p *plannedTemplate, c nagCheck, s nagSvc) []Macro {
		mapped, err := translateCheck(c, s)
		if err != nil {
			p.report.Skipped = append(p.report.Skipped, SkipEntry{Kind: "check", Name: s.Name, Reason: err.Error()})
			return nil
		}
		if mapped.Agent {
			plan.agentOnly[p.input.Name] = true
		}
		for _, it := range mapped.Items {
			if !slices.ContainsFunc(p.items, func(x ItemInput) bool { return x.Key == it.Key }) {
				p.items = append(p.items, it)
			}
		}
		for _, t := range mapped.Triggers {
			if !slices.ContainsFunc(p.triggers, func(x TriggerInput) bool { return x.Name == t.Name }) {
				p.triggers = append(p.triggers, t)
			}
		}
		return mapped.Macros
	}
	// Services for a single host group (and nothing else) are shared.
	groupOf := func(s *nagObject) string {
		gs := s.list("hostgroup_name")
		if len(gs) == 1 && len(s.list("host_name")) == 0 && gs[0] != "*" && !strings.HasPrefix(gs[0], "!") {
			if _, ok := cfg.HostGroups[gs[0]]; ok {
				return gs[0]
			}
		}
		return ""
	}
	// The plans keep pointers into plan.templates: reserve room first so
	// appending never moves them.
	plan.templates = make([]plannedTemplate, 0, len(cfg.Hosts)+len(cfg.HostGroups)+1)
	groupDone := map[string]bool{}
	for _, h := range cfg.Hosts {
		name := h.get("host_name")
		hp := nagHostPlan{obj: h, name: name, address: orDef(h.get("address"), name), enabled: h.get("active_checks_enabled") != "0"}
		hp.groups = cfg.groupsOf(h)
		cgs := h.list("contact_groups")
		for k, v := range h.Fields {
			if strings.HasPrefix(k, "_") && len(k) > 1 {
				hp.macros = append(hp.macros, Macro{Macro: "{$" + macroSafe(k[1:]) + "}", Value: v, Description: "Nagios-variabele " + k,
					Secret: nagSecretName.MatchString(k) || nagSecretValue.MatchString(v)})
			}
		}
		sort.Slice(hp.macros, func(i, j int) bool { return hp.macros[i].Macro < hp.macros[j].Macro })
		own := tplFor(nagTemplateName(name), "Checks van de Nagios-host "+name+".")
		var refs []string
		if hc := h.get("check_command"); hc != "" {
			check := resolveCheck(hc, cfg.Commands)
			refs = check.secretRefs()
			hp.macros = mergeMacros(hp.macros, add(own, check,
				nagSvc{Name: "Host", Delay: nagDelay(h), Attempts: nagAttempts(h), Template: own.input.Name}))
		}
		for _, s := range cfg.servicesOf(h, hp.groups) {
			cgs = append(cgs, s.list("contact_groups")...)
			check := resolveCheck(s.get("check_command"), cfg.Commands)
			svc := nagSvc{Name: s.get("service_description"), Delay: nagDelay(s), Attempts: nagAttempts(s)}
			if s.get("active_checks_enabled") == "0" {
				continue // passive only: nothing to measure
			}
			refs = append(refs, check.secretRefs()...)
			if g := groupOf(s); g != "" {
				tpl := tplFor(nagTemplateName("groep "+g), "Checks die in Nagios voor de hostgroep "+g+" gelden.")
				if !slices.Contains(hp.templates, tpl.input.Name) {
					hp.templates = append(hp.templates, tpl.input.Name)
				}
				svc.Template = tpl.input.Name
				if groupDone[g+"\x00"+svc.Name] {
					// The template has the check; this host still needs its macros.
					if mapped, err := translateCheck(check, svc); err == nil {
						hp.macros = mergeMacros(hp.macros, mapped.Macros)
					}
					continue
				}
				groupDone[g+"\x00"+svc.Name] = true
				hp.macros = mergeMacros(hp.macros, add(tpl, check, svc))
				continue
			}
			svc.Template = own.input.Name
			hp.macros = mergeMacros(hp.macros, add(own, check, svc))
		}
		hp.contacts = uniq(cgs)
		// A macro a check brings that points at a custom variable of the
		// host ({$SNMP_COMMUNITY} = {$COMMUNITY}) takes its value. A variable
		// that is used as a credential is a secret itself.
		byMacro := map[string]int{}
		for i, m := range hp.macros {
			byMacro[m.Macro] = i
		}
		for i, m := range hp.macros {
			if !m.Secret && !macroName.MatchString(m.Value) {
				continue
			}
			hp.macros[i].Value = userMacro.ReplaceAllStringFunc(m.Value, func(name string) string {
				j, ok := byMacro[name]
				if !ok || j == i {
					return name
				}
				if m.Secret {
					refs = append(refs, name)
				}
				return hp.macros[j].Value
			})
		}
		for _, name := range refs {
			if j, ok := byMacro[name]; ok {
				hp.macros[j].Secret = true
			}
		}
		if len(own.items) > 0 {
			hp.templates = append([]string{own.input.Name}, hp.templates...)
		}
		plan.hosts = append(plan.hosts, hp)
	}
	// Host templates without anything to measure are not written; their
	// skipped checks stay in the report.
	for i := range plan.templates {
		p := &plan.templates[i]
		p.report.Items, p.report.Triggers = len(p.items), len(p.triggers)
		p.report.Macros = len(p.input.Macros)
		p.report.ReadableNow = len(p.items)
	}
	// Contact groups that are used become actions.
	used := map[string]bool{}
	for _, hp := range plan.hosts {
		for _, cg := range hp.contacts {
			used[cg] = true
		}
	}
	for _, cg := range mapKeys(used) {
		a := NagiosAction{Name: NagiosTemplatePrefix + cg, ContactGroup: cg, Emails: []string{}, Contacts: []string{}}
		var members []string
		if g, ok := cfg.ContactGroups[cg]; ok {
			members = g.list("members")
		}
		for cname, c := range cfg.Contacts {
			if slices.Contains(c.list("contactgroups"), cg) {
				members = append(members, cname)
			}
		}
		for _, cname := range uniq(members) {
			a.Contacts = append(a.Contacts, cname)
			if c, ok := cfg.Contacts[cname]; ok && c.get("email") != "" {
				a.Emails = append(a.Emails, c.get("email"))
			}
		}
		sort.Strings(a.Contacts)
		a.Emails = uniq(a.Emails)
		plan.contacts = append(plan.contacts, a)
	}
	return plan
}

// ImportNagios brings a Nagios object configuration over.
func (s *Service) ImportNagios(ctx context.Context, actor events.Actor, in NagiosInput) (NagiosReport, error) {
	if strings.TrimSpace(in.Content) == "" {
		return NagiosReport{}, invalid("plak de objectconfiguratie van Nagios")
	}
	if in.Mode == "" {
		in.Mode = "cf"
	}
	if !slices.Contains(HostModes, in.Mode) {
		return NagiosReport{}, invalid("onbekende stand %s", in.Mode)
	}
	cfg, err := parseNagios(in.Content)
	if err != nil {
		return NagiosReport{}, err
	}
	plan := planNagios(cfg)
	rep := NagiosReport{DryRun: in.DryRun, Templates: ImportReport{DryRun: in.DryRun, Templates: []TemplateReport{}},
		Hosts: []MigrateHost{}, Actions: []NagiosAction{}, Unsupported: cfg.Unsupported}
	written := map[string]bool{}
	for i := range plan.templates {
		p := &plan.templates[i]
		if len(p.items) == 0 {
			p.report.Action = "skipped"
			if p.report.Reason = "niets om te meten"; len(p.report.Skipped) > 0 {
				p.report.Reason = "geen van de checks kon worden omgezet"
			}
			rep.Templates.Templates = append(rep.Templates.Templates, p.report)
			continue
		}
		if err := p.input.normalize(); err != nil {
			p.report.Action, p.report.Reason = "skipped", err.Error()
			rep.Templates.Templates = append(rep.Templates.Templates, p.report)
			continue
		}
		if plan.agentOnly[p.input.Name] {
			p.report.ReadableHint = "checks via NRPE of SSH leest de ClusterForge-agent; ze werken alleen op hosts met de agent"
		}
		var existing uuid.UUID
		var source string
		err := s.pool.QueryRow(ctx, `SELECT id, source FROM mon_templates WHERE name = $1`, p.input.Name).Scan(&existing, &source)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			p.report.Action = "created"
		case err != nil:
			return rep, err
		case source != "nagios":
			p.report.Action, p.report.Reason = "skipped", "er bestaat al een eigen template met deze naam"
		case !in.Replace:
			p.report.Action, p.report.Reason = "skipped", "al geïmporteerd; kies vervangen om bij te werken"
			written[p.input.Name] = true // the earlier import still links
		default:
			p.report.Action = "replaced"
		}
		if p.report.Action != "skipped" {
			written[p.input.Name] = true
		}
		if in.DryRun || p.report.Action == "skipped" {
			rep.Templates.Templates = append(rep.Templates.Templates, p.report)
			continue
		}
		id, err := s.writeImport(ctx, p, existing)
		if err != nil {
			return rep, err
		}
		p.report.ID = &id
		s.audit(ctx, actor, "mon_template", id, EventTemplateImported, map[string]any{
			"name": p.input.Name, "items": p.report.Items, "triggers": p.report.Triggers, "skipped": len(p.report.Skipped),
			"action": p.report.Action, "from": "nagios",
		})
		rep.Templates.Templates = append(rep.Templates.Templates, p.report)
	}
	for _, hp := range plan.hosts {
		mh, err := s.nagiosHost(ctx, actor, in, hp, written)
		if err != nil {
			return rep, err
		}
		rep.Hosts = append(rep.Hosts, mh)
	}
	for _, a := range plan.contacts {
		var id uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT id FROM mon_actions WHERE name = $1`, a.Name).Scan(&id)
		switch {
		case err == nil:
			a.Action, a.ID = "exists", &id
		case !errors.Is(err, pgx.ErrNoRows):
			return rep, err
		default:
			a.Action = "created"
			if !in.DryRun {
				off := false
				act, err := s.SaveAction(ctx, actor, nil, ActionInput{Name: a.Name, Enabled: &off, Position: 100,
					Conditions: ActionConditions{MinSeverity: nagWarning, Tags: []Tag{{Tag: "contactgroup", Value: a.ContactGroup}}},
					Steps:      []ActionStep{{AfterMinutes: 0, Channels: []string{}}}})
				if err != nil {
					return rep, fmt.Errorf("actie %s: %w", a.Name, err)
				}
				a.ID = &act.ID
			}
		}
		rep.Actions = append(rep.Actions, a)
	}
	return rep, nil
}

// nagiosHost finds or creates the ClusterForge host of a Nagios host and
// links its templates.
func (s *Service) nagiosHost(ctx context.Context, actor events.Actor, in NagiosInput, hp nagHostPlan, written map[string]bool) (MigrateHost, error) {
	mh := MigrateHost{Name: hp.name, Address: hp.address, Templates: []string{}, Missing: []string{}}
	tags := []Tag{}
	for _, g := range hp.groups {
		tags = append(tags, Tag{Tag: "hostgroup", Value: g})
	}
	for _, cg := range hp.contacts {
		tags = append(tags, Tag{Tag: "contactgroup", Value: cg})
	}
	tags = dedupTags(tags)
	mh.Macros, mh.Tags = len(hp.macros), len(tags)
	for _, t := range hp.templates {
		if written[t] {
			mh.Templates = append(mh.Templates, t)
		}
	}
	alias := orDef(hp.obj.get("alias"), hp.name)
	var id uuid.UUID
	var kind string
	err := s.pool.QueryRow(ctx, `SELECT h.id, h.kind FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id
		WHERE lower(h.name) IN (lower($1), lower($2)) OR (n.id IS NOT NULL AND lower(n.hostname) IN (lower($1), lower($2)))
		ORDER BY (h.kind = 'node') DESC LIMIT 1`, hp.name, alias).Scan(&id, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		if ip, perr := netip.ParseAddr(hp.address); perr == nil {
			err = s.pool.QueryRow(ctx, `SELECT h.id, h.kind FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id
				WHERE n.primary_ip = $1 OR (h.kind = 'device' AND h.address = $2) ORDER BY (h.kind = 'node') DESC LIMIT 1`, ip, hp.address).Scan(&id, &kind)
		}
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		mh.Action = "created"
	case err != nil:
		return mh, err
	case kind == "node":
		mh.Action = "node"
	default:
		mh.Action = "updated"
	}
	if in.DryRun {
		return mh, nil
	}
	if mh.Action == "created" {
		h, err := s.CreateHost(ctx, actor, HostInput{Name: hp.name, Address: hp.address, Mode: in.Mode, Macros: hp.macros, Tags: tags, Enabled: &hp.enabled})
		if err != nil {
			mh.Action, mh.Reason = "skipped", err.Error()
			return mh, nil
		}
		id = h.ID
	} else {
		old, err := s.host(ctx, id)
		if err != nil {
			return mh, err
		}
		up := HostInput{Name: old.Name, Address: old.Address, Macros: mergeMacros(old.Macros, keepSecretFlag(old.Macros, hp.macros)),
			Tags: dedupTags(append(old.Tags, tags...)), Enabled: &old.Enabled}
		if _, err := s.UpdateHost(ctx, actor, id, up); err != nil {
			mh.Action, mh.Reason = "skipped", err.Error()
			return mh, nil
		}
	}
	mh.ID = &id
	for _, t := range mh.Templates {
		var tid uuid.UUID
		if err := s.pool.QueryRow(ctx, `SELECT id FROM mon_templates WHERE name = $1`, t).Scan(&tid); err != nil {
			continue
		}
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mon_template_links WHERE template_id = $1 AND host_id = $2)`, tid, id).Scan(&exists); err != nil {
			return mh, err
		}
		if !exists {
			hid := id
			if _, err := s.CreateLink(ctx, actor, tid, LinkInput{HostID: &hid}); err != nil {
				return mh, fmt.Errorf("template %s koppelen aan %s: %w", t, hp.name, err)
			}
		}
	}
	return mh, nil
}

// keepSecretFlag keeps a macro secret that is secret on the host already.
func keepSecretFlag(old, in []Macro) []Macro {
	out := slices.Clone(in)
	for i, m := range out {
		if slices.ContainsFunc(old, func(o Macro) bool { return o.Macro == m.Macro && o.Secret }) {
			out[i].Secret = true
		}
	}
	return out
}
