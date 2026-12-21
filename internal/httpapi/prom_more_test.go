package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/crowdsec"
	"github.com/Jonasz1996/clusterforge/internal/opnsense"
	"github.com/Jonasz1996/clusterforge/internal/publish"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Backlog 163: het doorsturen naar syslog in Prometheus.
func TestPromSyslog(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	m := &promWriter{}
	e.api.promSyslog(ctx, m)
	if out := m.b.String(); !strings.Contains(out, "clusterforge_syslog_forward_enabled 0") || strings.Contains(out, "forward_ok") {
		t.Fatalf("uit: %s", out)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE syslog_forward SET enabled = true, address = 'siem:6514', sent_total = 42,
		failing_since = now() - interval '20 minutes', last_error = 'verbinding geweigerd'`); err != nil {
		t.Fatal(err)
	}
	m = &promWriter{}
	e.api.promSyslog(ctx, m)
	out := m.b.String()
	for _, want := range []string{"clusterforge_syslog_forward_enabled 1", "clusterforge_syslog_forward_ok 0",
		"clusterforge_syslog_forward_sent_total 42", "clusterforge_syslog_forward_failing_since_timestamp_seconds ", "clusterforge_syslog_forward_behind "} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}

// Backlog 164: lopende loginblokkades in Prometheus.
func TestPromLoginBlocks(t *testing.T) {
	e := newTestEnv(t)
	e.api.loginLimiter = newIPLimiter(time.Millisecond, 1000)
	e.api.ssoLimiter = newIPLimiter(time.Millisecond, 1000)
	e.createUser("jonas", "een-lang-wachtwoord", store.UserRoleAdmin)
	ctx := context.Background()
	m := &promWriter{}
	e.api.promLoginBlocks(ctx, m)
	if out := m.b.String(); strings.Contains(out, "clusterforge_clusterforge_") || !strings.Contains(out, "\nclusterforge_login_blocks{by=\"user\"} 0") || !strings.Contains(out, "clusterforge_login_blocked_24h 0") {
		t.Fatalf("leeg: %s", out)
	}
	c := e.client()
	for range auth.GuardUserMax {
		c.login("jonas", "fout-wachtwoord", "")
	}
	m = &promWriter{}
	e.api.promLoginBlocks(ctx, m)
	out := m.b.String()
	for _, want := range []string{`clusterforge_login_blocks{by="user"} 1`, `clusterforge_login_blocks{by="ip"} 0`, "clusterforge_login_blocked_24h 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}

// Backlog 165: de laatste back-upcontrole per cluster in Prometheus.
func TestPromBackupVerify(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('media', 'Media', 'generic', 'prod') RETURNING id`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO test_runs (kind, cluster_id, definition, result, created_at, finished_at) VALUES
		('backup.verify', $1, '{}', 'pass', now() - interval '8 days', now() - interval '8 days'),
		('backup.verify', $1, '{}', 'fail', now() - interval '1 day', now() - interval '1 day'),
		('backup.verify', $1, '{}', NULL, now(), NULL)`, cid); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promBackupVerify(ctx, m)
	out := m.b.String()
	if !strings.Contains(out, `clusterforge_backup_verify_ok{cluster="Media",result="fail"} 0`) || strings.Count(out, "clusterforge_backup_verify_last_timestamp_seconds{") != 1 {
		t.Fatalf("%s", out)
	}
}

// Backlog 181: Zabbix in Prometheus.
func TestPromZabbixFrom(t *testing.T) {
	m := &promWriter{}
	promZabbixFrom(m, nil, zabbixmon.State{}, false)
	if m.b.Len() != 0 {
		t.Fatalf("niet ingesteld: %s", m.b.String())
	}
	at := time.Unix(1764547200, 0)
	snap := &zabbixmon.Snapshot{At: at, Counts: zabbixmon.Counts{High: 2, Disaster: 1, Unacked: 3, HostsOK: 7, HostsDown: 1}}
	promZabbixFrom(m, snap, zabbixmon.State{Level: zabbixmon.LevelCritical}, true)
	out := m.b.String()
	for _, want := range []string{`clusterforge_zabbix_level{level="kritiek"} 1`, `clusterforge_zabbix_level{level="normaal"} 0`,
		`clusterforge_zabbix_problems{severity="high"} 2`, `clusterforge_zabbix_problems{severity="disaster"} 1`,
		"clusterforge_zabbix_problems_unacked 3", `clusterforge_zabbix_hosts{state="down"} 1`, "clusterforge_zabbix_updated_timestamp_seconds 1.7645472e+09"} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	checkPromText(t, out)
}

// Backlog 182: drift per node in Prometheus.
func TestPromDrift(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO clusters (slug, name, type, environment) VALUES ('web', 'Web', 'generic', 'lab')`,
		`INSERT INTO nodes (hostname, cluster_id) SELECT h, (SELECT id FROM clusters WHERE slug = 'web') FROM (VALUES ('web1'), ('web2'), ('web3'), ('web4')) AS v(h)`,
		`INSERT INTO drift_checks (node_id, status, source, findings, checked_at, drift_since)
			SELECT id, 'drift', 'template', '[{"key":"a"},{"key":"b"}]', now(), now() - interval '2 days' FROM nodes WHERE hostname = 'web1'`,
		`INSERT INTO drift_checks (node_id, status, source, checked_at) SELECT id, 'in_sync', 'template', now() FROM nodes WHERE hostname = 'web2'`,
		`INSERT INTO drift_checks (node_id, status, source, checked_at, error) SELECT id, 'error', 'template', now(), 'agent offline' FROM nodes WHERE hostname = 'web3'`,
		`INSERT INTO drift_checks (node_id, status, source, checked_at) SELECT id, 'none', 'template', now() FROM nodes WHERE hostname = 'web4'`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	m := &promWriter{}
	e.api.promDrift(ctx, m)
	out := m.b.String()
	for _, want := range []string{`clusterforge_drift_findings{cluster="Web",node="web1"} 2`, `clusterforge_drift_findings{cluster="Web",node="web2"} 0`,
		`clusterforge_drift_check_failed{cluster="Web",node="web3"} 1`, `clusterforge_drift_since_timestamp_seconds{cluster="Web",node="web1"} `} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "web4") || strings.Contains(out, `drift_findings{cluster="Web",node="web3"}`) {
		t.Errorf("web4 of web3 te veel:\n%s", out)
	}
	checkPromText(t, out)
}

