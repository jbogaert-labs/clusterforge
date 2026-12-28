package secupdates

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/updates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fix fills the database of a test.
type fix struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (f fix) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f fix) cluster(slug, tpl string) uuid.UUID {
	id := uuid.New()
	f.exec(`INSERT INTO clusters (id, slug, name, type, environment, template_name) VALUES ($1, $2, $2, 'keepalived', 'lab', nullif($3, ''))`, id, slug, tpl)
	return id
}

func (f fix) node(host string, cl *uuid.UUID, proto int, facts protocol.Facts) uuid.UUID {
	id := uuid.New()
	f.exec(`INSERT INTO nodes (id, hostname, cluster_id) VALUES ($1, $2, $3)`, id, host, cl)
	f.exec(`INSERT INTO agents (id, node_id, nkey_public, protocol_version) VALUES (gen_random_uuid(), $1, $2, $3)`, id, "U"+host, proto)
	f.exec(`INSERT INTO node_status (node_id, heartbeat_at) VALUES ($1, now())`, id)
	facts.Hostname = host
	b, _ := json.Marshal(facts)
	f.exec(`INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, id, b)
	return id
}

func (f fix) finding(n uuid.UUID, pkg string, bins []string, fixable, kev int) {
	d, _ := json.Marshal(map[string]any{"package": pkg, "binaries": bins, "fixable": fixable, "kev": kev})
	f.exec(`INSERT INTO security_findings (kind, subject, key, node_id, severity, title, detail) VALUES ('cve', $1, $2, $3, 'hoog', $2, $4)`, n.String(), pkg, n, d)
}

func TestSecurityUpdates(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	f := fix{t: t, pool: pool}
	cluster, node, finding := f.cluster, f.node, f.finding
	debian := protocol.Facts{OS: protocol.OSInfo{ID: "debian", Codename: "trixie"}}

	web := cluster("web", "")
	web1 := node("web1", &web, protocol.AptOnlySince, debian)
	web2 := node("web2", &web, protocol.AptOnlySince, debian)
	finding(web1, "openssl", []string{"libssl3", "openssl"}, 2, 1)
	finding(web2, "curl", []string{"curl", "libcurl4"}, 1, 0)
	finding(web2, "glibc", []string{"libc6"}, 0, 0) // geen fix: telt niet

	old := cluster("oud", "")
	old1 := node("oud1", &old, protocol.AptOnlySince-1, debian)
	finding(old1, "curl", []string{"curl"}, 1, 0)

	pveFacts := debian
	pveFacts.Proxmox = &protocol.PVEFacts{Node: "pve01"}
	pve := node("pve01", nil, protocol.AptOnlySince, pveFacts)
	finding(pve, "openssl", []string{"openssl"}, 2, 1)

	media := cluster("media", MediaTemplate)
	mediaFacts := debian
	mediaFacts.Docker = &protocol.Docker{Projects: []protocol.ComposeProject{{Name: "cf-platform"}}}
	node("media1", &media, protocol.AptOnlySince, mediaFacts)

	runner := jobs.NewRunner(pool, ev, log)
	upd := updates.NewService(pool, ev, runner, nil)
	s := NewService(pool, upd, ev)

	ov, err := s.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Group{}
	for _, g := range ov.Groups {
		byName[g.Name] = g
	}
	if len(ov.Groups) != 3 || ov.Groups[0].Name != "web" {
		t.Fatalf("groepen (KEV eerst): %+v", ov.Groups)
	}
	w := byName["web"]
	if !slices.Equal(w.Packages, []string{"curl", "libcurl4", "libssl3", "openssl"}) || !slices.Equal(w.KEVPackages, []string{"libssl3", "openssl"}) ||
		w.CVEs != 3 || w.State != "nu" || w.Docker {
		t.Fatalf("web: %+v", w)
	}
	if o := byName["oud"]; o.State != "wacht" {
		t.Fatalf("oude agent: %+v", o)
	}
	if m := byName["media"]; !m.Docker || len(m.Packages) != 0 || (m.State != "klaar" && m.State != "nu") {
		t.Fatalf("media: %+v", m)
	}
	if len(ov.Proposals) != 1 || ov.Proposals[0].Name != "pve01" || ov.Proposals[0].State != "voorstel" {
		t.Fatalf("Proxmox-host: %+v", ov.Proposals)
	}

	// KEV: meteen een ronde met alleen de pakketten, als clustertaak.
	s.Now = func() time.Time { return time.Now() }
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT params FROM jobs WHERE kind = $1 AND cluster_id = $2`, updates.Kind, web).Scan(&raw); err != nil {
		t.Fatalf("geen taak voor web: %v", err)
	}
	var p struct {
		Apt    *updates.Apt    `json:"apt"`
		Docker *updates.Docker `json:"docker"`
		Auto   bool            `json:"auto"`
		Nodes  []struct {
			Hostname string `json:"hostname"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Apt == nil || !slices.Equal(p.Apt.Only, w.Packages) || p.Apt.Full || p.Docker != nil || !p.Auto || len(p.Nodes) != 2 {
		t.Fatalf("taak: %s", raw)
	}
	var oudJobs int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE cluster_id = $1`, old).Scan(&oudJobs)
	if oudJobs != 0 {
		t.Fatal("cluster met een oude agent kreeg een taak")
	}
	// Een tweede tik begint niet opnieuw.
	ov, _ = s.Plan(ctx)
	for _, g := range ov.Groups {
		if g.Name == "web" && (g.State == "nu" || g.Last == nil || g.Last.JobID == nil) {
			t.Fatalf("web na de ronde: %+v", g)
		}
	}

	// De instellingen: KEV niet meer meteen.
	if _, err := s.SetSettings(ctx, events.System(), nil, Settings{KEVNow: false, DockerMedia: false}); err != nil {
		t.Fatal(err)
	}
	ov, _ = s.Plan(ctx)
	for _, g := range ov.Groups {
		if g.Name == "media" {
			t.Fatalf("media zonder Docker en zonder pakketten hoort er niet bij: %+v", g)
		}
	}
	// Nu bijwerken van een groep die wacht, kan niet.
	if _, err := s.RunNow(ctx, events.System(), "cluster:"+old.String()); err == nil {
		t.Fatal("oude agent: RunNow lukte")
	}
}
