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

func TestTranslateMultiline(t *testing.T) {
	log := "$ docker compose pull\nClusterForge: geen nieuw image voor web; de containers blijven draaien\nklaar"
	want := "$ docker compose pull\nClusterForge: no new image for web; the containers keep running\ndone"
	if got := Translate("en", log); got != want {
		t.Errorf("joblog: %q", got)
	}
	one := "ClusterForge: geen nieuw image voor web; de containers blijven draaien\n"
	if got := Translate("en", one); got != "ClusterForge: no new image for web; the containers keep running\n" {
		t.Errorf("met regeleinde: %q", got)
	}
}

// What the YAML of a Kubernetes object leaves out is a text of the server.
func TestTranslateYAML(t *testing.T) {
	in := "data:\n  token: (verborgen, 6 bytes)\nmetadata:\n  annotations:\n    x/applied: (verborgen)\nspec: (alleen voor beheerders)\n"
	want := "data:\n  token: (hidden, 6 bytes)\nmetadata:\n  annotations:\n    x/applied: (hidden)\nspec: (administrators only)\n"
	if got := Translate("en", in); got != want {
		t.Errorf("yaml: %q", got)
	}
}

func TestTranslateTwoStep(t *testing.T) {
	// fmt.Sprintf(fmt.Sprintf("%%s draait nu %%s, %s", x), a, b): de code en
	// de catalogus hebben %%s, de tekst die de gebruiker ziet %s.
	c := build(map[string]string{"%%s draait nu %%s": "%%s now runs %%s"})
	if got := c.translate("db1 draait nu 11.4", 0); got != "db1 now runs 11.4" {
		t.Errorf("twee stappen: %q", got)
	}
}

func TestTranslateDocument(t *testing.T) {
	c := build(map[string]string{
		"%s niet met %s":                    "%s not with %s",
		"Wijzig dit niet met de hand.":      "Do not edit this by hand.",
		"Een node herstarten":               "Restart a node",
		"Terugzetten: %s.":                  "Restore: %s.",
		"%s is nu down: %s":                 "%s is down now: %s",
		"Waar":                              "Where",
		"Bevinding":                         "Finding",
		"VIP %s heeft geen eigenaar":        "VIP %s has no owner",
		"VIP %s heeft geen failovertest":    "VIP %s has no failover test",
		"Geen gewenste staat: leg die vast": "No desired state: record it",
	})
	doc := "# Web\n\nWijzig dit niet met de hand.\n\n## Een node herstarten\n\n" +
		"| Waar | Bevinding |\n| --- | --- |\n| Web | Web is nu down: VIP 192.0.2.1 heeft geen eigenaar |\n\n" +
		"Terugzetten: [Runbooks](runbooks.md#een-node-herstarten).\n\n```\nWaar\n```\n"
	want := "# Web\n\nDo not edit this by hand.\n\n## Restart a node\n\n" +
		"| Where | Finding |\n| --- | --- |\n| Web | Web is down now: VIP 192.0.2.1 has no owner |\n\n" +
		"Restore: [Runbooks](runbooks.md#restart-a-node).\n\n```\nWaar\n```\n"
	if got := c.translate(doc, 0); got != want {
		t.Errorf("document:\n%s", got)
	}
	list := "VIP 192.0.2.1 heeft geen eigenaar; VIP 192.0.2.1 heeft geen failovertest; Geen gewenste staat: leg die vast"
	if got := c.translate(list, 0); got != "VIP 192.0.2.1 has no owner; VIP 192.0.2.1 has no failover test; No desired state: record it" {
		t.Errorf("list: %q", got)
	}
}
