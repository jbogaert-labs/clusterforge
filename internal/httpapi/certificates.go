package httpapi

import (
	"errors"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Jonasz1996/clusterforge/internal/certs"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/publish"
)

// GetCertificates geeft alle certificaten die ClusterForge kent.
func (s *Server) GetCertificates(w http.ResponseWriter, r *http.Request) {
	src, err := certs.Read(r.Context(), s.q, s.publish)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ov := certs.Build(src, time.Now())
	out := gen.CertificateOverview{Items: make([]gen.CertificateItem, 0, len(ov.Items))}
	out.Counts.Expired = ov.Counts[certs.StatusExpired]
	out.Counts.Urgent = ov.Counts[certs.StatusUrgent]
	out.Counts.Soon = ov.Counts[certs.StatusSoon]
	out.Counts.Ok = ov.Counts[certs.StatusOK]
	out.Counts.Unknown = ov.Counts[certs.StatusUnknown]
	for _, it := range ov.Items {
		g := gen.CertificateItem{
			Source: gen.CertificateItemSource(it.Source), Name: it.Name, DnsNames: nonNil(it.DNSNames), Issuer: it.Issuer, Path: it.Path,
			Where: it.Where, NodeId: it.NodeID, NotAfter: it.NotAfter, Status: gen.CertificateItemStatus(it.Status), Days: it.Days,
			SelfSigned: it.SelfSigned, LetsEncrypt: it.LetsEncrypt, UsedBy: nonNil(it.UsedBy), SeenAt: it.SeenAt, Link: it.Link,
		}
		if c := it.Cluster; c != nil {
			g.Cluster = &struct {
				Environment string             `json:"environment"`
				Id          openapi_types.UUID `json:"id"`
				Name        string             `json:"name"`
				Slug        string             `json:"slug"`
			}{c.Environment, c.ID, c.Name, c.Slug}
		}
		out.Items = append(out.Items, g)
	}
	writeJSON(w, http.StatusOK, out)
}

// ProbeCertificates kijkt live welk certificaat NPM toont voor elke proxy
// host.
func (s *Server) ProbeCertificates(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.publish == nil {
		writeError(w, http.StatusBadRequest, "invalid", "Publicatie staat uit op deze server")
		return
	}
	addr, names, err := s.publish.NPMProbeTargets(r.Context())
	var ve publish.ValidationError
	if errors.As(err, &ve) {
		writeError(w, http.StatusBadRequest, "invalid", ve.Msg)
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	if len(names) == 0 {
		writeError(w, http.StatusBadRequest, "invalid", "geen proxy hosts met een certificaat gevonden; vernieuw eerst bij Publicatie → Proxy hosts")
		return
	}
	now := time.Now()
	res := certs.Probe(r.Context(), addr, names, now, nil)
	out := gen.CertificateProbe{Address: addr, CheckedAt: now, Results: make([]gen.CertificateProbeResult, 0, len(res))}
	for _, p := range res {
		out.Results = append(out.Results, gen.CertificateProbeResult{
			Name: p.Name, Status: gen.CertificateProbeResultStatus(p.Status), Subject: p.Subject, Issuer: p.Issuer,
			NotAfter: p.NotAfter, Days: p.Days, Error: p.Error,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
