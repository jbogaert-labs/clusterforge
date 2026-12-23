package zabbixpacks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestBuiltinClusterForge(t *testing.T) {
	p, ok := builtinPack("clusterforge")
	if !ok {
		t.Fatal("ingebouwd pakket clusterforge ontbreekt")
	}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Templates, []string{"ClusterForge node by Zabbix agent", "ClusterForge cluster"}) {
		t.Fatalf("templates %v", p.Templates)
	}
	if !slices.Equal(p.NodeTemplates(), []string{"ClusterForge node by Zabbix agent"}) {
		t.Fatalf("nodetemplates %v", p.NodeTemplates())
	}
	if !slices.Equal(UserParamKeys(p.UserParams), []string{"clusterforge.status"}) {
		t.Fatalf("userparams %q", p.UserParams)
	}
	if p.Collector != "clusterforge-zbx-collect.py" || len(p.AgentFiles()) != 1 {
		t.Fatalf("collector %q files %d", p.Collector, len(p.AgentFiles()))
	}
}

// Alle ingebouwde pakketten: geldig, clustertemplate aanwezig, collector
// leest CF_ZBX_CONF, elke {$..}-macro die CF op de hulphost zet bestaat in de
// clustertemplate, en geen heartbeat-discard op getallen met tijdvenster.
func TestBuiltinAll(t *testing.T) {
	for _, p := range Builtin() {
		t.Run(p.Key, func(t *testing.T) {
			if err := p.Normalize(); err != nil {
				t.Fatal(err)
			}
			if len(p.NodeTemplates()) != 1 || len(p.ClusterTemplates) > 1 {
				t.Fatalf("templates %v cluster %v", p.Templates, p.ClusterTemplates)
			}
			if !strings.Contains(p.Files[0].Content, "CF_ZBX_CONF") {
				t.Fatal("collector leest CF_ZBX_CONF niet")
			}
			if keys := UserParamKeys(p.UserParams); len(keys) != 1 || keys[0] != p.Key+".status" {
				t.Fatalf("userparams %v", keys)
			}
			for m := range p.macros {
				if !strings.Contains(p.TemplateYAML, "macro: '"+m+"'") {
					t.Errorf("macro %s bestaat niet in de template", m)
				}
			}
			if len(p.ClusterTemplates) == 1 && (p.HostGroup == "" || p.Key != "clusterforge" && !strings.Contains(p.TemplateYAML, `group="`+p.HostGroup+`"`)) {
				t.Errorf("hostgroep %q niet gebruikt in de berekende items", p.HostGroup)
			}
			for _, k := range heartbeatWindowed(t, p.TemplateYAML) {
				t.Errorf("%s: DISCARD_UNCHANGED_HEARTBEAT met een min/max/count-trigger (venster blijft leeg)", k)
			}
		})
	}
}

func TestExpandMacro(t *testing.T) {
	ip := map[string]string{"vip": "10.0.0.10", "leeg": ""}
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"http://{vip}:8080", "http://10.0.0.10:8080", true},
		{"{nodes}", "3", true},
		{"vast", "vast", true},
		{"{db_vip}", "", false},
		{"{leeg}", "", false},
	} {
		got, ok := expandMacro(c.in, ip, 3)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v", c.in, got, ok)
		}
	}
}

func TestNormalizeRejects(t *testing.T) {
	ok := Pack{Key: "mijn-app", UserParams: "UserParameter=mijn.app[*],/etc/zabbix/scripts/mijn-app/x.sh $1",
		Files: []File{{Name: "x.sh", Content: "#!/bin/sh\necho 1\n"}}, Collector: "x.sh"}
	if err := ok.Normalize(); err != nil {
		t.Fatal(err)
	}
	if ok.Files[0].Target != TargetScripts || ok.CollectEvery != 30 {
		t.Fatalf("standaarden: %+v", ok)
	}
	bad := []Pack{
		{Key: "A"},
		{Key: "ok", UserParams: "Server=1.2.3.4"},
		{Key: "ok", Conf: "x=1"},
		{Key: "ok", Conf: "X=$(rm -rf /)"},
		{Key: "ok", Files: []File{{Name: "../x"}}},
		{Key: "ok", Files: []File{{Name: "x", Target: "/etc"}}},
		{Key: "ok", Collector: "y"},
		{Key: "ok", TemplateYAML: "zabbix_export: {}"},
		{Key: "ok", TemplateYAML: "zabbix_export:\n  templates:\n  - template: A\n", ClusterTemplates: []string{"B"}},
	}
	for i, p := range bad {
		if err := p.Normalize(); err == nil {
			t.Errorf("%d: geen fout voor %+v", i, p)
		}
	}
}

