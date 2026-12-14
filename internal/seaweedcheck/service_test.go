package seaweedcheck

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fakeRun geeft per soort script vaste uitvoer en onthoudt de scripts.
type fakeRun struct {
	mu      sync.Mutex
	fsck    []string
	mount   []string
	scripts []string
	nodes   []uuid.UUID
}

func (f *fakeRun) DoWith(_ context.Context, log noderun.Log, _ noderun.StepState, node uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scripts = append(f.scripts, spec.Script)
	f.nodes = append(f.nodes, node)
	out := f.mount
	if strings.Contains(spec.Script, "volume.fsck") {
		out = f.fsck
	}
	log.Logf("%s\n", strings.Join(out, "\n"))
	return protocol.RunStatus{State: protocol.RunOK}, nil
}

func TestServiceFsckAndMount(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('media', 'jbogaertmedia', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	node := func(host, ip string, leader bool, version string) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, lifecycle, cluster_id, primary_ip) VALUES ($1, 'active', $2, $3) RETURNING id`, host, cluster, ip).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, protocol_version, last_seen_at) VALUES (gen_random_uuid(), $1, $2, 64, now())`, id, "N"+host); err != nil {
			t.Fatal(err)
		}
		f := map[string]any{"seaweed": protocol.SeaweedFacts{
			Version: "30GB " + version,
			Processes: []protocol.SeaweedProcess{
				{Role: "master", IP: ip, Ports: map[string]int{"master": 9333}, Container: "abc"},
				{Role: "volume"}, {Role: "filer"},
				{Role: "mount", Unit: "cf-platform-mount.service"},
			},
			Master: &protocol.SeaweedMaster{IsLeader: leader, Leader: "192.168.25.11:9333"},
		}}
		b, _ := json.Marshal(f)
		if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', $2, now())`, id, b); err != nil {
			t.Fatal(err)
		}
		return id
	}
	node("media2", "192.168.25.12", false, "4.57")
	leader := node("media1", "192.168.25.11", true, "4.56")
	node("media3", "192.168.25.13", false, "4.57")

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	run := &fakeRun{fsck: fsckOut, mount: []string{"CFSW lines 0", "CFSW fids 0", "CFSW show NRestarts=1", "CFSW show Result=success"}}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, run)
	s.Loc = time.UTC

	// Nooit gecontroleerd: meteen aan de beurt, op de leider.
	if err := s.fsckDue(ctx); err != nil {
		t.Fatal(err)
	}
	if len(run.nodes) != 1 || run.nodes[0] != leader || !strings.Contains(run.scripts[0], "M='192.168.25.11:9333'") {
		t.Fatalf("fsck op %v: %s", run.nodes, run.scripts)
	}
	v, err := s.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Clusters) != 1 {
		t.Fatalf("%+v", v)
	}
	c := v.Clusters[0]
	if c.Last == nil || c.Last.State != "missing" || c.Last.Lost != 2 || c.Last.Partial != 1 || len(c.Last.Files) != 3 || c.FsckNode != "media1" {
		t.Fatalf("laatste run %+v", c.Last)
	}
	if len(c.Versions) != 2 || !hasNotice(c.Notices, "niet overal dezelfde versie") || !hasNotice(c.Notices, "2 bestanden") {
		t.Errorf("aandacht %+v", c.Notices)
	}
	if got := countEvents(t, s, EventFsckLost); got != 1 {
		t.Errorf("%d keer %s", got, EventFsckLost)
	}
	// Deze week al gedaan: niet nog eens.
	if err := s.fsckDue(ctx); err != nil || len(run.nodes) != 1 {
		t.Fatalf("tweede keer: %v %d", err, len(run.nodes))
	}
	// Met de hand, nu alles in orde: Opgelost voor beide problemen.
	run.fsck = []string{"find missing file chunks in dataNodeId 192.168.25.11:8081 volume 7 ...", "CFFSCK rc=0"}
	id, err := s.Check(ctx, events.System(), cluster)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, s, id)
	for _, a := range []string{EventFsckLostResolved, EventFsckPartialResolved, EventFsckClean, EventFsckRequested} {
		if got := countEvents(t, s, a); got != 1 {
			t.Errorf("%d keer %s", got, a)
		}
	}
	r, err := s.GetRun(ctx, id)
	if err != nil || r.State != "clean" || r.Trigger != "manual" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := s.GetRun(ctx, uuid.New()); err != ErrNotFound {
		t.Errorf("onbekende run: %v", err)
	}
	if _, err := s.Check(ctx, events.System(), uuid.New()); err != ErrNotFound {
		t.Errorf("onbekend cluster: %v", err)
	}

	// Mounts: eerst een basismeting, dan een storm en een harde herstart.
	if err := s.CheckMounts(ctx); err != nil {
		t.Fatal(err)
	}
	run.mount = []string{"CFSW lines 250", "CFSW fids 4", "CFSW fid 200 7,01637037d6", "CFSW show NRestarts=2", "CFSW show Result=oom-kill"}
	if err := s.CheckMounts(ctx); err != nil {
		t.Fatal(err)
	}
	if got := countEvents(t, s, EventMountStorm); got != 3 {
		t.Errorf("%d stormen (3 nodes)", got)
	}
	if got := countEvents(t, s, EventMountRestarted); got != 3 {
		t.Errorf("%d herstarts", got)
	}
	run.mount = []string{"CFSW lines 2", "CFSW fids 1", "CFSW show NRestarts=2", "CFSW show Result=oom-kill"}
	if err := s.CheckMounts(ctx); err != nil {
		t.Fatal(err)
	}
	if got := countEvents(t, s, EventMountStormOver); got != 3 {
		t.Errorf("%d keer storm voorbij", got)
	}
	// Na de harde herstart: een extra controle, maar pas een uur later en
	// hoogstens één per dag.
	s.mu.Lock()
	if s.unclean[cluster].IsZero() {
		t.Error("geen harde herstart onthouden")
	}
	s.mu.Unlock()
	// Geen fouten in de paden: niets wordt ooit gewist.
	for _, sc := range run.scripts {
		if forbidden.MatchString(sc) {
			t.Errorf("script wist iets:\n%s", sc)
		}
	}
}

func hasNotice(ns []Notice, sub string) bool {
	for _, n := range ns {
		if strings.Contains(n.Text, sub) {
			return true
		}
	}
	return false
}

func countEvents(t *testing.T, s *Service, action string) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE action = $1`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func waitRun(t *testing.T, s *Service, id uuid.UUID) {
	t.Helper()
	for range 100 {
		r, err := s.GetRun(context.Background(), id)
		if err == nil && r.State != "running" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("run bleef lopen")
}
