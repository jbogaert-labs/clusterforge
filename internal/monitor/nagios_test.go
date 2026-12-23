package monitor

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// sampleNagios is a small object configuration written for these tests:
// templates with use and register 0, additive inheritance, host groups
// with nested groups, services by host and by group with an exclusion,
// NRPE, SNMP and a check that cannot be translated.
const sampleNagios = `
# commands
define command {
    command_name    check-host-alive
    command_line    $USER1$/check_ping -H $HOSTADDRESS$ -w 3000.0,80% -c 5000.0,100% -p 5
}
define command {
    command_name    check_http
    command_line    $USER1$/check_http -I $HOSTADDRESS$ $ARG1$
}
define command {
    command_name    check_nrpe
    command_line    $USER1$/check_nrpe -H $HOSTADDRESS$ -c $ARG1$
}
define command {
    command_name    check_snmp_oid
    command_line    $USER1$/check_snmp -H $HOSTADDRESS$ -C $_HOSTCOMMUNITY$ -o $ARG1$ -w $ARG2$ -c $ARG3$
}
define command {
    command_name    check_ssh
    command_line    $USER1$/check_ssh $ARG1$ $HOSTADDRESS$
}
define command {
    command_name    check_weird
    command_line    /opt/custom/check_weird --thing $ARG1$ ; trailing comment
}

define host {
    name                    generic-host
    check_command           check-host-alive
    max_check_attempts      4
    check_interval          2
    contact_groups          admins
    register                0
}
define host {
    use                     generic-host
    host_name               web1
    alias                   Web server one
    address                 192.0.2.10
    hostgroups              web
    contact_groups          +webteam
    _ROLE                   frontend
}
define host {
    use                     generic-host
    host_name               web2
    address                 192.0.2.11
}
define host {
    use                     generic-host
    host_name               switch1
    address                 192.0.2.2
    _COMMUNITY              s3cret
}
define hostgroup {
    hostgroup_name          web
    members                 web2
}
define hostgroup {
    hostgroup_name          all-servers
    hostgroup_members       web
}

define service {
    name                    generic-service
    max_check_attempts      3
    check_interval          5
    register                0
}
define service {
    use                     generic-service
    hostgroup_name          web
    service_description     HTTP
    check_command           check_http!-u /health -s "ok" -w 2 -c 5
}
define service {
    use                     generic-service
    host_name               web1,web2
    service_description     Load
    check_command           check_nrpe!check_load
}
define service {
    use                     generic-service
    host_name               *,!switch1
    service_description     SSH
    check_command           check_ssh!-p 2222
}
define service {
    use                     generic-service
    host_name               switch1
    service_description     Uplink errors
    check_command           check_snmp_oid!.1.3.6.1.2.1.2.2.1.14.1!10!100
}
define service {
    use                     generic-service
    host_name               switch1
    service_description     Weird
    check_command           check_weird!x
}

define contact {
    contact_name            alice
    email                   alice@example.com
    contactgroups           admins
}
define contact {
    contact_name            bob
    email                   bob@example.com
}
define contactgroup {
    contactgroup_name       webteam
    members                 bob
}
define timeperiod {
    timeperiod_name         24x7
    monday                  00:00-24:00
}
`

