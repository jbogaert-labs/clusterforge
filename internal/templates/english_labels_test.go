package templates

import (
	"regexp"
	"testing"
)

// dutchWord are words that give away a Dutch label.
var dutchWord = regexp.MustCompile(`(?i)\b(van|voor|naar|niet|geen|erbij|bewaren|sleutel|geheime?|taal|tijdzone|meldingen|aanmelden|nieuw|netwerken|ontvangen|verplicht|zoeken|publieke?|poorten|tussen|zet)\b`)

// The English form of a template has no Dutch labels left. The lists of
// proxies get theirs together with the feature that fills them in (#168).
func TestEnglishLabels(t *testing.T) {
	skip := map[string]bool{"cssthema.trusted_proxies": true, "vaultx.trusted_proxies": true, "homepage.npm_ip": true, "media-platform.trusted_proxies": true}
	for _, tpl := range Builtin() {
		_, _, params := tpl.Text("en")
		for _, p := range params {
			if w := dutchWord.FindString(p.Label); w != "" && !skip[tpl.Name+"."+p.Name] {
				t.Errorf("%s: the English label of %s is Dutch: %q", tpl.Name, p.Name, p.Label)
			}
		}
	}
}
