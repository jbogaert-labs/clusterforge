package monitor

import (
	"testing"
	"time"
)

// The templates for devices and services that few installations use yet:
// what raises an alarm and what does not.
func TestShippedDeviceTriggers(t *testing.T) {
	now := time.Now()
	s := func(v ...string) []Sample { return series(now, time.Minute, v...) }
	rep := func(v string, n int) []Sample {
		vals := make([]string, n)
		for i := range vals {
			vals[i] = v
		}
		return s(vals...)
	}
	// late is a history that stopped ten minutes ago.
	late := func(v string) []Sample { return series(now.Add(-10*time.Minute), time.Minute, v, v, v) }
	const vm, logs, fw, certs = "ClusterForge VM", "ClusterForge logs", "OPNsense firewall-logs", "ClusterForge certificaten en back-ups"
	const (
		oper   = "net.if.status[ifOperStatus.{#SNMPINDEX}]"
		upt    = "system.uptime[sysUpTime.0]"
		status = "http.status[{$WEB.URL}]"
		errs   = "log.count[level:=error,300]"
	)
	for _, c := range []struct {
		name, template, trigger string
		hist                    map[string][]Sample
		want                    bool
	}{
		{"one lost ping", TemplatePing, "Niet bereikbaar met ping", map[string][]Sample{"icmpping": s("0", "1", "1")}, false},
		{"three lost pings", TemplatePing, "Niet bereikbaar met ping", map[string][]Sample{"icmpping": s("0", "0", "0", "1")}, true},
		{"half the packets lost", TemplatePing, "Veel pakketverlies", map[string][]Sample{"icmppingloss": rep("50", 6)}, true},
		{"all packets lost is down, not lossy", TemplatePing, "Veel pakketverlies", map[string][]Sample{"icmppingloss": rep("100", 6)}, false},
		{"a short loss", TemplatePing, "Veel pakketverlies", map[string][]Sample{"icmppingloss": s("60", "0", "0", "0")}, false},
		{"slow", TemplatePing, "Trage antwoordtijd", map[string][]Sample{"icmppingsec": rep("0.4", 6)}, true},
		{"fast", TemplatePing, "Trage antwoordtijd", map[string][]Sample{"icmppingsec": rep("0.002", 6)}, false},

		{"port goes down", TemplateSNMP, "{#IFNAME} ({#IFALIAS}) is uitgevallen", map[string][]Sample{oper: s("2", "1", "1")}, true},
		{"port was never up", TemplateSNMP, "{#IFNAME} ({#IFALIAS}) is uitgevallen", map[string][]Sample{oper: s("2", "2", "2")}, false},
		{"device answers", TemplateSNMP, "Geen antwoord via SNMP", map[string][]Sample{upt: rep("5000", 5)}, false},
		{"device is silent", TemplateSNMP, "Geen antwoord via SNMP", map[string][]Sample{upt: late("5000")}, true},

		{"guest runs", vm, "VM draait niet volgens Proxmox", map[string][]Sample{"pve.guest.status": rep("1", 4)}, false},
		{"guest stopped", vm, "VM draait niet volgens Proxmox", map[string][]Sample{"pve.guest.status": rep("0", 4)}, true},
		{"host steals CPU", vm, "Host steelt CPU van de VM", map[string][]Sample{"system.cpu.util[,steal]": rep("60", 12)}, true},
		{"no steal", vm, "Host steelt CPU van de VM", map[string][]Sample{"system.cpu.util[,steal]": rep("0.1", 12)}, false},
		{"VM on its CPU limit", vm, "VM zit aan zijn CPU-limiet", map[string][]Sample{"pve.guest.cpu": rep("99", 17)}, true},

		{"agent alive", TemplateWindows, "Agent meldt zich niet", map[string][]Sample{"cf.monagent.age": s("30")}, false},
		{"agent silent", TemplateWindows, "Agent meldt zich niet", map[string][]Sample{"cf.monagent.age": s("900")}, true},
		{"service restarts", TemplateWindows, "Dienst {#DISPLAYNAME} draait niet", map[string][]Sample{"windows.service.state[{#SERVICE}]": s("1", "0", "1", "1", "1")}, false},
		{"service stopped", TemplateWindows, "Dienst {#DISPLAYNAME} draait niet", map[string][]Sample{"windows.service.state[{#SERVICE}]": rep("0", 6)}, true},
		{"disk full", TemplateWindows, "{#FSNAME}: schijf bijna vol", map[string][]Sample{"windows.fs.size[{#FSNAME},pused]": rep("95", 6)}, true},
		{"many errors in the event log", TemplateWindows, "Veel fouten in het systeemlogboek", map[string][]Sample{"windows.eventlog.count[System,error,15]": s("40")}, true},

		{"site fine", TemplateWebsite, "Site geeft een fout", map[string][]Sample{status: s("200", "200", "200")}, false},
		{"site fails", TemplateWebsite, "Site geeft een fout", map[string][]Sample{status: s("502", "502", "502")}, true},
		{"site fails once", TemplateWebsite, "Site geeft een fout", map[string][]Sample{status: s("502", "200", "200")}, false},
		{"no answer", TemplateWebsite, "Site onbereikbaar", map[string][]Sample{status: late("200")}, true},
		{"certificate ends", TemplateWebsite, "Certificaat van de site verloopt", map[string][]Sample{"tls.cert.days[{HOST.CONN},443]": s("9.5")}, true},
		{"certificate good", TemplateWebsite, "Certificaat van de site verloopt", map[string][]Sample{"tls.cert.days[{HOST.CONN},443]": s("60")}, false},

		{"certificate in ClusterForge", certs, "Certificaat verloopt binnenkort", map[string][]Sample{"cf.certs.expiring[{$CERT.DAYS.WARN}]": s("1")}, true},
		{"none", certs, "Certificaat verloopt binnenkort", map[string][]Sample{"cf.certs.expiring[{$CERT.DAYS.WARN}]": s("0")}, false},
		{"a burst of errors", logs, "Veel fouten in de logs", map[string][]Sample{errs: s("80", "3", "2")}, false},
		{"errors keep coming", logs, "Veel fouten in de logs", map[string][]Sample{errs: s("80", "90", "70", "60")}, true},
		{"firewall silent", fw, "Geen firewall-logs meer", map[string][]Sample{"fw.count[all,900]": s("0")}, true},
		{"port scan", fw, "Mogelijke poortscan", map[string][]Sample{"fw.dst.ports[block,300]": s("80")}, true},
		{"normal blocks", fw, "Mogelijke poortscan", map[string][]Sample{"fw.dst.ports[block,300]": s("4")}, false},
	} {
		got, ok := evalTrigger(t, c.template, shippedTrigger(t, c.template, c.trigger), now, c.hist, nil)
		if !ok || got != c.want {
			t.Errorf("%s (%s): got %v (known %v), want %v", c.name, c.trigger, got, ok, c.want)
		}
	}
}
