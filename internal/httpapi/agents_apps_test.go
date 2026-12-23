package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/agent"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// What an app reports about itself goes to the server with the facts. The
// agent sends those at once when a check turns, comes or goes, and does not
// wait for the next regular facts. Other words alone are no reason.
func TestAgentSendsAppStatusAtOnce(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	var cl cluster
	c.do("POST", "/api/v1/clusters", map[string]any{"slug": "media", "name": "Media", "type": "keepalived", "environment": "lab"}, &cl)
	var tok newToken
	if status := c.do("POST", "/api/v1/enrollment-tokens", map[string]any{"cluster_id": cl.ID, "max_uses": 1}, &tok); status != http.StatusCreated {
		t.Fatalf("token: %d", status)
	}
	root := fakeRoot(t, strings.Repeat("7", 32))
	cfg, err := agent.Enroll(ctx, agent.EnrollOptions{ServerURL: e.srv.URL, AllowHTTP: true, Token: tok.Token, Version: "test", Root: root})
	if err != nil {
		t.Fatal(err)
	}

	// As a status script does: a new file, moved into place.
	file := filepath.Join(root, "var/lib/clusterforge/app-status/media-platform.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(checks ...protocol.AppCheck) {
		t.Helper()
		body, err := json.Marshal(protocol.AppStatus{App: "media-platform", Title: "Mediaplatform", UpdatedAt: time.Now(), Checks: checks})
		if err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(filepath.Dir(file), ".media-platform.json.tmp")
		if err := os.WriteFile(tmp, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, file); err != nil {
			t.Fatal(err)
		}
	}
	mount := func(ok bool, detail string) protocol.AppCheck {
		return protocol.AppCheck{ID: "mount", Label: "Bestanden gemount", OK: ok, Severity: "red", Detail: detail}
	}
	write(mount(true, "gemount"))

	a := &agent.Agent{
		Config: cfg, Version: "test", Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Collector: fakeCollector(root, "192.0.2.50"), HeartbeatInterval: 100 * time.Millisecond, Root: root,
		Exec: func(context.Context, string, ...string) ([]byte, error) {
			return nil, errors.New("geen commando's in tests")
		},
		// The regular facts never come within this test.
		FactsInterval: time.Hour, AppsInterval: 50 * time.Millisecond,
	}
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() { _ = a.Run(runCtx) }()

	// reported gives the checks of the app as the server has them: id to
	// "ok detail".
	reported := func() map[string]string {
		var rt struct {
			Facts *struct {
				Apps []protocol.AppStatus `json:"apps"`
			} `json:"facts"`
		}
		c.do("GET", "/api/v1/nodes/"+cfg.NodeID+"/facts", nil, &rt)
		out := map[string]string{}
		if rt.Facts == nil {
			return nil
		}
		for _, app := range rt.Facts.Apps {
			for _, ch := range app.Checks {
				state := "bad "
				if ch.OK {
					state = "ok "
				}
				out[ch.ID] = state + ch.Detail
			}
		}
		return out
	}
	is := func(want map[string]string) func() bool {
		return func() bool {
			got := reported()
			if got == nil || len(got) != len(want) {
				return false
			}
			for id, v := range want {
				if got[id] != v {
					return false
				}
			}
			return true
		}
	}
	eventually(t, "the first facts", is(map[string]string{"mount": "ok gemount"}))

	// Other words alone: the server keeps what it has until the next
	// regular facts.
	write(mount(true, "gemount, 12 bestanden"))
	time.Sleep(600 * time.Millisecond) // a dozen looks of the agent
	if !is(map[string]string{"mount": "ok gemount"})() {
		t.Fatalf("other words alone sent the facts: %v", reported())
	}
	// The check turns bad: at once, with the words of that moment.
	write(mount(false, "niet gemount"))
	eventually(t, "a check that turns bad", is(map[string]string{"mount": "bad niet gemount"}))
	// A check that is only there while something is wrong comes and goes.
	write(mount(false, "niet gemount"), protocol.AppCheck{ID: "waakhond", Label: "Waakhond", Severity: "amber", Detail: "herstart de app"})
	eventually(t, "a check that comes", is(map[string]string{"mount": "bad niet gemount", "waakhond": "bad herstart de app"}))
	write(mount(true, "gemount"))
	eventually(t, "good again, and the extra check gone", is(map[string]string{"mount": "ok gemount"}))
	// The app is removed from the node.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	eventually(t, "an app that is gone", is(map[string]string{}))
}