// Backlog 183: de laatste failovertest per cluster in Prometheus.
func TestPromFailoverTests(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('db', 'DB', 'generic', 'prod') RETURNING id`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO test_runs (kind, cluster_id, definition, result, restored, created_at, finished_at) VALUES
		('failover.test', $1, '{}', 'fail', false, now() - interval '3 days', now() - interval '3 days'),
		('failover.test', $1, '{}', 'pass', true, now() - interval '1 day', now() - interval '1 day'),
		('backup.verify', $1, '{}', 'fail', NULL, now(), now())`, cid); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promFailoverTests(ctx, m)
	out := m.b.String()
	for _, want := range []string{`clusterforge_failover_test_ok{cluster="DB",result="pass"} 1`, `clusterforge_failover_test_unrestored{cluster="DB"} 1`,
		`clusterforge_failover_test_last_timestamp_seconds{cluster="DB"} `} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	checkPromText(t, out)
}

// Backlog 189: publicatie in Prometheus.
func TestPromPublishFrom(t *testing.T) {
	at := time.Unix(1764547200, 0)
	ov := &publish.Overview{
		NPM:       publish.ReadState{Linked: true, ReadAt: &at},
		Authentik: publish.ReadState{Linked: true, Error: "502"},
		Hosts: []publish.HostView{
			{Domains: []string{"a.example.be"}},
			{Domains: []string{"b.example.be"}, Problems: []publish.Problem{{Level: "warn"}, {Level: "crit"}}},
			{Domains: []string{"c.example.be"}, Problems: []publish.Problem{{Level: "warn"}}},
		},
	}
	m := &promWriter{}
	promPublishFrom(m, ov)
	out := m.b.String()
	for _, want := range []string{`clusterforge_publish_read_ok{system="npm"} 1`, `clusterforge_publish_read_ok{system="authentik"} 0`,
		`clusterforge_publish_read_timestamp_seconds{system="npm"} `, `clusterforge_publish_hosts{state="crit"} 1`, `clusterforge_publish_hosts{state="ok"} 1`,
		`clusterforge_publish_host_problem{domain="b.example.be",level="crit"} 1`, `clusterforge_publish_host_problem{domain="c.example.be",level="warn"} 1`} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `read_timestamp_seconds{system="authentik"}`) {
		t.Errorf("authentik zonder ReadAt:\n%s", out)
	}
	checkPromText(t, out)
}

