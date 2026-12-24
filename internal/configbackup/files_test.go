package configbackup

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

func TestConfigFiles(t *testing.T) {
	bus := &fakeBus{files: map[string]string{
		"/etc/nginx/nginx.conf":           "events {}\n",
		"/etc/pve/priv/authkey.key":       "-----BEGIN PRIVATE KEY-----\nx\n",
		"/etc/keepalived/keepalived.conf": "vrrp_instance VI_1 {\n\tauth_pass geheim1\n}\n",
	}}
	s, id := newTestService(t, bus)
	ctx := context.Background()
	actor := events.System()
	log := slog.New(slog.DiscardHandler)
	runner := jobs.NewRunner(s.pool, events.NewWriter(store.New(s.pool), log), log)
	runner.Poll = 50 * time.Millisecond
	s.UseJobs(runner)
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go runner.Run(rctx)

	v1, _, err := s.BackupNode(ctx, actor, id, "gepland")
	if err != nil {
		t.Fatal(err)
	}
	cs, err := s.FilesOverview(ctx)
	if err != nil || len(cs) != 1 || len(cs[0].Paths) != 3 || cs[0].Nodes[0].Hostname != "pve1" || !cs[0].Nodes[0].Editable {
		t.Fatalf("overzicht: %v %+v", err, cs)
	}
	d, err := s.FileDetail(ctx, id, "/etc/nginx/nginx.conf", true)
	if err != nil || !d.Live || d.Content != "events {}\n" || !d.Editable || d.Validator != "nginx" || d.Reload != "nginx" || len(d.History) != 1 || d.Changed {
		t.Fatalf("detail: %v %+v", err, d)
	}
	if v, _ := s.FileDetail(ctx, id, "/etc/nginx/nginx.conf", false); v.Content != "" || v.Editable {
		t.Fatal("kijker ziet inhoud of mag bewerken")
	}
	// The hash of a file with only a password is enough to guess it.
	bus.files["/etc/pve/priv/storage/nas.pw"] = "password=geheim1\n"
	if v, _ := s.FileDetail(ctx, id, "/etc/pve/priv/storage/nas.pw", false); !v.Exists || !v.Secret || v.SHA256 != "" {
		t.Fatalf("kijker en een wachtwoordbestand: %+v", v)
	}
	if k, _ := s.FileDetail(ctx, id, "/etc/pve/priv/authkey.key", true); k.Content != "" || k.Editable {
		t.Fatal("sleutel te bewerken")
	}
	// Verschil tussen versie en nu, wachtwoord gemaskeerd.
	bus.files["/etc/keepalived/keepalived.conf"] = "vrrp_instance VI_1 {\n\tauth_pass geheim2\n\tpriority 150\n}\n"
	pd, err := s.FileDiff(ctx, id, "/etc/keepalived/keepalived.conf", v1.ID.String(), "live")
	if err != nil || !strings.Contains(pd.Diff, "+\tpriority 150") || strings.Contains(pd.Diff, "geheim") {
		t.Fatalf("diff: %v %+v", err, pd)
	}

	// Bewerken als taak.
	content := "events { worker_connections 512; }\n"
	if _, err := s.StartWrite(ctx, actor, id, WriteInput{Path: "/etc/nginx/nginx.conf", Content: &content, Expect: "fout"}); err == nil {
		t.Fatal("verkeerde expect niet geweigerd")
	}
	if _, err := s.StartWrite(ctx, actor, id, WriteInput{Path: "/etc/pve/priv/authkey.key", Content: &content, Expect: shaHex(bus.files["/etc/pve/priv/authkey.key"])}); err == nil {
		t.Fatal("sleutel bewerken niet geweigerd")
	}
	j, err := s.StartWrite(ctx, actor, id, WriteInput{Path: "/etc/nginx/nginx.conf", Content: &content, Expect: d.SHA256, Reload: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(j.Params), "worker_connections") {
		t.Fatal("inhoud leesbaar in de parameters van de taak")
	}
	job := waitJob(t, s, j.ID)
	if job.Status != store.JobStatusSucceeded {
		t.Fatalf("taak %s: %s", job.Status, job.Error)
	}
	if bus.files["/etc/nginx/nginx.conf"] != content || len(bus.writes) != 1 || bus.writes[0].Validate != "nginx" || bus.writes[0].Reload != "nginx" {
		t.Fatalf("geschreven: %+v", bus.writes)
	}
	vs, _ := s.Versions(ctx, &id, nil)
	if len(vs) < 3 || vs[0].Reason != "na bewerking" || vs[1].Reason != "vóór bewerking" || !vs[1].Pinned {
		t.Fatalf("versies: %+v", vs)
	}
	// Oude inhoud terugzetten uit een versie; controle faalt → taak mislukt.
	bus.failValidate = true
	j, err = s.StartWrite(ctx, actor, id, WriteInput{Path: "/etc/nginx/nginx.conf", VersionID: &v1.ID, Expect: shaHex(content)})
	if err != nil {
		t.Fatal(err)
	}
	if job := waitJob(t, s, j.ID); job.Status != store.JobStatusFailed || !strings.Contains(job.Error, "vorige inhoud") {
		t.Fatalf("taak %s: %s", job.Status, job.Error)
	}
	if bus.files["/etc/nginx/nginx.conf"] != content {
		t.Fatal("inhoud veranderd na een mislukte controle")
	}
	// Vergelijken tussen nodes (zelfde node twee keer: gelijk).
	if c, err := s.CompareNodes(ctx, "/etc/nginx/nginx.conf", id, id); err != nil || c.Note != "gelijk" {
		t.Fatalf("vergelijken: %v %+v", err, c)
	}
}

func waitJob(t *testing.T, s *Service, id uuid.UUID) store.Job {
	t.Helper()
	q := store.New(s.pool)
	for range 200 {
		row, err := q.GetJob(context.Background(), id)
		j := row.Job
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == store.JobStatusSucceeded || j.Status == store.JobStatusFailed {
			return j
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("taak niet klaar")
	return store.Job{}
}
