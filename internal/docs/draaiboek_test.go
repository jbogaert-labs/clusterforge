package docs

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// TestDraaiboek: het draaiboek haalt alles uit wat ClusterForge weet en uit
// het draaiboek van de template, en laat tekst van de template nooit als
// Markdown door.
// Backlog 305: met pre_update een stuk Terugdraaien na een update, met de
// commando's om terug te zetten.
func TestDraaiboekTerugdraaien(t *testing.T) {
	f := fleet()
	c := &f.Clusters[0]
	c.Template.Runbook = &templates.Runbook{
		PreUpdate: "Eerst een dump in /var/backups/x.",
		Commands: []templates.RunbookCommand{
			{Title: "Stand van deze node", Run: "x status", On: "all"},
			{Title: "Back-up van vóór de update terugzetten", Run: "x terugzetten"},
		},
	}
	md := Chapter(c, KindDraaiboek, Opts{Loc: time.UTC})
	for _, want := range []string{"## Terugdraaien na een update", "Vóór een nieuwe versie: Eerst een dump in /var/backups/x.",
		"**Back-up van vóór de update terugzetten**", "Updates → Snapshots"} {
		if !strings.Contains(md, want) {
			t.Errorf("mist %q:\n%s", want, md)
		}
	}
	// Backlog 322: het alarm staat erbij, met het statuscommando.
	if !strings.Contains(md, "### Toepassen mislukt: de nieuwe versie start niet gezond") || !strings.Contains(md, "```sh\nx status\n```") {
		t.Errorf("alarm na een update ontbreekt:\n%s", md)
	}
	if strings.Contains(md, "dan de commando's hieronder: **Stand van deze node**") {
		t.Error("Stand van deze node is geen commando om terug te zetten")
	}
}

func TestDraaiboek(t *testing.T) {
	f := fleet()
	c := &f.Clusters[0]
	c.Template.Runbook = &templates.Runbook{
		About:    "Twee webservers achter een VIP.",
		Restart:  "Herstart nginx alleen na nginx -t.",
		Failover: "Na een overname niets te doen.",
		Backup:   "De site staat in Git [hier](https://evil.example).",
		Commands: []templates.RunbookCommand{{Title: "Config testen", Run: "nginx -t", On: "all"}},
		Alarms:   []templates.RunbookAlarm{{Alarm: "502 Bad Gateway", Do: "Kijk of de upstream draait.", Run: "curl -sI http://127.0.0.1/"}},
	}
	c.Cron.Managed = []CronManaged{{Name: "site", Describe: "elke minuut", Enabled: true, Sync: &CronSync{Source: "/var/www/", Target: "/var/www/"}}}
	md := Chapter(c, KindDraaiboek, Opts{Loc: time.UTC})
	for _, want := range []string{
		"# Web \\*front\\* \\<b\\>: draaiboek",
		"## Wat het is", "Twee webservers achter een VIP.", "| **web-01** | web | `10.0.20.11` | VM 201 op pve1, met HA (Thuislab) |",
		"**Heeft nodig:** postgres in DB.",
		"## Herstarten", "Herstart nginx alleen na nginx -t.", "`systemctl restart nginx.service`", "[Runbooks](runbooks.md#een-node-herstarten)",
		"## Failover", "`10.0.20.100` op `eth0`", "Na een overname niets te doen.", "**VIP overname**: geslaagd op 3 november 2026",
		"## Back-up", "hoogstens 30 uur", "`pbs:backup/vm/1`", "Sync **site**: `/var/www/` naar de andere nodes, elke minuut.",
		"De site staat in Git \\[hier\\](https://evil.example).",
		"## Handige commando's", "**Config testen** (op elke node)", "```sh\nnginx -t\n```",
		"## Alarmen", "### 502 Bad Gateway", "curl -sI http://127.0.0.1/", "### Split-brain", "### Afwijking (drift)", "### Back-up ontbreekt of is ouder dan 30 uur",
		"## Wat recent veranderde", "Nodes: `1` → `2`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("draaiboek mist %q:\n%s", want, md)
		}
	}
	// De alarmen van de template komen voor die van ClusterForge.
	if strings.Index(md, "### 502 Bad Gateway") > strings.Index(md, "### Cluster ligt plat") {
		t.Error("alarm van de template staat niet eerst")
	}

	// Zonder template, VIP, nodes en draaiboek: geen lege of foute stukken.
	bare := Cluster{Name: "Los", Slug: "los", Env: "lab"}
	md = Chapter(&bare, KindDraaiboek, Opts{Loc: time.UTC})
	for _, want := range []string{"geen: dit cluster komt niet uit een template", "Er staan nog geen nodes", "heeft geen VIP", "Er zijn nog geen revisies."} {
		if !strings.Contains(md, want) {
			t.Errorf("leeg draaiboek mist %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "Terugdraaien na een update") {
		t.Error("leeg draaiboek heeft Terugdraaien na een update")
	}
	for _, not := range []string{"Split-brain", "Afwijking", "Handige commando's", "Back-up ontbreekt"} {
		if strings.Contains(md, not) {
			t.Errorf("leeg draaiboek noemt %q", not)
		}
	}
}

func TestSteps(t *testing.T) {
	c := &Cluster{
		Template: &Template{Runbook: &templates.Runbook{
			Commands: []templates.RunbookCommand{{Title: "Status", Run: "app status", On: "vip"}},
			Alarms:   []templates.RunbookAlarm{{Alarm: "Traag", Do: "kijk", Run: "app top"}, {Alarm: "Zonder", Do: "niets"}},
		}},
		VIPs:     []VIP{{Address: "10.0.0.5", Interface: "eth0"}},
		Services: []Svc{{Unit: "app.service"}, {Unit: "app.service"}},
		Nodes:    []Node{{Hostname: "a", HasAgent: true}},
	}
	st := Steps(c)
	var titles []string
	for _, s := range st {
		titles = append(titles, s.Title)
		if len(s.Key) != 16 {
			t.Fatalf("key %q", s.Key)
		}
	}
	want := []string{"Status", "Traag", "Logboek van app.service lezen", "app.service herstarten",
		"Kijken welke node het VIP 10.0.0.5 heeft", "keepalived herstarten", "Agent nakijken", "Schijfruimte bekijken"}
	if !slices.Equal(titles, want) {
		t.Fatalf("titels %v", titles)
	}
	if st[0].On != "vip" || st[4].On != "all" {
		t.Fatalf("on %+v", st)
	}
	if again := Steps(c); again[3].Key != st[3].Key {
		t.Fatal("key niet stabiel")
	}
	if len(Steps(&Cluster{})) != 0 {
		t.Fatal("leeg cluster heeft stappen")
	}
}
