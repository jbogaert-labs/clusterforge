package monitor

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/agent"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// An export as Zabbix writes it: trigger prototypes below their item
// prototype, two steps of one check under one name, JSONPath with a dot
// before a bracket, and parts ClusterForge cannot use.
const storageExport = `zabbix_export:
  version: '7.0'
  templates:
    - template: 'Storage by HTTP'
      name: 'Storage by HTTP'
      macros:
        - { macro: '{$POOL.WARN}', value: '80' }
      items:
        - name: Raw
          type: HTTP_AGENT
          key: storage.get
          url: 'http://{HOST.CONN}/api'
          value_type: TEXT
        - name: Login
          type: HTTP_AGENT
          key: storage.login
          url: 'http://{HOST.CONN}/login'
          authtype: KERBEROS
          username: '{$USER}'
          password: '{$PASS}'
          value_type: TEXT
        - name: Session
          type: DEPENDENT
          key: storage.session
          master_item: { key: storage.login }
        - name: XML
          type: DEPENDENT
          key: storage.xml
          master_item: { key: storage.get }
          preprocessing:
            - type: XMLPATH
              parameters: ['/a/b']
          triggers:
            - name: 'XML bad'
              expression: 'last(/Storage by HTTP/storage.xml)=0'
        - name: Below XML
          type: DEPENDENT
          key: storage.xml.child
          master_item: { key: storage.xml }
        - name: Below that
          type: DEPENDENT
          key: storage.xml.grandchild
          master_item: { key: storage.xml.child }
        - name: Quoted name
          type: DEPENDENT
          key: storage.conns
          master_item: { key: storage.get }
          preprocessing:
            - type: JSONPATH
              parameters: ["$.['accepted conn']"]
        - name: Fetch
          type: DEPENDENT
          key: storage.fetch
          master_item: { key: storage.get }
          preprocessing:
            - type: JAVASCRIPT
              parameters: ['var r = new HttpRequest(); return r.get(value);']
        - name: Lookbehind
          type: DEPENDENT
          key: storage.lookbehind
          master_item: { key: storage.get }
          preprocessing:
            - type: REGEX
              parameters: ['a(?<!b)c', '\0']
        - name: Broken script
          type: DEPENDENT
          key: storage.broken
          master_item: { key: storage.get }
          preprocessing:
            - type: JAVASCRIPT
              parameters: ['return value +;']
        - name: Script
          type: SCRIPT
          key: storage.script
          params: 'return 1;'
        - name: Log
          type: ZABBIX_ACTIVE
          key: 'log[/var/log/syslog,error]'
          value_type: LOG
        - name: Uptime
          key: system.uptime
          triggers:
            - name: 'Level'
              expression: 'last(/Storage by HTTP/system.uptime)<600'
              priority: WARNING
              dependencies:
                - name: 'Level'
                  expression: 'last(/Storage by HTTP/system.uptime)<60'
            - name: 'Level'
              expression: 'last(/Storage by HTTP/system.uptime)<60'
              priority: HIGH
      discovery_rules:
        - name: Pools
          type: DEPENDENT
          key: storage.pools.discovery
          master_item: { key: storage.get }
          lld_macro_paths:
            - lld_macro: '{#POOL}'
              path: "$.['pool-name']"
            - lld_macro: '{#POOL.CRIT}'
              path: '$.crit'
          item_prototypes:
            - name: 'Pool {#POOL} used'
              type: DEPENDENT
              key: 'storage.pool.used[{#POOL}]'
              master_item: { key: storage.get }
              preprocessing:
                - type: JSONPATH
                  parameters: ["$.pools.[?(@.name == '{#POOL}')].used.first()"]
              trigger_prototypes:
                - name: 'Pool {#POOL} is filling up'
                  expression: 'last(/Storage by HTTP/storage.pool.used[{#POOL}])>{$POOL.WARN}'
                  priority: WARNING
                  dependencies:
                    - name: 'Pool {#POOL} is filling up'
                      expression: |-
                        last(/Storage by HTTP/storage.pool.used[{#POOL}])
                        >{#POOL.CRIT}
                - name: 'Pool {#POOL} is filling up'
                  expression: 'last(/Storage by HTTP/storage.pool.used[{#POOL}])>{#POOL.CRIT}'
                  priority: HIGH
                - name: 'Pool {#POOL} unknown function'
                  expression: 'nosuch(/Storage by HTTP/storage.pool.used[{#POOL}])>1'
            - name: 'Pool {#POOL} state'
              type: INTERNAL
              key: 'zabbix[pool,{#POOL}]'
              trigger_prototypes:
                - name: 'Pool {#POOL} state bad'
                  expression: 'last(/Storage by HTTP/zabbix[pool,{#POOL}])=0'
            - name: 'Pool {#POOL} child'
              type: DEPENDENT
              key: 'storage.pool.child[{#POOL}]'
              master_item: { key: 'zabbix[pool,{#POOL}]' }
            - name: 'No macro'
              type: DEPENDENT
              key: storage.pool.nomacro
              master_item: { key: storage.get }
          trigger_prototypes:
            - name: 'Pool {#POOL} and uptime'
              expression: 'last(/Storage by HTTP/storage.pool.used[{#POOL}])>1 and last(/Storage by HTTP/system.uptime)>0'
              dependencies:
                - name: 'Level'
                  expression: 'last(/Storage by HTTP/system.uptime)<60'
                - name: 'Of another template'
                  expression: 'last(/Other/x)=1'
        - name: Volumes
          type: DEPENDENT
          key: storage.volumes.discovery
          master_item: { key: storage.get }
          preprocessing:
            - type: XML_TO_JSON
        - name: Sessions
          type: DEPENDENT
          key: storage.sessions.discovery
          master_item: { key: storage.session }
          item_prototypes:
            - name: 'Session {#ID}'
              type: DEPENDENT
              key: 'storage.session[{#ID}]'
              master_item: { key: storage.session }
`