func TestScriptsSyntaxAndChunks(t *testing.T) {
	p, _ := builtinPack("clusterforge")
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("echo groot\n", 20000) // >200 KB: meer scripts
	pl := Payload{Key: p.Key, Agent: true, UserParams: p.UserParams, Files: append(p.AgentFiles(), File{Name: "groot.sh", Target: TargetScripts, Content: big}),
		Collector: p.Collector, CollectEvery: 30, Conf: "APP_VIP=10.0.0.1", LegacyUnits: p.legacyUnits,
		ServerFiles: []File{{Name: "check.sh", Target: TargetExternal, Content: "#!/bin/sh\n"}}}
	scripts := Scripts(pl)
	if len(scripts) < 4 {
		t.Fatalf("maar %d scripts voor >200 KB", len(scripts))
	}
	for i, s := range append(scripts, RemoveScript("clusterforge", []string{"externalscripts/check.sh", "../x/y"})) {
		if len(s) > protocol.MaxRunScript {
			t.Fatalf("script %d is %d bytes", i, len(s))
		}
		cmd := exec.Command("bash", "-n")
		cmd.Stdin = strings.NewReader(s)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("script %d: %v\n%s", i, err, out)
		}
	}
	if strings.Contains(RemoveScript("x", []string{"../x/y"}), "../x") {
		t.Fatal("onveilig pad in weghaalscript")
	}
	if pl.Hash() == (Payload{Key: p.Key}).Hash() {
		t.Fatal("hash verandert niet")
	}
}

// TestScriptsRoundTrip draait de stukjes-scripts en controleert dat de
// bestanden in de tijdelijke map precies terugkomen.
func TestScriptsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("regel met 'quotes' en $dollar\n", 5000)
	pl := Payload{Key: "rt", Agent: true, Files: []File{{Name: "a.sh", Target: TargetScripts, Content: content}}}
	scripts := Scripts(pl)
	for _, s := range scripts[:len(scripts)-1] {
		s = strings.ReplaceAll(s, stageDir("rt"), dir+"/stage")
		cmd := exec.Command("bash", "-c", s)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	out, err := exec.Command("bash", "-c", "base64 -d "+filepath.Join(dir, "stage", "0.b64")).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != content {
		t.Fatal("inhoud komt niet terug")
	}
	_ = os.RemoveAll(dir)
}

