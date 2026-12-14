package notify

import (
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// VIPReachActions zijn de meldingen van de plugin vip-bereik (incident
// 13/12: verouderde ARP-entry op de router na een VIP-overname).
var VIPReachActions = []string{"vipreach.garp_fixed", "vipreach.unreachable", "vipreach.reachable"}

func vipReachMessage(e audit.Entry) (Message, bool) {
	str := func(k string) string { v, _ := e.Payload[k].(string); return v }
	addr, host, name := str("address"), str("hostname"), str("name")
	m := Message{Level: "warning"}
	switch e.Action {
	case "vipreach.garp_fixed":
		m.Title = "VIP " + addr + " (" + name + ") hersteld met een GARP"
		m.Body = "ClusterForge bereikte het VIP niet meer (TCP " + str("ports") + "), terwijl het op " + host +
			" wel antwoordde: waarschijnlijk had de router nog de MAC van de vorige houder. " + host +
			" stuurde een gratuitous ARP en het VIP is weer bereikbaar."
		m.Level, m.Tags = "info", []string{"wrench"}
	case "vipreach.unreachable":
		m.Title = "VIP " + addr + " (" + name + ") van buiten onbereikbaar"
		m.Body = "Het VIP antwoordt op de houder " + host + ", maar ClusterForge bereikt het niet (TCP " + str("ports") + ")."
		if b, _ := e.Payload["garp"].(bool); b {
			m.Body += " Een gratuitous ARP hielp niet."
		}
		if b, _ := e.Payload["no_arping"].(bool); b {
			m.Body += " arping ontbreekt op " + host + " en kon niet geïnstalleerd worden."
		}
		m.Body += " Kijk de ARP-tabel van de firewall na (OPNsense → Interfaces → Diagnostics → ARP Table) en of een andere node het adres nog heeft."
		m.Level, m.Tags = "critical", []string{"rotating_light"}
	case "vipreach.reachable":
		m.Title = "VIP " + addr + " (" + name + ") weer bereikbaar"
		m.Body = "ClusterForge bereikt het VIP weer van buiten (TCP " + str("ports") + ")."
		m.Level, m.Tags = "info", []string{"white_check_mark"}
	default:
		return m, false
	}
	return m, true
}

// NtfyAuthActions zijn de meldingen over de gebruikers en tokens van ntfy op
// de nodes van de Postfix-relay (bug 13/12: user.db verschilde per node).
var NtfyAuthActions = []string{"ntfy.auth_synced", "ntfy.auth_drift", "ntfy.auth_ok"}

func ntfyAuthMessage(e audit.Entry) (Message, bool) {
	str := func(k string) string { v, _ := e.Payload[k].(string); return v }
	list := func(k string) string {
		var out []string
		switch v := e.Payload[k].(type) {
		case []string:
			out = v
		case []any:
			for _, x := range v {
				if s, ok := x.(string); ok {
					out = append(out, s)
				}
			}
		}
		return strings.Join(out, ", ")
	}
	name := ""
	if e.Cluster != nil {
		name = e.Cluster.Name
	}
	m := Message{Level: "warning"}
	switch e.Action {
	case "ntfy.auth_synced":
		m.Title = "ntfy-gebruikers gelijkgezet (" + name + ")"
		m.Body = "De ntfy-gebruikers en tokens verschilden tussen de nodes; ClusterForge zette ze gelijk op " + list("nodes") + "."
		if a := list("added"); a != "" {
			m.Body += " Erbij: " + a + "."
		}
		if r := list("removed"); r != "" {
			m.Body += " Weg: " + r + "."
		}
		if f := list("failed"); f != "" {
			m.Body += " Mislukt: " + f + "."
		}
		m.Level, m.Tags = "info", []string{"wrench"}
	case "ntfy.auth_drift":
		m.Title = "ntfy-gebruikers verschillen tussen de nodes (" + name + ")"
		m.Body = "Na een failover kan een app dan niet meer inloggen bij ntfy. " + str("detail") + "."
		m.Tags = []string{"warning"}
	case "ntfy.auth_ok":
		m.Title = "ntfy-gebruikers weer gelijk (" + name + ")"
		m.Body = "Alle nodes van " + name + " hebben weer dezelfde ntfy-gebruikers, tokens en rechten."
		m.Level, m.Tags = "info", []string{"white_check_mark"}
	default:
		return m, false
	}
	return m, true
}