func storagePlan(t *testing.T) plannedTemplate {
	t.Helper()
	x, err := parseExport(storageExport)
	if err != nil {
		t.Fatal(err)
	}
	plans := planImport(x)
	if len(plans) != 1 {
		t.Fatalf("%d plans", len(plans))
	}
	return plans[0]
}

func skipReasons(entries []SkipEntry) map[string]string {
	out := map[string]string{}
	for _, e := range entries {
		out[e.Kind+" "+e.Name] = e.Reason
	}
	return out
}

// What Zabbix exports below an item prototype arrives, one part that cannot
// be used leaves the rest of its rule in place, and the report names every
// part that was left out.
func TestImportPrototypes(t *testing.T) {
	p := storagePlan(t)
	var keys []string
	for _, it := range p.items {
		keys = append(keys, it.Key)
	}
	if want := []string{"storage.get", "storage.login", "storage.session", "storage.conns", "storage.script", "log[/var/log/syslog,error]", "system.uptime"}; !slices.Equal(keys, want) {
		t.Fatalf("items %v, want %v", keys, want)
	}
	skipped := skipReasons(p.report.Skipped)
	for name, part := range map[string]string{
		"item storage.xml":                      "XMLPATH",
		"item storage.xml.child":                "storage.xml ontbreekt",
		"item storage.xml.grandchild":           "storage.xml.child ontbreekt",
		"item storage.fetch":                    "HttpRequest",
		"item storage.lookbehind":               "reguliere expressie",
		"item storage.broken":                   "geen geldige JavaScript",
		"trigger XML bad":                       "storage.xml niet geïmporteerd",
		"item zabbix[pool,{#POOL}]":             "INTERNAL",
		"item storage.pool.child[{#POOL}]":      "zabbix[pool,{#POOL}] ontbreekt",
		"item storage.pool.nomacro":             "LLD-macro",
		"trigger Pool {#POOL} state bad":        "zabbix[pool,{#POOL}] niet geïmporteerd",
		"discovery storage.volumes.discovery":   "XML_TO_JSON",
		"trigger Pool {#POOL} unknown function": "nosuch",
	} {
		if !strings.Contains(skipped[name], part) {
			t.Errorf("%s: reason %q, want it to name %q", name, skipped[name], part)
		}
	}
	if len(skipped) != 13 {
		t.Errorf("%d parts left out, want 13: %+v", len(skipped), p.report.Skipped)
	}

	// Two triggers under one name get their severity behind it, and the
	// dependency follows the expression to the right one.
	if len(p.triggers) != 2 || p.triggers[0].Name != "Level (Warning)" || p.triggers[1].Name != "Level (High)" ||
		!slices.Equal(p.triggers[0].DependsOn, []string{"Level (High)"}) || len(p.triggers[1].DependsOn) != 0 {
		t.Fatalf("triggers: %+v", p.triggers)
	}

	if len(p.rules) != 2 || p.rules[0].Key != "storage.pools.discovery" || p.rules[1].Key != "storage.sessions.discovery" {
		t.Fatalf("rules: %+v", p.rules)
	}
	pools := p.rules[0]
	if len(pools.ItemPrototypes) != 1 || pools.ItemPrototypes[0].Key != "storage.pool.used[{#POOL}]" {
		t.Fatalf("item prototypes: %+v", pools.ItemPrototypes)
	}
	protos := map[string]TriggerInput{}
	for _, tr := range pools.TriggerPrototypes {
		protos[tr.Name] = tr
	}
	warn, high, both := protos["Pool {#POOL} is filling up (Warning)"], protos["Pool {#POOL} is filling up (High)"], protos["Pool {#POOL} and uptime"]
	if len(protos) != 3 || !slices.Equal(warn.DependsOn, []string{"Pool {#POOL} is filling up (High)"}) || *warn.Severity != 2 ||
		*high.Severity != 4 || !strings.HasSuffix(high.Expression, ">{#POOL.CRIT}") {
		t.Fatalf("trigger prototypes: %+v", pools.TriggerPrototypes)
	}
	// A prototype may wait for a trigger of the template, under the name
	// that one got, and for a trigger of another template by its own name.
	if !slices.Equal(both.DependsOn, []string{"Level (High)", "Of another template"}) {
		t.Errorf("dependencies of the rule prototype: %v", both.DependsOn)
	}

	// Imported, and listed as not measured.
	unread := skipReasons(p.report.Unread)
	for name, part := range map[string]string{
		"item storage.login":                   "KERBEROS",
		"item storage.session":                 "storage.login",
		"item storage.script":                  "JavaScript",
		"item log[/var/log/syslog,error]":      "logregel",
		"discovery storage.sessions.discovery": "storage.session",
	} {
		if !strings.Contains(unread[name], part) {
			t.Errorf("unread %s: reason %q, want it to name %q", name, unread[name], part)
		}
	}
	if len(unread) != 5 || p.report.ReadableNow != 3 || p.report.Items != 7 || p.report.Triggers != 2 || p.report.Discovery != 2 {
		t.Errorf("unread %+v, report %+v", p.report.Unread, p.report)
	}
}