func TestPlan(t *testing.T) {
	cfCluster, zbxCluster, other := uuid.New(), uuid.New(), uuid.New()
	now := time.Now()
	w := world{
		clusters: map[uuid.UUID]Cluster{
			cfCluster:  {ID: cfCluster, Slug: "cf", Template: "clusterforge", IPs: map[string]string{"vip": "10.0.0.10", "db_vip": "10.0.0.11"}},
			zbxCluster: {ID: zbxCluster, Slug: "zbx", Template: "zabbix"},
			other:      {ID: other, Slug: "web", Template: "generic"},
		},
		nodes: []zabbixagent.Node{
			{NodeID: uuid.New(), Hostname: "cf-01", ClusterID: &cfCluster, Supported: true, AppliedAt: &now},
			{NodeID: uuid.New(), Hostname: "cf-02", ClusterID: &cfCluster, Supported: true}, // geen zabbix-agent
			{NodeID: uuid.New(), Hostname: "zbx-01", ClusterID: &zbxCluster, Supported: true, AgentService: "active"},
			{NodeID: uuid.New(), Hostname: "web-01", ClusterID: &other, Supported: true, AgentService: "active"},
		},
	}
	p, _ := builtinPack("clusterforge")
	_ = p.Normalize()
	p.Files = append(p.Files, File{Name: "ext.sh", Target: TargetExternal, Content: "x"})
	got := w.plan(Entry{Pack: p})
	names := map[string]target{}
	for _, tg := range got {
		names[tg.Node.Hostname] = tg
	}
	if len(names) != 2 || !names["cf-01"].Payload.Agent || names["zbx-01"].Payload.Agent || len(names["zbx-01"].Payload.ServerFiles) != 1 {
		t.Fatalf("plan: %v", names)
	}
	conf := names["cf-01"].Payload.Conf
	for _, want := range []string{"APP_VIP=10.0.0.10", "DB_VIP=10.0.0.11", "PARAM_DB_VIP=10.0.0.11", "CF_CLUSTER=cf"} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf mist %s:\n%s", want, conf)
		}
	}
	off := Entry{Pack: p}
	off.Enabled = false
	if len(w.plan(off)) != 0 {
		t.Fatal("uitgezet pakket heeft nodes")
	}
	all := Pack{Key: "alles", MatchAll: true}
	_ = all.Normalize()
	if len(w.plan(Entry{Pack: all, State: State{}})) != 0 {
		// Enabled staat op false in een nieuwe Pack.
		t.Fatal("uit")
	}
	all.Enabled = true
	if n := len(w.plan(Entry{Pack: all})); n != 3 {
		t.Fatalf("alle nodes met agent: %d", n)
	}
}

func TestSpecIPs(t *testing.T) {
	got := specIPs([]byte(`{"params":{"vip":"192.168.113.154","db_vip":"192.168.113.155","nodes":3,"timezone":"Europe/Brussels"}}`))
	if len(got) != 2 || got["vip"] != "192.168.113.154" {
		t.Fatalf("%v", got)
	}
}

// fakeZabbix is een minimale JSON-RPC-API.
type fakeZabbix struct {
	mu     sync.Mutex
	calls  []string
	params []map[string]any
	hosts  map[string]string
	macros []map[string]any
}

func (f *fakeZabbix) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var req struct {
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	_ = json.Unmarshal(b, &req)
	f.mu.Lock()
	f.calls = append(f.calls, req.Method)
	f.params = append(f.params, req.Params)
	f.mu.Unlock()
	var res any = true
	switch req.Method {
	case "host.get":
		name := req.Params["filter"].(map[string]any)["host"].([]any)[0].(string)
		if id, ok := f.hosts[name]; ok {
			res = []map[string]string{{"hostid": id}}
		} else {
			res = []any{}
		}
	case "hostgroup.get":
		res = []map[string]string{{"groupid": "7"}}
	case "template.get":
		var out []map[string]string
		for i, n := range req.Params["filter"].(map[string]any)["host"].([]any) {
			out = append(out, map[string]string{"templateid": string(rune('1' + i)), "host": n.(string)})
		}
		res = out
	case "host.create":
		res = map[string]any{"hostids": []string{"99"}}
	case "usermacro.get":
		res = f.macros
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "result": res, "id": 1})
}

