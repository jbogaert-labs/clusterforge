package httpapi

import (
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Jonasz1996/clusterforge/internal/drp"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// The disaster recovery plan (plugin rampenplan): how important every app
// is, how long it may be down and how much data it may lose, and for every
// kind of disaster what fails and what keeps working.

func (s *Server) drpError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *drp.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "invalid", fe.Msg)
	case errors.Is(err, drp.ErrNotFound), errors.Is(err, drp.ErrNoScenario), errors.Is(err, drp.ErrNoTarget), errors.Is(err, drp.ErrNoStorage),
		errors.Is(err, drp.ErrNoAssumption), errors.Is(err, drp.ErrNoCopy):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, drp.ErrUnavailable), errors.Is(err, drp.ErrNoWorld):
		writeError(w, http.StatusServiceUnavailable, "unavailable", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

// drpReady says whether the plan is there; without it the answer is 404.
func (s *Server) drpReady(w http.ResponseWriter) bool {
	if s.drp == nil {
		writeError(w, http.StatusNotFound, "not_found", "het rampenplan is niet beschikbaar")
		return false
	}
	return true
}

// ListDrpApps is for every signed-in user: the plan is there to be read.
func (s *Server) ListDrpApps(w http.ResponseWriter, r *http.Request) {
	if !s.drpReady(w) {
		return
	}
	v, err := s.drp.Apps(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) AcceptDrpProposals(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	v, err := s.drp.Accept(r.Context(), events.User(p.User.ID))
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SetDrpApp(w http.ResponseWriter, r *http.Request, kind string, id openapi_types.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	// Pointers: a field that is left out is not the same as zero, which
	// means no target.
	var in struct {
		Tier       *string `json:"tier"`
		RTOMinutes *int    `json:"rto_minutes"`
		RPOHours   *int    `json:"rpo_hours"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Tier == nil || in.RTOMinutes == nil || in.RPOHours == nil {
		writeError(w, http.StatusBadRequest, "invalid", "geef het belang, de hersteltijd en het dataverlies op")
		return
	}
	a, err := s.drp.Set(r.Context(), events.User(p.User.ID), kind, id, drp.Update{Tier: *in.Tier, RTOMinutes: *in.RTOMinutes, RPOHours: *in.RPOHours})
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) ResetDrpApp(w http.ResponseWriter, r *http.Request, kind string, id openapi_types.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	a, err := s.drp.Reset(r.Context(), events.User(p.User.ID), kind, id)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// ListDrpScenarios is for every signed-in user, like the plan itself.
func (s *Server) ListDrpScenarios(w http.ResponseWriter, r *http.Request) {
	if !s.drpReady(w) {
		return
	}
	v, err := s.drp.Scenarios(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// GetDrpScenario works a scenario out. It only reads, so every signed-in
// user may ask.
func (s *Server) GetDrpScenario(w http.ResponseWriter, r *http.Request, scenario string, params gen.GetDrpScenarioParams) {
	if !s.drpReady(w) {
		return
	}
	target := ""
	if params.Target != nil {
		target = *params.Target
	}
	out, err := s.drp.Scenario(r.Context(), scenario, target)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GetDrpGaps is for every signed-in user: it says nothing the backup
// overview, the test runs and the tasks do not show them.
func (s *Server) GetDrpGaps(w http.ResponseWriter, r *http.Request) {
	if !s.drpReady(w) {
		return
	}
	v, err := s.drp.Gaps(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ListDrpStorages is for every signed-in user: it names the storages the
// page Backups names too, with what was said about each.
func (s *Server) ListDrpStorages(w http.ResponseWriter, r *http.Request) {
	if !s.drpReady(w) {
		return
	}
	v, err := s.drp.Storages(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// SetDrpStorage keeps what an administrator says about a storage. Nothing
// changes on the storage itself.
func (s *Server) SetDrpStorage(w http.ResponseWriter, r *http.Request, connection openapi_types.UUID, storage string) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	// Pointers: a field that is left out would otherwise take a mark off.
	var in struct {
		Offsite   *bool `json:"offsite"`
		Immutable *bool `json:"immutable"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Offsite == nil || in.Immutable == nil {
		writeError(w, http.StatusBadRequest, "invalid", "geef op of de opslag buitenshuis staat en of ze van hieruit te wissen is")
		return
	}
	v, err := s.drp.SetStorage(r.Context(), events.User(p.User.ID), connection, storage, drp.StorageMarks{Offsite: *in.Offsite, Immutable: *in.Immutable})
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// GetDrpOffsite is for every signed-in user: it adds up the sizes the page
// Backups shows them too.
func (s *Server) GetDrpOffsite(w http.ResponseWriter, r *http.Request) {
	if !s.drpReady(w) {
		return
	}
	v, err := s.drp.Offsite(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// SetDrpOffsiteApp keeps whether an app goes along to the copy off-site.
// Nothing changes on a backup, a storage or a job.
func (s *Server) SetDrpOffsiteApp(w http.ResponseWriter, r *http.Request, kind string, id openapi_types.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	// A pointer: a field that is left out would otherwise leave the app out.
	var in struct {
		Included *bool `json:"included"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Included == nil {
		writeError(w, http.StatusBadRequest, "invalid", "geef op of de app meegaat naar de kopie buitenshuis")
		return
	}
	v, err := s.drp.SetOffsiteApp(r.Context(), events.User(p.User.ID), kind, id, *in.Included)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// SetDrpOffsiteSettings keeps how fast backups leave this site and whether
// the backups of guests outside the plan go along.
func (s *Server) SetDrpOffsiteSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	// Pointers: a field that is left out would otherwise forget the speed or
	// leave the guests outside the plan out.
	var in struct {
		UploadKbit *int  `json:"upload_kbit"`
		Others     *bool `json:"others"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.UploadKbit == nil || in.Others == nil {
		writeError(w, http.StatusBadRequest, "invalid", "geef de uploadsnelheid op en of gasten buiten het plan meegaan")
		return
	}
	v, err := s.drp.SetOffsiteSettings(r.Context(), events.User(p.User.ID), drp.OffsiteSettings{UploadKbit: *in.UploadKbit, Others: *in.Others})
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ListDrpOffsiteCopies is for every signed-in user: it names the storages
// the tab names already, and how the copy of each is set up holds no secret.
func (s *Server) ListDrpOffsiteCopies(w http.ResponseWriter, r *http.Request) {
	if !s.drpReady(w) {
		return
	}
	v, err := s.drp.Copies(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// SetDrpOffsiteCopy keeps how a backup server elsewhere fetches the backups
// of a storage. Nothing changes on a backup server, a storage or a job.
func (s *Server) SetDrpOffsiteCopy(w http.ResponseWriter, r *http.Request, connection openapi_types.UUID, storage string) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	// A field that is left out is empty or zero, and the check says which
	// of those a copy cannot do without.
	var in drp.Copy
	if !decode(w, r, &in) {
		return
	}
	v, err := s.drp.SetCopy(r.Context(), events.User(p.User.ID), connection, storage, in)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) RemoveDrpOffsiteCopy(w http.ResponseWriter, r *http.Request, connection openapi_types.UUID, storage string) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	v, err := s.drp.RemoveCopy(r.Context(), events.User(p.User.ID), connection, storage)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// GetDrpOffsiteCopyScript gives the script for the backup server elsewhere.
// It is for an administrator: only they can run it there. It is text, not
// JSON, so that nothing on the way translates or rewrites a command.
func (s *Server) GetDrpOffsiteCopyScript(w http.ResponseWriter, r *http.Request, connection openapi_types.UUID, storage string) {
	if _, ok := requireAdmin(w, r); !ok || !s.drpReady(w) {
		return
	}
	script, err := s.drp.CopyScript(r.Context(), connection, storage)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+script.File+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(script.Text))
}

// ListDrpAssumptions is for every signed-in user: the durations are part of
// every scenario they can read.
func (s *Server) ListDrpAssumptions(w http.ResponseWriter, r *http.Request) {
	if !s.drpReady(w) {
		return
	}
	v, err := s.drp.Assumptions(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// SetDrpAssumption keeps how long an administrator says a kind of work
// takes. It only changes what the plan counts with.
func (s *Server) SetDrpAssumption(w http.ResponseWriter, r *http.Request, key string) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	var in struct {
		Minutes *int `json:"minutes"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Minutes == nil {
		writeError(w, http.StatusBadRequest, "invalid", "geef de duur in minuten op")
		return
	}
	v, err := s.drp.SetAssumption(r.Context(), events.User(p.User.ID), key, *in.Minutes)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) ResetDrpAssumption(w http.ResponseWriter, r *http.Request, key string) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.drpReady(w) {
		return
	}
	v, err := s.drp.ResetAssumption(r.Context(), events.User(p.User.ID), key)
	if err != nil {
		s.drpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
