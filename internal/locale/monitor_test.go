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
