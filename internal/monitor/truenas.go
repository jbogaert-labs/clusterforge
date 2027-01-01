package monitor

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// TrueNAS servers: the warnings ClusterForge already collects for the
// TrueNAS page (the alerts of TrueNAS itself, pools, disks, failed tasks) as
// items, so a critical one raises a problem. Every warning is followed on
// its own: a second one alerts also while the first is still open.

// TrueNASWarning is one thing that needs attention.
type TrueNASWarning struct {
	// ID and Name stay the same while the matter lasts; Text has the
	// details, with numbers that change.
	ID, Name, Text string
	Critical       bool
}

// TrueNASStatus is what the last round read of one server.
type TrueNASStatus struct {
	At       time.Time
	Error    string
	Warnings []TrueNASWarning
}

// trueNASStale is how old a reading may be: three rounds were missed.
const trueNASStale = 35 * time.Minute

// SetTrueNAS gives the last reading of a TrueNAS server; false when there
// is none (the plugin is off, or the first round has yet to run).
func (s *Service) SetTrueNAS(f func(node uuid.UUID) (TrueNASStatus, bool)) { s.trueNAS = f }

func (r *builtinRun) trueNASStatus(h *engHost) (TrueNASStatus, error) {
	if h.nodeID == nil {
		return TrueNASStatus{}, errNoAgent
	}
	if r.s.trueNAS == nil {
		return TrueNASStatus{}, notApplicable("TrueNAS-gegevens niet beschikbaar")
	}
	st, ok := r.s.trueNAS(*h.nodeID)
	switch {
	case !ok:
		return st, notApplicable("ClusterForge heeft deze TrueNAS nog niet gelezen, of de plugin TrueNAS staat uit")
	case st.Error != "":
		return st, errors.New(st.Error)
	case r.now.Sub(st.At) > trueNASStale:
		return st, fmt.Errorf("de laatste lezing van TrueNAS is van %s geleden", displayDuration(r.now.Sub(st.At).Seconds()))
	}
	return st, nil
}

// trueNASWarnings answers an item from the warnings.
func trueNASWarnings(f func(list []TrueNASWarning, p []string) (string, error)) builtinFunc {
	return func(r *builtinRun, h *engHost, p []string) (string, error) {
		st, err := r.trueNASStatus(h)
		if err != nil {
			return "", err
		}
		return f(st.Warnings, p)
	}
}

func init() {
	const c = "truenas"
	addBuiltin("truenas.api.up", "truenas.api.up", c, "1 als ClusterForge de TrueNAS-server kan lezen", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			_, err := r.trueNASStatus(h)
			if errors.Is(err, errNoAgent) || naReason(err) != "" {
				return "", err
			}
			return boolStr(err == nil), nil
		})
	addBuiltin("truenas.warnings", "truenas.warnings[<critical|warning>]", c, "Aantal waarschuwingen van een TrueNAS-server van die ernst", "", "unsigned",
		trueNASWarnings(func(list []TrueNASWarning, p []string) (string, error) {
			level := param(p, 0)
			if level != "critical" && level != "warning" {
				return "", errors.New("kies critical of warning")
			}
			n := 0
			for _, w := range list {
				if w.Critical == (level == "critical") {
					n++
				}
			}
			return strconv.Itoa(n), nil
		}))
	addBuiltin("truenas.warnings.list", "truenas.warnings.list", c, "De gewone waarschuwingen van een TrueNAS-server, zonder de kritieke", "", "text",
		trueNASWarnings(func(list []TrueNASWarning, _ []string) (string, error) {
			var out []string
			for _, w := range list {
				if !w.Critical {
					out = append(out, w.Text)
				}
			}
			return strings.Join(out, "; "), nil
		}))
	addBuiltin("truenas.critical.discovery", "truenas.critical.discovery", c, "Ontdekking van de kritieke waarschuwingen: {#ID} en {#WARNING}", "", "text",
		trueNASWarnings(func(list []TrueNASWarning, _ []string) (string, error) {
			rows := []map[string]string{}
			for _, w := range list {
				if w.Critical {
					rows = append(rows, map[string]string{"{#ID}": w.ID, "{#WARNING}": w.Name})
				}
			}
			return lld(rows)
		}))
	addBuiltin("truenas.critical", "truenas.critical[<id>]", c, "1 zolang een kritieke waarschuwing van TrueNAS geldt", "", "unsigned",
		trueNASWarnings(func(list []TrueNASWarning, p []string) (string, error) {
			return boolStr(criticalText(list, param(p, 0)) != ""), nil
		}))
	addBuiltin("truenas.critical.text", "truenas.critical.text[<id>]", c, "De tekst van een kritieke waarschuwing van TrueNAS; leeg als ze voorbij is", "", "text",
		trueNASWarnings(func(list []TrueNASWarning, p []string) (string, error) {
			return criticalText(list, param(p, 0)), nil
		}))
}

