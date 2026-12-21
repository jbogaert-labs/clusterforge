package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/configbackup"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Config-back-up (plugin configbackup, 8/12); de pagina is
// web/src/app/(app)/config-backup.

func (s *Server) cbError(w http.ResponseWriter, r *http.Request, err error) {
	var fe *configbackup.FieldError
	var oe *configbackup.OPNError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, "validation", fe.Msg)
	case errors.As(err, &oe):
		writeError(w, http.StatusBadGateway, "opnsense", oe.Msg)
	case errors.Is(err, configbackup.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "niet gevonden")
	case errors.Is(err, configbackup.ErrNoKey):
		writeError(w, http.StatusConflict, "no_key", err.Error())
	case errors.Is(err, agentbus.ErrAgentOffline):
		writeError(w, http.StatusConflict, "agent_offline", "de agent van deze node is offline")
	case errors.Is(err, agentbus.ErrNoAnswer):
		writeError(w, http.StatusConflict, "no_answer", "de agent antwoordde niet op tijd")
	case strings.Contains(err.Error(), "SQLSTATE"):
		s.internalError(w, r, err)
	default:
		writeError(w, http.StatusConflict, "failed", err.Error())
	}
}

func (s *Server) cbOff(w http.ResponseWriter) bool {
	if s.configBackup == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return true
	}
	return false
}

// cbConfirm: een back-up bevat alle wachtwoorden en sleutels, dus
// downloaden en terugzetten altijd met code of wachtwoord.
func (s *Server) cbConfirm(w http.ResponseWriter, r *http.Request, p auth.Principal, password, code, purpose string) bool {
	if s.confirmMissing(w, r, p, password, code, "een config-back-up bevat wachtwoorden en sleutels; geef de code van je tweestapsverificatie (of je wachtwoord)") {
		return false
	}
	return !s.authError(w, r, s.auth.Confirm(r.Context(), p, password, code, purpose))
}

func (s *Server) GetConfigBackups(w http.ResponseWriter, r *http.Request) {
	if s.cbOff(w) {
		return
	}
	v, err := s.configBackup.Overview(r.Context())
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) SetConfigBackupSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in configbackup.Settings
	if !decode(w, r, &in) {
		return
	}
	id := p.User.ID
	st, err := s.configBackup.SetSettings(r.Context(), events.User(p.User.ID), &id, in)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) SetConfigBackupNode(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in configbackup.NodeInput
	if !decode(w, r, &in) {
		return
	}
	n, err := s.configBackup.SetNode(r.Context(), events.User(p.User.ID), nodeId, in)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) RunConfigBackupNode(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	v, isNew, err := s.configBackup.BackupNode(r.Context(), events.User(p.User.ID), nodeId, "met de hand")
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": v, "new": isNew})
}

func (s *Server) ListConfigBackupNodeVersions(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID) {
	if s.cbOff(w) {
		return
	}
	vs, err := s.configBackup.Versions(r.Context(), &nodeId, nil)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": vs})
}

func (s *Server) CreateConfigBackupFirewall(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in configbackup.FirewallInput
	if !decode(w, r, &in) {
		return
	}
	f, err := s.configBackup.SaveFirewall(r.Context(), events.User(p.User.ID), nil, in)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, f)
}

