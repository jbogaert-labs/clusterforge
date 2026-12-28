package locale

import "testing"

// The messages of an alarm that goes on: whole sentences, also with the
// last value, a comment or the line of a late delivery behind them.
func TestTranslateAlarmMessages(t *testing.T) {
	for nl, en := range map[string]string{
		"Escalatie, stap 2: het probleem (waarschuwing) op vm is na 3 minuten nog niet bevestigd. Laatste waarde: 12.1.":                                                        "Escalation, step 2: the problem (warning) on vm is still not acknowledged after 3 minutes. Last value: 12.1.",
		"Vertraagd: dit bericht is van 18:39; het kanaal nam het toen niet aan.\nHerinnering: het probleem (hoog) op vm is na 6 minuten nog niet bevestigd. Laatste waarde: 0.": "Delayed: this message is from 18:39; the channel did not accept it then.\nReminder: the problem (high) on vm is still not acknowledged after 6 minutes. Last value: 0.",
		"morgan bevestigde het probleem op vm. looking": "morgan acknowledged the problem on vm. looking",
	} {
		if got := Translate("en", nl); got != en {
			t.Errorf("%q\n got %q\nwant %q", nl, got, en)
		}
	}
}

// The texts of cause above consequence: why a problem that follows from an
// outage did not alert, what the problem of the outage says, and its alert.
func TestTranslateCause(t *testing.T) {
	for nl, en := range map[string]string{
		"gevolg van: uitval van pve-1":                                                                         "consequence of: outage of pve-1",
		"gevolg van: uitval van fw-1 en fw-2":                                                                  "consequence of: outage of fw-1 and fw-2",
		"gevolg van: uitval van postgresql op DB":                                                              "consequence of: outage of postgresql on DB",
		"nog steeds na uitval van pve-1":                                                                       "still there after outage of pve-1",
		"postgresql ligt plat: wat ervan afhangt valt mee uit":                                                 "postgresql is down: what depends on it goes down with it",
		"1 probleem volgt hieruit: web-1: x":                                                                   "1 problem follows from this: web-1: x",
		"2 problemen volgen hieruit: web-1: x; web-1: y":                                                       "2 problems follow from this: web-1: x; web-1: y",
		"7 problemen op 4 hosts volgen hieruit: a: x; b: y en nog 5":                                           "7 problems on 4 hosts follow from this: a: x; b: y and 5 more",
		"Probleem (hoog) op pve-1. Laatste waarde: 2 problemen op 2 hosts volgen hieruit: web-1: x; web-2: y.": "Problem (high) on pve-1. Last value: 2 problems on 2 hosts follow from this: web-1: x; web-2: y.",
		"pve-1: Proxmox-host niet bereikbaar: zijn gasten vallen mee uit":                                      "pve-1: Proxmox host unreachable: its guests go down with it",
		"Opgelost: fw-1: Firewall niet bereikbaar: alles erachter valt mee uit":                                "Resolved: fw-1: Firewall unreachable: everything behind it goes down with it",
	} {
		if got := Translate("en", nl); got != en {
			t.Errorf("%q\n got %q\nwant %q", nl, got, en)
		}
	}
}

// The texts of the weekly drill of the alert chain: its alert and its
// reminders, the message that it is over with how it ended, and the problem
// that a missed drill leaves in the list.
func TestTranslateDrill(t *testing.T) {
	const detail = "Dit is de vaste oefening, er is niets stuk. Bevestig het probleem met de knop in de melding of in de lijst van de monitoring. Zonder bevestiging volgen de latere stappen van je alarmacties"
	const detailEN = "This is the weekly drill, nothing is broken. Acknowledge the problem with the button in the notification or in the list of the monitoring. Without an acknowledgement the later steps of your alert actions follow"
	for nl, en := range map[string]string{
		// The title of the first alert has no word of its own around the
		// name of the host and that of the problem.
		"ClusterForge: Oefening van de meldketen: bevestig deze melding":                                                        "ClusterForge: Drill of the alert chain: acknowledge this alert",
		"Nog open: ClusterForge: Oefening van de meldketen: bevestig deze melding":                                              "Still open: ClusterForge: Drill of the alert chain: acknowledge this alert",
		"Opgelost: ClusterForge: Oefening van de meldketen: bevestig deze melding":                                              "Resolved: ClusterForge: Drill of the alert chain: acknowledge this alert",
		"Probleem (hoog) op ClusterForge. Laatste waarde: " + detail + ".":                                                      "Problem (high) on ClusterForge. Last value: " + detailEN + ".",
		"Herinnering: het probleem (ramp) op ClusterForge is na 60 minuten nog niet bevestigd. Laatste waarde: " + detail + ".": "Reminder: the problem (disaster) on ClusterForge is still not acknowledged after 60 minutes. Last value: " + detailEN + ".",
		// How the drill ended, behind the message that it is over.
		"Het probleem op ClusterForge is voorbij. De oefening is bevestigd door morgan na 3 min.":                                   "The problem on ClusterForge is over. The drill was acknowledged by morgan after 3 min.",
		"Het probleem op ClusterForge is voorbij. De oefening is bevestigd door knop in de melding (ntfy) binnen de minuut.":        "The problem on ClusterForge is over. The drill was acknowledged by button in the notification (ntfy) within a minute.",
		"Het probleem op ClusterForge is voorbij. Niemand bevestigde de oefening binnen 240 minuten: de meldketen is niet bewezen.": "The problem on ClusterForge is over. Nobody acknowledged the drill within 240 minutes: the alert chain is not proven.",
		"Het probleem op web-1 is voorbij.": "The problem on web-1 is over.",
		// The problem of a missed drill, which is only listed.
		"Meldketen niet bewezen: de laatste oefening is niet bevestigd": "Alert chain not proven: the last drill was not acknowledged",
		"De oefening van 2027-01-21 09:00 is niet bevestigd binnen 120 minuten. Kijk na of je meldingen aankomen: Monitoring → Alarmacties toont wat er verstuurd is": "The drill of 2027-01-21 09:00 was not acknowledged within 120 minutes. Check whether your notifications arrive: Monitoring → Alert actions shows what was sent",
		"de oefening zelf heeft al gemeld": "the drill itself has alerted already",
		// The event log.
		"Oefening van de meldketen ingesteld: maandag om 09:00, ernst hoog, 240 minuten wachten op de bevestiging": "Drill of the alert chain set up: Monday at 09:00, severity high, 240 minutes to wait for the acknowledgement",
		"Oefening van de meldketen bevestigd door knop in de melding (ntfy) na 3 minuten":                          "Drill of the alert chain acknowledged by button in the notification (ntfy) after 3 minutes",
		"Oefening van de meldketen bevestigd door iemand na 3 minuten":                                             "Drill of the alert chain acknowledged by someone after 3 minutes",
	} {
		if got := Translate("en", nl); got != en {
			t.Errorf("%q\n got %q\nwant %q", nl, got, en)
		}
	}
}

