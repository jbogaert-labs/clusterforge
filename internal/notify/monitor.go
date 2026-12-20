package notify

import (
	"fmt"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// MonitorActions are the alerts of the plugin monitoring (plan 20/12): a
// trigger that fires and the problem that is over. Each carries notify:
// false for severity below warning, a dependency or a Zabbix template on a
// host Zabbix still watches.
var MonitorActions = []string{"monitor.problem_opened", "monitor.problem_resolved"}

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
	default:
		return Message{}, false
	}
	return m, true
}
