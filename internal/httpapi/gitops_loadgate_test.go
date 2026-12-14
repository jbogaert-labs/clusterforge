package httpapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestApplyLoadGateSkip speelt de homepage-update van 7/12 na: de
// load-gate hield de laatste node tegen, de taak stopte en het cluster
// stond half bijgewerkt. Toch doorgaan (beheerder, auditlog) laat de gate
// door en gaat verder bij de stap die misliep: de node die al bijgewerkt
// was, krijgt niets opnieuw.
func TestApplyLoadGateSkip(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	fl, clusterID, _ := deployWeb(t, e, c)
	web01, web02 := fl.host("web-01"), fl.host("web-02")
	_, export, commit := gitLinked(t, e, c, clusterID)

	// web-01 (de VIP-eigenaar, als laatste) meldt echte CPU-druk.
	p := filepath.Join(web01.Root, "proc/pressure/cpu")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte("some avg10=90.00 avg60=80.00 avg300=50.00 total=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, "CPU-druk van web-01", func() bool {
		var v *float32
		_ = e.pool.QueryRow(ctx, `SELECT s.cpu_pressure FROM node_status s JOIN nodes n ON n.id = s.node_id WHERE n.hostname = 'web-01'`).Scan(&v)
		return v != nil && *v >= 90
	})
	e.ro.LoadWait = 500 * time.Millisecond
	defer func() { e.ro.LoadWait = 0 }()

	if _, err := e.pool.Exec(ctx, "UPDATE users SET totp_enabled_at = now() WHERE username = 'admin'"); err != nil {
		t.Fatal(err)
	}
	id := commit(strings.Replace(export, "name: Web\n", "name: Homepage\n", 1))
	var dec gitDecision
	if s := c.do("POST", "/api/v1/gitops/changes/"+id+"/approve", map[string]any{"confirm": "web"}, &dec); s != http.StatusAccepted || dec.Job == nil {
		t.Fatalf("goedkeuren: %d %+v", s, dec)
	}
	type gateJob struct {
		job
		Retryable      bool    `json:"retryable"`
		CanSkipGates   bool    `json:"can_skip_gates"`
		GatesSkippedAt *string `json:"gates_skipped_at"`
	}
	j := waitJob(t, c, dec.Job.ID)
	var gj gateJob
	c.do("GET", "/api/v1/jobs/"+j.ID, nil, &gj)
	if j.Status != "failed" || !strings.Contains(j.Error, "CPU-druk 90 %") || !strings.Contains(j.Error, "Toch doorgaan") ||
		!gj.Retryable || !gj.CanSkipGates || gj.GatesSkippedAt != nil {
		t.Fatalf("taak op de gate: %+v", gj)
	}
	names := []string{}
	for _, s := range j.Steps {
		names = append(names, s.Name+"="+s.Status)
	}
	if strings.Join(names, ",") != "Toepassen op web-02=succeeded,Toepassen op web-01 (VIP-eigenaar)=failed" {
		t.Fatalf("stappen: %v", names)
	}

	// Een viewer mag niet.
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	v.login("piet", "een-lang-wachtwoord", "")
	if s := v.do("POST", "/api/v1/jobs/"+j.ID+"/skip-gates", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer: %d", s)
	}

	calls02 := len(web02.Calls())
	if s := c.do("POST", "/api/v1/jobs/"+j.ID+"/skip-gates", nil, &gj); s != http.StatusAccepted || gj.GatesSkippedAt == nil || gj.CanSkipGates {
		t.Fatalf("toch doorgaan: %d %+v", s, gj)
	}
	j = waitJob(t, c, j.ID)
	if j.Status != "succeeded" {
		t.Fatalf("na toch doorgaan: %+v", j)
	}
	if got := web02.Calls()[calls02:]; len(got) != 0 {
		t.Fatalf("web-02 kreeg opnieuw: %v", got)
	}
	last := j.Steps[len(j.Steps)-1]
	if !strings.Contains(strings.Join(last.Log, "\n"), "Toch doorgaan") {
		t.Fatalf("log web-01: %v", last.Log)
	}
	for _, h := range []string{web01.Root, web02.Root} {
		b, _ := os.ReadFile(filepath.Join(h, "var/www/html/index.html"))
		if !strings.Contains(string(b), "<h1>Homepage</h1>") {
			t.Fatalf("index.html in %s: %s", h, b)
		}
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'job.gates_skipped' AND subject_id = $1`, j.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("auditlog: %d", n)
	}
	eventually(t, "wijziging toegepast", func() bool {
		var ch gitChange
		c.do("GET", "/api/v1/gitops/changes/"+id, nil, &ch)
		return ch.Status == "applied"
	})
	if s := c.do("POST", "/api/v1/jobs/"+j.ID+"/skip-gates", nil, nil); s != http.StatusConflict {
		t.Fatalf("na afloop: %d", s)
	}
}
