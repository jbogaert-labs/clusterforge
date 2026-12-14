package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// innerAPI is de API zonder cookie, voor een bevestigde AI-actie en de
// AI-API (7/12). De aanroeper zet de principal in de context; verder gelden
// dezelfde controles als bij de webinterface: alleen lezen, de plugins, en
// de rechten en de prod-controles in de handlers zelf.
func (s *Server) innerAPI() http.Handler {
	s.innerOnce.Do(func() {
		r := chi.NewRouter()
		r.Use(s.refuseWhenReadOnly)
		r.Route("/api/v1", func(api chi.Router) {
			if s.plugins != nil {
				api.Use(s.plugins.Middleware("/api/v1"))
			}
			api.Use(s.clearAttentionOnWrite)
			gen.HandlerWithOptions(s, gen.ChiServerOptions{
				BaseRouter:  api,
				Middlewares: []gen.MiddlewareFunc{requirePrincipal},
				ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
					writeError(w, http.StatusBadRequest, "bad_request", err.Error())
				},
			})
			api.NotFound(func(w http.ResponseWriter, r *http.Request) {
				writeError(w, http.StatusNotFound, "not_found", "onbekend endpoint")
			})
			api.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
				writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "methode niet toegestaan")
			})
		})
		s.inner = r
	})
	return s.inner
}

// requirePrincipal laat alleen aanroepen door waarvoor de aanroeper al een
// gebruiker in de context zette.
func requirePrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principalFrom(r.Context()); !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "niet ingelogd")
			return
		}
		next.ServeHTTP(w, r)
	})
}
