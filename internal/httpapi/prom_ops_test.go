package httpapi

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Backlog 131: open incidenten per ernst, zonder failovertests.
func TestPromIncidents(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO incidents (title, severity, status, started_at, detected_at, caused_by_test) VALUES
		('a', 'critical', 'open', now(), now(), false), ('b', 'high', 'open', now(), now(), false), ('c', 'high', 'open', now(), now(), false),
		('d', 'critical', 'open', now(), now(), true)`); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promIncidents(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		"# TYPE clusterforge_incidents_open gauge",
		`clusterforge_incidents_open{severity="critical"} 1`,
		`clusterforge_incidents_open{severity="high"} 2`,
		`clusterforge_incidents_open{severity="low"} 0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}

// Backlog 132: taken per stand, en wat de voorbije 24 uur afliep.
func TestPromJobs(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	// Zonder runner blijft de taak in de wachtrij staan.
	e.stopRunner()
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, finished_at) VALUES
		('x', 'a', 'failed', now()), ('x', 'oud', 'failed', now() - interval '2 days'), ('x', 'b', 'succeeded', now()),
		('x', 'c', 'succeeded', now() - interval '1 hour'), ('x', 'd', 'queued', NULL), ('x', 'e', 'running', NULL)`); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promJobs(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_jobs{status="queued"} 1`,
		`clusterforge_jobs{status="running"} 1`,
		`clusterforge_jobs_finished_24h{status="failed"} 1`,
		`clusterforge_jobs_finished_24h{status="succeeded"} 2`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}

