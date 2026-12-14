package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
	"github.com/Jonasz1996/clusterforge/internal/zabbixpacks"
)

// Zabbix-templates per app (plugin zabbixtemplates). De antwoorden zijn de
// structs van internal/zabbixpacks; hun JSON volgt de schema's
// ZabbixTemplate* in openapi.yaml.

func (s *Server) zabbixTemplateError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *zabbixpacks.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "invalid", fe.Msg)
	case errors.Is(err, zabbixpacks.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) GetZabbixTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	packs, ready, err := s.zabbixPacks.Overview(ctx)
	if err != nil {
		s.zabbixTemplateError(w, r, err)
		return
	}
	set, err := s.zabbixAgents.Settings(ctx)
	if err != nil {
		s.zabbixTemplateError(w, r, err)
		return
	}
	if packs == nil {
		packs = []zabbixpacks.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"packs": packs, "ready": ready, "auto_prod": set.AutoProd})
}

func (s *Server) SaveZabbixTemplate(w http.ResponseWriter, r *http.Request, key string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.ZabbixTemplateInput
	if !decode(w, r, &in) {
		return
	}
	pack := zabbixpacks.Pack{
		Key: key, Name: in.Name, Description: in.Description, Enabled: in.Enabled, TemplateYAML: in.TemplateYaml,
		ClusterTemplates: in.ClusterTemplates, UserParams: in.Userparams, Collector: in.Collector, CollectEvery: in.CollectEvery,
		Conf: in.Conf, MatchAll: in.MatchAll, MatchTemplates: in.MatchTemplates, HostGroup: in.HostGroup,
	}
	for _, f := range in.Files {
		pack.Files = append(pack.Files, zabbixpacks.File{Name: f.Name, Target: string(f.Target), Content: f.Content})
	}
	for _, c := range in.MatchClusters {
		pack.MatchClusters = append(pack.MatchClusters, uuid.UUID(c))
	}
	uid := p.User.ID
	out, err := s.zabbixPacks.Save(r.Context(), events.User(uid), &uid, pack)
	if err != nil {
		s.zabbixTemplateError(w, r, err)
		return
	}
	s.kickZabbixTemplates()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) DeleteZabbixTemplate(w http.ResponseWriter, r *http.Request, key string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if err := s.zabbixPacks.Delete(r.Context(), events.User(p.User.ID), key); err != nil {
		s.zabbixTemplateError(w, r, err)
		return
	}
	s.kickZabbixTemplates()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ApplyZabbixTemplate(w http.ResponseWriter, r *http.Request, key string) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	err := s.zabbixPacks.ApplyNow(r.Context(), events.User(p.User.ID), key)
	var fe *zabbixpacks.FieldError
	switch {
	case errors.Is(err, zabbixpacks.ErrNotFound), errors.As(err, &fe):
		s.zabbixTemplateError(w, r, err)
	case errors.Is(err, zabbixagent.ErrNotConfigured):
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
	case err != nil:
		// Import of een node faalde: de rest liep wel; toon de fout.
		writeJSON(w, http.StatusOK, gen.ZabbixTemplateApplyResult{Ok: false, Error: err.Error()})
	default:
		writeJSON(w, http.StatusOK, gen.ZabbixTemplateApplyResult{Ok: true, Error: ""})
	}
}

// kickZabbixTemplates draait meteen een ronde.
func (s *Server) kickZabbixTemplates() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.zabbixPacks.Tick(ctx, false, ""); err != nil && !errors.Is(err, zabbixagent.ErrNotConfigured) {
			s.log.Warn("ronde Zabbix-templates mislukt", "err", err)
		}
	}()
}