// What the report of a template import says about a part it left out or
// cannot measure: the reason of a step stands behind the step.
func TestTranslateImportReport(t *testing.T) {
	for nl, en := range map[string]string{
		"voorbewerking stap 2: XMLPATH wordt niet ondersteund":                                                              "preprocessing step 2: XMLPATH is not supported",
		`voorbewerking stap 1 (JSONPATH): JSONPath "x.y" moet met $ beginnen`:                                               `preprocessing step 1 (JSONPATH): JSONPath "x.y" must start with $`,
		`voorbewerking stap 1 (REGEX): reguliere expressie "a(?<!b)c" leest ClusterForge niet`:                              `preprocessing step 1 (REGEX): ClusterForge cannot read the regular expression "a(?<!b)c"`,
		"voorbewerking stap 3 (JAVASCRIPT): het script is geen geldige JavaScript":                                          "preprocessing step 3 (JAVASCRIPT): the script is not valid JavaScript",
		"voorbewerking stap 3 (JAVASCRIPT): het script gebruikt HttpRequest, dat de JavaScript van ClusterForge niet heeft": "preprocessing step 3 (JAVASCRIPT): the script uses HttpRequest, which the JavaScript of ClusterForge does not have",
		"de sleutel moet een LLD-macro bevatten":                                                                            "the key must contain an LLD macro",
		"master-item storage.xml ontbreekt":                                                                                 "master item storage.xml is missing",
		"item zabbix[pool,{#POOL}] niet geïmporteerd":                                                                       "item zabbix[pool,{#POOL}] not imported",
		"het master-item storage.login wordt niet gemeten":                                                                  "the master item storage.login is not measured",
		"het HTTP-item meldt zich aan (BASIC) en dat doet de proxy niet":                                                    "the HTTP item signs in (BASIC) and the proxy does not do that",
		"scriptitems (JavaScript) voert ClusterForge niet uit":                                                              "ClusterForge does not run script items (JavaScript)",
		"logitems van de Zabbix-agent leest ClusterForge niet; een logregel telt wel regels in opgeslagen logs":             "ClusterForge does not read log items of the Zabbix agent; a log rule does count lines in stored logs",
		"de ClusterForge-agent kent deze sleutel niet; hij werkt alleen op een node met een UserParameter ervoor":           "the ClusterForge agent does not know this key; it only works on a node with a UserParameter for it",
		"wat ClusterForge niet zelf kan meten blijft zonder waarde; de lijst zegt waarom":                                   "what ClusterForge cannot measure itself stays without a value; the list says why",
	} {
		if got := Translate("en", nl); got != en {
			t.Errorf("%q\n got %q\nwant %q", nl, got, en)
		}
	}
}

// What a watching node says when ClusterForge answers but does not work,
// and the rule on the NATS of ClusterForge itself.
func TestTranslateWatchReasons(t *testing.T) {
	for nl, en := range map[string]string{
		"de server bereikt zijn database niet":                   "the server cannot reach its database",
		"de database neemt geen wijzigingen aan (alleen-lezen)":  "the database takes no changes (read-only)",
		"NATS werkt niet, dus de agents bereiken de server niet": "NATS does not work, so the agents cannot reach the server",
		"schrijven naar de database mislukt":                     "writing to the database fails",
		"NATS van ClusterForge werkt niet":                       "NATS of ClusterForge does not work",
		"deze server zegt niet of NATS werkt":                    "this server does not say whether NATS works",
	} {
		if got := Translate("en", nl); got != en {
			t.Errorf("%q\n got %q\nwant %q", nl, got, en)
		}
	}
}
