package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Monitoring plugin (plan 20/12): templates, items, triggers, links, hosts
// and problems. The pages are web/src/app/(app)/monitor. The plugin
// middleware already answers 404 plugin_off when the plugin is off.

func (s *Server) monitorError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *monitor.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.As(err, new(*monitor.StaleError)):
		writeError(w, http.StatusConflict, "changed", err.Error())
	case errors.Is(err, monitor.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "niet gevonden")
	case errors.Is(err, monitor.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "die naam of sleutel bestaat al")
	case errors.As(err, new(*monitor.RemedyBusyError)):
		writeError(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, monitor.ErrBuiltin):
		writeError(w, http.StatusConflict, "builtin", err.Error())
	case errors.Is(err, monitor.ErrBusy):
		w.Header().Set("Retry-After", "10")
		writeError(w, http.StatusTooManyRequests, "busy", "er lopen al te veel zware opvragingen tegelijk; probeer het zo opnieuw")
	default:
		s.internalError(w, r, err)
	}
}

// monitorReady answers 404 when the service is not there (tests, old setup).
func (s *Server) monitorReady(w http.ResponseWriter) bool {
	if s.monitor == nil {
		writeError(w, http.StatusNotFound, "not_found", "niet beschikbaar")
		return false
	}
	return true
}

// monitorAdmin is monitorReady plus an admin check; it gives the actor.
func (s *Server) monitorAdmin(w http.ResponseWriter, r *http.Request) (events.Actor, bool) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.monitorReady(w) {
		return events.Actor{}, false
	}
	return events.User(p.User.ID), true
}

// monitorScope gives the hosts the caller may see: nil (everything) for an
// administrator, the host-group limit of a read-only user otherwise.
func (s *Server) monitorScope(r *http.Request) (*monitor.Scope, error) {
	p, _ := principalFrom(r.Context())
	return s.monitorScopeOf(r.Context(), p)
}

// monitorScopeOf is monitorScope for a caller.
func (s *Server) monitorScopeOf(ctx context.Context, p auth.Principal) (*monitor.Scope, error) {
	if s.monitor == nil || p.User.Role == store.UserRoleAdmin {
		return nil, nil
	}
	return s.monitor.ScopeFor(ctx, p.User.ID)
}

// monitorOutside says which lines of the log are about monitoring outside
// the host-group limit of the caller; nil without a limit.
func (s *Server) monitorOutside(ctx context.Context) (func(audit.Entry) bool, error) {
	p, _ := principalFrom(ctx)
	sc, err := s.monitorScopeOf(ctx, p)
	if err != nil || !sc.Restricted() {
		return nil, err
	}
	hosts, err := s.monitor.HostsIn(ctx, sc)
	if err != nil {
		return nil, err
	}
	inside := map[string]bool{}
	for _, id := range sc.ClusterIDs {
		inside[id.String()] = true
	}
	for _, h := range hosts {
		inside[h.ID.String()] = true
	}
	return func(e audit.Entry) bool {
		host, _ := e.Payload["host_id"].(string)
		return monitorEvent(e.Action) && !inside[host] && (e.Cluster == nil || !inside[e.Cluster.ID])
	}, nil
}

// monitorEvent reports whether an event comes from the monitoring.
func monitorEvent(action string) bool { return strings.HasPrefix(action, "monitor.") }

// monitorUnrestricted is monitorReady for views that cannot be filtered
// by host group (logs, dashboards, services, network, noise, settings,
// actions, remedies, proxies, maintenance, mutes, reports): a read-only user
// with a host-group limit gets 403 instead of every host (security review
// CF-13).
func (s *Server) monitorUnrestricted(w http.ResponseWriter, r *http.Request) bool {
	if !s.monitorReady(w) {
		return false
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return false
	}
	if sc.Restricted() {
		writeError(w, http.StatusForbidden, "forbidden", "niet beschikbaar met een beperking tot hostgroepen; vraag een beheerder")
		return false
	}
	return true
}

