package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/aiverslag"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// AI-verslag via de agent (fase 38). De antwoorden zijn de structs van
// internal/aiverslag; ze staan als Aiv* in openapi.yaml.

func (s *Server) aivError(w http.ResponseWriter, err error) {
	var ve aiverslag.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.Is(err, aiverslag.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.log.Warn("AI-verslag", "err", err)
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
	}
}

func (s *Server) ListAiverslag(w http.ResponseWriter, r *http.Request) {
	list, err := s.aiverslag.Instances(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list, "protocol": protocol.AIVSince})
}

// GetAiverslagSummary geeft de laatste achtergrondronde (SOC-pagina, M3).
func (s *Server) GetAiverslagSummary(w http.ResponseWriter, r *http.Request) {
	sums := s.aiverslag.Cached()
	if sums == nil {
		sums = []aiverslag.Summary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sums})
}

func (s *Server) GetAiverslagOverview(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	o, err := s.aiverslag.Overview(r.Context(), id)
	if err != nil {
		s.aivError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

// GetAiverslagApi leest een pad: ?path=/api/…&andere=parameters.
func (s *Server) GetAiverslagApi(w http.ResponseWriter, r *http.Request, id uuid.UUID, p gen.GetAiverslagApiParams) {
	q := r.URL.Query()
	params := map[string]string{}
	for k, v := range q {
		if k != "path" && len(v) > 0 {
			params[k] = v[0]
		}
	}
	data, err := s.aiverslag.Get(r.Context(), id, p.Path, params)
	if err != nil {
		s.aivError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func (s *Server) CallAiverslag(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in aiverslag.Call
	if !decode(w, r, &in) {
		return
	}
	prep, err := s.aiverslag.Prepare(r.Context(), id, in)
	if err != nil {
		s.aivError(w, err)
		return
	}
	if prep.Rule.Firewall && s.needs2FA(r.Context(), p) {
		writeError(w, http.StatusForbidden, "totp_required", "een fix van AI-verslag verandert de firewall; dat kan alleen een beheerder met tweestapsverificatie (zet die aan bij Instellingen)")
		return
	}
	if prep.Rule.Direct {
		data, err := s.aiverslag.CallNow(r.Context(), events.User(p.User.ID), prep)
		if err != nil {
			s.aivError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": data})
		return
	}
	j, err := s.aiverslag.StartCall(r.Context(), events.User(p.User.ID), prep)
	if err != nil {
		s.aivError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}

// InstallAiverslagExt installeert of werkt de koppeling ext56 in AI-verslag bij (M4).
func (s *Server) InstallAiverslagExt(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	j, err := s.aiverslag.StartInstall(r.Context(), events.User(p.User.ID), id)
	if err != nil {
		s.aivError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}
