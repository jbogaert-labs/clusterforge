package httpapi

import (
	"context"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// TestConsoleEndsWithSession: an open console is a root shell. It ends when
// the session it was opened with ends, or when the account is switched off
// or is no longer an administrator.
func TestConsoleEndsWithSession(t *testing.T) {
	e, c := adminClient(t)
	e.api.consoleCheck = 50 * time.Millisecond
	pve, _, _ := newPVE(t)
	sim := &pveSim{t: t, pve: pve}
	sim.extra = func(cmd string, out io.Writer) (int, bool) {
		switch {
		case strings.HasPrefix(cmd, "pvesh get /cluster/status "):
			_, _ = io.WriteString(out, `[{"type":"cluster","name":"thuislab","quorate":1,"version":3},{"type":"node","name":"pve1","online":1,"ip":"10.0.0.11"}]`)
		case strings.HasPrefix(cmd, "pvesh get /cluster/"):
			_, _ = io.WriteString(out, `[]`)
		default:
			return 0, false
		}
		return 0, true
	}
	sim.console = func(protocol.ConsoleRequest, string) *exec.Cmd { return exec.Command("cat") }
	startPVEHost(t, e, c, sim, []byte("x"))
	eventually(t, "datacenter", func() bool {
		var dcs struct {
			Items []struct {
				Via *string `json:"via"`
			} `json:"items"`
		}
		c.do("GET", "/api/v1/pve/datacenters", nil, &dcs)
		return len(dcs.Items) == 1 && dcs.Items[0].Via != nil
	})

	const pw = "een-lang-wachtwoord"
	for name, stop := range map[string]func(a *client, id string) int{
		"afgemeld": func(a *client, _ string) int { return a.do("POST", "/api/v1/auth/logout", nil, nil) },
		"uitgeschakeld": func(_ *client, id string) int {
			return c.do("PUT", "/api/v1/auth/accounts/"+id+"/disabled", map[string]any{"disabled": true, "password": pw}, nil)
		},
		"kijker geworden": func(_ *client, id string) int {
			return c.do("PUT", "/api/v1/auth/accounts/"+id+"/role", map[string]any{"role": "viewer", "password": pw}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			user, id := strings.ReplaceAll(name, " ", "-"), ""
			e.createUser(user, pw, store.UserRoleAdmin)
			if err := e.pool.QueryRow(t.Context(), `SELECT id::text FROM users WHERE username = $1`, user).Scan(&id); err != nil {
				t.Fatal(err)
			}
			a := e.client()
			if s, _, _ := a.login(user, pw, ""); s != http.StatusOK {
				t.Fatalf("login: %d", s)
			}
			var term struct {
				Session string `json:"session"`
			}
			if s := a.do("POST", "/api/v1/pve/datacenters/thuislab/console", map[string]any{"node": "pve1", "kind": "host", "cols": 80, "rows": 24}, &term); s != http.StatusCreated {
				t.Fatalf("console openen: %d", s)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+"/api/v1/pve/console/"+term.Session,
				&websocket.DialOptions{HTTPClient: a.http, HTTPHeader: http.Header{"Origin": {e.srv.URL}}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.CloseNow() }()
			echo := func(line string) error {
				if err := ws.Write(ctx, websocket.MessageBinary, []byte(line+"\n")); err != nil {
					return err
				}
				var got string
				for !strings.Contains(got, line) {
					_, b, err := ws.Read(ctx)
					if err != nil {
						return err
					}
					got += string(b)
				}
				return nil
			}
			// It stays open for as long as the session counts.
			for range 3 {
				if err := echo("nog open"); err != nil {
					t.Fatalf("console met een geldige sessie: %v", err)
				}
				time.Sleep(60 * time.Millisecond)
			}
			if s := stop(a, id); s != http.StatusOK && s != http.StatusNoContent {
				t.Fatalf("%s: %d", name, s)
			}
			time.Sleep(500 * time.Millisecond)
			err = echo("na het einde")
			if err == nil {
				t.Fatal("de console werkt nog")
			}
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("einde: %v", err)
			}
		})
	}
}
