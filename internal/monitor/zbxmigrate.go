package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Migration from Zabbix: read the templates and hosts straight from the
// Zabbix API (the address and token of the Zabbix plugin) and bring them
// over in one go. The templates that hosts use (with the templates linked
// into them) go through the normal import; every host becomes a
// ClusterForge host, or is matched to the node it is, with its macros,
// tags (host groups become tags "hostgroup") and template links. A dry run
// reports all of it and writes nothing.

// EventZabbixMigrated is written after a migration that wrote something.
const EventZabbixMigrated = "monitor.zabbix_migrated"

// ZabbixCaller is the Zabbix API, as the Zabbix plugin's client offers it.
type ZabbixCaller interface {
	Call(ctx context.Context, method string, params, out any) error
	Version(ctx context.Context) (string, error)
}

// ZabbixAPIFunc gives the Zabbix API client; it fails when the Zabbix
// plugin has no address or token.
type ZabbixAPIFunc func(ctx context.Context) (ZabbixCaller, error)

// SetZabbixAPI gives the Zabbix API for the migration.
func (s *Service) SetZabbixAPI(f ZabbixAPIFunc) { s.zbxAPI = f }

// MigrateInput says what to bring over.
type MigrateInput struct {
	DryRun bool `json:"dry_run"`
	// Replace renews templates imported earlier.
	Replace bool `json:"replace"`
	// Mode is the mode of the hosts: zabbix (ClusterForge only shows),
	// both (default) or cf.
	Mode string `json:"mode"`
	// Hosts limits the migration to these Zabbix host names; empty = all.
	Hosts []string `json:"hosts"`
	// Disabled also brings hosts that are disabled in Zabbix (as disabled).
	Disabled bool `json:"disabled"`
}

// MigrateReport says what the migration did, or would do.
type MigrateReport struct {
	DryRun        bool          `json:"dry_run"`
	ZabbixVersion string        `json:"zabbix_version"`
	Templates     ImportReport  `json:"templates"`
	Hosts         []MigrateHost `json:"hosts"`
	// SecretMacros counts the secret and vault macros Zabbix does not hand
	// out: fill them in by hand on the host.
	SecretMacros int `json:"secret_macros"`
}

// MigrateHost is one Zabbix host in the report.
type MigrateHost struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	// Action: created, updated (an existing device), node (matched to a
	// ClusterForge node) or skipped.
	Action    string     `json:"action"`
	Reason    string     `json:"reason,omitempty"`
	ID        *uuid.UUID `json:"id,omitempty"`
	Templates []string   `json:"templates"`
	// Missing are linked templates ClusterForge does not have (skipped by
	// the import, or builtin Zabbix ones without anything to read).
	Missing []string `json:"missing"`
	Macros  int      `json:"macros"`
	Tags    int      `json:"tags"`
}

// Zabbix API shapes (only what is used).
type zbxAPIHost struct {
	HostID     string         `json:"hostid"`
	Host       string         `json:"host"`
	Name       string         `json:"name"`
	Status     string         `json:"status"`
	Parents    []zbxAPITplRef `json:"parentTemplates"`
	Interfaces []zbxAPIIface  `json:"interfaces"`
	Macros     []zbxAPIMacro  `json:"macros"`
	Tags       []Tag          `json:"tags"`
	HostGroups []zbxAPIGroup  `json:"hostgroups"`
	Groups     []zbxAPIGroup  `json:"groups"`
}

type zbxAPITplRef struct {
	TemplateID string `json:"templateid"`
	Host       string `json:"host"`
}

type zbxAPIIface struct {
	Type    string         `json:"type"`
	Main    string         `json:"main"`
	UseIP   string         `json:"useip"`
	IP      string         `json:"ip"`
	DNS     string         `json:"dns"`
	Port    string         `json:"port"`
	Details map[string]any `json:"details"`
}

