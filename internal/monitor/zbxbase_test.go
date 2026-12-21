package monitor

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMacroContextWithBraces(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	hist := func(k string) ([]Sample, bool) {
		switch k {
		case `net.if.in["eth0"]`:
			return []Sample{{now, "950"}}, true
		case "system.localtime":
			return []Sample{{now, strconv.FormatInt(now.Unix()-30, 10)}}, true
		}
		return nil, false
	}
	macros := func(name, ctx string) (string, bool) {
		if name == "{$IF.UTIL.MAX}" && ctx == "eth0" {
			return "90", true
		}
		if name == "{$IF.UTIL.MAX}" {
			return "99", true
		}
		return "", false
	}
	for _, c := range []struct {
		expr string
		want bool
	}{
		// After discovery {#IFNAME} is eth0; before, the prototype must parse.
		{`last(/T/net.if.in["eth0"])>({$IF.UTIL.MAX:"eth0"}*10)`, true},
		{`last(/T/net.if.in["eth0"]) / 10 > {$IF.UTIL.MAX:"eth0"}`, true},
		{`fuzzytime(/T/system.localtime,60)=1`, true},
		{`fuzzytime(/T/system.localtime,10)=0`, true},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		got, _, ok := e.Eval(now, now.Add(-time.Hour), hist, macros)
		if !ok || got != c.want {
			t.Errorf("%s = %v (ok %v), want %v", c.expr, got, ok, c.want)
		}
	}
	if _, err := ParseExpression(`avg(/T/net.if.in["{#IFNAME}"],15m)>({$IF.UTIL.MAX:"{#IFNAME}"}/100)`); err != nil {
		t.Fatalf("prototype: %v", err)
	}
	if got := macroEnd(`{$A:"x\"}"} rest`); got != 10 {
		t.Fatalf("escaped quote: %d", got)
	}
}

func TestRefTemplatesIgnoresDivision(t *testing.T) {
	got := uniq(refTemplates(`min(/Proxmox VE by HTTP/a[x],5m) / last(/Proxmox VE by HTTP/b[x]) * 100 > 90`))
	if len(got) != 1 || got[0] != "Proxmox VE by HTTP" {
		t.Fatalf("%v", got)
	}
}

func TestLLDOverrides(t *testing.T) {
	no := false
	sev := 5
	ovs := []LLDOverride{
		{Name: "dynamic fs", Step: 1, Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#FSTYPE}", Value: "^(btrfs|zfs)$"}}},
			Operations: []LLDOperation{{Object: "item_prototype", Operator: "LIKE", Value: "Inodes", Discover: &no}}},
		{Name: "root critical", Step: 2, Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#FSNAME}", Value: "^/$"}}},
			Operations: []LLDOperation{{Object: "trigger_prototype", Operator: "REGEXP", Value: "space", Severity: &sev}}},
	}
	for i := range ovs {
		if err := ovs[i].normalize(); err != nil {
			t.Fatal(err)
		}
	}
	expand := func(s string) string { return s }
	zfs := overridesFor(ovs, map[string]string{"{#FSTYPE}": "zfs", "{#FSNAME}": "/tank"}, expand)
	it := ItemInput{Name: "FS [{#FSNAME}]: Inodes: Free, in %"}
	if overrideItem(zfs, it.Name, &it, expand) {
		t.Fatal("inode item kept on zfs")
	}
	other := ItemInput{Name: "{#FSNAME}: Used space"}
	if !overrideItem(zfs, other.Name, &other, expand) {
		t.Fatal("space item dropped on zfs")
	}
	root := overridesFor(ovs, map[string]string{"{#FSTYPE}": "ext4", "{#FSNAME}": "/"}, expand)
	tr := TriggerInput{Name: "{#FSNAME}: Disk space is low"}
	if !overrideTrigger(root, tr.Name, &tr, expand) || tr.Severity == nil || *tr.Severity != 5 {
		t.Fatalf("root trigger %+v", tr)
	}
	if err := (&LLDOverride{Name: "x", Operations: []LLDOperation{{Object: "graph_prototype"}}}).normalize(); err == nil {
		t.Fatal("graph prototype accepted")
	}
}

