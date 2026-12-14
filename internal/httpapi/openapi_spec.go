package httpapi

import (
	"net/http"

	"github.com/Jonasz1996/clusterforge/api"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// openAPISpec geeft de OpenAPI-beschrijving van deze versie van de API,
// zodat een script of een andere tool hem kan inlezen (backlog 66).
func (s *Server) GetOpenApiSpec(w http.ResponseWriter, r *http.Request, params gen.GetOpenApiSpecParams) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	if deref(params.Download) != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="clusterforge-openapi.yaml"`)
	}
	_, _ = w.Write(api.Spec)
}