// Backlog 190: CrowdSec in Prometheus.
func TestPromCrowdSecFrom(t *testing.T) {
	m := &promWriter{}
	promCrowdSecFrom(m, crowdsec.Overview{})
	if m.b.Len() != 0 {
		t.Fatalf("zonder beheerde nodes: %s", m.b.String())
	}
	o := crowdsec.Overview{
		Stats:    crowdsec.Stats{Managed: 2, Running: 1, Bouncers: 2, BouncersDown: 1, ActiveBans: 40, Alerts24h: 7},
		Nodes:    []crowdsec.Node{{Hostname: "npm1", Enabled: true, Managed: true}, {Hostname: "npm2", Enabled: true, Managed: true}, {Hostname: "uit"}},
		Warnings: []crowdsec.Warning{{Hostname: "npm2", Text: "offline"}},
	}
	promCrowdSecFrom(m, o)
	out := m.b.String()
	for _, want := range []string{`clusterforge_crowdsec_nodes{state="running"} 1`, `clusterforge_crowdsec_bouncers{state="down"} 1`,
		"clusterforge_crowdsec_active_bans 40", "clusterforge_crowdsec_alerts_24h 7",
		`clusterforge_crowdsec_node_warnings{node="npm1"} 0`, `clusterforge_crowdsec_node_warnings{node="npm2"} 1`} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"uit"`) {
		t.Errorf("node uit te veel:\n%s", out)
	}
	checkPromText(t, out)
}

// Backlog 191: Kubernetes in Prometheus.
func TestPromKubeFrom(t *testing.T) {
	m := &promWriter{}
	promKubeFrom(m, []store.ListKubeClustersRow{{Name: "nooit"}})
	if m.b.Len() != 0 {
		t.Fatalf("zonder samenvatting: %s", m.b.String())
	}
	at := time.Unix(1700000000, 0)
	promKubeFrom(m, []store.ListKubeClustersRow{
		{Name: "k3s", Environment: "production", Synced: true, ApiOk: true, NodesTotal: 3, NodesReady: 2,
			PodsRunning: 20, PodsPending: 1, PodsProblem: 2, WorkloadsTotal: 10, WorkloadsReady: 9, SyncedAt: &at},
		{Name: "nooit"},
	})
	out := m.b.String()
	for _, want := range []string{`clusterforge_kube_api_ok{cluster="k3s",env="production"} 1`,
		`clusterforge_kube_nodes_not_ready{cluster="k3s",env="production"} 1`,
		`clusterforge_kube_pods{cluster="k3s",env="production",state="problem"} 2`,
		`clusterforge_kube_workloads_not_ready{cluster="k3s",env="production"} 1`,
		`clusterforge_kube_synced_timestamp_seconds{cluster="k3s",env="production"} 1.7e+09`} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "nooit") {
		t.Errorf("niet gesynchroniseerd cluster te veel:\n%s", out)
	}
	checkPromText(t, out)
}

// Backlog 192: OPNsense CARP in Prometheus.
func TestPromOPNsenseFrom(t *testing.T) {
	m := &promWriter{}
	promOPNsenseFrom(m, nil)
	if m.b.Len() != 0 {
		t.Fatalf("zonder firewalls: %s", m.b.String())
	}
	master := uuid.New()
	fw := func(name, role string, demotion int, maint bool) opnsense.Firewall {
		return opnsense.Firewall{Hostname: name, Role: role, Online: true,
			Facts: &protocol.OPNsenseFacts{CARP: protocol.OPNsenseCARP{Demotion: demotion, Maintenance: maint}}}
	}
	promOPNsenseFrom(m, []opnsense.Cluster{
		{Name: "fw", HA: true, Master: &master, Nodes: []opnsense.Firewall{fw("fw1", "master", 0, false), fw("fw2", "backup", 240, true)},
			Problems: []opnsense.Problem{{Level: "warn", Text: "x"}}},
		{Name: "los", Nodes: []opnsense.Firewall{fw("los1", "", 0, false)}},
	})
	out := m.b.String()
	for _, want := range []string{`clusterforge_opnsense_problems{firewall="fw",level="warn"} 1`,
		`clusterforge_opnsense_carp_master_ok{firewall="fw"} 1`,
		`clusterforge_opnsense_node_master{firewall="fw",node="fw1"} 1`,
		`clusterforge_opnsense_carp_demotion{firewall="fw",node="fw2"} 240`,
		`clusterforge_opnsense_carp_maintenance{firewall="fw",node="fw2"} 1`,
		`clusterforge_opnsense_node_online{firewall="los",node="los1"} 1`} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `carp_master_ok{firewall="los"}`) || strings.Contains(out, `node_master{firewall="los"`) {
		t.Errorf("losse firewall zonder CARP te veel:\n%s", out)
	}
	checkPromText(t, out)
}

// Jonas 1/12, punt 1: verkeer door de firewalls in Prometheus.
func TestPromFlowsFrom(t *testing.T) {
	m := &promWriter{}
	promFlowsFrom(m, nil)
	if m.b.Len() != 0 {
		t.Fatalf("zonder verkeer: %s", m.b.String())
	}
	promFlowsFrom(m, map[[2]string]int64{{"fw", "block"}: 12, {"fw", "pass"}: 3400})
	out := m.b.String()
	for _, want := range []string{`clusterforge_opnsense_flows_recent{action="block",firewall="fw"} 12`, `clusterforge_opnsense_flows_recent{action="pass",firewall="fw"} 3400`} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	checkPromText(t, out)
}