func TestPickPVEConn(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	conns := []pveConn{{id: a, host: "pve1.example.org", nodes: []string{"pve1", "pve2"}}, {id: b, host: "192.0.2.50", nodes: []string{"lab"}}}
	h := &engHost{name: "proxmox", address: "192.0.2.99"}
	for _, c := range []struct {
		params map[string]any
		host   *engHost
		want   uuid.UUID
	}{
		{map[string]any{"url": "https://192.0.2.50:8006/api2/json/cluster/resources"}, h, b},
		{map[string]any{"param.url": "pve1.example.org"}, h, a},
		{nil, &engHost{name: "pve2"}, a},
		{nil, &engHost{name: "lab.example.org"}, b},
	} {
		got, err := pickPVEConn(conns, c.host, c.params)
		if err != nil || got != c.want {
			t.Errorf("%v: %v %v", c.params, got, err)
		}
	}
	if _, err := pickPVEConn(conns, h, map[string]any{"url": "https://{$PVE.URL.HOST}:8006/"}); err == nil {
		t.Fatal("no match must fail with two connections")
	}
	if got, err := pickPVEConn(conns[:1], h, nil); err != nil || got != a {
		t.Fatalf("single connection: %v %v", got, err)
	}
}

func TestAvailabilityKey(t *testing.T) {
	if !isAvailabilityKey("zabbix[host,agent,available]") || isAvailabilityKey("zabbix[host,agent]") {
		t.Fatal("isAvailabilityKey")
	}
	in, err := zbxItemInput(zbxItem{Type: "INTERNAL", Key: "zabbix[host,snmp,available]", ValueType: "UNSIGNED"})
	if err != nil || in.Type != "builtin" {
		t.Fatalf("%+v %v", in, err)
	}
	r := &builtinRun{s: &Service{}, now: time.Now()}
	if v, _ := availability(r, &engHost{}, []string{"host", "snmp", "available"}); v != "0" {
		t.Fatalf("without engine config: %s", v)
	}
}

func TestOwnNames(t *testing.T) {
	x, err := parseExport(ownNamesExport)
	if err != nil {
		t.Fatal(err)
	}
	tpl := x.Export.Templates[0]
	if tpl.Name != "Linux by agent" {
		t.Fatalf("template name %q", tpl.Name)
	}
	for _, it := range tpl.Items {
		if strings.Contains(it.Name, "Zabbix agent") {
			t.Fatalf("item name %q", it.Name)
		}
		if it.Key == "agent.ping" && it.Name != "agent ping" {
			t.Fatalf("agent.ping named %q", it.Name)
		}
	}
	if got := ownNames("zabbix[host,agent,available] Zabbix server"); got != "zabbix[host,agent,available] monitoring server" {
		t.Fatalf("ownNames: %q", got)
	}
}

// ownNamesExport is a minimal export written for this test, in the format
// of a Zabbix 7.0 template export.
const ownNamesExport = `zabbix_export:
  version: '7.0'
  templates:
    - uuid: 6b2a4f1e7c9d4e1f8a3b5c7d9e1f2a3b
      template: 'Linux by Zabbix agent'
      name: 'Linux by Zabbix agent'
      groups:
        - name: Templates/Operating systems
      items:
        - uuid: 1c2d3e4f5a6b4c7d8e9f0a1b2c3d4e5f
          name: 'Zabbix agent ping'
          key: agent.ping
        - uuid: 2d3e4f5a6b7c4d8e9f0a1b2c3d4e5f6a
          name: 'Version of Zabbix agent running'
          key: agent.version
          value_type: CHAR
`
