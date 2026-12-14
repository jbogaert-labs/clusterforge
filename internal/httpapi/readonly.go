package httpapi

import (
	"net/http"
	"os"
	"strings"
)

// readOnlyMessage is wat een wijziging terugkrijgt als de database alleen
// lezen toelaat (HA 6/12, punt 2).
const readOnlyMessage = "ClusterForge staat in alleen-lezen: te weinig nodes van het ClusterForge-cluster zijn bereikbaar " +
	"(geen meerderheid voor de database). Bekijken kan; wijzigen kan weer vanzelf zodra de meerderheid terug is."

// readOnlyAllowed mag ook in alleen-lezen: inloggen en uitloggen (de
// sessie staat dan in het geheugen van de server).
var readOnlyAllowed = map[string]bool{
	"POST /api/v1/auth/login":  true,
	"POST /api/v1/auth/logout": true,
}

// refuseWhenReadOnly weigert elke wijziging via de API zolang de database
// alleen lezen toelaat, met een duidelijke melding in plaats van een
// interne fout halverwege.
func (s *Server) refuseWhenReadOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.ro.ReadOnly() && !isSafeMethod(r.Method) && !readOnlyAllowed[r.Method+" "+r.URL.Path] &&
			(strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/selfexport/")) {
			w.Header().Set("Retry-After", "30")
			writeError(w, http.StatusServiceUnavailable, "read_only", readOnlyMessage)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// probeHost is de naam van deze machine, voor de rij van de schrijftest.
func probeHost() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "onbekend"
	}
	return h
}
