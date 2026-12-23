package templates

import (
	"regexp"
	"testing"
)

// dutchWord are words that give away a Dutch label.
var dutchWord = regexp.MustCompile(`(?i)\b(van|voor|naar|niet|geen|erbij|bewaren|sleutel|geheime?|taal|tijdzone|meldingen|aanmelden|nieuw|netwerken|ontvangen|verplicht|zoeken|publieke?|poorten|tussen|zet)\b`)

// The English form of a template has no Dutch labels left.
func TestEnglishLabels(t *testing.T) {
	for _, tpl := range Builtin() {
		_, _, params := tpl.Text("en")
		for _, p := range params {
			if w := dutchWord.FindString(p.Label); w != "" {
				t.Errorf("%s: the English label of %s is Dutch: %q", tpl.Name, p.Name, p.Label)
			}
		}
	}
}
