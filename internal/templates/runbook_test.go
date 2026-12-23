package templates

import (
	"strings"
	"testing"
	"testing/fstest"
)

// TestRunbook: het draaiboek van een template wordt gelezen en
// gecontroleerd, en de ingebouwde templates die Morgan gebruikt hebben er een.
func TestRunbook(t *testing.T) {
	base := versionYAML("1.0.0", "80")
	ok := base + `runbook:
  about: Een webserver.
  commands:
    - { title: Testen, run: nginx -t, on: all }
  alarms:
    - { alarm: "502", do: Kijk naar de upstream., run: curl -sI http://127.0.0.1/ }
`
	tpl, err := Parse(fstest.MapFS{"template.yaml": &fstest.MapFile{Data: []byte(ok)}})
	if err != nil {
		t.Fatal(err)
	}
	if r := tpl.Runbook; r == nil || r.About != "Een webserver." || len(r.Commands) != 1 || r.Commands[0].On != "all" || len(r.Alarms) != 1 {
		t.Fatalf("runbook: %+v", tpl.Runbook)
	}
	for name, bad := range map[string]string{
		"on":        "runbook:\n  commands:\n    - { title: X, run: y, on: elders }\n",
		"zonder do": "runbook:\n  alarms:\n    - { alarm: X }\n",
		"onbekend":  "runbook:\n  wat: x\n",
	} {
		if _, err := Parse(fstest.MapFS{"template.yaml": &fstest.MapFile{Data: []byte(base + bad)}}); err == nil {
			t.Errorf("%s: geen fout", name)
		}
	}
	for _, name := range []string{"media-platform", "nginx-proxy-manager", "authentik", "clusterforge", "postfix-relay", "homepage", "vaultx", "rustdesk", "docker-ha"} {
		tpl, ok := BuiltinRegistry().Latest(name)
		if !ok || tpl.Runbook == nil || tpl.Runbook.Restart == "" || len(tpl.Runbook.Commands) == 0 {
			t.Errorf("%s heeft geen draaiboek met herstarten en commando's", name)
			continue
		}
		for _, c := range tpl.Runbook.Commands {
			if strings.Contains(c.Run, "{{") {
				t.Errorf("%s: commando %s heeft een parameter; het draaiboek vult die niet in", name, c.Title)
			}
		}
	}
}

// TestRunbookPreUpdate (backlog 291): elk recept dat vóór een nieuwe versie
// zelf een back-up maakt, zegt dat in pre_update; het venster Toepassen
// toont het.
func TestRunbookPreUpdate(t *testing.T) {
	for _, name := range []string{"authentik", "cssthema", "homepage", "vaultx"} {
		tpl, ok := BuiltinRegistry().Latest(name)
		if !ok || tpl.Runbook == nil || !strings.Contains(tpl.Runbook.PreUpdate, "dump") {
			t.Errorf("%s: geen pre_update met de dump", name)
		}
	}
}
