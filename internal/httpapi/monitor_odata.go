package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/odata"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/go-chi/chi/v5"
)

// The read-only OData feed of the monitoring plugin, for Power BI, Excel
// and other BI tools (see monitor.BIFeed). It needs an API token with the
// scope monitor.bi, sent as "Authorization: Bearer" or as the password of
// HTTP Basic authentication (the user name is ignored), which is what
// Power BI and Excel offer for an OData feed. A token for some clusters
// gives the rows of those clusters.
//
// GET /api/v1/monitor/odata/                 service document
// GET /api/v1/monitor/odata/$metadata        CSDL
// GET /api/v1/monitor/odata/{set}            rows ($filter, $select, ...)
// GET /api/v1/monitor/odata/{set}/$count     number of rows

const odataRoot = "/api/v1/monitor/odata/"

func (s *Server) monitorOData(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("OData-Version", "4.0")
	if !s.monitorReady(w) {
		return
	}
	next := http.HandlerFunc(s.serveOData)
	odataAuth(s.apiToken(false)(s.requireScope("monitor.bi", false)(next))).ServeHTTP(w, r)
}

// odataAuth takes the token from HTTP Basic authentication and asks for
// it (WWW-Authenticate) when it is missing or wrong.
func odataAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, ok := r.BasicAuth(); ok && r.Header.Get("X-API-Key") == "" {
			r.Header.Set("Authorization", "Bearer "+pass)
		}
		next.ServeHTTP(&basicChallenge{ResponseWriter: w}, r)
	})
}

type basicChallenge struct{ http.ResponseWriter }

func (b *basicChallenge) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		b.Header().Set("WWW-Authenticate", `Basic realm="ClusterForge Monitoring", charset="UTF-8"`)
	}
	b.ResponseWriter.WriteHeader(code)
}

func (s *Server) serveOData(w http.ResponseWriter, r *http.Request) {
	base := baseURL(r, s.cfg.TrustProxyHeaders) + odataRoot
	set := chi.URLParam(r, "set")
	op := chi.URLParam(r, "op")
	switch {
	case set == "":
		writeOData(w, http.StatusOK, "application/json;odata.metadata=minimal", monitor.BIFeed.ServiceDocument(base))
		return
	case set == "$metadata" && op == "":
		writeOData(w, http.StatusOK, "application/xml", monitor.BIFeed.Metadata())
		return
	}
	es, ok := monitor.BIFeed.Set(set)
	if !ok || (op != "" && op != "$count") {
		odataError(w, http.StatusNotFound, "NotFound", "unknown resource "+strings.TrimPrefix(r.URL.Path, "/api/v1/monitor/odata"))
		return
	}
	q, err := odata.Parse(es, r.URL.Query())
	if err != nil {
		s.odataFail(w, r, err)
		return
	}
	t, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	rows, err := s.monitor.BIQuery(r.Context(), set, q, monitor.ClusterScope(t.ClusterIds), t.ID.String())
	if err != nil {
		s.odataFail(w, r, err)
		return
	}
	if op == "$count" {
		writeOData(w, http.StatusOK, "text/plain", []byte(strconv.Itoa(len(rows))))
		return
	}
	size := odata.PageSize
	if n, ok := maxPageSize(r.Header.Values("Prefer")); ok && n < size {
		size = n
		w.Header().Set("Preference-Applied", "odata.maxpagesize="+strconv.Itoa(n))
	}
	writeOData(w, http.StatusOK, "application/json;odata.metadata=minimal;odata.streaming=true", q.Paginate(rows, base, size).Encode())
}

// maxPageSize reads odata.maxpagesize from the Prefer headers.
func maxPageSize(prefer []string) (int, bool) {
	for _, h := range prefer {
		for _, part := range strings.Split(h, ",") {
			name, val, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(name), "odata.maxpagesize") {
				continue
			}
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n > 0 {
				return n, true
			}
		}
	}
	return 0, false
}

func (s *Server) odataFail(w http.ResponseWriter, r *http.Request, err error) {
	var oe *odata.Error
	var be *monitor.BIError
	switch {
	case errors.As(err, &oe):
		code := "BadRequest"
		if oe.Status == http.StatusNotImplemented {
			code = "NotImplemented"
		}
		odataError(w, oe.Status, code, oe.Msg)
	case errors.As(err, &be):
		odataError(w, http.StatusBadRequest, "BadRequest", be.Msg)
	case errors.Is(err, monitor.ErrBusy):
		w.Header().Set("Retry-After", "10")
		odataError(w, http.StatusTooManyRequests, "TooManyRequests", "too many requests at once; try again shortly")
	default:
		s.log.ErrorContext(r.Context(), "monitoring OData feed", "path", r.URL.Path, "err", err)
		odataError(w, http.StatusInternalServerError, "InternalError", "internal error")
	}
}

func odataError(w http.ResponseWriter, status int, code, msg string) {
	writeOData(w, status, "application/json;odata.metadata=minimal", odata.ErrorBody(code, msg))
}

func writeOData(w http.ResponseWriter, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
