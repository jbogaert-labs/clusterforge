package monitor

import "strconv"

// Templates for the applications ClusterForge deploys (version 4.0 of the
// shipped templates): does the API run, does it answer healthy, and is there
// a recent backup. Link one to the cluster of the application; it brings the
// Linux and database checks along.

const (
	TemplateHomepage  = "ClusterForge homepage"
	TemplateVaultX    = "ClusterForge Vault-X"
	TemplateCssthema  = "ClusterForge cssthema"
	TemplateMedia     = "ClusterForge media"
	TemplateAIVerslag = "ClusterForge AI-verslag"
)

// appSpec is what differs between the applications.
type appSpec struct {
	template, app, intro string
	// unit runs the API; everyNode says whether it runs on every node or
	// only on the one with the main VIP.
	unit      string
	everyNode bool
	// worker runs only on the node with the main VIP; empty without one.
	worker string
	// port and path give the health answer.
	port int
	path string
	// backupUnit makes the nightly backup and backups matches its files;
	// empty when ClusterForge itself makes the dumps.
	backupUnit, backups string
}

func appTemplates(ln, db string) []shippedTemplate {
	var out []shippedTemplate
	for _, a := range []appSpec{
		{template: TemplateHomepage, app: "Homepage", unit: "cf-homepage-api", everyNode: true, worker: "cf-homepage-worker", port: 80, path: "/api/healthz",
			backupUnit: "cf-homepage-backup.service", backups: "/var/backups/homepage/homepage-*.dump"},
		{template: TemplateVaultX, app: "Vault-X", unit: "cf-vaultx", everyNode: true, port: 8000, path: "/health/ready",
			backupUnit: "cf-vaultx-backup.service", backups: "/var/backups/cf-vaultx/vaultx-*.dump"},
		{template: TemplateCssthema, app: "cssthema", unit: "cf-cssthema-api", everyNode: true, worker: "cf-cssthema-worker", port: 80, path: "/readyz",
			backupUnit: "cf-cssthema-backup.service", backups: "/var/backups/cf-cssthema/cssthema-*/database.dump"},
		{template: TemplateMedia, app: "Media", unit: "cf-platform", port: 80, path: "/health/ready",
			intro: " De opslag (SeaweedFS) en de controles die het platform zelf doet, zitten in de template ClusterForge Linux-node."},
	} {
		out = append(out, appTemplate(a, ln, db))
	}
	return append(out, aiVerslagTemplate(ln))
}

func appTemplate(a appSpec, ln, db string) shippedTemplate {
	k := func(key string) string { return "/" + a.template + "/" + key }
	active := "cf.service.active[" + a.unit + "]"
	health := "cf.http.local[" + strconv.Itoa(a.port) + "," + a.path + "]"
	t := shippedTemplate{
		input: TemplateInput{Name: a.template, Linked: []string{ln, db},
			Description: a.app + " op de nodes van zijn HA-cluster: de dienst, het antwoord van de gezondheidscontrole en de back-up, met clustertriggers over alle nodes. Koppel aan het cluster; brengt ClusterForge Linux-node en ClusterForge database mee." + a.intro},
		items: []ItemInput{
			bi(active, a.app+": API draait", "unsigned", "", "1m"),
			bi("cf.vip.main", "Draagt de hoofd-VIP", "unsigned", "", "30s"),
			{Key: health, Name: a.app + ": antwoord van de gezondheidscontrole", Type: "agent", ValueType: "unsigned", Delay: "1m"},
		},
		triggers: []TriggerInput{
			trig(a.app+" draait niet op de node met de VIP", "max("+k(active)+",3m)=0 and min("+k("cf.vip.main")+",3m)=1", 4,
				"De dienst "+a.unit+" staat stil op de node waar de gebruikers uitkomen.", "Agent meldt zich niet"),
			trig(a.app+" antwoordt niet gezond op deze node", "count("+k(health)+",5m,\"eq\",\"200\")=0 and count("+k(health)+",5m)>=3 and min("+k(active)+",5m)=1", 3,
				"De dienst draait, maar "+a.path+" geeft al 5 minuten geen 200: 0 is geen antwoord, 503 meestal een database of worker die niet meedoet.", a.app+" draait niet op de node met de VIP"),
			{Name: a.app + " antwoordt op geen enkele node gezond", Expression: "sum(count_foreach(" + k(health) + ",5m,\"eq\",\"200\"))=0 and sum(count_foreach(" + k(health) + ",5m))>=3",
				Severity: sev(5), Scope: "cluster", Description: a.app + " is onbereikbaar: geen node van het cluster geeft een goed antwoord op " + a.path + "."},
		},
	}
	if a.everyNode {
		t.triggers = append(t.triggers, TriggerInput{Name: a.app + " draait op minder dan twee nodes", Expression: "sum(last_foreach(" + k(active) + "))<2 and count(last_foreach(" + k(active) + "))>1",
			Severity: sev(2), Scope: "cluster", Description: "De API draait op elke node, zodat de VIP kan verhuizen. Valt deze node weg, dan is er geen reserve."})
	}
	if a.worker != "" {
		w := "cf.service.active[" + a.worker + "]"
		t.items = append(t.items, bi(w, a.app+": worker draait", "unsigned", "", "1m"))
		t.triggers = append(t.triggers, trig("De worker van "+a.app+" draait niet", "max("+k(w)+",5m)=0 and min("+k("cf.vip.main")+",5m)=1", 3,
			"De worker hoort op de node met de hoofd-VIP te draaien; achtergrondtaken blijven liggen.", a.app+" draait niet op de node met de VIP"),
			// A worker that keeps running after the VIP left: five minutes
			// is longer than a failover takes.
			trig("De worker van "+a.app+" draait op een node zonder de VIP", "min("+k(w)+",5m)=1 and max("+k("cf.vip.main")+",5m)=0 and count("+k(w)+",5m)>=3", 3,
				"De worker hoort alleen op de node met de hoofd-VIP te draaien. Hier draait hij al 5 minuten zonder de VIP; draait hij ook op de node met de VIP, dan lopen achtergrondtaken dubbel."),
			TriggerInput{Name: "De worker van " + a.app + " draait op meer dan één node", Expression: "sum(min_foreach(" + k(w) + ",5m))>1",
				Severity: sev(4), Scope: "cluster", Description: "De worker draait al 5 minuten op meer dan één node tegelijk: achtergrondtaken lopen dubbel, zoals mails of verwerkingen. Stop hem op de nodes zonder de hoofd-VIP."})
	}
	if a.backupUnit != "" {
		res, age := "systemd.unit.info["+a.backupUnit+",Result]", "cf.file.age["+a.backups+"]"
		t.input.Macros = []Macro{m("{$APP.BACKUP.AGE.MAX}", "93600", "Seconden zonder nieuwe back-up op een van de nodes (26 uur)")}
		t.items = append(t.items,
			ItemInput{Key: res, Name: a.app + ": resultaat van de laatste back-up", Type: "agent", ValueType: "char", Delay: "5m"},
			ItemInput{Key: age, Name: a.app + ": leeftijd van de nieuwste back-up", Type: "agent", ValueType: "float", Units: "s", Delay: "15m"})
		t.triggers = append(t.triggers,
			trig("De back-up van "+a.app+" mislukte", "find("+k(res)+",,\"regexp\",\"^(success|exec-condition)?$\")=0", 3,
				"De laatste run van "+a.backupUnit+" mislukte; het logboek van die dienst zegt waarom. Een node die de back-up bewust overslaat (exec-condition, een stand-by) telt niet."),
			TriggerInput{Name: a.app + " heeft geen recente back-up", Expression: "count(last_foreach(" + k(age) + "),\"le\",{$APP.BACKUP.AGE.MAX})=count(last_foreach(" + k(age) + "),\"lt\",0) and count(last_foreach(" + k(age) + "))>0",
				Severity: sev(3), Scope: "cluster", Description: "Geen enkele node heeft een back-up van de laatste 26 uur in " + a.backups + ". De back-up draait maar op één node; daarom telt het hele cluster."})
	}
	return t
}

