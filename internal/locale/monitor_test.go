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