// The imported template is written, and discovery makes both steps of one
// check for every thing it finds.
func TestImportPrototypesDiscovered(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, nil)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}
	rep, err := s.Import(ctx, admin, ImportInput{Content: storageExport})
	if err != nil || len(rep.Templates) != 1 || rep.Templates[0].ID == nil {
		t.Fatalf("import: %+v %v", rep, err)
	}
	tplID := *rep.Templates[0].ID
	// A second import replaces it in place: the names are the same again.
	if again, err := s.Import(ctx, admin, ImportInput{Content: storageExport, Replace: true}); err != nil || again.Templates[0].Action != "replaced" {
		t.Fatalf("replace: %+v %v", again, err)
	}
	d, err := s.GetTemplate(ctx, tplID)
	if err != nil || len(d.TriggerList) != 2 {
		t.Fatalf("template: %+v %v", d, err)
	}
	h, err := s.CreateHost(ctx, admin, HostInput{Name: "nas", Address: "192.0.2.9"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateLink(ctx, admin, tplID, LinkInput{HostID: &h.ID}); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rule *engRule
	for _, r := range cfg.rules {
		if r.Key == "storage.pools.discovery" {
			rule = r
		}
	}
	var eh *engHost
	for _, x := range cfg.hosts {
		if x.id == h.ID {
			eh = x
		}
	}
	if rule == nil || eh == nil {
		t.Fatalf("rule %v, host %v", rule, eh)
	}
	n, err := s.applyDiscovery(ctx, cfg, eh, rule, `[{"pool-name":"tank","crit":95},{"pool-name":"backup"}]`, time.Now())
	if err != nil || n != 2 {
		t.Fatalf("discovery: %d %v", n, err)
	}
	rows, err := pool.Query(ctx, `SELECT name, expression, depends_on::text FROM mon_triggers WHERE host_id = $1 ORDER BY name`, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string][2]string{}
	for rows.Next() {
		var name, expr, deps string
		if err := rows.Scan(&name, &expr, &deps); err != nil {
			t.Fatal(err)
		}
		got[name] = [2]string{expr, deps}
	}
	// tank has a limit of its own and gets both steps. backup has none:
	// its high step would read a macro that is not there, and is not made.
	for name, want := range map[string][2]string{
		"Pool tank is filling up (Warning)":   {"last(/Storage by HTTP/storage.pool.used[tank])>{$POOL.WARN}", `["Pool tank is filling up (High)"]`},
		"Pool tank is filling up (High)":      {"last(/Storage by HTTP/storage.pool.used[tank])>95", `[]`},
		"Pool backup is filling up (Warning)": {"last(/Storage by HTTP/storage.pool.used[backup])>{$POOL.WARN}", `["Pool backup is filling up (High)"]`},
		"Pool tank and uptime":                {"last(/Storage by HTTP/storage.pool.used[tank])>1 and last(/Storage by HTTP/system.uptime)>0", `["Level (High)", "Of another template"]`},
		"Pool backup and uptime":              {"last(/Storage by HTTP/storage.pool.used[backup])>1 and last(/Storage by HTTP/system.uptime)>0", `["Level (High)", "Of another template"]`},
	} {
		if got[name] != want {
			t.Errorf("%s: %v, want %v", name, got[name], want)
		}
	}
	if len(got) != 5 {
		t.Errorf("%d triggers on the host: %v", len(got), got)
	}
}

// The list of keys the import takes for the agent's own is the list the
// agent has.
func TestAgentNativeKeys(t *testing.T) {
	have := agent.NativeItemKeys()
	slices.Sort(have)
	var listed []string
	for k := range agentNativeKeys {
		listed = append(listed, k)
	}
	slices.Sort(listed)
	if !slices.Equal(have, listed) {
		t.Errorf("agentNativeKeys differs from the agent:\nagent:  %v\nimport: %v", have, listed)
	}
}

// Every step the import lets through is one the engine runs, and the
// other way round.
func TestStepTypesMatchEngine(t *testing.T) {
	all := []string{"MULTIPLIER", "RTRIM", "LTRIM", "TRIM", "STR_REPLACE", "REGEX", "BOOL_TO_DECIMAL", "OCTAL_TO_DECIMAL",
		"HEX_TO_DECIMAL", "JSONPATH", "IN_RANGE", "MATCHES_REGEX", "NOT_MATCHES_REGEX", "CHECK_JSON_ERROR", "CHECK_REGEX_ERROR",
		"SIMPLE_CHANGE", "CHANGE_PER_SECOND", "DISCARD_UNCHANGED", "DISCARD_UNCHANGED_HEARTBEAT", "JAVASCRIPT",
		"PROMETHEUS_PATTERN", "PROMETHEUS_TO_JSON", "CSV_TO_JSON", "SNMP_WALK_VALUE", "SNMP_WALK_TO_JSON", "SNMP_GET_VALUE",
		"CHECK_NOT_SUPPORTED", "XMLPATH", "XML_TO_JSON", "CHECK_XML_ERROR", "NO_SUCH_STEP"}
	for _, typ := range all {
		_, _, err := stepValue(Step{Type: typ, Parameters: []string{"1", "1", "1"}}, "1", &ppState{}, time.Now())
		runs := typ == "CHECK_NOT_SUPPORTED" || err == nil || !strings.Contains(err.Error(), "wordt niet ondersteund")
		if runs != itemStepTypes[typ] {
			t.Errorf("%s: the engine runs it: %v, the import lets it through: %v", typ, runs, itemStepTypes[typ])
		}
		_, err = lldPreprocess([]Step{{Type: typ, Parameters: []string{"1", "1", "1"}}}, "1", func(s string) string { return s })
		runs = err == nil || !strings.Contains(err.Error(), typ+" wordt n")
		if runs != ruleStep(typ) {
			t.Errorf("%s in a discovery rule: the engine runs it: %v, the import lets it through: %v", typ, runs, ruleStep(typ))
		}
	}
	if len(itemStepTypes) != 27 {
		t.Errorf("%d step types listed, want 27", len(itemStepTypes))
	}
}

func TestStepsProblem(t *testing.T) {
	for _, c := range []struct {
		name string
		step Step
		rule bool
		want string
	}{
		{"a path with a dot before the bracket", Step{Type: "JSONPATH", Parameters: []string{"$.['a b']"}}, false, ""},
		{"a path with macros", Step{Type: "JSONPATH", Parameters: []string{`$.x[?(@.id=={#ID} && @.name=="{$NAME:\"a\"}")].v.first()`}}, false, ""},
		{"a path that does not start at the root", Step{Type: "JSONPATH", Parameters: []string{"x.y"}}, false, "moet met $ beginnen"},
		{"a regular expression with a macro", Step{Type: "MATCHES_REGEX", Parameters: []string{"^{$PATTERN}$"}}, false, ""},
		{"a regular expression Go cannot read", Step{Type: "CHECK_REGEX_ERROR", Parameters: []string{"(?<=a)b", `\0`}}, false, "reguliere expressie"},
		{"a script", Step{Type: "JAVASCRIPT", Parameters: []string{"return JSON.parse(value).a + {#N};"}}, false, ""},
		{"a script with its own md5", Step{Type: "JAVASCRIPT", Parameters: []string{"function md5(s) { return s; }\nreturn md5(value);"}}, false, ""},
		{"a script that asks for the sign of a number", Step{Type: "JAVASCRIPT", Parameters: []string{"return Math.sign(value);"}}, false, ""},
		{"a script that hashes", Step{Type: "JAVASCRIPT", Parameters: []string{"return sha256(value);"}}, false, "sha256"},
		{"a script that reads XML", Step{Type: "JAVASCRIPT", Parameters: []string{"return XML.query(value, '/a');"}}, false, "XML"},
		{"a script that sleeps", Step{Type: "JAVASCRIPT", Parameters: []string{"Zabbix.sleep(10); return value;"}}, false, "Zabbix.sleep"},
		{"a step the engine does not have", Step{Type: "XMLPATH", Parameters: []string{"/a"}}, false, "XMLPATH wordt niet ondersteund"},
		{"a change step in a discovery rule", Step{Type: "CHANGE_PER_SECOND"}, true, "CHANGE_PER_SECOND wordt niet ondersteund"},
		{"a check for a failed read in a discovery rule", Step{Type: "CHECK_NOT_SUPPORTED"}, true, ""},
	} {
		got := stepsProblem([]Step{{Type: "TRIM", Parameters: []string{" "}}, c.step}, c.rule)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if got != "" && !strings.Contains(got, "stap 2") {
			t.Errorf("%s: %q does not name the step", c.name, got)
		}
	}
}

func TestTriggerNames(t *testing.T) {
	trs := []zbxTrigger{
		{Name: "A", Priority: "WARNING"}, {Name: "A", Priority: "HIGH"}, {Name: "B"},
		{Name: "C", Priority: "INFO"}, {Name: "C", Priority: "INFO"}, {Name: "C", Priority: "INFO"},
		{Name: "A (High)", Priority: "DISASTER"},
	}
	want := []string{"A (Warning)", "A (High)", "B", "C (Information)", "C (Information) #2", "C (Information) #3", "A (High) #2"}
	if got := triggerNames(trs); !slices.Equal(got, want) {
		t.Errorf("names %q, want %q", got, want)
	}
}

// In a trigger prototype an LLD macro may stand where a value goes; in a
// trigger it may not, since nothing ever fills it in there.
func TestPrototypeExpression(t *testing.T) {
	const expr = `last(/T/k[{#N}])>{#LIMIT} and min(/T/k[{#N}],{#PERIOD})>{$FLOOR:"{#N}"}`
	if _, err := ParseExpression(expr); err == nil {
		t.Error("a trigger takes an LLD macro for a value")
	}
	e, err := ParsePrototypeExpression(expr)
	if err != nil || !slices.Equal(e.Refs, []string{"k[{#N}]", "k[{#N}]"}) {
		t.Fatalf("prototype: %v, refs %v", err, e)
	}
	// Until discovery fills the macro in, the outcome is not known.
	if _, _, ok := e.Eval(time.Now(), time.Now(), func(string) ([]Sample, bool) { return []Sample{{At: time.Now(), Value: "1"}}, true }, nil); ok {
		t.Error("a prototype with an empty LLD macro has an outcome")
	}
	for _, bad := range []string{`last(/T/k)>{HOST.NAME}`, `last(/T/k)>{#lower}`, `last(/T/k)>{#A}{#B}`, `last(/T/k)>{#A`} {
		if _, err := ParsePrototypeExpression(bad); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
	// A rule made by hand takes such a prototype too, and a trigger of a
	// template does not.
	rule := DiscoveryRuleInput{Key: "k.discovery", ItemPrototypes: []ItemInput{{Key: "k[{#N}]"}},
		TriggerPrototypes: []TriggerInput{{Name: "High {#N}", Expression: expr}}}
	if err := rule.normalize(); err != nil {
		t.Errorf("rule: %v", err)
	}
	tr := TriggerInput{Name: "High", Expression: expr}
	if err := tr.normalize(); err == nil {
		t.Error("a trigger of a template takes an LLD macro for a value")
	}
}