type zbxAPIMacro struct {
	Macro       string `json:"macro"`
	Value       string `json:"value"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

type zbxAPIGroup struct {
	Name string `json:"name"`
}

type zbxAPITemplate struct {
	TemplateID string         `json:"templateid"`
	Host       string         `json:"host"`
	Parents    []zbxAPITplRef `json:"parentTemplates"`
}

// MigrateFromZabbix runs the migration.
func (s *Service) MigrateFromZabbix(ctx context.Context, actor events.Actor, in MigrateInput) (MigrateReport, error) {
	if s.zbxAPI == nil {
		return MigrateReport{}, invalid("de Zabbix API is niet beschikbaar")
	}
	if in.Mode == "" {
		in.Mode = "both"
	}
	if err := oneOf("mode", in.Mode, HostModes); err != nil {
		return MigrateReport{}, err
	}
	api, err := s.zbxAPI(ctx)
	if err != nil {
		return MigrateReport{}, invalid("Zabbix API: %v (vul adres en token in bij Zabbix → Agents)", err)
	}
	rep := MigrateReport{DryRun: in.DryRun, Hosts: []MigrateHost{}}
	if rep.ZabbixVersion, err = api.Version(ctx); err != nil {
		return rep, err
	}
	hosts, err := zbxHosts(ctx, api)
	if err != nil {
		return rep, err
	}
	if len(in.Hosts) > 0 {
		hosts = slices.DeleteFunc(hosts, func(h zbxAPIHost) bool { return !slices.Contains(in.Hosts, h.Host) })
	}
	if !in.Disabled {
		hosts = slices.DeleteFunc(hosts, func(h zbxAPIHost) bool { return h.Status != "0" })
	}

	// The templates the hosts use, with the templates linked into them.
	ids := map[string]bool{}
	for _, h := range hosts {
		for _, t := range h.Parents {
			ids[t.TemplateID] = true
		}
	}
	all, err := zbxTemplateClosure(ctx, api, ids)
	if err != nil {
		return rep, err
	}
	rep.Templates = ImportReport{DryRun: in.DryRun, Templates: []TemplateReport{}}
	if len(all) > 0 {
		var content string
		if err := api.Call(ctx, "configuration.export", map[string]any{
			"format": "yaml", "options": map[string]any{"templates": all},
		}, &content); err != nil {
			return rep, err
		}
		if rep.Templates, err = s.Import(ctx, actor, ImportInput{Content: content, DryRun: in.DryRun, Replace: in.Replace}); err != nil {
			return rep, err
		}
	}
	// The templates the import creates (in a dry run: would create).
	willHave := map[string]bool{}
	for _, t := range rep.Templates.Templates {
		willHave[t.Name] = t.Action == "created" || t.Action == "replaced"
	}

	for _, zh := range hosts {
		mh, secret, err := s.migrateHost(ctx, actor, in, zh, willHave)
		if err != nil {
			return rep, err
		}
		rep.SecretMacros += secret
		rep.Hosts = append(rep.Hosts, mh)
	}
	sort.SliceStable(rep.Hosts, func(i, j int) bool { return rep.Hosts[i].Name < rep.Hosts[j].Name })
	if !in.DryRun {
		created, updated := 0, 0
		for _, h := range rep.Hosts {
			switch h.Action {
			case "created":
				created++
			case "updated", "node":
				updated++
			}
		}
		s.audit(ctx, actor, "mon_template", uuid.Nil, EventZabbixMigrated, map[string]any{
			"templates": len(rep.Templates.Templates), "created": created, "updated": updated, "version": rep.ZabbixVersion})
	}
	return rep, nil
}

// zbxHosts reads every host; Zabbix before 6.2 calls host groups groups.
func zbxHosts(ctx context.Context, api ZabbixCaller) ([]zbxAPIHost, error) {
	params := map[string]any{
		"output":                []string{"hostid", "host", "name", "status"},
		"selectParentTemplates": []string{"templateid", "host"},
		"selectInterfaces":      []string{"type", "main", "useip", "ip", "dns", "port", "details"},
		"selectMacros":          []string{"macro", "value", "type", "description"},
		"selectTags":            []string{"tag", "value"},
		"selectHostGroups":      []string{"name"},
	}
	var hosts []zbxAPIHost
	err := api.Call(ctx, "host.get", params, &hosts)
	if err != nil && strings.Contains(err.Error(), "selectHostGroups") {
		delete(params, "selectHostGroups")
		params["selectGroups"] = []string{"name"}
		hosts = nil
		err = api.Call(ctx, "host.get", params, &hosts)
	}
	if err != nil {
		return nil, err
	}
	for i := range hosts {
		hosts[i].HostGroups = append(hosts[i].HostGroups, hosts[i].Groups...)
	}
	return hosts, nil
}

// zbxTemplateClosure adds the templates linked into the given ones, until
// none is new; at most 10 levels.
func zbxTemplateClosure(ctx context.Context, api ZabbixCaller, ids map[string]bool) ([]string, error) {
	todo := mapKeys(ids)
	for level := 0; len(todo) > 0 && level < 10; level++ {
		var tpls []zbxAPITemplate
		if err := api.Call(ctx, "template.get", map[string]any{
			"templateids": todo, "output": []string{"templateid", "host"}, "selectParentTemplates": []string{"templateid", "host"},
		}, &tpls); err != nil {
			return nil, err
		}
		todo = nil
		for _, t := range tpls {
			for _, p := range t.Parents {
				if !ids[p.TemplateID] {
					ids[p.TemplateID] = true
					todo = append(todo, p.TemplateID)
				}
			}
		}
	}
	out := mapKeys(ids)
	sort.Strings(out)
	return out, nil
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// mainAddress is the address of the main interface: agent first, then
// SNMP, IPMI, JMX.
func mainAddress(ifs []zbxAPIIface) (addr string, snmp *zbxAPIIface) {
	best := 99
	for i := range ifs {
		f := &ifs[i]
		if f.Type == "2" && (snmp == nil || f.Main == "1") {
			snmp = f
		}
		rank := map[string]int{"1": 0, "2": 1, "3": 2, "4": 3}[f.Type]
		if f.Main != "1" {
			rank += 10
		}
		if rank < best {
			a := f.IP
			if f.UseIP == "0" && f.DNS != "" {
				a = f.DNS
			}
			if a != "" {
				addr, best = a, rank
			}
		}
	}
	return addr, snmp
}

// snmpMacros turns the SNMP interface of a Zabbix host into the host
// macros the SNMP items read (see snmp.go).
func snmpMacros(f *zbxAPIIface) []Macro {
	if f == nil {
		return nil
	}
	var out []Macro
	add := func(name, v string) {
		if v != "" {
			out = append(out, Macro{Macro: name, Value: v, Description: "Zabbix SNMP-interface"})
		}
	}
	secret := func(name, v string) {
		out = append(out, Macro{Macro: name, Value: v, Secret: true, Description: "Zabbix SNMP-interface"})
	}
	add("{$CF.SNMP.PORT}", f.Port)
	str := func(k string) string {
		v, _ := f.Details[k].(string)
		return v
	}
	add("{$CF.SNMP.VERSION}", map[string]string{"1": "1", "2": "2c", "3": "3"}[str("version")])
	if c := str("community"); c != "" && !strings.HasPrefix(c, "{$") {
		secret("{$SNMP_COMMUNITY}", c)
	}
	add("{$CF.SNMP.SECNAME}", str("securityname"))
	add("{$CF.SNMP.SECLEVEL}", map[string]string{"0": "noAuthNoPriv", "1": "authNoPriv", "2": "authPriv"}[str("securitylevel")])
	add("{$CF.SNMP.AUTHPROTO}", map[string]string{"0": "MD5", "1": "SHA1", "2": "SHA224", "3": "SHA256", "4": "SHA384", "5": "SHA512"}[str("authprotocol")])
	add("{$CF.SNMP.PRIVPROTO}", map[string]string{"0": "DES", "1": "AES128", "2": "AES192", "3": "AES256", "4": "AES192C", "5": "AES256C"}[str("privprotocol")])
	add("{$CF.SNMP.CONTEXT}", str("contextname"))
	for _, k := range []string{"authpassphrase", "privpassphrase"} {
		if v := str(k); v != "" && !strings.HasPrefix(v, "{$") {
			secret("{$CF.SNMP."+strings.ToUpper(k)+"}", v)
		}
	}
	return out
}

// migrateHost brings one Zabbix host over.
func (s *Service) migrateHost(ctx context.Context, actor events.Actor, in MigrateInput, zh zbxAPIHost, willHave map[string]bool) (MigrateHost, int, error) {
	addr, snmp := mainAddress(zh.Interfaces)
	mh := MigrateHost{Name: zh.Host, Address: addr, Templates: []string{}, Missing: []string{}}
	secret := 0
	var macros []Macro
	for _, m := range zh.Macros {
		if m.Type != "" && m.Type != "0" {
			secret++
			continue
		}
		macros = append(macros, Macro{Macro: m.Macro, Value: m.Value, Description: m.Description})
	}
	macros = mergeMacros(macros, snmpMacros(snmp))
	tags := append([]Tag{}, zh.Tags...)
	for _, g := range zh.HostGroups {
		tags = append(tags, Tag{Tag: "hostgroup", Value: g.Name})
	}
	tags = dedupTags(tags)
	mh.Macros, mh.Tags = len(macros), len(tags)
	for _, t := range zh.Parents {
		mh.Templates = append(mh.Templates, ownNames(t.Host))
	}
	sort.Strings(mh.Templates)

	// Which ClusterForge host is it: a node, a device of the same name, or
	// a new device.
	var id uuid.UUID
	var kind string
	err := s.pool.QueryRow(ctx, `SELECT h.id, h.kind FROM mon_hosts h LEFT JOIN nodes n ON n.id = h.node_id
		WHERE lower(h.name) IN (lower($1), lower($2)) OR (n.id IS NOT NULL AND lower(n.hostname) IN (lower($1), lower($2)))
		ORDER BY (h.kind = 'node') DESC LIMIT 1`, zh.Host, zh.Name).Scan(&id, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		if ip, perr := netip.ParseAddr(addr); perr == nil {
			err = s.pool.QueryRow(ctx, `SELECT h.id, h.kind FROM mon_hosts h JOIN nodes n ON n.id = h.node_id WHERE n.primary_ip = $1 LIMIT 1`, ip).Scan(&id, &kind)
		}
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		mh.Action = "created"
		if addr == "" {
			mh.Action, mh.Reason = "skipped", "geen adres in Zabbix (geen interface)"
			return mh, secret, nil
		}
	case err != nil:
		return mh, secret, err
	case kind == "node":
		mh.Action = "node"
	default:
		mh.Action = "updated"
	}
	for _, t := range mh.Templates {
		if !willHave[t] && !s.templateExists(ctx, t) {
			mh.Missing = append(mh.Missing, t)
		}
	}
	if in.DryRun {
		return mh, secret, nil
	}
	enabled := zh.Status == "0"
	if mh.Action == "created" {
		h, err := s.CreateHost(ctx, actor, HostInput{Name: zh.Host, Address: addr, Mode: in.Mode, Macros: macros, Tags: tags, Enabled: &enabled})
		if err != nil {
			mh.Action, mh.Reason = "skipped", err.Error()
			return mh, secret, nil
		}
		id = h.ID
	} else {
		old, err := s.host(ctx, id)
		if err != nil {
			return mh, secret, err
		}
		up := HostInput{Name: old.Name, Address: old.Address, Mode: in.Mode, Macros: mergeMacros(old.Macros, macros),
			Tags: dedupTags(append(old.Tags, tags...)), Enabled: &old.Enabled}
		if old.Kind == "device" && addr != "" {
			up.Address = addr
		}
		if _, err := s.UpdateHost(ctx, actor, id, up); err != nil {
			mh.Action, mh.Reason = "skipped", err.Error()
			return mh, secret, nil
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
			return mh, secret, err
		}
		if !exists {
			hid := id
			if _, err := s.CreateLink(ctx, actor, tid, LinkInput{HostID: &hid}); err != nil {
				return mh, secret, fmt.Errorf("template %s koppelen aan %s: %w", t, zh.Host, err)
			}
		}
	}
	return mh, secret, nil
}

func (s *Service) templateExists(ctx context.Context, name string) bool {
	var ok bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mon_templates WHERE name = $1)`, name).Scan(&ok)
	return ok
}

// mergeMacros puts add over base, by macro name.
func mergeMacros(base, add []Macro) []Macro {
	out := append([]Macro{}, base...)
	for _, m := range add {
		if i := slices.IndexFunc(out, func(x Macro) bool { return x.Macro == m.Macro }); i >= 0 {
			out[i] = m
		} else {
			out = append(out, m)
		}
	}
	return out
}

func dedupTags(in []Tag) []Tag {
	out := []Tag{}
	for _, t := range in {
		if strings.TrimSpace(t.Tag) == "" || slices.Contains(out, t) {
			continue
		}
		out = append(out, t)
	}
	return out
}
