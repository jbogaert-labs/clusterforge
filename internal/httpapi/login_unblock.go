package httpapi

import (
	"net/http"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Backlog 29: een login-blokkade met de hand opheffen. Sinds de blokkades
// in de database staan (backlog 25), heft een herstart ze niet meer op.

type loginBlockOut struct {
	Key   string    `json:"key"`
	ByIP  bool      `json:"by_ip"`
	Until time.Time `json:"until"`
}

func (s *Server) ListLoginBlocks(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	out := []loginBlockOut{}
	for _, b := range s.auth.LoginBlocks(r.Context()) {
		out = append(out, loginBlockOut{Key: b.Key, ByIP: b.ByIP, Until: b.Until})
	}
	writeJSON(w, http.StatusOK, map[string]any{"blocks": out})
}

func (s *Server) UnblockLogin(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Key  string `json:"key"`
		ByIP bool   `json:"by_ip"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Key == "" {
		writeError(w, http.StatusBadRequest, "invalid", "geef de gebruikersnaam of het adres")
		return
	}
	if err := s.auth.Unblock(r.Context(), events.User(p.User.ID), in.Key, in.ByIP); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.attnCache.clear()
	s.ListLoginBlocks(w, r)
}
