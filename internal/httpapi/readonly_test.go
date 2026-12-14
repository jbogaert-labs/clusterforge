package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestRefuseWhenReadOnly (HA 6/12, punt 2): in alleen-lezen geeft elke
// wijziging 503 read_only; lezen, inloggen en uitloggen gaan door.
func TestRefuseWhenReadOnly(t *testing.T) {
	m := store.NewReadOnlyMonitor(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s := &Server{ro: m}
	h := s.refuseWhenReadOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	do := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	if w := do("POST", "/api/v1/clusters"); w.Code != http.StatusNoContent {
		t.Fatalf("zonder alleen-lezen: %d", w.Code)
	}
	m.MarkReadOnly()
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/v1/clusters", http.StatusNoContent},
		{"POST", "/api/v1/clusters", http.StatusServiceUnavailable},
		{"DELETE", "/api/v1/nodes/x", http.StatusServiceUnavailable},
		{"PUT", "/api/import/v1/nmap", http.StatusServiceUnavailable},
		{"POST", "/api/v1/auth/login", http.StatusNoContent},
		{"POST", "/api/v1/auth/logout", http.StatusNoContent},
	} {
		w := do(c.method, c.path)
		if w.Code != c.want {
			t.Errorf("%s %s: %d, wil %d", c.method, c.path, w.Code, c.want)
		}
		if c.want == http.StatusServiceUnavailable && !strings.Contains(w.Body.String(), `"read_only"`) {
			t.Errorf("%s %s: %s", c.method, c.path, w.Body.String())
		}
	}
}
