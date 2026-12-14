package zabbixpacks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
)

// importYAML zet een export in Zabbix: nieuwe templates erbij, bestaande
// bijwerken, items en triggers die uit de template verdwenen zijn weg.
func importYAML(ctx context.Context, api *zabbixagent.Client, src string) error {
	all := map[string]bool{"createMissing": true, "updateExisting": true, "deleteMissing": true}
	cu := map[string]bool{"createMissing": true, "updateExisting": true}
	rules := map[string]any{
		"template_groups":    cu,
		"templates":          cu,
		"items":              all,
		"triggers":           all,
		"discoveryRules":     all,
		"graphs":             all,
		"httptests":          all,
		"valueMaps":          all,
		"templateDashboards": all,
		"templateLinkage":    map[string]bool{"createMissing": true},
	}
	var ok bool
	if err := api.Call(ctx, "configuration.import", map[string]any{"format": "yaml", "source": src, "rules": rules}, &ok); err != nil {
		return fmt.Errorf("template importeren: %w", err)
	}
	return nil
}

func templateIDs(ctx context.Context, api *zabbixagent.Client, names []string) ([]string, error) {
	var ts []struct {
		TemplateID string `json:"templateid"`
		Host       string `json:"host"`
	}
	if err := api.Call(ctx, "template.get", map[string]any{"output": []string{"templateid", "host"},
		"filter": map[string]any{"host": names}}, &ts); err != nil {
		return nil, err
	}
	var ids, missing []string
	for _, n := range names {
		i := slices.IndexFunc(ts, func(t struct {
			TemplateID string `json:"templateid"`
			Host       string `json:"host"`
		}) bool {
			return strings.EqualFold(t.Host, n)
		})
		if i < 0 {
			missing = append(missing, n)
			continue
		}
		ids = append(ids, ts[i].TemplateID)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("template niet gevonden in Zabbix: %s", strings.Join(missing, ", "))
	}
	return ids, nil
}

func groupID(ctx context.Context, api *zabbixagent.Client, name string) (string, error) {
	var gs []struct {
		GroupID string `json:"groupid"`
	}
	if err := api.Call(ctx, "hostgroup.get", map[string]any{"output": []string{"groupid"}, "filter": map[string]any{"name": []string{name}}}, &gs); err != nil {
		return "", err
	}
	if len(gs) > 0 {
		return gs[0].GroupID, nil
	}
	var r struct {
		GroupIDs []string `json:"groupids"`
	}
	if err := api.Call(ctx, "hostgroup.create", map[string]any{"name": name}, &r); err != nil {
		return "", err
	}
	if len(r.GroupIDs) == 0 {
		return "", errors.New("geen groupid in het antwoord van Zabbix")
	}
	return r.GroupIDs[0], nil
}

func ids(key string, vs []string) []map[string]string {
	out := make([]map[string]string, 0, len(vs))
	for _, v := range vs {
		out = append(out, map[string]string{key: v})
	}
	return out
}

// linkTemplates koppelt templates aan een host (bestaande koppelingen
// blijven) en zet hem in group als die niet leeg is.
func linkTemplates(ctx context.Context, api *zabbixagent.Client, hostID string, names []string, group string) error {
	tids, err := templateIDs(ctx, api, names)
	if err != nil {
		return err
	}
	params := map[string]any{"hosts": []map[string]string{{"hostid": hostID}}, "templates": ids("templateid", tids)}
	if group != "" {
		gid, err := groupID(ctx, api, group)
		if err != nil {
			return err
		}
		params["groups"] = []map[string]string{{"groupid": gid}}
	}
	return api.Call(ctx, "host.massadd", params, nil)
}

// unlinkTemplates haalt templates van een host, met hun items.
func unlinkTemplates(ctx context.Context, api *zabbixagent.Client, hostID string, names []string) error {
	var ts []struct {
		TemplateID string `json:"templateid"`
	}
	if err := api.Call(ctx, "template.get", map[string]any{"output": []string{"templateid"}, "filter": map[string]any{"host": names},
		"hostids": []string{hostID}}, &ts); err != nil {
		return err
	}
	if len(ts) == 0 {
		return nil
	}
	var tids []string
	for _, t := range ts {
		tids = append(tids, t.TemplateID)
	}
	return api.Call(ctx, "host.massremove", map[string]any{"hostids": []string{hostID}, "templateids_clear": tids}, nil)
}

// ensureClusterHost maakt de hulphost (zonder interface) of werkt hem bij:
// templates erbij en de macro's van ClusterForge gezet.
func ensureClusterHost(ctx context.Context, api *zabbixagent.Client, host, visible, group string, tpls []string, macros map[string]string) (string, error) {
	id, err := api.HostID(ctx, host)
	if err != nil {
		return "", err
	}
	gid, err := groupID(ctx, api, group)
	if err != nil {
		return "", err
	}
	tids, err := templateIDs(ctx, api, tpls)
	if err != nil {
		return "", err
	}
	if id == "" {
		var ms []map[string]string
		for k, v := range macros {
			ms = append(ms, map[string]string{"macro": k, "value": v, "description": "ClusterForge"})
		}
		var r struct {
			HostIDs []string `json:"hostids"`
		}
		if err := api.Call(ctx, "host.create", map[string]any{"host": host, "name": visible,
			"groups": []map[string]string{{"groupid": gid}}, "templates": ids("templateid", tids), "macros": ms}, &r); err != nil {
			return "", err
		}
		if len(r.HostIDs) == 0 {
			return "", errors.New("geen hostid in het antwoord van Zabbix")
		}
		return r.HostIDs[0], nil
	}
	if err := api.Call(ctx, "host.massadd", map[string]any{"hosts": []map[string]string{{"hostid": id}},
		"templates": ids("templateid", tids), "groups": []map[string]string{{"groupid": gid}}}, nil); err != nil {
		return "", err
	}
	var have []struct {
		ID    string `json:"hostmacroid"`
		Macro string `json:"macro"`
		Value string `json:"value"`
	}
	if err := api.Call(ctx, "usermacro.get", map[string]any{"output": []string{"hostmacroid", "macro", "value"}, "hostids": []string{id}}, &have); err != nil {
		return "", err
	}
	for k, v := range macros {
		i := slices.IndexFunc(have, func(m struct {
			ID    string `json:"hostmacroid"`
			Macro string `json:"macro"`
			Value string `json:"value"`
		}) bool {
			return m.Macro == k
		})
		switch {
		case i < 0:
			err = api.Call(ctx, "usermacro.create", map[string]any{"hostid": id, "macro": k, "value": v, "description": "ClusterForge"}, nil)
		case have[i].Value != v:
			err = api.Call(ctx, "usermacro.update", map[string]any{"hostmacroid": have[i].ID, "value": v}, nil)
		}
		if err != nil {
			return "", err
		}
	}
	return id, nil
}
