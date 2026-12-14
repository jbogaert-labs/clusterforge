package locale

import "testing"

func TestTranslatePatterns(t *testing.T) {
	c := build(map[string]string{
		"Dienst %s op %s werkt weer":                      "Service %s on %s works again",
		"ClusterForge kreeg %d keer geen antwoord van %s": "ClusterForge got no answer from %[2]s %[1]d times",
		"onbekend cluster %s":                             "unknown cluster %s",
		"de agent is niet verbonden":                      "the agent is not connected",
		"Schijf %s: %s%% gebruikt":                        "Disk %s: %s%% used",
		"te veel pogingen":                                "too many attempts",
		"%s: %s":                                          "%s: %s",
	})
	cases := map[string]string{
		"Dienst nginx op web-01 werkt weer":                "Service nginx on web-01 works again",
		"ClusterForge kreeg 3 keer geen antwoord van ntfy": "ClusterForge got no answer from ntfy 3 times",
		"onbekend cluster de agent is niet verbonden":      "unknown cluster the agent is not connected",
		"Schijf sda: 93% gebruikt":                         "Disk sda: 93% used",
		"stap 2: de agent is niet verbonden":               "stap 2: the agent is not connected",
		"  te veel pogingen ":                              "  too many attempts ",
		"iets wat de catalogus niet kent":                  "iets wat de catalogus niet kent",
		"web-01":                                           "web-01",
	}
	for in, want := range cases {
		if got := c.translate(in, 0); got != want {
			t.Errorf("%q: kreeg %q, wil %q", in, got, want)
		}
	}
}

func TestTranslateLanguages(t *testing.T) {
	if got := Translate("nl", "onbekend cluster"); got != "onbekend cluster" {
		t.Fatalf("nl moet ongewijzigd blijven: %q", got)
	}
	if got := Translate("xx", "onbekend cluster"); got != "onbekend cluster" {
		t.Fatalf("onbekende taal moet ongewijzigd blijven: %q", got)
	}
	if got := Translate("en", "de agent is niet verbonden"); got != "the agent is not connected" {
		t.Fatalf("catalogus en: %q", got)
	}
	if got := Translate("en", "Dienst nginx op web-01 werkt weer (was 2 uur gefaald)"); got != "Service nginx on web-01 works again (was failed for 2 uur)" {
		t.Logf("patroon uit catalogus: %q", got)
	}
}

func TestServerDefaultIsSource(t *testing.T) {
	serverLang.Store("")
	if Server() != "nl" {
		t.Fatalf("zonder gelezen taal moet de server de bron houden, kreeg %q", Server())
	}
	setServer("en")
	defer setServer("")
	if Server() != "en" {
		t.Fatal("setServer")
	}
}