// aiVerslagTemplate is AI-verslag, which runs on one machine without a VIP.
func aiVerslagTemplate(ln string) shippedTemplate {
	const name = TemplateAIVerslag
	k := func(key string) string { return "/" + name + "/" + key }
	const web, timer, ollama, health = "systemd.unit.info[aiverslag-web.service,ActiveState]", "systemd.unit.info[aiverslag-run.timer,ActiveState]", "systemd.unit.info[ollama.service,ActiveState]", "cf.http.local[8088,/api/app/ping]"
	unit := func(key, title string) ItemInput {
		return ItemInput{Key: key, Name: title, Type: "agent", ValueType: "char", Delay: "1m"}
	}
	result := func(u string) string { return "systemd.unit.info[aiverslag-" + u + ".service,Result]" }
	failed := func(u string) string {
		return "find(" + k(result(u)) + ",,\"regexp\",\"^(success|exec-condition)?$\")=0"
	}
	down := func(key string) string {
		return "count(" + k(key) + ",#3,\"regexp\",\"^(active|activating|reloading)$\")=0 and count(" + k(key) + ",#3)=3"
	}
	return shippedTemplate{
		input: TemplateInput{Name: name, Linked: []string{ln},
			Description: "AI-verslag op zijn eigen machine: de webdienst, het antwoord van de API, de geplande analyses en Ollama. Koppel aan de host; brengt ClusterForge Linux-node mee. De back-up is die van de gast in Proxmox."},
		items: []ItemInput{
			unit(web, "AI-verslag: webdienst"),
			{Key: health, Name: "AI-verslag: antwoord van de API", Type: "agent", ValueType: "unsigned", Delay: "1m"},
			unit(timer, "AI-verslag: planning van de analyses"),
			unit(ollama, "Ollama"),
			unit(result("run"), "AI-verslag: resultaat van de laatste analyse"),
			unit(result("inzicht"), "AI-verslag: resultaat van het laatste inzicht"),
			unit(result("werker"), "AI-verslag: resultaat van de werker"),
		},
		triggers: []TriggerInput{
			trig("AI-verslag draait niet", down(web), 4, "De dienst aiverslag-web staat stil.", "Agent meldt zich niet"),
			trig("AI-verslag antwoordt niet", "count("+k(health)+",5m,\"eq\",\"200\")=0 and count("+k(health)+",5m)>=3", 4,
				"De webdienst draait, maar /api/app/ping geeft al 5 minuten geen 200.", "AI-verslag draait niet"),
			trig("AI-verslag plant geen analyses", down(timer), 3, "De timer aiverslag-run staat uit; er komen geen nieuwe verslagen.", "Agent meldt zich niet"),
			trig("Ollama draait niet", down(ollama), 3, "Zonder Ollama kan AI-verslag niets analyseren.", "Agent meldt zich niet"),
			trig("Een analyse van AI-verslag mislukte", failed("run")+" or "+failed("inzicht")+" or "+failed("werker"), 2,
				"De laatste run van aiverslag-run, aiverslag-inzicht of aiverslag-werker mislukte; het logboek van die dienst zegt waarom."),
		},
	}
}