// Backlog 133: seconden tot een sleutel verloopt.
func TestPromTokenExpiry(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO api_tokens (name, token_hash, prefix, expires_at) VALUES
		('homepage', '\x01', 'a', now() + interval '2 days'), ('altijd', '\x02', 'b', NULL), ('weg', '\x03', 'c', now() - interval '1 day')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO security_import_tokens (name, token_hash, expires_at) VALUES ('pentest', '\x04', now() + interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promTokenExpiry(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		"# TYPE clusterforge_api_token_expiry_seconds gauge",
		`clusterforge_api_token_expiry_seconds{kind="api",token="homepage"} 17279`,
		`clusterforge_api_token_expiry_seconds{kind="api",token="weg"} -8640`,
		`clusterforge_api_token_expiry_seconds{kind="import",token="pentest"} 359`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "altijd") {
		t.Errorf("zonder vervaldatum:\n%s", out)
	}
}

// Backlog 139: bezetting en dagen tot vol per schijf.
func TestPromCapacity(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	// Groeit 1 GiB per dag, 10 van 100 GiB vrij: vol over 10 dagen. De
	// tweede groeit niet.
	if _, err := e.pool.Exec(ctx, `INSERT INTO capacity_history (kind, key, day, label, location, used_bytes, size_bytes)
		SELECT 'node', 'db-01:/', current_date - d, '/', 'db-01', (90 - d)::bigint << 30, 100::bigint << 30 FROM generate_series(0, 9) d
		UNION ALL SELECT 'node', 'db-01:/var', current_date - d, '/var', 'db-01', 5::bigint << 30, 100::bigint << 30 FROM generate_series(0, 9) d`); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promCapacity(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_capacity_used_ratio{kind="node",location="db-01",name="/"} 0.9`,
		`clusterforge_capacity_used_ratio{kind="node",location="db-01",name="/var"} 0.05`,
		`clusterforge_capacity_days_left{kind="node",location="db-01",name="/"} 10`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `days_left{kind="node",location="db-01",name="/var"}`) {
		t.Errorf("zonder groei:\n%s", out)
	}
}

// Backlog 140: slijtage per SSD.
func TestPromDiskWear(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('i9') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO disk_wear (node_id, disk_key, devpath, model, health, used_pct, read_at) VALUES
		($1, 'a', '/dev/nvme0n1', 'Samsung 980', 'PASSED', 72, now()), ($1, 'c', '/dev/sdc', 'WD Red', 'FAILED', NULL, now())`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO disk_wear_history (node_id, disk_key, day, used_pct) VALUES ($1, 'a', current_date - 30, 69), ($1, 'a', current_date, 72)`, id); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promDiskWear(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_disk_smart_ok{device="/dev/nvme0n1",model="Samsung 980",node="i9"} 1`,
		`clusterforge_disk_smart_ok{device="/dev/sdc",model="WD Red",node="i9"} 0`,
		`clusterforge_disk_wear_used_ratio{device="/dev/nvme0n1",model="Samsung 980",node="i9"} 0.72`,
		`clusterforge_disk_wear_days_left{device="/dev/nvme0n1",model="Samsung 980",node="i9"} `,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `wear_used_ratio{device="/dev/sdc"`) {
		t.Errorf("zonder SMART-waarde:\n%s", out)
	}
}

// Backlog 142: nieuwste back-up per VM.
func TestPromBackups(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	conn := uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO proxmox_connections (id, name, api_url, token_id, token_secret_enc, key_id) VALUES ($1, 'I9', 'https://i9:8006', 't', 'x', 'k')`, conn)
	exec(`UPDATE proxmox_connections SET backup_checked_at = now() WHERE id = $1`, conn)
	var cl uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, status) VALUES ('media', 'Media', 'generic', 'prod', 'healthy') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(time.Now().Add(-2*time.Hour).Unix(), 0)
	for i, h := range []string{"media1", "media2"} {
		exec(`INSERT INTO nodes (hostname, role, proxmox_id, pve_vmid, cluster_id) VALUES ($1, 'node', $2, $3, $4)`, h, conn, 101+i, cl)
		exec(`INSERT INTO proxmox_resources (connection_id, pve_id, type, pve_node, vmid, name, status, data, synced_at) VALUES ($1, $2, 'lxc', 'i9', $3, $4, 'running', '{}', now())`,
			conn, "lxc/"+h, 101+i, "ct-"+h)
	}
	exec(`INSERT INTO proxmox_backups (connection_id, volid, storage, pve_node, vmid, ctime, synced_at) VALUES ($1, 'pbs:backup/ct/101', 'pbs', 'i9', 101, $2, now())`, conn, at)
	m := &promWriter{}
	e.api.promBackups(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		`clusterforge_backup_guests{freshness="ok"} 1`,
		`clusterforge_backup_guests{freshness="missing"} 1`,
		fmt.Sprintf(`clusterforge_backup_last_timestamp_seconds{cluster="Media",connection="I9",name="ct-media1",node="media1",vmid="101"} %g`, float64(at.Unix())),
		`clusterforge_backup_max_age_seconds{cluster="Media",connection="I9",name="ct-media2",node="media2",vmid="102"} 691200`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `last_timestamp_seconds{cluster="Media",connection="I9",name="ct-media2"`) {
		t.Errorf("zonder back-up:\n%s", out)
	}
}

// Backlog 143: snapshots van vóór een update.
func TestPromUpdateSnapshots(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var host, web uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('i9') RETURNING id`).Scan(&host); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO nodes (hostname) VALUES ('web01') RETURNING id`).Scan(&web); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(time.Now().Add(-72*time.Hour).Unix(), 0)
	if _, err := e.pool.Exec(ctx, `INSERT INTO update_snapshots (node_id, host_node_id, guest_type, vmid, name, taken_at, deleted_at) VALUES
		($1, $2, 'lxc', 101, 'cf-update-1', $3, NULL), ($1, $2, 'lxc', 101, 'cf-update-2', now(), NULL), ($1, $2, 'lxc', 101, 'cf-update-0', $3 - interval '1 day', now())`,
		web, host, old); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	// Backlog 281: een mislukte snapshot vóór Toepassen; een oude telt niet,
	// een cluster met de snapshot uit staat er niet in.
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('snap', 'Snap', 'generic', 'lab'), ('uit', 'Uit', 'generic', 'lab')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE clusters SET apply_snapshot = false WHERE slug = 'uit'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO events (ts, actor_type, subject_type, subject_id, cluster_id, action, payload)
		SELECT x.ts, 'system', 'node', 'n', c.id, 'cluster.apply_snapshot_failed', '{}' FROM clusters c,
		(VALUES (now()), (now() - interval '2 days')) x(ts) WHERE c.slug IN ('snap', 'uit')`); err != nil {
		t.Fatal(err)
	}
	e.api.promUpdateSnapshots(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		"clusterforge_update_snapshots_total 2",
		`clusterforge_update_snapshots{cluster="",host="i9",node="web01"} 2`,
		fmt.Sprintf(`clusterforge_update_snapshot_oldest_timestamp_seconds{cluster="",host="i9",node="web01"} %g`, float64(old.Unix())),
		`clusterforge_apply_snapshot_failed_24h{cluster="Snap",environment="lab"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, `cluster="Uit"`) {
		t.Errorf("cluster met de snapshot uit:\n%s", out)
	}
}

// Backlog 154: update-snapshots in het weekrapport.
func TestWeekReportUpdateSnapshots(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO nodes (hostname) VALUES ('i9'), ('web01')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO update_snapshots (node_id, host_node_id, guest_type, vmid, name, taken_at)
		SELECT w.id, h.id, 'lxc', 101, x.name, x.at FROM nodes w, nodes h,
			(VALUES ('cf-update-1', now() - interval '20 days'), ('cf-update-2', now())) AS x(name, at)
		WHERE w.hostname = 'web01' AND h.hostname = 'i9'`); err != nil {
		t.Fatal(err)
	}
	var out weekReportOut
	now := time.Now()
	if err := e.api.weekReportUpdates(ctx, now.Add(-7*24*time.Hour), now, &out); err != nil {
		t.Fatal(err)
	}
	if out.Updates.Snapshots != 2 || out.Updates.SnapshotsOld != 1 {
		t.Fatalf("%+v", out.Updates)
	}
}

