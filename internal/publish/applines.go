package publish

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// Vaste regels van een app in Advanced: wat een app in nginx nodig heeft,
// krijgt elke host die naar die app wijst, in een eigen blok. Eigen regels
// ernaast blijven zoals ze zijn, en een eigen waarde voor dezelfde
// instelling gaat voor: twee keer dezelfde in één server weigert nginx.

const (
	appBegin = "# clusterforge-app begin (beheerd door ClusterForge)"
	appEnd   = "# clusterforge-app eind"
	// ActAppLines zet de vaste regels van de app op een host (HostID).
	ActAppLines = "app_lines"
)

// appRule zijn de regels voor één poort van een template.
type appRule struct {
	template string
	port     int
	lines    []string
}

// Media (22/12): een speler die pauzeert, leest een tijd niets. Na de
// standaard van 60 seconden sloot nginx de verbinding en stopte de film.
var appRules = []appRule{
	{template: "media-platform", port: 80, lines: []string{"send_timeout 4h;"}},
}

// appLines geeft de vaste regels voor een doel: het VIP of een node van een
// cluster met die template.
func appLines(clusters []clusterRow, nodes []nodeRow, host string, port int) []string {
	for _, r := range appRules {
		if r.port != port {
			continue
		}
		for _, c := range clusters {
			if c.Template != r.template {
				continue
			}
			if slices.ContainsFunc(c.VIPs, func(v vipRow) bool { return v.Address == host }) ||
				slices.ContainsFunc(nodes, func(n nodeRow) bool {
					return n.ClusterID != nil && *n.ClusterID == c.ID && n.PrimaryIP != "" && n.PrimaryIP == host
				}) {
				return r.lines
			}
		}
	}
	return nil
}

// appBlock geeft het blok met vaste regels in een config, of leeg.
func appBlock(adv string) string {
	i := strings.Index(adv, appBegin)
	if i < 0 {
		return ""
	}
	j := strings.Index(adv[i:], appEnd)
	if j < 0 {
		return ""
	}
	return adv[i : i+j+len(appEnd)]
}

func withoutAppBlock(adv string) string {
	b := appBlock(adv)
	if b == "" {
		return adv
	}
	i := strings.Index(adv, b)
	rest := strings.TrimLeft(adv[i+len(b):], "\n")
	return strings.TrimRight(adv[:i], "\n") + joinNL(adv[:i], rest)
}

// withAppLines zet de vaste regels vooraan in een config. Staat een
// instelling er al buiten het blok, dan blijft die regel weg.
func withAppLines(adv string, lines []string) string {
	base := withoutAppBlock(adv)
	var add []string
	for _, l := range lines {
		name, _, _ := strings.Cut(l, " ")
		if !regexp.MustCompile(`(?m)^[^#\n]*\b` + regexp.QuoteMeta(name) + `\s`).MatchString(base) {
			add = append(add, l)
		}
	}
	if len(add) == 0 {
		return base
	}
	return joinBlocks(appBegin+"\n"+strings.Join(add, "\n")+"\n"+appEnd, base)
}

// addAppLines vult een plan aan: elke wijziging aan een host die naar zo'n
// app wijst, brengt de vaste regels mee.
func (s *Service) addAppLines(ctx context.Context, byID map[int]NPMHost, p *Plan) error {
	clusters, err := s.clusters(ctx)
	if err != nil {
		return err
	}
	nodes, err := s.nodes(ctx)
	if err != nil {
		return err
	}
	for i := range p.Hosts {
		ph := &p.Hosts[i]
		h, exists := byID[ph.HostID]
		if ph.Delete || ph.Disable || len(ph.Body) == 0 || (ph.HostID > 0 && !exists) {
			continue
		}
		if planAppLines(ph, h, clusters, nodes) {
			p.Lines = append(p.Lines, "NPM: vaste regels van de app in Advanced bij "+ph.Domain+"; je eigen regels blijven staan")
		}
	}
	return nil
}

// planAppLines past één host aan; true = de vaste regels zijn nieuw.
func planAppLines(ph *PlannedHost, h NPMHost, clusters []clusterRow, nodes []nodeRow) bool {
	host, port := h.ForwardHost, h.ForwardPort
	v, moved := ph.Body["forward_host"].(string)
	if moved {
		host = v
	}
	if v, ok := ph.Body["forward_port"]; ok {
		port, moved = toInt(v), true
	}
	lines := appLines(clusters, nodes, host, port)
	adv, changes := ph.Body["advanced_config"].(string)
	if !changes {
		adv = h.AdvancedConfig
	}
	if len(lines) == 0 {
		if b := appBlock(h.AdvancedConfig); b != "" && !moved {
			// Het cluster is even niet bekend: het blok blijft.
			if changes {
				ph.Body["advanced_config"] = joinBlocks(b, withoutAppBlock(adv))
			}
			return false
		}
	}
	want := withAppLines(adv, lines)
	if ph.HostID == 0 && ph.Protect {
		// Een nieuwe host achter Authentik krijgt daarna deze Advanced.
		ph.Advanced = withAppLines(ph.Advanced, lines)
	}
	if want == adv {
		return false
	}
	ph.Body["advanced_config"] = want
	if ph.HostID > 0 && !changes {
		if ph.Old == nil {
			ph.Old = map[string]any{}
		}
		ph.Old["advanced_config"] = h.AdvancedConfig
	}
	return appBlock(want) != "" && appBlock(want) != appBlock(h.AdvancedConfig)
}
