package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/dockernet"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Docker-subnetten buiten 192.168 (plugin docker-subnetten, bug 8/12); de
// pagina is web/src/app/(app)/docker/subnetten.

func (s *Server) GetDockerSubnets(w http.ResponseWriter, r *http.Request) {
	if s.dockerNet == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	v, err := s.dockerNet.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) CheckDockerSubnets(w http.ResponseWriter, r *http.Request, params gen.CheckDockerSubnetsParams) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.dockerNet == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	var node *uuid.UUID
	if params.Node != nil {
		id := uuid.UUID(*params.Node)
		node = &id
	}
	s.dockerNetResult(w, r, s.dockerNet.Check(r.Context(), node))
}

func (s *Server) SetDockerSubnetsMode(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.dockerNet == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	var in gen.DockerSubnetsSettings
	if !decode(w, r, &in) {
		return
	}
	err := s.dockerNet.SetMode(r.Context(), events.User(p.User.ID), string(in.Mode))
	switch {
	case errors.Is(err, dockernet.ErrInvalidMode):
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
	case err != nil:
		s.internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) ApplyDockerSubnets(w http.ResponseWriter, r *http.Request, nodeID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.dockerNet == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	s.dockerNetResult(w, r, s.dockerNet.Apply(r.Context(), events.User(p.User.ID), nodeID))
}

func (s *Server) RestartDockerForSubnets(w http.ResponseWriter, r *http.Request, nodeID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.dockerNet == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return
	}
	s.dockerNetResult(w, r, s.dockerNet.Restart(r.Context(), events.User(p.User.ID), nodeID))
}

func (s *Server) dockerNetResult(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, dockernet.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		s.internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// dockerNetAttention: een Docker-netwerk in 192.168 (rood), of een herstart
// van Docker die nog wacht (oranje).
func (s *Server) dockerNetAttention(ctx context.Context) []gen.AttentionItem {
	if s.dockerNet == nil || (s.plugins != nil && !s.plugins.Enabled("docker-subnetten")) {
		return nil
	}
	var red, amber []string
	for _, n := range s.dockerNet.Notices(ctx) {
		if n.Level == "crit" {
			red = append(red, n.Text)
		} else {
			amber = append(amber, n.Text)
		}
	}
	help := ptr("Docker mag nooit een subnet in 192.168.0.0/16 geven: dan routeert de node dat deel van het LAN (VLAN's) via een bridge in plaats van via de gateway. ClusterForge zet default-address-pools in /etc/docker/daemon.json (10.200.0.0/15), ruimt ongebruikte bridges in 192.168 op en maakt gebruikte opnieuw in een vrij subnet. Docker herstart alleen als het veilig is of in het updatevenster.")
	var out []gen.AttentionItem
	if len(red) > 0 {
		out = append(out, gen.AttentionItem{Id: "docker-subnet-lan", Tone: gen.AttentionItemToneRed, Count: len(red), Href: "/docker/subnetten",
			Title: plural(len(red), "Docker-netwerk in 192.168", "Docker-netwerken in 192.168"), Detail: names(red), Help: help})
	}
	if len(amber) > 0 {
		out = append(out, gen.AttentionItem{Id: "docker-subnet-pending", Tone: gen.AttentionItemToneAmber, Count: len(amber), Href: "/docker/subnetten",
			Title: plural(len(amber), "Docker-subnetten nog niet actief", "Docker-subnetten nog niet actief"), Detail: names(amber), Help: help})
	}
	return out
}
