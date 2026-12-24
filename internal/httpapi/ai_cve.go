package httpapi

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/security"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// De AI-CVE-check (plugin ai-diagnose): het advies per
// kwetsbaarheid en de knop Oplossen. Het werk zit in internal/aiops/cve.go.

func (s *Server) ListAiCve(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	ov, err := s.ai.CVENotes(r.Context())
	if s.aiError(w, r, err) {
		return
	}
	job := nullable.NewNullNullable[gen.AiJob]()
	if ov.Job != nil {
		job = nullable.NewNullableWithValue(aiJobOut(*ov.Job))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ov.Items, "stale": ov.Stale, "job": job})
}

func (s *Server) StartAiCve(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok || !s.aiReady(w) {
		return
	}
	j, err := s.ai.StartCVE(r.Context(), caller(r))
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusAccepted, aiJobOut(j))
}

func (s *Server) ProposeAiCveFix(w http.ResponseWriter, r *http.Request, findingID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok || !s.aiReady(w) {
		return
	}
	uid := p.User.ID
	a, err := s.ai.ProposeCVEFix(r.Context(), aiops.Source{Kind: "cve", UserID: &uid, IP: clientIP(r)}, caller(r), findingID)
	if s.aiError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, aiActionOut(a))
}

// maxPentestBody is de grootte van één bericht van de pentest.
const maxPentestBody = 8 << 20

// pentestFindingsAPI is POST /api/v1/pentest/findings: de pentest-interface
// stuurt zijn bevindingen met een API-token (cfa_) met de scope pentest.
// Body: {"source": "...", "full": true, "findings": [{host, port, proto,
// title, severity, cve, description, fix, evidence, id, kev}]}. Met full
// is het bericht de hele ronde voor de hosts erin.
func (s *Server) pentestFindingsAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.securityReady(w) {
		return
	}
	var in struct {
		Source   string                    `json:"source"`
		Full     bool                      `json:"full"`
		Findings []security.PentestFinding `json:"findings"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPentestBody))
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "validation", "de body is geen geldige JSON (max 8 MB)")
		return
	}
	nodes, err := s.pentestNodesOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	byHost := map[string]*security.PentestTarget{}
	for _, n := range nodes {
		t := &security.PentestTarget{NodeID: n.ID, ClusterID: n.ClusterID, Hostname: n.Hostname}
		byHost[strings.ToLower(n.Hostname)] = t
		for _, ip := range n.IPs {
			if a := net.ParseIP(ip); a != nil {
				byHost[a.String()] = t
			}
		}
	}
	find := func(host string) *security.PentestTarget {
		if a := net.ParseIP(host); a != nil {
			return byHost[a.String()]
		}
		if t := byHost[host]; t != nil {
			return t
		}
		// Een FQDN: de korte naam.
		if i := strings.IndexByte(host, '.'); i > 0 {
			return byHost[host[:i]]
		}
		return nil
	}
	token, _ := r.Context().Value(dashboardTokenKey{}).(store.ApiToken)
	resolve := func(host string) *security.PentestTarget {
		if t := find(host); t != nil || len(token.ClusterIds) == 0 {
			return t
		}
		return security.PentestOutside
	}
	res, err := s.security.ImportPentest(r.Context(), events.System(), in.Source, in.Findings, in.Full, resolve)
	if err != nil {
		var fe *security.FieldError
		if errors.As(err, &fe) {
			writeError(w, http.StatusBadRequest, "validation", fe.Msg)
			return
		}
		s.internalError(w, r, err)
		return
	}
	if s.ai != nil && !s.plugins.Off("ai-diagnose") && res.Accepted > 0 {
		// De AI weegt ze bij de volgende ronde; nu meteen als er plaats is.
		s.ai.Kick()
	}
	writeJSON(w, http.StatusOK, res)
}