func (s *Server) UpdateConfigBackupFirewall(w http.ResponseWriter, r *http.Request, firewallId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in configbackup.FirewallInput
	if !decode(w, r, &in) {
		return
	}
	f, err := s.configBackup.SaveFirewall(r.Context(), events.User(p.User.ID), &firewallId, in)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) DeleteConfigBackupFirewall(w http.ResponseWriter, r *http.Request, firewallId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	if err := s.configBackup.DeleteFirewall(r.Context(), events.User(p.User.ID), firewallId); err != nil {
		s.cbError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) RunConfigBackupFirewall(w http.ResponseWriter, r *http.Request, firewallId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	v, isNew, err := s.configBackup.BackupOPN(r.Context(), events.User(p.User.ID), firewallId, "met de hand")
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": v, "new": isNew})
}

func (s *Server) ListConfigBackupFirewallVersions(w http.ResponseWriter, r *http.Request, firewallId uuid.UUID) {
	if s.cbOff(w) {
		return
	}
	vs, err := s.configBackup.Versions(r.Context(), nil, &firewallId)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": vs})
}

func (s *Server) GetConfigBackupFirewallHistory(w http.ResponseWriter, r *http.Request, firewallId uuid.UUID) {
	if _, ok := requireAdmin(w, r); !ok || s.cbOff(w) {
		return
	}
	items, err := s.configBackup.History(r.Context(), firewallId)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) ImportConfigBackupFirewall(w http.ResponseWriter, r *http.Request, firewallId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in struct {
		Data           string `json:"data"`
		ExportPassword string `json:"export_password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 60<<20)
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Data) == "" {
		writeError(w, http.StatusBadRequest, "validation", "kies een config.xml of een versleutelde export")
		return
	}
	v, isNew, err := s.configBackup.ImportOPN(r.Context(), events.User(p.User.ID), firewallId, []byte(in.Data), in.ExportPassword)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": v, "new": isNew})
}

func (s *Server) GetConfigBackupVersion(w http.ResponseWriter, r *http.Request, versionId uuid.UUID) {
	if s.cbOff(w) {
		return
	}
	v, err := s.configBackup.Version(r.Context(), versionId)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) PinConfigBackupVersion(w http.ResponseWriter, r *http.Request, versionId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in struct {
		Pinned bool   `json:"pinned"`
		Note   string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	v, err := s.configBackup.Pin(r.Context(), events.User(p.User.ID), versionId, in.Pinned, in.Note)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) DiffConfigBackupVersion(w http.ResponseWriter, r *http.Request, versionId uuid.UUID, params gen.DiffConfigBackupVersionParams) {
	if s.cbOff(w) {
		return
	}
	v, err := s.configBackup.Diff(r.Context(), versionId, params.Against)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	// A viewer sees which files changed and how many lines, never the
	// content: for the first version of a node the "difference" is every
	// file in full (security review CF-01).
	if p, _ := principalFrom(r.Context()); p.User.Role != store.UserRoleAdmin {
		v = configbackup.WithoutContent(v)
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) GetConfigBackupFile(w http.ResponseWriter, r *http.Request, versionId uuid.UUID, params gen.GetConfigBackupFileParams) {
	if _, ok := requireAdmin(w, r); !ok || s.cbOff(w) {
		return
	}
	if params.Path == nil || *params.Path == "" {
		writeError(w, http.StatusBadRequest, "validation", "geef het pad")
		return
	}
	v, err := s.configBackup.File(r.Context(), versionId, *params.Path)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) DownloadConfigBackupVersion(w http.ResponseWriter, r *http.Request, versionId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in struct {
		opnConfirmInput
		// ExportPassword versleutelt een config.xml zoals OPNsense zelf.
		ExportPassword string `json:"export_password"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !s.cbConfirm(w, r, p, in.Password, in.TotpCode, "configbackup_download") {
		return
	}
	name, ctype, data, err := s.configBackup.Download(r.Context(), events.User(p.User.ID), versionId, in.ExportPassword)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) RestoreConfigBackupVersion(w http.ResponseWriter, r *http.Request, versionId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in struct {
		opnConfirmInput
		// Paths: de bestanden (node).
		Paths []string `json:"paths"`
		// Via bij OPNsense: api (uit de eigen geschiedenis) of web
		// (volledig, met gebruiker en wachtwoord van de webinterface).
		Via         string `json:"via"`
		Reboot      bool   `json:"reboot"`
		WebUser     string `json:"web_user"`
		WebPassword string `json:"web_password"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !s.cbConfirm(w, r, p, in.Password, in.TotpCode, "configbackup_restore") {
		return
	}
	v, err := s.configBackup.Version(r.Context(), versionId)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	actor := events.User(p.User.ID)
	var res configbackup.RestoreResult
	switch {
	case v.NodeID != nil:
		res, err = s.configBackup.RestoreNode(r.Context(), actor, versionId, in.Paths)
	case in.Via == "api":
		res, err = s.configBackup.RestoreOPNHistory(r.Context(), actor, versionId, in.Reboot)
	case in.Via == "web":
		res, err = s.configBackup.RestoreOPNWeb(r.Context(), actor, versionId, in.WebUser, in.WebPassword, in.Reboot)
	default:
		writeError(w, http.StatusBadRequest, "validation", "kies via api of via web")
		return
	}
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- configbestanden beheren (plugin configbestanden, 8/12) -------------

func (s *Server) GetConfigFiles(w http.ResponseWriter, r *http.Request) {
	if s.cbOff(w) {
		return
	}
	cs, err := s.configBackup.FilesOverview(r.Context())
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clusters": cs})
}

func (s *Server) GetConfigFile(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID, params gen.GetConfigFileParams) {
	if s.cbOff(w) {
		return
	}
	p, _ := principalFrom(r.Context())
	d, err := s.configBackup.FileDetail(r.Context(), nodeId, params.Path, p.User.Role == store.UserRoleAdmin)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) DiffConfigFile(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID, params gen.DiffConfigFileParams) {
	// The content of a node file, read live as root: administrators only,
	// like the single-file view (security review CF-01).
	if _, ok := requireAdmin(w, r); !ok || s.cbOff(w) {
		return
	}
	from, to := "", "live"
	if params.From != nil {
		from = *params.From
	}
	if params.To != nil {
		to = *params.To
	}
	d, err := s.configBackup.FileDiff(r.Context(), nodeId, params.Path, from, to)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) CompareConfigFile(w http.ResponseWriter, r *http.Request, params gen.CompareConfigFileParams) {
	// The content of a node file, read live as root: administrators only,
	// like the single-file view (security review CF-01).
	if _, ok := requireAdmin(w, r); !ok || s.cbOff(w) {
		return
	}
	d, err := s.configBackup.CompareNodes(r.Context(), params.Path, params.A, params.B)
	if err != nil {
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) WriteConfigFile(w http.ResponseWriter, r *http.Request, nodeId uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || s.cbOff(w) {
		return
	}
	var in struct {
		configbackup.WriteInput
		opnConfirmInput
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if !decode(w, r, &in) {
		return
	}
	if !s.cbConfirm(w, r, p, in.Password, in.TotpCode, "configfile_write") {
		return
	}
	j, err := s.configBackup.StartWrite(r.Context(), events.User(p.User.ID), nodeId, in.WriteInput)
	if err != nil {
		var be jobs.BusyError
		if errors.As(err, &be) {
			writeError(w, http.StatusConflict, "busy", be.Error())
			return
		}
		s.cbError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}