// Backlog 308: Toepassen per cluster en uitkomst, 7 dagen.
func TestPromRollouts(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('ro', 'Ro', 'generic', 'prod') RETURNING id::text`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('stil', 'Stil', 'generic', 'lab')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, cluster_id, error, created_at) VALUES
		('cluster.apply', 'T', 'succeeded', $1, '', now()), ('cluster.apply', 'T', 'failed', $1, 'x', now()),
		('cluster.apply', 'T', 'failed', $1, 'x', now() - interval '9 days'), ('command.run', 'C', 'failed', $1, 'x', now())`, cid); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promRollouts(ctx, m)
	out := m.b.String()
	for _, want := range []string{
		"# TYPE clusterforge_rollouts_7d gauge",
		`clusterforge_rollouts_7d{cluster="Ro",environment="prod",status="succeeded"} 1`,
		`clusterforge_rollouts_7d{cluster="Ro",environment="prod",status="failed"} 1`,
		`clusterforge_rollouts_7d{cluster="Stil",environment="lab",status="failed"} 0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("mist %q in:\n%s", want, out)
		}
	}
}

// Backlog 352: de duur van de laatste geslaagde Toepassen per cluster.
func TestPromRolloutDuration(t *testing.T) {
	e, _ := adminClient(t)
	ctx := context.Background()
	var cid string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('ro', 'Ro', 'generic', 'prod') RETURNING id::text`).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('stil', 'Stil', 'generic', 'lab')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO jobs (kind, title, status, cluster_id, error, started_at, finished_at) VALUES
		('cluster.apply', 'T', 'succeeded', $1, '', now() - interval '2 days', now() - interval '2 days' + interval '600 seconds'),
		('cluster.apply', 'T', 'succeeded', $1, '', now() - interval '1 hour', now() - interval '1 hour' + interval '90 seconds'),
		('cluster.apply', 'T', 'failed', $1, 'x', now() - interval '5 minutes', now())`, cid); err != nil {
		t.Fatal(err)
	}
	m := &promWriter{}
	e.api.promRolloutDuration(ctx, m)
	out := m.b.String()
	if !strings.Contains(out, `clusterforge_rollout_last_duration_seconds{cluster="Ro",environment="prod"} 90`) || strings.Contains(out, `"Stil"`) {
		t.Fatalf("%s", out)
	}
}