// monitorHostVisible is monitorReady plus the host-group check for one
// host; a host outside the limit answers 404.
func (s *Server) monitorHostVisible(w http.ResponseWriter, r *http.Request, id uuid.UUID) bool {
	if !s.monitorReady(w) {
		return false
	}
	sc, err := s.monitorScope(r)
	if err == nil {
		err = s.monitor.HostAllowed(r.Context(), sc, id)
	}
	if err != nil {
		s.monitorError(w, r, err)
		return false
	}
	return true
}

// monitorProblemVisible is the same check for one problem.
func (s *Server) monitorProblemVisible(w http.ResponseWriter, r *http.Request, id uuid.UUID) bool {
	if !s.monitorReady(w) {
		return false
	}
	sc, err := s.monitorScope(r)
	if err == nil && sc.Restricted() {
		err = s.monitor.ProblemAllowed(r.Context(), sc, id)
	}
	if err != nil {
		s.monitorError(w, r, err)
		return false
	}
	return true
}

func (s *Server) monitorWrite(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	if v == nil {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, status, maskMonitor(v))
}

// maskMonitor takes secret macro values and item credentials out of what
// goes to the browser.
func maskMonitor(v any) any {
	switch x := v.(type) {
	case monitor.Host:
		return x.Masked()
	case []monitor.Host:
		out := make([]monitor.Host, len(x))
		for i, h := range x {
			out[i] = h.Masked()
		}
		return out
	case monitor.Template:
		return x.Masked()
	case []monitor.Template:
		out := make([]monitor.Template, len(x))
		for i, t := range x {
			out[i] = t.Masked()
		}
		return out
	case monitor.TemplateDetail:
		return x.Masked()
	case monitor.Item:
		return x.Masked()
	case monitor.DiscoveryRule:
		return x.Masked()
	case []monitor.DiscoveryRule:
		out := make([]monitor.DiscoveryRule, len(x))
		for i, r := range x {
			out[i] = r.Masked()
		}
		return out
	case monitor.Device:
		x.Host = x.Host.Masked()
		return x
	case monitor.SubnetRule:
		return x.Masked()
	case []monitor.SubnetRule:
		out := make([]monitor.SubnetRule, len(x))
		for i, r := range x {
			out[i] = r.Masked()
		}
		return out
	}
	return v
}

