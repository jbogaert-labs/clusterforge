package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Backlog 66: de server levert zijn eigen openapi.yaml mee.
func TestOpenAPISpec(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	s.GetOpenApiSpec(w, httptest.NewRequest("GET", "/api/v1/openapi.yaml?download=1", nil), gen.GetOpenApiSpecParams{Download: ptr("1")})
	if !strings.HasPrefix(w.Body.String(), "openapi:") {
		t.Fatalf("geen openapi-document: %.40q", w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "clusterforge-openapi.yaml") {
		t.Fatalf("geen bestandsnaam: %q", w.Header().Get("Content-Disposition"))
	}
	w = httptest.NewRecorder()
	s.GetOpenApiSpec(w, httptest.NewRequest("GET", "/api/v1/openapi.yaml", nil), gen.GetOpenApiSpecParams{})
	if w.Header().Get("Content-Disposition") != "" {
		t.Fatal("zonder download geen bijlage")
	}
}