func TestParseNagios(t *testing.T) {
	cfg, err := parseNagios(sampleNagios)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Hosts) != 3 || len(cfg.Services) != 5 || len(cfg.Contacts) != 2 || cfg.Unsupported["timeperiod"] != 1 {
		t.Fatalf("hosts %d services %d contacts %d unsupported %v", len(cfg.Hosts), len(cfg.Services), len(cfg.Contacts), cfg.Unsupported)
	}
	web1 := cfg.Hosts[1]
	if web1.get("host_name") != "web1" || web1.get("check_command") != "check-host-alive" || web1.get("max_check_attempts") != "4" {
		t.Fatalf("web1 did not inherit: %v", web1.Fields)
	}
	if got := web1.list("contact_groups"); !slices.Equal(got, []string{"admins", "webteam"}) {
		t.Fatalf("additive contact_groups = %v", got)
	}
	if web1.get("_ROLE") != "frontend" {
		t.Fatalf("custom variable lost: %v", web1.Fields)
	}
	if got := cfg.groupsOf(cfg.Hosts[2]); !slices.Equal(got, []string{"all-servers", "web"}) {
		t.Fatalf("groups of web2 = %v", got)
	}
	names := func(h *nagObject) []string {
		var out []string
		for _, s := range cfg.servicesOf(h, cfg.groupsOf(h)) {
			out = append(out, s.get("service_description"))
		}
		return out
	}
	if got := names(cfg.Hosts[0]); !slices.Equal(got, []string{"Uplink errors", "Weird"}) {
		t.Fatalf("switch1 services = %v (SSH must be excluded)", got)
	}
	if got := names(web1); !slices.Equal(got, []string{"HTTP", "Load", "SSH"}) {
		t.Fatalf("web1 services = %v", got)
	}
	if cmd := cfg.Commands["check_weird"]; strings.Contains(cmd, "comment") {
		t.Fatalf("inline comment kept: %q", cmd)
	}

	for _, bad := range []string{"", "nothing here", "define host {\nhost_name x\n"} {
		if _, err := parseNagios(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNagRange(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"10", "v>10"},
		{"10:", "v<10"},
		{"~:10", "v>10"},
		{"5:10", "(v<5 or v>10)"},
		{"@5:10", "(v>=5 and v<=10)"},
		{"1:", "v<1"},
	} {
		got, ok := nagRange(c.in, "v")
		if !ok || got != c.want {
			t.Errorf("nagRange(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
	}
	for _, bad := range []string{"", "x", "~:", "a:b"} {
		if _, ok := nagRange(bad, "v"); ok {
			t.Errorf("nagRange(%q) accepted", bad)
		}
	}
}

func TestResolveCheck(t *testing.T) {
	cmds := map[string]string{
		"check_nrpe":  "$USER1$/check_nrpe -H $HOSTADDRESS$ -c $ARG1$ -a $ARG2$",
		"check_local": "$USER1$/check_disk -w 20% -c 10% -p /",
	}
	c := resolveCheck("check_nrpe!check_disk!-w 30% -c 15% -p /var", cmds)
	if !c.Remote || c.Plugin != "check_disk" {
		t.Fatalf("nrpe: %+v", c)
	}
	m, err := translateCheck(c, nagSvc{Name: "Disk", Delay: "5m", Attempts: 3, Template: "T"})
	if err != nil || !m.Agent || len(m.Items) != 1 || m.Items[0].Key != "vfs.fs.size[/var,pfree]" {
		t.Fatalf("disk via nrpe: %+v %v", m, err)
	}
	if m.Triggers[0].Expression != "last(/T/vfs.fs.size[/var,pfree])<15" {
		t.Fatalf("disk trigger: %s", m.Triggers[0].Expression)
	}
	if _, err := translateCheck(resolveCheck("check_local", cmds), nagSvc{Name: "Disk", Delay: "5m", Attempts: 3, Template: "T"}); err == nil {
		t.Fatal("local check_disk translated: it measures the Nagios server")
	}
	c = resolveCheck("check_https!-H example.org -p 8443 -C 30,7", nil)
	m, err = translateCheck(c, nagSvc{Name: "Cert", Delay: "1m", Attempts: 2, Template: "T"})
	if err != nil || len(m.Items) != 1 || m.Items[0].Key != "tls.cert.days[example.org,8443]" || len(m.Triggers) != 2 {
		t.Fatalf("cert only: %+v %v", m, err)
	}
	c = resolveCheck("check_tcp!-p 5432", map[string]string{"check_tcp": "check_tcp -H $HOSTADDRESS$ $ARG1$"})
	m, err = translateCheck(c, nagSvc{Name: "PG", Delay: "1m", Attempts: 2, Template: "T"})
	if err != nil || m.Items[0].Key != "net.tcp.service[tcp,,5432]" || m.Triggers[0].Expression != "max(/T/net.tcp.service[tcp,,5432],#2)=0" {
		t.Fatalf("tcp: %+v %v", m, err)
	}
	if got := shellSplit(`a "b c" 'd e' f\ g`); !slices.Equal(got, []string{"a", "b c", "d e", "f g"}) {
		t.Fatalf("shellSplit = %q", got)
	}
}

// Every trigger the import makes from the sample must parse.
func TestPlanNagios(t *testing.T) {
	cfg, err := parseNagios(sampleNagios)
	if err != nil {
		t.Fatal(err)
	}
	plan := planNagios(cfg)
	tpl := map[string]plannedTemplate{}
	for _, p := range plan.templates {
		tpl[p.input.Name] = p
		for _, tr := range p.triggers {
			if _, err := ParseExpression(tr.Expression); err != nil {
				t.Errorf("%s / %s: %v (%s)", p.input.Name, tr.Name, err, tr.Expression)
			}
			for _, d := range tr.DependsOn {
				if !slices.ContainsFunc(p.triggers, func(x TriggerInput) bool { return x.Name == d }) {
					t.Errorf("%s depends on missing %s", tr.Name, d)
				}
			}
		}
	}
	group := tpl[NagiosTemplatePrefix+"groep web"]
	if len(group.items) != 3 || !slices.ContainsFunc(group.items, func(i ItemInput) bool {
		return i.Key == `http.find[http://{HOST.CONN}/health,ok]`
	}) {
		t.Fatalf("group template items: %+v", group.items)
	}
	sw := tpl[NagiosTemplatePrefix+"switch1"]
	if len(sw.report.Skipped) != 1 || !strings.Contains(sw.report.Skipped[0].Reason, "check_weird") {
		t.Fatalf("switch1 skipped: %+v", sw.report.Skipped)
	}
	if !slices.ContainsFunc(sw.items, func(i ItemInput) bool { return i.Type == "snmp" && i.Params["snmp_oid"] == "1.3.6.1.2.1.2.2.1.14.1" }) {
		t.Fatalf("switch1 snmp item missing: %+v", sw.items)
	}
	web1 := tpl[NagiosTemplatePrefix+"web1"]
	if !plan.agentOnly[web1.input.Name] || !slices.ContainsFunc(web1.items, func(i ItemInput) bool { return i.Key == "system.cpu.load[all,avg5]" }) {
		t.Fatalf("web1 load via nrpe: %+v", web1.items)
	}
	if !slices.ContainsFunc(web1.items, func(i ItemInput) bool { return i.Key == "net.tcp.service[ssh,,2222]" }) {
		t.Fatalf("web1 ssh: %+v", web1.items)
	}
	var hosts []string
	for _, h := range plan.hosts {
		hosts = append(hosts, h.name)
		if h.name == "web1" && (!slices.Equal(h.templates, []string{NagiosTemplatePrefix + "web1", NagiosTemplatePrefix + "groep web"}) ||
			!slices.Equal(h.contacts, []string{"admins", "webteam"}) || len(h.macros) != 1 || h.macros[0].Macro != "{$ROLE}") {
			t.Fatalf("web1 plan: %+v", h)
		}
		if h.name == "switch1" && !slices.ContainsFunc(h.macros, func(m Macro) bool { return m.Macro == "{$SNMP_COMMUNITY}" }) {
			t.Fatalf("switch1 macros: %+v", h.macros)
		}
	}
	if !slices.Equal(hosts, []string{"switch1", "web1", "web2"}) {
		t.Fatalf("hosts %v", hosts)
	}
	if len(plan.contacts) != 2 || plan.contacts[0].ContactGroup != "admins" || !slices.Equal(plan.contacts[0].Emails, []string{"alice@example.com"}) ||
		!slices.Equal(plan.contacts[1].Emails, []string{"bob@example.com"}) {
		t.Fatalf("contacts %+v", plan.contacts)
	}
}

func TestImportNagios(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	dry, err := s.ImportNagios(ctx, admin, NagiosInput{Content: sampleNagios, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.Hosts) != 3 || dry.Hosts[0].Action != "created" || dry.Hosts[0].ID != nil || len(dry.Actions) != 2 {
		t.Fatalf("dry run: %+v", dry)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_templates WHERE source = 'nagios'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("dry run wrote %d templates (%v)", n, err)
	}

	rep, err := s.ImportNagios(ctx, admin, NagiosInput{Content: sampleNagios})
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range rep.Templates.Templates {
		if tr.Action != "created" || tr.ID == nil {
			t.Fatalf("template %+v", tr)
		}
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var web1 *Host
	for i := range hosts {
		if hosts[i].Name == "web1" {
			web1 = &hosts[i]
		}
	}
	if web1 == nil || web1.Mode != "cf" || web1.Address != "192.0.2.10" ||
		!slices.ContainsFunc(web1.Tags, func(t Tag) bool { return t.Tag == "contactgroup" && t.Value == "webteam" }) {
		t.Fatalf("web1 = %+v", web1)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_template_links l JOIN mon_templates t ON t.id = l.template_id
		WHERE l.host_id = $1 AND t.source = 'nagios'`, web1.ID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("web1 links %d (%v)", n, err)
	}
	var enabled bool
	if err := pool.QueryRow(ctx, `SELECT enabled FROM mon_actions WHERE name = $1`, NagiosTemplatePrefix+"webteam").Scan(&enabled); err != nil || enabled {
		t.Fatalf("action webteam enabled=%v (%v)", enabled, err)
	}

	// Again: kept unless replaced, no second host or action.
	again, err := s.ImportNagios(ctx, admin, NagiosInput{Content: sampleNagios})
	if err != nil {
		t.Fatal(err)
	}
	if again.Templates.Templates[0].Action != "skipped" || again.Hosts[1].Action != "updated" || again.Actions[0].Action != "exists" {
		t.Fatalf("second import: %+v", again)
	}
	repl, err := s.ImportNagios(ctx, admin, NagiosInput{Content: sampleNagios, Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	if repl.Templates.Templates[0].Action != "replaced" {
		t.Fatalf("replace: %+v", repl.Templates.Templates[0])
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_hosts WHERE name IN ('web1', 'web2', 'switch1')`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("hosts %d (%v)", n, err)
	}

	// A template of its own with the same name is never overwritten.
	if _, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: NagiosTemplatePrefix + "other"}); err != nil {
		t.Fatal(err)
	}
	own, err := s.ImportNagios(ctx, admin, NagiosInput{Replace: true, Content: `define host {
    host_name other
    address 192.0.2.50
    check_command check_ping!100.0,20%!500.0,60%
}`})
	if err != nil {
		t.Fatal(err)
	}
	if own.Templates.Templates[0].Action != "skipped" || !strings.Contains(own.Templates.Templates[0].Reason, "eigen template") {
		t.Fatalf("own template: %+v", own.Templates.Templates[0])
	}
	if _, err := s.ImportNagios(ctx, admin, NagiosInput{Content: sampleNagios, Mode: "nope"}); err == nil {
		t.Fatal("unknown mode accepted")
	}
}

// Credentials in the configuration end up in secret macros only.
func TestNagiosSecrets(t *testing.T) {
	const conf = `
define command {
    command_name    check_snmp
    command_line    $USER1$/check_snmp -H $HOSTADDRESS$ -C $ARG1$ -o $ARG2$
}
define command {
    command_name    check_http
    command_line    $USER1$/check_http -I $HOSTADDRESS$ -a $_HOSTWEB$ $ARG1$
}
define host {
    host_name       nagsec1
    address         192.0.2.61
    _ROLE           frontend
    _WEB            hunter-web
    _DBPASSWORD     hunter-db
    _RO             hunter-one
}
define host {
    host_name       nagsec2
    address         192.0.2.62
    _RO             hunter-two
}
define hostgroup {
    hostgroup_name  nagsec
    members         nagsec1,nagsec2
}
define service {
    hostgroup_name          nagsec
    service_description     Uptime
    check_command           check_snmp!$_HOSTRO$!1.3.6.1.2.1.1.3.0
}
define service {
    host_name               nagsec1
    service_description     Site
    check_command           check_http!-u /health?api_token=hunter-token&x=1
}
define service {
    host_name               nagsec1
    service_description     Login
    check_command           check_http!-u https://bob:hunter-url@example.org/
}
define service {
    host_name               nagsec1
    service_description     Odd
    check_command           check_odd!--password hunter-odd
}
`
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	rep, err := s.ImportNagios(ctx, events.Actor{Type: "user", ID: uuid.NewString()}, NagiosInput{Content: conf})
	if err != nil {
		t.Fatal(err)
	}
	if out := string(js(rep)); strings.Contains(out, "hunter") {
		t.Errorf("report holds a credential: %s", out)
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT coalesce((SELECT string_agg(i::text, ' ') FROM mon_items i), '')
		|| coalesce((SELECT string_agg(g::text, ' ') FROM mon_triggers g), '') || coalesce((SELECT string_agg(t::text, ' ') FROM mon_templates t), '')`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if i := strings.Index(stored, "hunter"); i >= 0 {
		t.Errorf("credential outside the macros: %s", stored[max(0, i-200):i+20])
	}
	if !strings.Contains(stored, "Uit Nagios: check_snmp") {
		t.Error("the name of the command is gone")
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		"nagsec1": {"{$SNMP_COMMUNITY}": "hunter-one", "{$RO}": "hunter-one", "{$WEB}": "hunter-web", "{$DBPASSWORD}": "hunter-db",
			"{$NAGIOS.SITE.SECRET}": "hunter-token", "{$NAGIOS.LOGIN.SECRET}": "bob:hunter-url"},
		"nagsec2": {"{$SNMP_COMMUNITY}": "hunter-two", "{$RO}": "hunter-two"},
	}
	for _, h := range hosts {
		for name, v := range want[h.Name] {
			if !slices.ContainsFunc(h.Macros, func(m Macro) bool { return m.Macro == name && m.Value == v && m.Secret }) {
				t.Errorf("%s: %s is not the secret %q: %+v", h.Name, name, v, h.Macros)
			}
		}
		for _, m := range h.Macros {
			if m.Macro == "{$ROLE}" && m.Secret {
				t.Error("{$ROLE} became secret")
			}
		}
	}
}

// TestNagiosBounds checks that a crafted configuration cannot keep the
// server busy: shared templates resolve once, additive inheritance and
// arguments cannot grow without end, and too many templates stop it.
func TestNagiosBounds(t *testing.T) {
	// 20 levels where every template uses the two of the level below:
	// 2^20 paths without memoisation.
	var b strings.Builder
	for lvl := 0; lvl < 20; lvl++ {
		for _, side := range []string{"a", "b"} {
			fmt.Fprintf(&b, "define host {\n name t%d%s\n register 0\n", lvl, side)
			if lvl > 0 {
				fmt.Fprintf(&b, " use t%da,t%db\n", lvl-1, lvl-1)
			}
			b.WriteString(" check_interval 5\n}\n")
		}
	}
	b.WriteString("define host {\n host_name h1\n address 192.0.2.1\n use t19a,t19b\n}\n")
	start := time.Now()
	cfg, err := parseNagios(b.String())
	if err != nil || len(cfg.Hosts) != 1 || cfg.Hosts[0].get("check_interval") != "5" {
		t.Fatalf("diamond: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("diamond took %v", d)
	}

	// Additive inheritance that doubles at every level.
	b.Reset()
	b.WriteString("define host {\n name g0\n register 0\n hostgroups " + strings.Repeat("x", 2048) + "\n}\n")
	for lvl := 1; lvl < 20; lvl++ {
		fmt.Fprintf(&b, "define host {\n name g%d\n register 0\n use g%d\n hostgroups +%s\n}\n", lvl, lvl-1, strings.Repeat("y", 2048))
	}
	b.WriteString("define host {\n host_name h1\n use g19\n}\n")
	if _, err := parseNagios(b.String()); err != nil {
		t.Fatalf("20 x 2 KiB is allowed: %v", err)
	}
	b.WriteString("define host {\n name big\n register 0\n hostgroups " + strings.Repeat("z", 40<<10) + "\n}\n")
	b.WriteString("define host {\n host_name h2\n use big\n hostgroups +" + strings.Repeat("z", 30<<10) + "\n}\n")
	if _, err := parseNagios(b.String()); err == nil || !strings.Contains(err.Error(), "KiB") {
		t.Fatalf("long field: %v", err)
	}

	// Too many templates in one use.
	b.Reset()
	uses := make([]string, 40)
	for i := range uses {
		uses[i] = fmt.Sprintf("u%d", i)
	}
	b.WriteString("define host {\n host_name h1\n use " + strings.Join(uses, ",") + "\n}\n")
	if _, err := parseNagios(b.String()); err == nil {
		t.Fatal("40 templates in use accepted")
	}

	// $ARG1$ many times with a long argument: no check instead of a huge line.
	cmd := "check_x " + strings.Repeat("$ARG1$ ", 1000)
	if c := resolveCheck("x!"+strings.Repeat("a", 1000), map[string]string{"x": cmd}); c.Plugin != "" {
		t.Fatalf("huge line became %q", c.Plugin)
	}
	if c := resolveCheck("x!abc", map[string]string{"x": "check_x -H $HOSTADDRESS$ -w $ARG1$"}); c.Plugin != "check_x" {
		t.Fatalf("normal check: %+v", c)
	}

	if _, err := parseNagios(strings.Repeat("#", maxNagBytes+1)); err == nil {
		t.Fatal("oversized input accepted")
	}
}
