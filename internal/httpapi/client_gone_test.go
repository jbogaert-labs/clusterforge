package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// droppedRequest is a request whose client has gone: its context is
// cancelled, as net/http does when the connection closes.
func droppedRequest(path string) *http.Request {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
}

// A request the browser dropped is not a server error: no 500, no line at
// the error level (the crash reporter keeps those), whatever the error the
// cancelled work came back with.
func TestInternalErrorClientGone(t *testing.T) {
	for _, err := range []error{
		context.Canceled,
		errors.New("write failed: write tcp 10.42.0.1:51684->10.42.0.2:5432: i/o timeout"),
	} {
		var logged bytes.Buffer
		s := &Server{log: slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))}
		rec := httptest.NewRecorder()
		s.internalError(rec, droppedRequest("/api/v1/clusters"), err)
		if rec.Code != statusClientClosedRequest {
			t.Fatalf("%v: status %d, want %d", err, rec.Code, statusClientClosedRequest)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("%v: body %q, want none", err, rec.Body.String())
		}
		if out := logged.String(); strings.Contains(out, `"level":"ERROR"`) || !strings.Contains(out, `"level":"DEBUG"`) ||
			!strings.Contains(out, "/api/v1/clusters") {
			t.Fatalf("%v: logged %s", err, out)
		}
	}
}

// The same errors on a request whose client still waits stay what they
// were: a 500 and an error in the log.
func TestInternalErrorClientWaits(t *testing.T) {
	var logged bytes.Buffer
	s := &Server{log: slog.New(slog.NewJSONHandler(&logged, nil))}
	rec := httptest.NewRecorder()
	// The work was cancelled by something else than the client, such as a
	// context of the handler itself.
	s.internalError(rec, httptest.NewRequest(http.MethodGet, "/api/v1/clusters", nil), context.Canceled)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal"`) {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logged.String(), `"level":"ERROR"`) {
		t.Fatalf("logged %s", logged.String())
	}

	// A deadline that passed on the request itself is the server giving up,
	// not the client: it must not count as dropped.
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	rec = httptest.NewRecorder()
	s.internalError(rec, httptest.NewRequest(http.MethodGet, "/api/v1/clusters", nil).WithContext(ctx), context.DeadlineExceeded)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("deadline on the request: status %d, want 500", rec.Code)
	}
}

// The route statistics do not count a dropped request as a failure, also
// when the handler answered 500 by itself; a real 500 still counts.
func TestRouteStatsClientGone(t *testing.T) {
	rs := newRouteStats()
	r := chi.NewRouter()
	r.Use(rs.middleware)
	r.Get("/api/v1/broken", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })

	for range 20 {
		r.ServeHTTP(httptest.NewRecorder(), droppedRequest("/api/v1/broken"))
	}
	if bad := rs.failing(time.Now(), 1, 0); len(bad) != 0 {
		t.Fatalf("dropped requests count as failures: %+v", bad)
	}
	m := &promWriter{}
	rs.write(m)
	if out := m.b.String(); !strings.Contains(out, `clusterforge_http_request_duration_seconds_count{code="4xx",method="GET",route="/api/v1/broken"} 20`) ||
		strings.Contains(out, `code="5xx"`) {
		t.Fatalf("dropped requests in the histogram:\n%s", out)
	}

	for range 3 {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/broken", nil))
	}
	bad := rs.failing(time.Now(), 1, 0)
	if len(bad) != 1 || bad[0].Errors != 3 || bad[0].Total != 23 {
		t.Fatalf("real failures: %+v", bad)
	}
}
