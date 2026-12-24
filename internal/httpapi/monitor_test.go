package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestMonitorPlugin (plan 20/12): the monitoring plugin is off by default;
// on, an admin builds a template with an item, a trigger and a role link,
// the nodes show up as hosts, and a viewer can read but not write.
func TestMonitorPlugin(t *testing.T) {
	e, c := adminClient(t)
	var off aiErr
	if s := c.do("GET", "/api/v1/monitor/templates", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("plugin off: %d %+v", s, off)
	}
	if s := c.do("PUT", "/api/v1/plugins/clusterforge-monitoring", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO nodes (hostname, role) VALUES ('web-01', 'nginx')`); err != nil {
		t.Fatal(err)
	}

	// Firewall logs are their own plugin on top of monitoring.
	var fwOff aiErr
	if s := c.do("GET", "/api/v1/monitor/firewall-logs", nil, &fwOff); s != http.StatusNotFound || fwOff.Error != "plugin_off" {
		t.Fatalf("firewall-logs off: %d %+v", s, fwOff)
	}
	if s := c.do("PUT", "/api/v1/plugins/firewall-logs", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("firewall-logs on: %d", s)
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	var fwBad aiErr
	if s := c.do("GET", "/api/v1/monitor/firewall-logs?src=a%20b", nil, &fwBad); s != http.StatusBadRequest || fwBad.Code != "invalid" {
		t.Fatalf("firewall-logs bad src: %d %+v", s, fwBad)
	}
	// Without a proxy with log storage the page gets an empty view that
	// says so, not an error.
	var fwEmpty struct {
		NoStore bool             `json:"no_store"`
		Lines   []map[string]any `json:"lines"`
	}
	if s := c.do("GET", "/api/v1/monitor/firewall-logs?window=1h", nil, &fwEmpty); s != http.StatusOK || !fwEmpty.NoStore || len(fwEmpty.Lines) != 0 {
		t.Fatalf("firewall-logs without proxies: %d %+v", s, fwEmpty)
	}

	// Network discovery needs OPNsense too.
	var ndOff aiErr
	if s := c.do("GET", "/api/v1/monitor/network", nil, &ndOff); s != http.StatusNotFound || ndOff.Error != "plugin_off" {
		t.Fatalf("network off: %d %+v", s, ndOff)
	}
	for _, p := range []string{"opnsense", "network-discovery"} {
		if s := c.do("PUT", "/api/v1/plugins/"+p, map[string]any{"enabled": true}, nil); s != http.StatusOK {
			t.Fatalf("%s on: %d", p, s)
		}
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	var nv monitor.NetView
	if s := c.do("GET", "/api/v1/monitor/network", nil, &nv); s != http.StatusOK || len(nv.Devices) != 0 || nv.Settings.Sweep == nil {
		t.Fatalf("network: %d %+v", s, nv)
	}
	if s := c.do("PUT", "/api/v1/monitor/network/settings", map[string]any{"sweep": []string{"10.0.0.0/8"}}, nil); s != http.StatusBadRequest {
		t.Fatalf("big sweep: %d", s)
	}
	if s := c.do("PUT", "/api/v1/monitor/network/settings", map[string]any{"sweep": []string{"192.0.2.0/24"}}, nil); s != http.StatusOK {
		t.Fatalf("sweep: %d", s)
	}
	if s := c.do("PATCH", "/api/v1/monitor/network/devices/"+uuid.NewString(), map[string]any{"known": true}, nil); s != http.StatusNotFound {
		t.Fatalf("unknown device: %d", s)
	}
	var acc struct {
		Accepted int `json:"accepted"`
	}
	if s := c.do("POST", "/api/v1/monitor/network/accept", map[string]any{}, &acc); s != http.StatusOK || acc.Accepted != 0 {
		t.Fatalf("accept: %d %+v", s, acc)
	}

	// Stored logs.
	var lgOff aiErr
	if s := c.do("GET", "/api/v1/monitor/log-rules", nil, &lgOff); s != http.StatusNotFound || lgOff.Error != "plugin_off" {
		t.Fatalf("logs off: %d %+v", s, lgOff)
	}
	if s := c.do("PUT", "/api/v1/plugins/monitoring-logs", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("logs on: %d", s)
	}
	if err := e.api.plugins.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	var rules []monitor.LogRule
	if s := c.do("GET", "/api/v1/monitor/log-rules", nil, &rules); s != http.StatusOK || len(rules) != 1 {
		t.Fatalf("rules: %d %+v", s, rules)
	}
	var rule monitor.LogRule
	if s := c.do("POST", "/api/v1/monitor/log-rules", map[string]any{"name": "sshd", "kind": "journal", "source": "ssh.service"}, &rule); s != http.StatusCreated || rule.Source != "ssh.service" {
		t.Fatalf("create rule: %d %+v", s, rule)
	}
	if s := c.do("POST", "/api/v1/monitor/log-rules", map[string]any{"name": "bad", "kind": "file", "source": "/etc/passwd"}, nil); s != http.StatusBadRequest {
		t.Fatalf("bad rule: %d", s)
	}
	if s := c.do("PUT", "/api/v1/monitor/log-rules/"+rule.ID.String(), map[string]any{"name": "sshd", "kind": "journal", "source": "ssh.service", "enabled": false}, &rule); s != http.StatusOK || rule.Enabled {
		t.Fatalf("update rule: %d %+v", s, rule)
	}
	if s := c.do("DELETE", "/api/v1/monitor/log-rules/"+rule.ID.String(), nil, nil); s != http.StatusNoContent {
		t.Fatalf("delete rule: %d", s)
	}
	if s := c.do("GET", "/api/v1/monitor/logs?query=a%20%7C%20delete", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("pipe in search: %d", s)
	}
	if s := c.do("GET", "/api/v1/monitor/logs/problems/"+uuid.NewString(), nil, nil); s != http.StatusNotFound {
		t.Fatalf("problem logs: %d", s)
	}

	var tpl struct {
		ID string `json:"id"`
	}
	if s := c.do("POST", "/api/v1/monitor/templates", map[string]any{"name": "Nginx"}, &tpl); s != http.StatusCreated {
		t.Fatalf("template: %d", s)
	}
	var bad aiErr
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/items", map[string]any{"key": "bad key"}, &bad); s != http.StatusBadRequest || bad.Code != "invalid" {
		t.Fatalf("bad key: %d %+v", s, bad)
	}
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/items", map[string]any{"key": "net.tcp.port[,443]", "value_type": "unsigned"}, nil); s != http.StatusCreated {
		t.Fatalf("item: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/triggers",
		map[string]any{"name": "HTTPS down", "expression": "max(/Nginx/net.tcp.port[,443],3m)=0", "severity": 4}, nil); s != http.StatusCreated {
		t.Fatalf("trigger: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/links", map[string]any{"role": "nginx"}, nil); s != http.StatusCreated {
		t.Fatalf("link: %d", s)
	}
	var detail struct {
		Items       int `json:"items"`
		TriggerList []struct {
			Severity int `json:"severity"`
		} `json:"trigger_list"`
	}
	if s := c.do("GET", "/api/v1/monitor/templates/"+tpl.ID, nil, &detail); s != http.StatusOK || detail.Items != 1 || len(detail.TriggerList) != 1 || detail.TriggerList[0].Severity != 4 {
		t.Fatalf("detail: %d %+v", s, detail)
	}
	var hosts []struct {
		Name      string   `json:"name"`
		Templates []string `json:"templates"`
	}
	if s := c.do("GET", "/api/v1/monitor/hosts", nil, &hosts); s != http.StatusOK || len(hosts) != 1 || hosts[0].Name != "web-01" || len(hosts[0].Templates) != 1 {
		t.Fatalf("hosts: %d %+v", s, hosts)
	}
	if s := c.do("GET", "/api/v1/monitor/problems?resolved=true", nil, nil); s != http.StatusOK {
		t.Fatalf("problems: %d", s)
	}
	var proxies []monitor.Proxy
	if s := c.do("GET", "/api/v1/monitor/proxies", nil, &proxies); s != http.StatusOK || len(proxies) != 0 {
		t.Fatalf("proxies: %d %+v", s, proxies)
	}
	var dev monitor.Host
	if s := c.do("POST", "/api/v1/monitor/hosts", map[string]any{"name": "ups", "address": "192.0.2.9", "mode": "cf"}, &dev); s != http.StatusCreated {
		t.Fatalf("device: %d", s)
	}
	// A secret macro never comes back, and saving it empty keeps it.
	var sec monitor.Host
	body := map[string]any{"name": "sw", "address": "192.0.2.8", "mode": "cf", "macros": []map[string]any{{"macro": "{$SSH.PASSWORD}", "value": "hunter2", "secret": true}}}
	if s := c.do("POST", "/api/v1/monitor/hosts", body, &sec); s != http.StatusCreated || sec.Macros[0].Value != "" || !sec.Macros[0].Secret {
		t.Fatalf("secret macro: %d %+v", s, sec.Macros)
	}
	body["macros"] = []map[string]any{{"macro": "{$SSH.PASSWORD}", "value": "", "secret": true}}
	if s := c.do("PUT", "/api/v1/monitor/hosts/"+sec.ID.String(), body, nil); s != http.StatusOK {
		t.Fatalf("secret macro keep: %d", s)
	}
	var stored []byte
	if err := e.pool.QueryRow(t.Context(), `SELECT macros FROM mon_hosts WHERE id = $1`, sec.ID).Scan(&stored); err != nil || !strings.Contains(string(stored), "hunter2") {
		t.Fatalf("stored: %s %v", stored, err)
	}
	// No proxy runs in this test: the check says so instead of hanging.
	var noProxy struct{ Code string }
	if s := c.do("POST", "/api/v1/monitor/hosts/"+dev.ID.String()+"/check", map[string]any{"key": "icmpping"}, &noProxy); s != http.StatusBadRequest || noProxy.Code != "invalid" {
		t.Fatalf("check without proxy: %d %+v", s, noProxy)
	}
	if s := c.do("PUT", "/api/v1/monitor/hosts/"+dev.ID.String(), map[string]any{"name": "ups", "address": "192.0.2.9", "mode": "cf", "proxy": "nope"}, nil); s != http.StatusBadRequest {
		t.Fatalf("unknown proxy: %d", s)
	}
	var vals []monitor.ItemValue
	if s := c.do("GET", "/api/v1/monitor/hosts/"+dev.ID.String()+"/values", nil, &vals); s != http.StatusOK || len(vals) != 0 {
		t.Fatalf("values: %d %+v", s, vals)
	}
	// A bad trigger expression is refused with a readable error.
	var badExpr struct{ Code, Message string }
	if s := c.do("POST", "/api/v1/monitor/templates/"+tpl.ID+"/triggers", map[string]any{"name": "Bad", "expression": "last(/x/y)>"}, &badExpr); s != http.StatusBadRequest {
		t.Fatalf("bad expression: %d %+v", s, badExpr)
	}
	if s := c.do("POST", "/api/v1/monitor/problems/"+dev.ID.String()+"/ack", map[string]any{"message": "x"}, nil); s != http.StatusNotFound {
		t.Fatalf("ack unknown problem: %d", s)
	}
	var st monitor.Settings
	if s := c.do("PUT", "/api/v1/monitor/settings", map[string]any{"autoclose_days": 7, "group_threshold": 5, "noise_report": false}, &st); s != http.StatusOK || st.GroupThreshold != 5 {
		t.Fatalf("settings: %d %+v", s, st)
	}
	var mute monitor.Mute
	if s := c.do("POST", "/api/v1/monitor/mutes", map[string]any{"host_id": dev.ID, "until": time.Now().Add(time.Hour), "reason": "werk"}, &mute); s != http.StatusCreated || mute.HostName != "ups" || mute.CreatedBy == "" {
		t.Fatalf("mute: %d %+v", s, mute)
	}
	if s := c.do("GET", "/api/v1/monitor/noise?days=7", nil, nil); s != http.StatusOK {
		t.Fatalf("noise: %d", s)
	}
	if s := c.do("DELETE", "/api/v1/monitor/mutes/"+mute.ID.String(), nil, nil); s != http.StatusNoContent {
		t.Fatalf("end mute: %d", s)
	}

	// Import: a dry run of a built-in pack writes nothing, then the import.
	var packs []monitor.PackInfo
	if s := c.do("GET", "/api/v1/monitor/import", nil, &packs); s != http.StatusOK || len(packs) == 0 {
		t.Fatalf("packs: %d %+v", s, packs)
	}
	var rep monitor.ImportReport
	if s := c.do("POST", "/api/v1/monitor/import", map[string]any{"pack": "homepage", "dry_run": true}, &rep); s != http.StatusOK || !rep.DryRun || len(rep.Templates) == 0 || rep.Templates[0].ID != nil {
		t.Fatalf("import dry run: %d %+v", s, rep)
	}
	if s := c.do("POST", "/api/v1/monitor/import", map[string]any{"pack": "homepage"}, &rep); s != http.StatusOK || rep.Templates[0].Action != "created" || rep.Templates[0].ID == nil {
		t.Fatalf("import: %d %+v", s, rep)
	}
	if s := c.do("POST", "/api/v1/monitor/import", map[string]any{"content": "<zabbix_export/>"}, nil); s != http.StatusBadRequest {
		t.Fatalf("xml import: %d", s)
	}
	// Import from a Nagios configuration: a dry run reports the host and
	// its checks; garbage is refused.
	var nag monitor.NagiosReport
	nagCfg := "define host {\n host_name nagios-web\n address 192.0.2.80\n check_command check_ping!-w 100.0,20% -c 500.0,60%\n}\n"
	if s := c.do("POST", "/api/v1/monitor/import/nagios", map[string]any{"content": nagCfg, "dry_run": true}, &nag); s != http.StatusOK || !nag.DryRun ||
		len(nag.Hosts) != 1 || nag.Hosts[0].Action != "created" || len(nag.Templates.Templates) != 1 || nag.Templates.Templates[0].Items != 3 {
		t.Fatalf("nagios dry run: %d %+v", s, nag)
	}
	if s := c.do("POST", "/api/v1/monitor/import/nagios", map[string]any{"content": "nothing to see"}, nil); s != http.StatusBadRequest {
		t.Fatalf("nagios garbage: %d", s)
	}
	var run monitor.TestRun
	if s := c.do("POST", "/api/v1/monitor/templates/"+rep.Templates[0].ID.String()+"/testrun", map[string]any{"host_id": dev.ID}, &run); s != http.StatusOK || run.Host != "ups" || len(run.Items) == 0 {
		t.Fatalf("test run: %d %+v", s, run)
	}

	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatal("login viewer")
	}
	if s := v.do("GET", "/api/v1/monitor/templates", nil, nil); s != http.StatusOK {
		t.Fatalf("viewer reads: %d", s)
	}
	if s := v.do("DELETE", "/api/v1/monitor/templates/"+tpl.ID, nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer deletes: %d", s)
	}

	// Discovery per subnet: admins only, SNMP secrets masked, a run without
	// a proxy records the error instead of failing.
	var srule monitor.SubnetRule
	if s := c.do("POST", "/api/v1/monitor/subnets", map[string]any{
		"name": "lan", "cidr": "192.0.2.0/24", "interval_minutes": 60, "ports": []int{22, 443},
		"snmp": map[string]any{"version": "2c", "community": "geheim"},
	}, &srule); s != http.StatusCreated || srule.Name != "lan" {
		t.Fatalf("subnet create: %d %+v", s, srule)
	}
	if s := c.do("POST", "/api/v1/monitor/subnets", map[string]any{"name": "groot", "cidr": "10.0.0.0/16"}, nil); s != http.StatusBadRequest {
		t.Fatalf("subnet too big: %d", s)
	}
	var srules []monitor.SubnetRule
	if s := c.do("GET", "/api/v1/monitor/subnets", nil, &srules); s != http.StatusOK || len(srules) != 1 || srules[0].SNMP == nil || srules[0].SNMP.Community != monitor.SecretMask {
		t.Fatalf("subnet list: %d %+v", s, srules)
	}
	if s := v.do("GET", "/api/v1/monitor/subnets", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer subnets: %d", s)
	}
	var srun monitor.SubnetRun
	if s := c.do("POST", "/api/v1/monitor/subnets/"+srule.ID.String()+"/run", nil, &srun); s != http.StatusOK || srun.Error == "" {
		t.Fatalf("subnet run without proxy: %d %+v", s, srun)
	}
	var sdev []monitor.SubnetDevice
	if s := c.do("GET", "/api/v1/monitor/subnets/"+srule.ID.String()+"/devices", nil, &sdev); s != http.StatusOK || len(sdev) != 0 {
		t.Fatalf("subnet devices: %d %+v", s, sdev)
	}
	if s := c.do("DELETE", "/api/v1/monitor/subnets/"+srule.ID.String(), nil, nil); s != http.StatusNoContent {
		t.Fatalf("subnet delete: %d", s)
	}

	// Data analysis is read-only and open to viewers; bad input is a 400.
	var pairs []monitor.ProblemPair
	if s := v.do("GET", "/api/v1/monitor/analysis/related-problems?range=30d&window=5", nil, &pairs); s != http.StatusOK {
		t.Fatalf("related problems: %d", s)
	}
	if s := v.do("GET", "/api/v1/monitor/analysis/related-problems?window=90", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("related problems bad window: %d", s)
	}
	if s := v.do("POST", "/api/v1/monitor/analysis", map[string]any{"range": "7d", "sensitivity": 50}, nil); s != http.StatusBadRequest {
		t.Fatalf("analysis bad sensitivity: %d", s)
	}
	var m3 monitor.Map3D
	if s := v.do("GET", "/api/v1/monitor/map3d", nil, &m3); s != http.StatusOK || m3.Nodes == nil {
		t.Fatalf("map3d: %d %+v", s, m3)
	}
	if s := v.do("POST", "/api/v1/monitor/analysis/correlate", map[string]any{"host_id": uuid.NewString(), "key": "a*"}, nil); s != http.StatusBadRequest {
		t.Fatalf("correlate pattern: %d", s)
	}

	// Access per host group: limited to a tag no host has, the viewer sees
	// no hosts, gets 404 on a host and may not acknowledge.
	var all, mine []monitor.Host
	v.do("GET", "/api/v1/monitor/hosts", nil, &all)
	var users []monitor.UserAccess
	if s := c.do("GET", "/api/v1/monitor/access", nil, &users); s != http.StatusOK {
		t.Fatalf("access list: %d", s)
	}
	if s := v.do("GET", "/api/v1/monitor/access", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer access list: %d", s)
	}
	var viewerID string
	for _, u := range users {
		if u.Username == "kijker" {
			viewerID = u.UserID.String()
		}
	}
	if s := c.do("PUT", "/api/v1/monitor/access/"+viewerID, map[string]any{"host_tags": []map[string]string{{"tag": "hostgroup", "value": "Nothing"}}}, nil); s != http.StatusOK {
		t.Fatalf("access put: %d", s)
	}
	if s := v.do("GET", "/api/v1/monitor/hosts", nil, &mine); s != http.StatusOK || len(all) == 0 || len(mine) != 0 {
		t.Fatalf("limited hosts: %d %d/%d", s, len(mine), len(all))
	}
	if s := v.do("GET", "/api/v1/monitor/hosts/"+dev.ID.String()+"/values", nil, nil); s != http.StatusNotFound {
		t.Fatalf("limited host values: %d", s)
	}
	// CF-13: views that cannot be filtered by host group refuse a limited viewer,
	// and still answer an unlimited one.
	for _, path := range []string{"/api/v1/monitor/logs", "/api/v1/monitor/dashboards", "/api/v1/monitor/services", "/api/v1/monitor/network",
		"/api/v1/monitor/noise", "/api/v1/monitor/settings", "/api/v1/monitor/actions", "/api/v1/monitor/remedies", "/api/v1/monitor/remedy-runs",
		"/api/v1/monitor/proxies", "/api/v1/monitor/maintenances", "/api/v1/monitor/mutes", "/api/v1/monitor/firewall-logs"} {
		if s := v.do("GET", path, nil, nil); s != http.StatusForbidden {
			t.Errorf("limited viewer %s: %d", path, s)
		}
		if s := c.do("GET", path, nil, nil); s == http.StatusForbidden {
			t.Errorf("admin %s: %d", path, s)
		}
	}
	if s := v.do("POST", "/api/v1/monitor/problems/"+dev.ID.String()+"/ack", map[string]any{"message": "x"}, nil); s != http.StatusForbidden {
		t.Fatalf("limited ack: %d", s)
	}
	// Test alarms: only an admin sends one; the delivery log is not for a
	// limited viewer and needs a sane reference.
	var acts []monitor.Action
	if s := c.do("GET", "/api/v1/monitor/actions", nil, &acts); s != http.StatusOK || len(acts) == 0 {
		t.Fatalf("actions: %d %d", s, len(acts))
	}
	var at monitor.AlertTest
	if s := v.do("POST", "/api/v1/monitor/actions/"+acts[0].ID.String()+"/alert-test", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer alert test: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/actions/"+acts[0].ID.String()+"/alert-test", nil, &at); s != http.StatusOK || at.Ref == "" {
		t.Fatalf("alert test: %d %+v", s, at)
	}
	if s := c.do("GET", "/api/v1/monitor/alert-deliveries?ref="+at.Ref, nil, nil); s != http.StatusOK {
		t.Fatalf("alert deliveries: %d", s)
	}
	if s := c.do("GET", "/api/v1/monitor/alert-deliveries?ref="+strings.Repeat("x", 65), nil, nil); s != http.StatusBadRequest {
		t.Fatalf("alert deliveries long ref: %d", s)
	}
	if s := v.do("GET", "/api/v1/monitor/alert-deliveries?ref="+at.Ref, nil, nil); s != http.StatusForbidden {
		t.Fatalf("limited alert deliveries: %d", s)
	}
	// The drill of the alert chain: admin only. With its plugin off the
	// settings are kept and a drill by hand is refused.
	for _, call := range [][2]string{{"GET", "/api/v1/monitor/drill"}, {"PUT", "/api/v1/monitor/drill"}, {"POST", "/api/v1/monitor/drill/start"}} {
		if s := v.do(call[0], call[1], map[string]any{}, nil); s != http.StatusForbidden {
			t.Fatalf("viewer %s %s: %d", call[0], call[1], s)
		}
	}
	var drill monitor.Drill
	if s := c.do("GET", "/api/v1/monitor/drill", nil, &drill); s != http.StatusOK || drill.Enabled || drill.Settings != monitor.DefaultDrillSettings || drill.Runs == nil || drill.Actions == nil {
		t.Fatalf("drill: %d %+v", s, drill)
	}
	drillSet := monitor.DrillSettings{Weekday: 2, Time: "07:30", Timezone: "Europe/Brussels", Severity: 5, WaitMinutes: 30}
	if s := c.do("PUT", "/api/v1/monitor/drill", drillSet, &drill); s != http.StatusOK || drill.Settings != drillSet || drill.Zone != "Europe/Brussels" {
		t.Fatalf("save drill: %d %+v", s, drill)
	}
	if s := c.do("PUT", "/api/v1/monitor/drill", map[string]any{"weekday": 9, "time": "07:30", "severity": 5, "wait_minutes": 30}, nil); s != http.StatusBadRequest {
		t.Fatalf("drill settings that cannot hold: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/drill/start", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("drill by hand with the plugin off: %d", s)
	}
	// On: a drill by hand starts, and a second one waits for the first.
	e.api.monitor.SetDrill(func() bool { return true })
	if s := c.do("POST", "/api/v1/monitor/drill/start", nil, &drill); s != http.StatusOK || !drill.Enabled || drill.NextAt == nil ||
		len(drill.Runs) != 1 || drill.Runs[0].Planned || drill.Runs[0].Outcome != "" || drill.Runs[0].ProblemID == nil || drill.Runs[0].Severity != 5 {
		t.Fatalf("drill by hand: %d %+v", s, drill)
	}
	if s := c.do("POST", "/api/v1/monitor/drill/start", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("a second drill while one runs: %d", s)
	}
	// Acknowledging its problem ends the drill at once, with the name of
	// who did; the list shows it as a problem of the drill meanwhile.
	var open []monitor.Problem
	if s := c.do("GET", "/api/v1/monitor/problems", nil, &open); s != http.StatusOK || len(open) != 1 || open[0].Source != monitor.SourceDrill ||
		open[0].ID != *drill.Runs[0].ProblemID || !open[0].ManualClose {
		t.Fatalf("the drill in the list of problems: %d %+v", s, open)
	}
	if s := c.do("POST", "/api/v1/monitor/problems/"+drill.Runs[0].ProblemID.String()+"/ack", map[string]any{"message": "gezien"}, nil); s != http.StatusOK {
		t.Fatalf("acknowledge the drill: %d", s)
	}
	if s := c.do("GET", "/api/v1/monitor/drill", nil, &drill); s != http.StatusOK || len(drill.Runs) != 1 || drill.Runs[0].Outcome != monitor.DrillAcknowledged ||
		drill.Runs[0].AcknowledgedBy != "admin" || drill.Runs[0].AckSeconds == nil || drill.Runs[0].EndedAt == nil {
		t.Fatalf("the drill after its acknowledgement: %d %+v", s, drill)
	}
	if s := c.do("GET", "/api/v1/monitor/problems", nil, &open); s != http.StatusOK || len(open) != 0 {
		t.Fatalf("problems after the drill: %d %+v", s, open)
	}
	e.api.monitor.SetDrill(nil)
	// Adding a device with its checks: admin only, and the SNMP community
	// does not come back.
	dv := map[string]any{"name": "ups-1", "address": "192.0.2.77", "ping": true, "snmp": map[string]any{"version": "2c", "community": "s3cret"}}
	if s := v.do("POST", "/api/v1/monitor/devices", dv, nil); s != http.StatusForbidden {
		t.Fatalf("viewer add device: %d", s)
	}
	var added monitor.Device
	if s := c.do("POST", "/api/v1/monitor/devices", dv, &added); s != http.StatusCreated || len(added.Templates) != 2 {
		t.Fatalf("add device: %d %+v", s, added)
	}
	for _, m := range added.Host.Macros {
		if m.Value == "s3cret" {
			t.Fatal("community in the answer")
		}
	}
	if s := c.do("POST", "/api/v1/monitor/devices", map[string]any{"name": "none", "address": "192.0.2.78"}, nil); s != http.StatusBadRequest {
		t.Fatalf("device without checks: %d", s)
	}
	// A Windows machine with the monitoring agent: the key comes back once,
	// signs the agent in on its own routes, and stops working when revoked.
	var win monitor.Device
	if s := c.do("POST", "/api/v1/monitor/devices", map[string]any{"name": "pc-01", "windows": true}, &win); s != http.StatusCreated || win.AgentKey == nil {
		t.Fatalf("add windows: %d %+v", s, win)
	}
	keyPath := "/api/v1/monitor/hosts/" + win.Host.ID.String() + "/agent-key"
	if s := v.do("GET", keyPath, nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer agent key: %d", s)
	}
	var info map[string]map[string]any
	if s := c.do("GET", keyPath, nil, &info); s != http.StatusOK || info["key"]["hint"] == "" || info["key"]["key"] != nil {
		t.Fatalf("agent key info: %d %+v", s, info)
	}
	var agentCfg protocol.MonAgentConfig
	if s, _ := aiCall(t, c, "GET", "/api/v1/monitor/agent/config", win.AgentKey.Key, nil, &agentCfg); s != http.StatusOK || agentCfg.Host != "pc-01" || len(agentCfg.Items) == 0 {
		t.Fatalf("agent config: %d %+v", s, agentCfg)
	}
	var agentRes protocol.MonAgentResult
	if s, _ := aiCall(t, c, "POST", "/api/v1/monitor/agent/values", win.AgentKey.Key,
		protocol.MonAgentValues{Version: "test", Values: []protocol.MonAgentValue{{ID: "windows.cpu.util", Value: "5"}}}, &agentRes); s != http.StatusOK || agentRes.Accepted != 1 {
		t.Fatalf("agent values: %d %+v", s, agentRes)
	}
	for _, k := range []string{"", "cfm_wrong", "cfa_" + win.AgentKey.Key[4:]} {
		if s, _ := aiCall(t, c, "GET", "/api/v1/monitor/agent/config", k, nil, nil); s != http.StatusUnauthorized {
			t.Fatalf("agent config with %q: %d", k, s)
		}
	}
	if s := c.do("DELETE", keyPath, nil, nil); s != http.StatusNoContent {
		t.Fatalf("revoke agent key: %d", s)
	}
	if s, _ := aiCall(t, c, "GET", "/api/v1/monitor/agent/config", win.AgentKey.Key, nil, nil); s != http.StatusUnauthorized {
		t.Fatalf("revoked agent key: %d", s)
	}
	// Sender certificates (CF-07): administrators only; the key comes once.
	var bundle monitor.SenderCertBundle
	if s := c.do("POST", "/api/v1/monitor/hosts/"+dev.ID.String()+"/sender-certs", nil, &bundle); s != http.StatusCreated || bundle.Key == "" || bundle.CA == "" {
		t.Fatalf("issue sender certificate: %d", s)
	}
	var stls monitor.SenderTLS
	if s := c.do("PUT", "/api/v1/monitor/hosts/"+dev.ID.String()+"/sender-tls", map[string]any{"tls_only": true}, &stls); s != http.StatusOK || !stls.TLSOnly || len(stls.Certs) != 1 {
		t.Fatalf("sender TLS only: %d %+v", s, stls)
	}
	if s := v.do("GET", "/api/v1/monitor/hosts/"+dev.ID.String()+"/sender-tls", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer sender TLS: %d", s)
	}
	if s := v.do("POST", "/api/v1/monitor/hosts/"+dev.ID.String()+"/sender-certs", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer issues sender certificate: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/hosts/"+dev.ID.String()+"/sender-certs/"+bundle.Serial+"/revoke", nil, nil); s != http.StatusNoContent {
		t.Fatalf("revoke sender certificate: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/hosts/"+dev.ID.String()+"/sender-certs/"+bundle.Serial+"/revoke", nil, nil); s != http.StatusNotFound {
		t.Fatalf("revoke twice: %d", s)
	}
	// Scripts run on the nodes: administrators only, approval by hash.
	if s := v.do("GET", "/api/v1/monitor/scripts", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer scripts: %d", s)
	}
	var sc monitor.Script
	if s := c.do("POST", "/api/v1/monitor/scripts", map[string]any{"name": "hello", "interpreter": "sh", "content": "echo hi"}, &sc); s != http.StatusCreated || sc.Approved {
		t.Fatalf("create script: %d %+v", s, sc)
	}
	if s := c.do("POST", "/api/v1/monitor/scripts/"+sc.ID.String()+"/approve", map[string]any{"sha256": sc.SHA256}, nil); s != http.StatusBadRequest {
		t.Fatalf("approve without interpreter and privilege: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/scripts/"+sc.ID.String()+"/approve", map[string]any{"sha256": "x", "interpreter": "sh", "privileged": false}, nil); s != http.StatusConflict {
		t.Fatalf("approve wrong hash: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/proxy-keys/none/approve", map[string]any{"nkey": "x"}, nil); s != http.StatusConflict {
		t.Fatalf("approve a key that does not wait: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/scripts/"+sc.ID.String()+"/approve", map[string]any{"sha256": sc.SHA256, "interpreter": "sh", "privileged": false}, &sc); s != http.StatusOK || !sc.Approved {
		t.Fatalf("approve: %d %+v", s, sc)
	}
	if s := c.do("POST", "/api/v1/monitor/scripts/"+sc.ID.String()+"/test", map[string]any{"host_id": dev.ID}, nil); s != http.StatusBadRequest {
		t.Fatalf("test on a device without agent: %d", s)
	}
	if s := c.do("DELETE", "/api/v1/monitor/scripts/"+sc.ID.String(), nil, nil); s != http.StatusNoContent {
		t.Fatalf("delete script: %d", s)
	}
	var gm monitor.MonMap
	if s := c.do("POST", "/api/v1/monitor/maps/generate", map[string]any{"name": "All"}, &gm); s != http.StatusCreated || len(gm.Elements) == 0 {
		t.Fatalf("generate map: %d %+v", s, gm)
	}
	var vm monitor.MonMap
	if s := v.do("GET", "/api/v1/monitor/maps/"+gm.ID.String(), nil, &vm); s != http.StatusOK || vm.Elements[0].State == nil || (vm.Elements[0].Kind == "host" && !vm.Elements[0].State.Missing) {
		t.Fatalf("viewer map: %d %+v", s, vm.Elements)
	}
	if s := v.do("DELETE", "/api/v1/monitor/maps/"+gm.ID.String(), nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer deletes map: %d", s)
	}
	var inv struct {
		Fields []string                `json:"fields"`
		Hosts  []monitor.HostInventory `json:"hosts"`
	}
	if s := c.do("PUT", "/api/v1/monitor/hosts/"+dev.ID.String()+"/inventory", map[string]any{"mode": "manual", "fields": map[string]string{"location": "Rack 1"}}, nil); s != http.StatusOK {
		t.Fatalf("inventory put: %d", s)
	}
	if s := c.do("GET", "/api/v1/monitor/inventory", nil, &inv); s != http.StatusOK || len(inv.Fields) < 50 || len(inv.Hosts) == 0 {
		t.Fatalf("inventory: %d %d %d", s, len(inv.Fields), len(inv.Hosts))
	}
	if s := v.do("GET", "/api/v1/monitor/inventory", nil, &inv); s != http.StatusOK || len(inv.Hosts) != 0 {
		t.Fatalf("limited inventory: %d %d", s, len(inv.Hosts))
	}
	if s := v.do("GET", "/api/v1/monitor/reports/availability?days=7&min_severity=2", nil, nil); s != http.StatusOK {
		t.Fatalf("availability report: %d", s)
	}
	if s := v.do("GET", "/api/v1/monitor/reports/top?days=400", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("top report bad days: %d", s)
	}
	var sched monitor.MonReport
	if s := c.do("POST", "/api/v1/monitor/reports/scheduled", map[string]any{"name": "Weekly", "kind": "top"}, &sched); s != http.StatusCreated {
		t.Fatalf("scheduled report: %d", s)
	}
	if s := c.do("POST", "/api/v1/monitor/reports/scheduled/"+sched.ID.String()+"/send", nil, nil); s != http.StatusNoContent {
		t.Fatalf("send report: %d", s)
	}
	if s := v.do("POST", "/api/v1/monitor/reports/scheduled/"+sched.ID.String()+"/send", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer sends report: %d", s)
	}
	var my map[string]bool
	if s := v.do("GET", "/api/v1/monitor/my-access", nil, &my); s != http.StatusOK || !my["restricted"] || my["can_ack"] {
		t.Fatalf("my access: %d %v", s, my)
	}
	if s := c.do("DELETE", "/api/v1/monitor/templates/"+tpl.ID, nil, nil); s != http.StatusNoContent {
		t.Fatalf("delete: %d", s)
	}
}
