package notify

import (
	"fmt"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// MonitorActions are the alerts of the plugin monitoring (plan 20/12): a
// trigger that fires and the problem that is over. Each carries notify:
// false for severity below warning, a dependency or a Zabbix template on a
// host Zabbix still watches.
var MonitorActions = []string{"monitor.problem_opened", "monitor.problem_resolved",
	"monitor.problem_grouped", "monitor.group_resolved", "monitor.noise_report",
	"monitor.problem_escalated", "monitor.problem_acked", "monitor.report", "monitor.alert_test"}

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
	m.Was = m.Level
	host, name := str("host"), str("name")
	switch e.Action {
	case "monitor.problem_opened":
		m.Title = fmt.Sprintf("%s: %s", host, name)
		m.Body = fmt.Sprintf("Probleem (%s) op %s.", monitorSeverity[sev], host)
		if v := str("value"); v != "" {
			m.Body += " Laatste waarde: " + v + "."
		}
	case "monitor.problem_escalated":
		step, minutes := 0, 0
		if v, ok := e.Payload["step"].(float64); ok {
			step = int(v)
		}
		if v, ok := e.Payload["minutes"].(float64); ok {
			minutes = int(v)
		}
		m.Title = fmt.Sprintf("Nog open: %s: %s", host, name)
		// The problem is as old as the event says, to the minute.
		if minutes > 0 {
			m.Since = e.Ts.Add(-time.Duration(minutes) * time.Minute)
		}
		if rem, _ := e.Payload["reminder"].(bool); rem {
			m.Reminder = true
			m.Body = fmt.Sprintf("Herinnering: het probleem (%s) op %s is na %d minuten nog niet bevestigd.", monitorSeverity[sev], host, minutes)
		} else {
			m.Body = fmt.Sprintf("Escalatie, stap %d: het probleem (%s) op %s is na %d minuten nog niet bevestigd.", step, monitorSeverity[sev], host, minutes)
		}
		if v := str("value"); v != "" {
			m.Body += " Laatste waarde: " + v + "."
		}
	case "monitor.problem_acked":
		m.Title = fmt.Sprintf("Bevestigd: %s: %s", host, name)
		m.Body = fmt.Sprintf("%s bevestigde het probleem op %s.", str("by"), host)
		m.Level, m.Tags, m.Priority = "info", []string{"eyes"}, 0
		// Closed by hand: the problem is over for everyone who heard of it.
		if closed, _ := e.Payload["closed"].(bool); closed {
			m.Title = fmt.Sprintf("Gesloten: %s: %s", host, name)
			m.Body = fmt.Sprintf("%s sloot het probleem op %s met de hand.", str("by"), host)
			m.Tags = []string{"white_check_mark"}
		}
		if v := str("message"); v != "" {
			m.Body += " " + v
		}
	case "monitor.problem_resolved":
		m.Title = fmt.Sprintf("Opgelost: %s: %s", host, name)
		m.Body = fmt.Sprintf("Het probleem op %s is voorbij.", host)
		// What its source says about how it ended.
		if v := str("note"); v != "" {
			m.Body += " " + v
		}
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
	case "monitor.alert_test":
		m.Title = "Testalarm: ClusterForge Monitoring"
		m.Body = "Dit is een test. Komt dit bericht aan, dan bereiken alarmen van de monitoring dit kanaal."
		if a := str("action"); a != "" {
			m.Body = fmt.Sprintf("Dit is een test van alarmactie %s. Komt dit bericht aan, dan bereiken haar alarmen dit kanaal.", a)
		}
		m.Level, m.Tags, m.Priority = "warning", []string{"test_tube"}, 3
	case "monitor.report":
		m.Title, m.Body = reportMessage(e.Payload, str)
		m.Level, m.Tags, m.Priority = "info", []string{"bar_chart"}, 2
	default:
		return Message{}, false
	}
	// An alert action chose the channels.
	if v, ok := e.Payload["channels"].([]any); ok {
		m.Channels = strList(v)
	}
	m.Ref = str("problem_id")
	if m.Ref == "" {
		m.Ref = str("ref")
	}
	if g := str("group"); m.Ref == "" && g != "" {
		m.Ref = "group:" + g
	}
	m.Again = e.Action == "monitor.problem_escalated" || e.Action == "monitor.problem_acked"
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

// reportMessage writes a scheduled monitoring report as a short summary.
func reportMessage(p map[string]any, str func(string) string) (string, string) {
	num := func(r map[string]any, k string) float64 { v, _ := r[k].(float64); return v }
	month := str("period") == "month"
	pick := func(week, mon string) string {
		if month {
			return mon
		}
		return week
	}
	var lines []string
	rows, _ := p["lines"].([]any)
	for _, x := range rows {
		r, _ := x.(map[string]any)
		n, _ := r["name"].(string)
		switch str("kind") {
		case "availability":
			lines = append(lines, fmt.Sprintf("%s: %.2f %% beschikbaar, %d problemen", n, num(r, "value"), int(num(r, "count"))))
		case "top":
			lines = append(lines, fmt.Sprintf("%s: %d keer op %d hosts, samen %d minuten", n, int(num(r, "count")), int(num(r, "hosts")), int(num(r, "value")/60)))
		case "services":
			ok := "gehaald"
			if m, _ := r["met"].(bool); !m {
				ok = "niet gehaald"
			}
			lines = append(lines, fmt.Sprintf("%s: %.3f %% (doel %.3f %%, %s)", n, num(r, "value"), num(r, "target"), ok))
		}
	}
	var title, intro string
	switch str("kind") {
	case "availability":
		title = fmt.Sprintf(pick("Rapport %s: beschikbaarheid (vorige week)", "Rapport %s: beschikbaarheid (vorige maand)"), str("name"))
		intro = fmt.Sprintf("Gemiddeld %.2f %% beschikbaar over %d hosts.", num(p, "average"), int(num(p, "hosts")))
		if len(lines) == 0 {
			intro += " Geen enkele host had een probleem."
		}
	case "top":
		title = fmt.Sprintf(pick("Rapport %s: meest voorkomende problemen (vorige week)", "Rapport %s: meest voorkomende problemen (vorige maand)"), str("name"))
		intro = "De problemen die het vaakst kwamen."
		if len(lines) == 0 {
			intro = "Geen problemen in deze periode."
		}
	default:
		title = fmt.Sprintf(pick("Rapport %s: diensten en SLA (vorige week)", "Rapport %s: diensten en SLA (vorige maand)"), str("name"))
		intro = "Beschikbaarheid van de diensten tegen hun doel."
	}
	return title, strings.Join(append([]string{intro}, lines...), "\n")
}