func criticalText(list []TrueNASWarning, id string) string {
	for _, w := range list {
		if w.ID == id && w.Critical {
			return w.Text
		}
	}
	return ""
}

// TemplateTrueNAS is the shipped template for TrueNAS servers.
const TemplateTrueNAS = "ClusterForge TrueNAS"

func trueNASTemplate() shippedTemplate {
	const tn, unread = TemplateTrueNAS, "TrueNAS niet leesbaar"
	return shippedTemplate{
		input: TemplateInput{Name: tn,
			Description: "Een TrueNAS-server met de ClusterForge-agent: of hij te lezen is, en elke kritieke waarschuwing apart. Dat zijn de meldingen van TrueNAS zelf, pools, schijven die te warm worden en mislukte taken, zoals op de pagina TrueNAS. ClusterForge leest de server elke tien minuten."},
		items: []ItemInput{
			bi("truenas.api.up", "TrueNAS leesbaar", "unsigned", "", "1m"),
			bi("truenas.warnings[critical]", "Kritieke waarschuwingen van TrueNAS", "unsigned", "", "1m"),
			bi("truenas.warnings[warning]", "Gewone waarschuwingen van TrueNAS", "unsigned", "", "1m"),
			bi("truenas.warnings.list", "Gewone waarschuwingen van TrueNAS (lijst)", "text", "", "1m"),
		},
		rules: []DiscoveryRuleInput{
			{Key: "truenas.critical.discovery", Name: "Kritieke waarschuwingen van TrueNAS", Type: "builtin", Delay: "1m", Lifetime: "1d",
				ItemPrototypes: []ItemInput{
					bi("truenas.critical[{#ID}]", "TrueNAS: {#WARNING}", "unsigned", "", "1m"),
					bi("truenas.critical.text[{#ID}]", "TrueNAS: {#WARNING} (tekst)", "text", "", "1m"),
				},
				TriggerPrototypes: []TriggerInput{
					trig("Kritiek op TrueNAS: {#WARNING}", "last(/"+tn+"/truenas.critical[{#ID}])=1 and info(/"+tn+"/truenas.critical.text[{#ID}])", 4,
						"TrueNAS of ClusterForge vindt dit kritiek; zie de pagina TrueNAS. Het probleem sluit als de waarschuwing weg is, ook als je haar in TrueNAS wegklikt.", unread),
				}},
		},
		triggers: []TriggerInput{
			trig(unread, "max(/"+tn+"/truenas.api.up,15m)=0", 4,
				"ClusterForge kan de server al een kwartier niet lezen: hij staat uit, zijn agent is offline of te oud, of TrueNAS antwoordt niet. Kritieke waarschuwingen komen nu niet door."),
			trig("Waarschuwing op TrueNAS", "min(/"+tn+"/truenas.warnings[warning],30m)>0 and info(/"+tn+"/truenas.warnings.list)", 2,
				"Nog niet kritiek, zoals een pool boven 80 procent of een schijf die warm wordt. Zie de pagina TrueNAS.", unread),
		},
	}
}