func (s *Server) ListMonitorTemplates(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.ListTemplates(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorTemplate(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TemplateInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateTemplate(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) GetMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.GetTemplate(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) UpdateMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TemplateInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateTemplate(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteTemplate(r.Context(), actor, id))
}

func (s *Server) CreateMonitorItem(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ItemInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateItem(r.Context(), actor, templateID, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorItem(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.ItemInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateItem(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorItem(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteItem(r.Context(), actor, id))
}

func (s *Server) CreateMonitorTrigger(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TriggerInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateTrigger(r.Context(), actor, templateID, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorTrigger(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.TriggerInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateTrigger(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorTrigger(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteTrigger(r.Context(), actor, id))
}

func (s *Server) CreateMonitorLink(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.LinkInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateLink(r.Context(), actor, templateID, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

// LinkMonitorDefaults links the shipped templates to their kind of node.
func (s *Server) LinkMonitorDefaults(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.LinkDefaults(r.Context(), actor)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorLink(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteLink(r.Context(), actor, id))
}

func (s *Server) ListMonitorHosts(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.HostsIn(r.Context(), sc)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorHost(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.HostInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateHost(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorHost(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.HostInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateHost(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorHost(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteHost(r.Context(), actor, id))
}

func (s *Server) ListMonitorProblems(w http.ResponseWriter, r *http.Request, params gen.ListMonitorProblemsParams) {
	if !s.monitorReady(w) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.ProblemsIn(r.Context(), sc, params.Resolved != nil && *params.Resolved, 0)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CheckMonitorHost(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	_, ok := s.monitorAdmin(w, r)
	var in struct {
		Key string `json:"key"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.Check(r.Context(), id, in.Key)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorProxies(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.ListProxies(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorProxy(w http.ResponseWriter, r *http.Request, name string) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteProxy(r.Context(), actor, name))
}

// AckMonitorProblem is open to administrators, and to read-only users whose
// host-group access allows acknowledging (and only for problems of their
// hosts).
func (s *Server) AckMonitorProblem(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorReady(w) {
		return
	}
	p, _ := principalFrom(r.Context())
	if p.User.Role != store.UserRoleAdmin {
		sc, err := s.monitor.ScopeFor(r.Context(), p.User.ID)
		if err != nil {
			s.monitorError(w, r, err)
			return
		}
		if sc == nil || !sc.CanAck {
			writeError(w, http.StatusForbidden, "forbidden", "alleen voor beheerders")
			return
		}
		if err := s.monitor.ProblemAllowed(r.Context(), sc, id); err != nil {
			s.monitorError(w, r, err)
			return
		}
	}
	var in struct {
		Message string `json:"message"`
		Close   bool   `json:"close"`
	}
	if !decode(w, r, &in) {
		return
	}
	uid := p.User.ID
	v, err := s.monitor.AckProblem(r.Context(), events.User(uid), &uid, p.User.Username, id, in.Message, in.Close)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorHostValues(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorHostVisible(w, r, id) {
		return
	}
	v, err := s.monitor.LatestValues(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorSettings(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Settings(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) PutMonitorSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.Settings
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveSettings(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorMutes(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.ListMutes(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorMute(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.monitorReady(w) {
		return
	}
	var in monitor.MuteInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateMute(r.Context(), events.User(p.User.ID), p.User.Username, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) DeleteMonitorMute(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteMute(r.Context(), actor, id))
}

func (s *Server) GetMonitorNoise(w http.ResponseWriter, r *http.Request, params gen.GetMonitorNoiseParams) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	days := 7
	if params.Days != nil {
		days = *params.Days
	}
	v, err := s.monitor.Noise(r.Context(), days)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorImportPacks(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, monitor.Packs())
}

// maxImportBody leaves room for a 4 MiB export with JSON escaping.
const maxImportBody = 6 << 20

func (s *Server) ImportMonitorTemplates(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	allowSlowUpload(w)
	var in monitor.ImportInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxImportBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "ongeldige JSON: "+err.Error())
		return
	}
	if len(in.Content) > 4<<20 {
		writeError(w, http.StatusBadRequest, "invalid", "de export is te groot (hoogstens 4 MB)")
		return
	}
	rep, err := s.monitor.Import(r.Context(), actor, in)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) TestMonitorTemplate(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	_, ok := s.monitorAdmin(w, r)
	var in struct {
		HostID uuid.UUID `json:"host_id"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	run, err := s.monitor.TestTemplate(r.Context(), id, in.HostID)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) ListMonitorBuiltinKeys(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, monitor.BuiltinKeys())
}

// GetMonitorFirewallLogs searches the firewall logs on the proxies (plugin
// firewall-logs; the middleware answers 404 when it is off).
func (s *Server) GetMonitorFirewallLogs(w http.ResponseWriter, r *http.Request, params gen.GetMonitorFirewallLogsParams) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	q := monitor.FirewallQuery{Src: str(params.Src), Dst: str(params.Dst), Port: str(params.Port),
		Interface: str(params.Interface), Host: str(params.Host)}
	if params.Window != nil {
		q.Window = string(*params.Window)
	}
	if params.Action != nil {
		q.Action = string(*params.Action)
	}
	if params.Limit != nil {
		q.Limit = *params.Limit
	}
	v, err := s.monitor.FirewallLogs(r.Context(), q)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// Network discovery (plugin network-discovery).

func (s *Server) GetMonitorNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Network(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ScanMonitorNetwork(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.ScanNetwork(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) AcceptMonitorNetworkDevices(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Firewall string `json:"firewall"`
	}
	if !decode(w, r, &in) {
		return
	}
	n, err := s.monitor.AcceptNetDevices(r.Context(), actor, in.Firewall)
	s.monitorWrite(w, r, http.StatusOK, map[string]int{"accepted": n}, err)
}

func (s *Server) PutMonitorNetworkSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.NetSettings
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveNetSettings(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) UpdateMonitorNetworkDevice(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.NetDeviceInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveNetDevice(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorNetworkDevice(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteNetDevice(r.Context(), actor, id))
}

// Stored logs (plugin monitoring-logs).

func (s *Server) SearchMonitorLogs(w http.ResponseWriter, r *http.Request, params gen.SearchMonitorLogsParams) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	q := monitor.LogSearch{NodeID: params.NodeId, ClusterID: params.ClusterId}
	if params.Query != nil {
		q.Query = *params.Query
	}
	if params.Window != nil {
		q.Window = string(*params.Window)
	}
	if params.Level != nil {
		q.Level = string(*params.Level)
	}
	if params.Limit != nil {
		q.Limit = *params.Limit
	}
	v, err := s.monitor.SearchLogs(r.Context(), q)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorProblemLogs(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorProblemVisible(w, r, id) {
		return
	}
	v, err := s.monitor.ProblemLogs(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorLogRules(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.LogRules(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorLogRule(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.LogRuleInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveLogRule(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorLogRule(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.LogRuleInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveLogRule(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorLogRule(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteLogRule(r.Context(), actor, id))
}

func (s *Server) GetMonitorHostGraph(w http.ResponseWriter, r *http.Request, id uuid.UUID, p gen.GetMonitorHostGraphParams) {
	if !s.monitorHostVisible(w, r, id) {
		return
	}
	rng := "1d"
	if p.Range != nil {
		rng = string(*p.Range)
	}
	v, err := s.monitor.HostGraph(r.Context(), id, p.Key, rng, time.Now())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorRemedies(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Remedies(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorRemedy(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.RemedyInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveRemedy(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorRemedy(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.RemedyInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveRemedy(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorRemedy(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteRemedy(r.Context(), actor, id))
}

func (s *Server) ResumeMonitorRemedy(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.ResumeRemedy(r.Context(), actor, id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorRemedyRuns(w http.ResponseWriter, r *http.Request, p gen.ListMonitorRemedyRunsParams) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	limit := 0
	if p.Limit != nil {
		limit = *p.Limit
	}
	v, err := s.monitor.RemedyRuns(r.Context(), limit)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorProblemRemedy(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorProblemVisible(w, r, id) {
		return
	}
	v, err := s.monitor.ProblemRemedy(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) StartMonitorProblemRemedy(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.monitorReady(w) {
		return
	}
	var in struct {
		WithoutSnapshot bool `json:"without_snapshot"`
	}
	if !decode(w, r, &in) {
		return
	}
	uid := p.User.ID
	v, err := s.monitor.StartRemedy(r.Context(), events.User(uid), &uid, id, in.WithoutSnapshot)
	s.monitorWrite(w, r, http.StatusAccepted, v, err)
}

func (s *Server) GetMonitorHealth(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.Health(r.Context())
	if sc.Restricted() {
		// As on /monitor/proxies: a proxy is not of one host group.
		v.Proxies = []monitor.Proxy{}
	}
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorDiscoveryRules(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.ListDiscoveryRules(r.Context(), templateID)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorDiscoveryRule(w http.ResponseWriter, r *http.Request, templateID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.DiscoveryRuleInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CreateDiscoveryRule(r.Context(), actor, templateID, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorDiscoveryRule(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.DiscoveryRuleInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.UpdateDiscoveryRule(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorDiscoveryRule(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteDiscoveryRule(r.Context(), actor, id))
}

func (s *Server) GetMonitorHostDiscovery(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorHostVisible(w, r, id) {
		return
	}
	v, err := s.monitor.HostDiscovery(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) RunMonitorHostDiscovery(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	s.monitor.RunDiscoveryNow(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ListMonitorActions(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Actions(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorAction(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.ActionInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveAction(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorAction(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.ActionInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveAction(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorAction(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteAction(r.Context(), actor, id))
}

func (s *Server) TestMonitorProblemActions(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.TestActions(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) MigrateMonitorFromZabbix(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.MigrateInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.MigrateFromZabbix(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ImportMonitorFromNagios(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.NagiosInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.ImportNagios(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CompareMonitorWithZabbix(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	var in monitor.HostSelection
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.CompareWithZabbix(r.Context(), in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) SwitchMonitorHosts(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.SwitchInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SwitchHosts(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorDashboards(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Dashboards(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) QueryMonitorDashboard(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	var in monitor.DashQueryInput
	if !decode(w, r, &in) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.DashboardQuery(r.Context(), sc, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorDashboard(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Dashboard(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorDashboard(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.DashboardInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveDashboard(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorDashboard(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.DashboardInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveDashboard(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorDashboard(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteDashboard(r.Context(), actor, id))
}

func (s *Server) ListMonitorMaintenances(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Maintenances(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorMaintenance(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Maintenance(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorMaintenance(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.MaintenanceInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveMaintenance(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorMaintenance(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.MaintenanceInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveMaintenance(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorMaintenance(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteMaintenance(r.Context(), actor, id))
}

func (s *Server) ListMonitorServices(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Services(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorService(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.MonServiceByID(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorService(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.MonServiceInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveMonService(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorService(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.MonServiceInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveMonService(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorService(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteMonService(r.Context(), actor, id))
}

func (s *Server) GetMonitorServiceSLA(w http.ResponseWriter, r *http.Request, id uuid.UUID, params gen.GetMonitorServiceSLAParams) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	days := 30
	if params.Days != nil {
		days = *params.Days
	}
	v, err := s.monitor.ServiceSLA(r.Context(), id, days)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorAccess(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.ListAccess(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) PutMonitorAccess(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.UserAccessInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveAccess(r.Context(), actor, userID, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMyMonitorAccess(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	p, _ := principalFrom(r.Context())
	out := map[string]bool{"restricted": false, "can_ack": p.User.Role == store.UserRoleAdmin}
	if !out["can_ack"] {
		sc, err := s.monitor.ScopeFor(r.Context(), p.User.ID)
		if err != nil {
			s.monitorError(w, r, err)
			return
		}
		out["restricted"], out["can_ack"] = sc.Restricted(), sc != nil && sc.CanAck
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) ListMonitorMaps(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	v, err := s.monitor.Maps(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorMap(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.monitorReady(w) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.Map(r.Context(), id, sc)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorMap(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.MapInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveMap(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) GenerateMonitorMap(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.MapGenerateInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.GenerateMap(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorMap(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.MapInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveMap(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorMap(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteMap(r.Context(), actor, id))
}

func (s *Server) ListMonitorInventory(w http.ResponseWriter, r *http.Request) {
	if !s.monitorReady(w) {
		return
	}
	sc, err := s.monitorScope(r)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	hosts, err := s.monitor.Inventory(r.Context(), sc)
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"fields": monitor.InventoryFields, "hosts": hosts})
}

func (s *Server) PutMonitorHostInventory(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.InventoryInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveInventory(r.Context(), actor, id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

// reportFilter turns the query of a report into a filter.
func reportFilter(days *int, from, to *time.Time, minSev *int, tag *string, limit *int) (monitor.ReportFilter, error) {
	f := monitor.ReportFilter{To: time.Now(), MinSeverity: 2}
	if to != nil {
		f.To = *to
	}
	d := 7
	if days != nil {
		d = *days
	}
	if d < 1 || d > 365 {
		return f, &monitor.ValidationError{Msg: "periode moet tussen 1 en 365 dagen liggen"}
	}
	f.From = f.To.AddDate(0, 0, -d)
	if from != nil {
		f.From = *from
	}
	if !f.From.Before(f.To) || f.To.Sub(f.From) > 366*24*time.Hour {
		return f, &monitor.ValidationError{Msg: "kies een periode van hoogstens een jaar met het begin voor het einde"}
	}
	if minSev != nil {
		f.MinSeverity = *minSev
	}
	if tag != nil && strings.TrimSpace(*tag) != "" {
		name, value, _ := strings.Cut(strings.TrimSpace(*tag), "=")
		f.HostTags = []monitor.Tag{{Tag: name, Value: value}}
	}
	if limit != nil {
		f.Limit = *limit
	}
	return f, nil
}

func (s *Server) GetMonitorAvailabilityReport(w http.ResponseWriter, r *http.Request, p gen.GetMonitorAvailabilityReportParams) {
	if !s.monitorReady(w) {
		return
	}
	f, err := reportFilter(p.Days, p.From, p.To, p.MinSeverity, p.Tag, p.Limit)
	var sc *monitor.Scope
	if err == nil {
		sc, err = s.monitorScope(r)
	}
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.AvailabilityReport(r.Context(), f, sc)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) GetMonitorTopReport(w http.ResponseWriter, r *http.Request, p gen.GetMonitorTopReportParams) {
	if !s.monitorReady(w) {
		return
	}
	f, err := reportFilter(p.Days, p.From, p.To, p.MinSeverity, p.Tag, p.Limit)
	var sc *monitor.Scope
	if err == nil {
		sc, err = s.monitorScope(r)
	}
	if err != nil {
		s.monitorError(w, r, err)
		return
	}
	v, err := s.monitor.TopReport(r.Context(), f, sc)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorScheduledReports(w http.ResponseWriter, r *http.Request) {
	if !s.monitorUnrestricted(w, r) {
		return
	}
	v, err := s.monitor.Reports(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) CreateMonitorScheduledReport(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.MonReportInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveReport(r.Context(), actor, nil, in)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) UpdateMonitorScheduledReport(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	var in monitor.MonReportInput
	if !ok || !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveReport(r.Context(), actor, &id, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) DeleteMonitorScheduledReport(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.DeleteReport(r.Context(), actor, id))
}

func (s *Server) SendMonitorScheduledReport(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.SendReportNow(r.Context(), id))
}

func (s *Server) ListMonitorProxyKeys(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.ListProxyKeys(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ApproveMonitorProxyKey(w http.ResponseWriter, r *http.Request, name string) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in gen.MonProxyKeyApproval
	if !decode(w, r, &in) {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.ApproveProxyKey(r.Context(), actor, name, in.Nkey))
}

func (s *Server) RevokeMonitorProxyKey(w http.ResponseWriter, r *http.Request, name string) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.RevokeProxyKey(r.Context(), actor, name))
}

func (s *Server) DeleteMonitorProxyKey(w http.ResponseWriter, r *http.Request, name string) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.ForgetProxyKey(r.Context(), actor, name))
}

func (s *Server) GetMonitorProxySecurity(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.ProxySecuritySettings(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) PutMonitorProxySecurity(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in monitor.ProxySecurity
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveProxySecurity(r.Context(), actor, in)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) ListMonitorSSHHostKeys(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.ListSSHHostKeys(r.Context())
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) TrustMonitorSSHHostKey(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in gen.MonSSHHostKeyTrust
	if !decode(w, r, &in) {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.TrustSSHHostKey(r.Context(), actor, in.Target, in.Fingerprint))
}

func (s *Server) ForgetMonitorSSHHostKey(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in gen.MonSSHHostKeyTarget
	if !decode(w, r, &in) {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.ForgetSSHHostKey(r.Context(), actor, in.Target))
}

func (s *Server) GetMonitorHostSenderTLS(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, ok := s.monitorAdmin(w, r); !ok {
		return
	}
	v, err := s.monitor.GetSenderTLS(r.Context(), id)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) PutMonitorHostSenderTLS(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	var in gen.MonSenderTLSInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.monitor.SaveSenderTLSOnly(r.Context(), actor, id, in.TlsOnly)
	s.monitorWrite(w, r, http.StatusOK, v, err)
}

func (s *Server) IssueMonitorHostSenderCert(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	v, err := s.monitor.IssueSenderCert(r.Context(), actor, id)
	s.monitorWrite(w, r, http.StatusCreated, v, err)
}

func (s *Server) RevokeMonitorHostSenderCert(w http.ResponseWriter, r *http.Request, id uuid.UUID, serial string) {
	actor, ok := s.monitorAdmin(w, r)
	if !ok {
		return
	}
	s.monitorWrite(w, r, http.StatusNoContent, nil, s.monitor.RevokeSenderCert(r.Context(), actor, id, serial))
}
