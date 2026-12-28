package agent

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// openConns counts the connections a test server holds open.
type openConns struct {
	mu   sync.Mutex
	open map[net.Conn]struct{}
	seen int
}

func (o *openConns) state(c net.Conn, s http.ConnState) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch s {
	case http.StateNew:
		o.open[c] = struct{}{}
		o.seen++
	case http.StateClosed, http.StateHijacked:
		delete(o.open, c)
	}
}

func (o *openConns) counts() (open, seen int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.open), o.seen
}

// The agent asks local services the same thing for weeks. A server that
// never closes an idle connection itself (no idle timeout, like this one)
// must not end up with one more open connection per question.
func TestHTTPCallsLeaveNoConnections(t *testing.T) {
	const rounds = 10
	for _, https := range []bool{false, true} {
		conns := &openConns{open: map[net.Conn]struct{}{}}
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		}))
		srv.Config.ConnState = conns.state
		if https {
			srv.StartTLS()
		} else {
			srv.Start()
		}
		defer srv.Close()
		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		port, _ := strconv.Atoi(u.Port())
		var d net.Dialer
		pinned := &Config{ServerURL: srv.URL}
		if https {
			pinned.ServerPin = protocol.PublicKeyPin(srv.Certificate())
		}

		calls := map[string]func(ctx context.Context) error{
			"localHTTP": func(ctx context.Context) error {
				_, _, err := localHTTP(ctx, d.DialContext, &protocol.WebHTTP{Method: http.MethodGet, Port: port, Path: "/", HTTPS: https})
				return err
			},
			"checkURL": func(ctx context.Context) error {
				if res := checkURL(ctx, d.DialContext, &protocol.WebCheck{URL: srv.URL}); res.Status != http.StatusOK {
					t.Errorf("checkURL: %+v", res)
				}
				return nil
			},
			"page": func(ctx context.Context) error {
				a := &Agent{WebDial: d.DialContext}
				_, err := a.page(ctx, protocol.WebPage{Host: "app.example.org", Port: port, Path: "/", HTTPS: https})
				_ = err // the answer is no page; the connection is what counts
				return nil
			},
		}
		if https {
			calls["watchProbe"] = func(ctx context.Context) error {
				(&Agent{Config: pinned}).watchProbe(ctx, nil)
				return nil
			}
			calls["testServer"] = func(ctx context.Context) error { return (&Agent{}).testServer(ctx, *pinned) }
			calls["httpDownload"] = func(ctx context.Context) error {
				return httpDownload(ctx, srv.URL, io.Discard, pinned.ServerPin)
			}
		} else {
			calls["seaweedGet"] = func(ctx context.Context) error {
				var v map[string]any
				return (&Collector{}).seaweedGet(ctx, srv.URL, &v)
			}
			calls["kubeletReady"] = func(ctx context.Context) error {
				if !(&Agent{KubeletHealthz: srv.URL}).kubeletReady(ctx) {
					t.Error("kubeletReady: not ready")
				}
				return nil
			}
			calls["aivClient"] = func(ctx context.Context) error {
				c := &aivClient{base: srv.URL, http: aivHTTP(5 * time.Second)}
				_, _, err := c.send(ctx, http.MethodGet, "/", nil, nil, "", false)
				return err
			}
		}
		for name, call := range calls {
			t.Run(name+"/"+u.Scheme, func(t *testing.T) {
				before, seenBefore := conns.counts()
				for range rounds {
					if err := call(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if _, seen := conns.counts(); seen == seenBefore {
					t.Fatal("no connection reached the server")
				}
				// The server notices a close a moment later.
				var open int
				for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					if open, _ = conns.counts(); open <= before {
						return
					}
				}
				t.Fatalf("%d connections still open after %d calls", open-before, rounds)
			})
		}
	}
}

// Every transport the agent makes says what happens to a connection after
// the answer. Without either field it stays open until the other side
// closes it, which many local services never do.
func TestEveryTransportClosesItsConnections(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			typ, ok := lit.Type.(*ast.SelectorExpr)
			if !ok || typ.Sel.Name != "Transport" {
				return true
			}
			found++
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok && (k.Name == "DisableKeepAlives" || k.Name == "IdleConnTimeout") {
						return true
					}
				}
			}
			t.Errorf("%s: http.Transport without DisableKeepAlives or IdleConnTimeout leaves its connections open", fset.Position(lit.Pos()))
			return true
		})
	}
	if found == 0 {
		t.Fatal("no http.Transport found: this test looks for the wrong thing")
	}
}
