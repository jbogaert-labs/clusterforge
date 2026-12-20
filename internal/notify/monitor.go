package notify

import (
	"fmt"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// MonitorActions are the alerts of the plugin monitoring (plan 20/12): a
// trigger that fires and the problem that is over. Each carries notify:
// false for severity below warning, a dependency or a Zabbix template on a
// host Zabbix still watches.
var MonitorActions = []string{"monitor.problem_opened", "monitor.problem_resolved",
	"monitor.problem_grouped", "monitor.group_resolved", "monitor.noise_report"}

// monitorSeverity are the names of the Zabbix severities 0-5.
var monitorSeverity = []string{"niet ingedeeld", "informatie", "waarschuwing", "gemiddeld", "hoog", "ramp"}

func monitorMessage(e audit.Entry) (Message, bool) {
	if n, _ := e.Payload["notify"].(bool); !n {
		return Message{}, false
	}
	str := func(k string) string { v, _ := e.Payload[k].(string); return v }
	sev := 0
	if v, ok := e.Payload["severity"].(float64); ok {
		sev = int(v)
	}
	if sev < 0 || sev > 5 {
		sev = 0
	}
	m := Message{Level: "warning", Tags: []string{"warning"}}
	switch {
	case sev >= 4:
		m.Level, m.Tags = "critical", []string{"rotating_light"}
	}
	// The fixed priority table: disaster 5, high 4, warning and average 3.
	m.Priority = map[int]int{2: 3, 3: 3, 4: 4, 5: 5}[sev]
	host, name := str("host"), str("name")
	switch e.Action {
	case "monitor.problem_opened":
		m.Title = fmt.Sprintf("%s: %s", host, name)
		m.Body = fmt.Sprintf("Probleem (%s) op %s.", monitorSeverity[sev], host)
		if v := str("value"); v != "" {
			m.Body += " Laatste waarde: " + v + "."
		}
	case "monitor.problem_resolved":
		m.Title = fmt.Sprintf("Opgelost: %s: %s", host, name)
		m.Body = fmt.Sprintf("Het probleem op %s is voorbij.", host)
		m.Level, m.Tags, m.Priority = "info", []string{"white_check_mark"}, 0
	case "monitor.problem_grouped":
		count := 0
		if v, ok := e.Payload["count"].(float64); ok {
			count = int(v)
		}
		m.Title = fmt.Sprintf("%s op %d hosts", name, count)
		m.Body = fmt.Sprintf("Eén melding voor alle hosts met dit probleem (%s). Nieuw: %s.", monitorSeverity[sev], strings.Join(strList(e.Payload["hosts"]), ", "))
	case "monitor.group_resolved":
		m.Title = fmt.Sprintf("Opgelost: %s", name)
		m.Body = "Geen enkele host heeft dit probleem nog."
		m.Level, m.Tags, m.Priority = "info", []string{"white_check_mark"}, 0
	case "monitor.noise_report":
		var lines []string
		top, _ := e.Payload["top"].([]any)
		for _, x := range top {
			r, _ := x.(map[string]any)
			n, _ := r["name"].(string)
			o, _ := r["opened"].(float64)
			a, _ := r["acked"].(float64)
			lines = append(lines, fmt.Sprintf("%s: %d keer, %d keer bevestigd", n, int(o), int(a)))
		}
		m.Title = "Ruisrapport monitoring (7 dagen)"
		m.Body = "De triggers die het vaakst afgingen zonder dat iemand iets deed. Pas de drempel aan of demp ze.\n" + strings.Join(lines, "\n")
		m.Level, m.Tags, m.Priority = "info", []string{"bar_chart"}, 2
	default:
		return Message{}, false
	}
	return m, true
}

func strList(v any) []string {
	xs, _ := v.([]any)
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
