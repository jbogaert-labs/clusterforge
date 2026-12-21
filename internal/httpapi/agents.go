package httpapi

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/oapi-codegen/nullable"

	"github.com/Jonasz1996/clusterforge/internal/agents"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// AgentBus is wat de API van de NATS-kant nodig heeft.
type AgentBus interface {
	agents.Disconnecter
	Fingerprint() string
	Port() int
}

func (s *Server) ListEnrollmentTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.ListActiveEnrollmentTokens(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]gen.EnrollmentToken, 0, len(rows))
	for _, t := range rows {
		items = append(items, gen.EnrollmentToken{
			Id: t.ID, Description: t.Description, NodeId: nullableOf(t.NodeID), NodeHostname: nullableOf(t.NodeHostname),
			ClusterId: nullableOf(t.ClusterID), ClusterName: nullableOf(t.ClusterName), MaxUses: int(t.MaxUses),
			Uses: int(t.Uses), ExpiresAt: t.ExpiresAt, CreatedAt: t.CreatedAt, CreatedBy: nullableOf(t.CreatedByUsername),
		})
	}
	writeJSON(w, http.StatusOK, list[gen.EnrollmentToken]{items})
}

func (s *Server) CreateEnrollmentToken(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var req gen.EnrollmentTokenInput
	if !decode(w, r, &req) {
		return
	}
	in := agents.TokenInput{
		Description: deref(req.Description), NodeID: nullablePtr(req.NodeId), ClusterID: nullablePtr(req.ClusterId),
		MaxUses: deref(req.MaxUses), TTL: time.Duration(deref(req.TtlHours)) * time.Hour,
	}
	token, t, err := s.agents.CreateToken(r.Context(), p.User.ID, in)
	if s.agentsError(w, r, err) {
		return
	}
	resp := gen.NewEnrollmentToken{
		Id: t.ID, Token: token, Description: t.Description, NodeId: nullableOf(t.NodeID), ClusterId: nullableOf(t.ClusterID),
		MaxUses: int(t.MaxUses), Uses: int(t.Uses), ExpiresAt: t.ExpiresAt, CreatedAt: t.CreatedAt,
		CreatedBy:    nullable.NewNullableWithValue(p.User.Username),
		NodeHostname: nullable.NewNullNullable[string](), ClusterName: nullable.NewNullNullable[string](),
	}
	if t.NodeID != nil {
		if n, err := s.q.GetNode(r.Context(), *t.NodeID); err == nil {
			resp.NodeHostname = nullable.NewNullableWithValue(n.Node.Hostname)
		}
	}
	if t.ClusterID != nil {
		if c, err := s.q.GetCluster(r.Context(), *t.ClusterID); err == nil {
			resp.ClusterName = nullable.NewNullableWithValue(c.Name)
		}
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) DeleteEnrollmentToken(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.agentsError(w, r, s.agents.DeleteToken(r.Context(), p.User.ID, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) RevokeAgent(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	if s.agentsError(w, r, s.agents.Revoke(r.Context(), p.User.ID, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// EnrollAgent is publiek: de agent heeft nog geen sessie, alleen het token.
func (s *Server) EnrollAgent(w http.ResponseWriter, r *http.Request) {
	if !s.enrollLimiter.allow(clientIP(r)) {
		w.Header().Set("Retry-After", "6")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "te veel aanmeldpogingen, probeer het straks opnieuw")
		return
	}
	var req gen.EnrollRequest
	if !decode(w, r, &req) {
		return
	}
	if s.refuseOldAgent(w, r, req.ProtocolVersion, req.Hostname) {
		return
	}
	a, err := s.agents.Enroll(r.Context(), protocol.EnrollRequest{
		Token: req.Token, NkeyPublic: req.NkeyPublic, Hostname: req.Hostname, MachineID: req.MachineId,
		AgentVersion: req.AgentVersion, ProtocolVersion: req.ProtocolVersion,
	})
	if errors.Is(err, agents.ErrInvalidToken) {
		reason := "unknown"
		var te agents.TokenError
		if errors.As(err, &te) {
			reason = te.Reason
		}
		host := req.Hostname
		if len(host) > 64 {
			host = strings.ToValidUTF8(host[:64], "")
		}
		s.throttle.Write(r.Context(), clientIP(r), events.Event{
			Actor: events.System(), SubjectType: "agent", SubjectID: "onbekend", Action: "agent.enroll_failed",
			Payload: map[string]any{"ip": clientIP(r), "hostname": host, "reason": reason},
		})
		writeError(w, http.StatusUnauthorized, "invalid_token", err.Error())
		return
	}
	if s.agentsError(w, r, err) {
		return
	}
	s.log.InfoContext(r.Context(), "agent aangemeld", "node", a.NodeID, "hostname", req.Hostname, "ip", clientIP(r))
	writeJSON(w, http.StatusOK, gen.EnrollResponse{
		AgentId: a.ID, NodeId: a.NodeID, NatsUrl: s.natsURL(r), NatsCertSha256: s.bus.Fingerprint(),
	})
}

// ClaimAgent is publiek: een agent in een CT uit een CT-template meldt zich
// zonder token aan. Dat lukt alleen als een uitrol voor deze hostname een
// token met het adres van de CT klaarzette, en de aanvraag van dat adres
// komt (zie agents.Service.Claim).
func (s *Server) ClaimAgent(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.enrollLimiter.allow(ip) {
		w.Header().Set("Retry-After", "6")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "te veel aanmeldpogingen, probeer het straks opnieuw")
		return
	}
	var req gen.ClaimRequest
	if !decode(w, r, &req) {
		return
	}
	if s.refuseOldAgent(w, r, req.ProtocolVersion, req.Hostname) {
		return
	}
	a, err := s.agents.Claim(r.Context(), protocol.EnrollRequest{
		NkeyPublic: req.NkeyPublic, Hostname: req.Hostname, MachineID: req.MachineId,
		AgentVersion: req.AgentVersion, ProtocolVersion: req.ProtocolVersion,
	}, ip)
	if errors.Is(err, agents.ErrNoClaim) {
		// Wachten is gewoon: de agent vraagt het elke paar seconden. Alleen
		// een verkeerd adres is het onthouden waard.
		var ce agents.ClaimError
		if errors.As(err, &ce) && ce.Reason == "wrong_ip" {
			host := req.Hostname
			if len(host) > 64 {
				host = strings.ToValidUTF8(host[:64], "")
			}
			s.throttle.Write(r.Context(), ip, events.Event{
				Actor: events.System(), SubjectType: "agent", SubjectID: "onbekend", Action: "agent.enroll_failed",
				Payload: map[string]any{"ip": ip, "hostname": host, "reason": "claim_wrong_ip"},
			})
		}
		writeError(w, http.StatusNotFound, "no_claim", err.Error())
		return
	}
	if s.agentsError(w, r, err) {
		return
	}
	s.log.InfoContext(r.Context(), "agent aangemeld zonder token", "node", a.NodeID, "hostname", req.Hostname, "ip", ip)
	writeJSON(w, http.StatusOK, gen.EnrollResponse{
		AgentId: a.ID, NodeId: a.NodeID, NatsUrl: s.natsURL(r), NatsCertSha256: s.bus.Fingerprint(),
	})
}

// natsURL is het adres waarop de agent NATS bereikt: CF_NATS_ADVERTISE, of
// anders de hostnaam van deze request met de NATS-poort.
func (s *Server) natsURL(r *http.Request) string {
	if s.agentConf != nil {
		if e, err := s.agentConf.Endpoints(r.Context(), r.Host); err == nil && e.NatsURL != "" {
			return e.NatsURL
		}
	}
	if a := s.cfg.NATSAdvertise; a != "" {
		if _, _, err := net.SplitHostPort(a); err != nil {
			a = net.JoinHostPort(a, strconv.Itoa(s.bus.Port()))
		}
		return "tls://" + a
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return "tls://" + net.JoinHostPort(host, strconv.Itoa(s.bus.Port()))
}

func (s *Server) GetNodeFacts(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	ctx := r.Context()
	if _, err := s.q.GetNode(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "node niet gevonden")
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	// facts gaan als ruwe JSON door; ze zijn al door de server zelf opgebouwd.
	type heartbeat struct {
		ReceivedAt    time.Time         `json:"received_at"`
		UptimeSeconds int64             `json:"uptime_seconds"`
		Load          [3]float64        `json:"load"`
		Addresses     []string          `json:"addresses"`
		Services      map[string]string `json:"services"`
	}
	resp := struct {
		Facts       json.RawMessage `json:"facts"`
		CollectedAt *time.Time      `json:"collected_at"`
		ChangedAt   *time.Time      `json:"changed_at"`
		Heartbeat   *heartbeat      `json:"heartbeat"`
	}{Facts: json.RawMessage("null")}

	f, err := s.q.GetNodeFacts(ctx, id)
	switch {
	case err == nil:
		resp.Facts, resp.CollectedAt, resp.ChangedAt = f.Facts, &f.CollectedAt, &f.ChangedAt
		if p, _ := principalFrom(ctx); p.User.Role != store.UserRoleAdmin {
			resp.Facts = withoutMachineID(f.Facts)
		}
	case !errors.Is(err, pgx.ErrNoRows):
		s.internalError(w, r, err)
		return
	}
	st, err := s.q.GetNodeStatus(ctx, id)
	switch {
	case err == nil:
		hb := &heartbeat{
			ReceivedAt: st.HeartbeatAt, UptimeSeconds: st.UptimeSeconds, Load: [3]float64{st.Load1, st.Load5, st.Load15},
			Addresses: nonNil(st.Addresses), Services: map[string]string{},
		}
		_ = json.Unmarshal(st.Services, &hb.Services)
		resp.Heartbeat = hb
	case !errors.Is(err, pgx.ErrNoRows):
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) agentsError(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	var ve agents.ValidationError
	var ce agents.ConflictError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "validation", ve.Msg)
	case errors.As(err, &ce):
		writeError(w, http.StatusConflict, "conflict", ce.Msg)
	case errors.Is(err, agents.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "niet gevonden")
	default:
		s.internalError(w, r, err)
	}
	return true
}

// refuseOldAgent weigert een aanmelding van een agent onder het minimale
// protocol (CF_AGENT_MIN_PROTOCOL) met 426 en de melding "update agent".
func (s *Server) refuseOldAgent(w http.ResponseWriter, r *http.Request, have int, hostname string) bool {
	want := max(s.cfg.AgentMinProtocol, protocol.MinSupported)
	if have >= want {
		return false
	}
	if len(hostname) > 64 {
		hostname = strings.ToValidUTF8(hostname[:64], "")
	}
	s.throttle.Write(r.Context(), clientIP(r), events.Event{
		Actor: events.System(), SubjectType: "agent", SubjectID: "onbekend", Action: "agent.enroll_failed",
		Payload: map[string]any{"ip": clientIP(r), "hostname": hostname, "reason": "too_old", "protocol": have, "min_protocol": want},
	})
	writeError(w, http.StatusUpgradeRequired, protocol.TooOldCode, protocol.TooOldMessage(have, want))
	return true
}

// withoutMachineID drops machine_id from node facts for a read-only user:
// enrolment compares it to recognise a reinstalled node, so it should not
// be readable by everyone who can sign in (security review CF-11).
func withoutMachineID(facts json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(facts, &m) != nil || m == nil {
		return facts
	}
	if _, ok := m["machine_id"]; !ok {
		return facts
	}
	delete(m, "machine_id")
	out, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("null")
	}
	return out
}