func TestZabbixAPI(t *testing.T) {
	f := &fakeZabbix{hosts: map[string]string{"cf-cluster": "42"},
		macros: []map[string]any{{"hostmacroid": "5", "macro": "{$CF.URL}", "value": "oud"}}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	api := &zabbixagent.Client{URL: srv.URL, Token: "t"}
	ctx := context.Background()
	if err := importYAML(ctx, api, "zabbix_export: {}"); err != nil {
		t.Fatal(err)
	}
	if err := linkTemplates(ctx, api, "10", []string{"A"}, "ClusterForge"); err != nil {
		t.Fatal(err)
	}
	if err := unlinkTemplates(ctx, api, "10", []string{"A"}); err != nil {
		t.Fatal(err)
	}
	id, err := ensureClusterHost(ctx, api, "cf-cluster", "CF (cluster)", "ClusterForge", []string{"ClusterForge cluster"},
		map[string]string{"{$CF.URL}": "http://10.0.0.10:8080", "{$CF.APP.VIP}": "10.0.0.10"})
	if err != nil || id != "42" {
		t.Fatalf("%s %v", id, err)
	}
	id, err = ensureClusterHost(ctx, api, "nieuw-cluster", "Nieuw (cluster)", "ClusterForge", []string{"ClusterForge cluster"}, map[string]string{})
	if err != nil || id != "99" {
		t.Fatalf("%s %v", id, err)
	}
	for _, m := range []string{"configuration.import", "host.massadd", "host.massremove", "usermacro.update", "usermacro.create", "host.create"} {
		if !slices.Contains(f.calls, m) {
			t.Errorf("geen %s in %v", m, f.calls)
		}
	}
}

// heartbeatWindowed geeft items met DISCARD_UNCHANGED_HEARTBEAT waarop een
// trigger min(), max(), avg() of count() over een tijdvenster gebruikt.
func heartbeatWindowed(t *testing.T, y string) []string {
	t.Helper()
	var doc struct {
		Export struct {
			Templates []struct {
				Template string `yaml:"template"`
				Items    []struct {
					Key  string `yaml:"key"`
					Prep []struct {
						Type string `yaml:"type"`
					} `yaml:"preprocessing"`
				} `yaml:"items"`
			} `yaml:"templates"`
			Triggers []struct {
				Expression string `yaml:"expression"`
			} `yaml:"triggers"`
		} `yaml:"zabbix_export"`
	}
	if err := yaml.Unmarshal([]byte(y), &doc); err != nil {
		t.Fatal(err)
	}
	var bad []string
	for _, tp := range doc.Export.Templates {
		for _, it := range tp.Items {
			hb := false
			for _, pp := range it.Prep {
				hb = hb || pp.Type == "DISCARD_UNCHANGED_HEARTBEAT"
			}
			if !hb {
				continue
			}
			ref := "/" + tp.Template + "/" + it.Key + ","
			for _, fn := range []string{"min(", "max(", "avg(", "count("} {
				if strings.Contains(y, fn+ref) {
					bad = append(bad, it.Key)
					break
				}
			}
		}
	}
	return bad
}

func TestUUIDsV4(t *testing.T) {
	for _, p := range Builtin() {
		for _, m := range uuidLineRe.FindAllStringSubmatch(p.TemplateYAML, -1) {
			if !ValidUUIDv4(m[2]) {
				t.Errorf("%s: uuid %s is geen UUIDv4 (Zabbix weigert de import)", p.Key, m[2])
			}
		}
		if FixUUIDs(p.TemplateYAML) != p.TemplateYAML {
			t.Errorf("%s: FixUUIDs wijzigt een geldige template", p.Key)
		}
	}
	src := "  - uuid: B96A486CA92B58DF8AB361D596272C36\n    name: x\n  - uuid: '0123456789ab0def0123456789abcdef'\n"
	got := FixUUIDs(src)
	want := "  - uuid: b96a486ca92b48df8ab361d596272c36\n    name: x\n  - uuid: '0123456789ab4def8123456789abcdef'\n"
	if got != want {
		t.Fatalf("FixUUIDs:\n%s\nwant\n%s", got, want)
	}
	if FixUUIDs(got) != got {
		t.Fatal("FixUUIDs is niet vast")
	}
}

// A node from which the Zabbix agent is removed gets no template, even
// while its heartbeat still says the agent runs.
func TestPlanSkipsRemovedAgent(t *testing.T) {
	now := time.Now()
	n := zabbixagent.Node{NodeID: uuid.New(), Supported: true, AppliedAt: &now, AgentService: "active"}
	w := world{nodes: []zabbixagent.Node{n}, clusters: map[uuid.UUID]Cluster{}}
	e := Entry{Pack: Pack{Key: "x", Enabled: true, MatchAll: true}}
	if len(w.plan(e)) != 1 {
		t.Fatal("node with agent not planned")
	}
	w.nodes[0].RemoveRequested = true
	if got := w.plan(e); len(got) != 0 {
		t.Fatalf("removed agent planned: %+v", got)
	}
}
