package publish

import (
	"context"
	"slices"
	"strings"
	"time"
)

// NPMCertUse is een certificaat in NPM met de proxy hosts die het
// gebruiken, voor het overzicht van alle certificaten.
type NPMCertUse struct {
	NPMCert
	// Hosts zijn de eerste domeinnamen van de hosts die het gebruiken.
	Hosts []string
	// Node is de NPM-node waar ClusterForge het las.
	Node string
}

// NPMCertificates geeft de certificaten zoals ClusterForge ze laatst in NPM
// las, met wanneer dat was. Zonder gelezen NPM is de lijst leeg.
func (s *Service) NPMCertificates(ctx context.Context) ([]NPMCertUse, time.Time, error) {
	var npm NPMRead
	at, _, err := s.read(ctx, "npm", &npm)
	if err != nil {
		return nil, time.Time{}, err
	}
	used := map[int][]string{}
	for _, h := range npm.Hosts {
		if id := h.CertID(); id > 0 && len(h.DomainNames) > 0 {
			used[id] = append(used[id], h.DomainNames[0])
		}
	}
	out := make([]NPMCertUse, 0, len(npm.Certs))
	for _, c := range npm.Certs {
		out = append(out, NPMCertUse{NPMCert: c, Hosts: used[c.ID], Node: npm.Hostname})
	}
	return out, at, nil
}

// NPMProbeTargets geeft het adres van NPM (het VIP als de node het heeft,
// anders zijn eigen adres) en de domeinnamen van de proxy hosts die aan
// staan en een certificaat hebben, zoals ClusterForge ze laatst las.
func (s *Service) NPMProbeTargets(ctx context.Context) (string, []string, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return "", nil, err
	}
	n, err := s.npmNode(ctx, st)
	if err != nil {
		return "", nil, err
	}
	addr := n.PrimaryIP
	if len(n.VIPs) > 0 {
		addr = n.VIPs[0]
	}
	if addr == "" {
		return "", nil, invalid("NPM: het adres van %s is niet bekend", n.Hostname)
	}
	var npm NPMRead
	if _, _, err := s.read(ctx, "npm", &npm); err != nil {
		return "", nil, err
	}
	var names []string
	for _, h := range npm.Hosts {
		if !h.IsEnabled() || h.CertID() == 0 {
			continue
		}
		for _, d := range h.DomainNames {
			if !strings.HasPrefix(d, "*.") {
				names = append(names, strings.ToLower(d))
			}
		}
	}
	slices.Sort(names)
	return addr, slices.Compact(names), nil
}
