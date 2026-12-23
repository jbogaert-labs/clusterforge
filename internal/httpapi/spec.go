package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/gitops"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/precopy"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// De spec van een cluster uit een template wijzigen in de webinterface, met
// hetzelfde plan, dezelfde revisies en dezelfde uitrol als een wijziging
// uit Git.

func (s *Server) GetClusterSpecEdit(w http.ResponseWriter, r *http.Request, id uuid.UUID, params gen.GetClusterSpecEditParams) {
	f, err := s.git.EditForm(r.Context(), id, deref(params.Version))
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	out := gen.SpecEditForm{Template: f.Template, Version: f.Version, Versions: f.Versions, Params: []gen.SpecEditParam{}, Blocked: f.Blocked}
	if f.PreUpdate != "" {
		out.PreUpdate = &f.PreUpdate
	}
	for _, p := range f.Params {
		v := nullable.NewNullNullable[any]()
		if p.Value != nil {
			v = nullable.NewNullableWithValue(p.Value)
		}
		out.Params = append(out.Params, gen.SpecEditParam{Param: toAPIParam(p.Param), Value: v, Locked: p.Locked})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) PlanClusterSpec(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	var in gen.SpecEditInput
	if !decode(w, r, &in) {
		return
	}
	e := gitops.Edit{Version: deref(in.Version), Params: in.Params, AcceptMovedTags: deref(in.AcceptMovedTags)}
	if in.Offline != nil {
		e.Offline = string(*in.Offline)
	}
	ep, err := s.git.PlanEdit(r.Context(), id, e)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	// Het plan gaat via JSON naar het API-type; de velden heten gelijk.
	raw, err := json.Marshal(ep.Plan)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var plan gen.GitPlan
	if err := json.Unmarshal(raw, &plan); err != nil {
		s.internalError(w, r, err)
		return
	}
	snap := true
	if err := s.pool.QueryRow(r.Context(), `SELECT apply_snapshot FROM clusters WHERE id = $1`, id).Scan(&snap); err != nil {
		s.internalError(w, r, err)
		return
	}
	out := gen.SpecEditPlan{
		Plan: plan, Hash: ep.Hash, NeedsConfirmation: ep.Prod, FullApply: ep.All, Blocked: ep.Blocked, BlockedCode: ep.BlockedCode,
		Snapshot: &snap,
	}
	if len(ep.Offline) > 0 {
		off := make([]gen.SpecEditOfflineNode, 0, len(ep.Offline))
		for _, o := range ep.Offline {
			off = append(off, gen.SpecEditOfflineNode{NodeId: o.NodeID, Hostname: o.Hostname, CanStart: o.CanStart})
		}
		out.OfflineNodes = &off
	}
	if len(ep.MovedTags) > 0 {
		mv := make([]gen.SpecMovedTag, 0, len(ep.MovedTags))
		for _, m := range ep.MovedTags {
			mv = append(mv, gen.SpecMovedTag{Param: m.Param, Repo: m.Repo, Tag: m.Tag, Was: m.Was, Now: m.Now})
		}
		out.MovedTags = &mv
	}
	if s.precopyOn() {
		var tpl *templates.Template
		if s.deploy != nil && s.deploy.Templates != nil {
			tpl, _ = s.deploy.Templates.Get(ep.Plan.Template.Name, ep.Plan.Template.To)
		}
		a, err := s.precopy.Assess(r.Context(), id, precopy.ChangeOf(ep.Plan, tpl))
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out.Precopy = toAPIPreCopyAdvice(a)
	}
	writeJSON(w, http.StatusOK, out)
}

// SetClusterApplySnapshot zet de snapshot vóór Toepassen aan of uit
// (backlog 278).
func (s *Server) SetClusterApplySnapshot(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SetClusterApplySnapshotJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	tag, err := s.pool.Exec(ctx, `UPDATE clusters SET apply_snapshot = $2 WHERE id = $1`, id, in.Enabled)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "not_found", "cluster niet gevonden")
		return
	}
	_ = s.ev.Write(ctx, nil, events.Event{Actor: events.User(p.User.ID), SubjectType: "cluster", SubjectID: id.String(), ClusterID: &id,
		Action: "cluster.apply_snapshot_set", Payload: map[string]any{"enabled": in.Enabled}})
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": in.Enabled})
}

func (s *Server) ApplyClusterSpec(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SpecApplyInput
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	c, err := s.q.GetCluster(ctx, id)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	if !s.confirmProd(w, r, p, c.Environment == store.EnvironmentProd, c.Slug, in.Confirm, "de specificatie wijzigen") {
		return
	}
	e := gitops.Edit{Version: deref(in.Version), Params: in.Params, AcceptMovedTags: deref(in.AcceptMovedTags)}
	if in.Offline != nil {
		e.Offline = string(*in.Offline)
	}
	if s.precopyOn() {
		e.PreSnapshot, e.PreDump = in.PreSnapshot, in.PreDump
	}
	a, err := s.git.ApplyEdit(ctx, events.User(p.User.ID), id, e, in.Hash, deref(in.ServerUrl))
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	out := gen.SpecApplied{Revision: int(a.Revision), Job: nullable.NewNullNullable[gen.Job]()}
	status := http.StatusOK
	if a.Job != nil {
		out.Job = nullable.NewNullableWithValue(toAPIJob(*a.Job, &p.User.Username))
		status = http.StatusAccepted
	}
	writeJSON(w, status, out)
}
