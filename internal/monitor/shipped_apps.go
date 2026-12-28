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
	// parts are what the health answer says about itself.
	parts []healthPart
	// checksKey and checksPath are an item with every check of the health
	// answer, for an answer that keeps them in one place. The rule on the
	// answer as a whole shows it: it names a check no rule knows.
	checksKey, checksPath string
	// builtFile is the file the application keeps the version in that
	// is built on the node, which the agent reads; builtItem is an item
	// of ClusterForge itself that names that version instead. Either is
	// for the rule that says when another version became active.
	builtFile, builtItem string
}

// healthPart is one thing the health answer of an application says about
// itself, such as its database or its migrations. It becomes an item made
// from the answer and a rule that names the part, so that the alert says
// what is wrong and not only that the answer is not healthy.
type healthPart struct {
	// key is the key of the item, path where the value stands in the
	// answer (JSONPath).
	key, path string
	// item and rule are the names of the item and of the rule.
	item, rule string
	// good matches a value that is fine, whatever its case. A part the
	// answer does not have gives an empty value, which says nothing.
	good string
	// window is how long the part has to be wrong and least how many
	// values there have to be in it; severity is that of the rule.
	window   string
	least    int
	severity int
	desc     string
	// cause marks a part that explains an unhealthy answer, such as the
	// database: the rule on the answer itself waits behind it. last is the
	// rule that only speaks when no cause does: it waits behind the causes,
	// and the rule on the answer waits behind it.
	cause, last bool
}

// vipPort is where an application answers on the VIP of its cluster: the
// port its users, or the proxy in front of them, come in on.
const vipPort = "80"

// vipAnswers are the answers through the VIP that show the application is
// reachable there. A redirect or a refusal counts: the web server on the
// VIP answered. No answer (0) and an error of the server (5xx) do not.
const vipAnswers = "200-499"

// healthWindow is how long a part of the health answer has to be wrong: as
// long as the answer itself has to be unhealthy, so that a failure of the
// whole cluster opens its one cluster problem and not a problem per node
// first.
const healthWindow = "5m"

func databasePart(key, path, good, app string) healthPart {
	return healthPart{key: key, path: path, good: good, window: healthWindow, least: 3, severity: 3, cause: true,
		item: app + ": database volgens de gezondheidscontrole", rule: app + " bereikt zijn database niet",
		desc: "De gezondheidscontrole van " + app + " op deze node meldt al 5 minuten dat de database niet in orde is. De waarde is wat ze meldt. Kijk eerst naar de problemen van de database zelf: antwoordt ze, en staat haar VIP bij de leider? Is de database in orde, dan bereikt deze node haar niet: het netwerk, de firewall of het wachtwoord."}
}

func statusPart(key, path, good, app string) healthPart {
	return healthPart{key: key, path: path, good: good, window: healthWindow, least: 3, severity: 3, last: true,
		item: app + ": stand volgens de gezondheidscontrole", rule: "De gezondheidscontrole van " + app + " meldt een fout",
		desc: "De gezondheidscontrole van " + app + " op deze node meldt al 5 minuten zelf dat er iets mis is, en geen van de regels over een onderdeel van dat antwoord zegt wat. De waarde is de stand die ze meldt, met daarachter haar controles als het antwoord die apart noemt. Het item met de inhoud van het gezondheidsantwoord toont alles wat ze zegt."}
}

func appTemplates(ln, db string) []shippedTemplate {
	var out []shippedTemplate
	for _, a := range []appSpec{
		{template: TemplateHomepage, app: "Homepage", unit: "cf-homepage-api", everyNode: true, worker: "cf-homepage-worker", port: 80, path: "/api/healthz",
			backupUnit: "cf-homepage-backup.service", backups: "/var/backups/homepage/homepage-*.dump",
			builtFile: "/var/lib/cf-homepage/gebouwd",
			parts: []healthPart{
				{key: "homepage.health.restart", path: "$.herstart", good: "false", window: "15m", least: 12, severity: 2,
					item: "Homepage: herstart nodig volgens de gezondheidscontrole", rule: "Homepage vraagt een herstart",
					desc: "De API van Homepage op deze node meldt al een kwartier dat ze een herstart nodig heeft: er staat een nieuwe versie klaar terwijl de oude nog draait. Herstart cf-homepage-api op deze node; bij een update via ClusterForge gebeurt dat vanzelf, dus kijk dan of die update afgewerkt is."},
				statusPart("homepage.health.ok", "$.ok", "true", "Homepage"),
			}},
		{template: TemplateVaultX, app: "Vault-X", unit: "cf-vaultx", everyNode: true, port: 8000, path: "/health/ready",
			backupUnit: "cf-vaultx-backup.service", backups: "/var/backups/cf-vaultx/vaultx-*.dump",
			builtFile: "/var/lib/cf-vaultx/gebouwd",
			parts: []healthPart{
				databasePart("vaultx.health.database", "$.database", "up|ok", "Vault-X"),
				{key: "vaultx.health.migrations", path: "$.migrations", good: "ok", window: healthWindow, least: 3, severity: 3, cause: true,
					item: "Vault-X: migraties volgens de gezondheidscontrole", rule: "De migraties van Vault-X zijn niet in orde",
					desc: "De gezondheidscontrole van Vault-X op deze node meldt al 5 minuten dat de migraties niet in orde zijn: het schema van de database hoort bij een andere versie dan de code die draait, bijvoorbeeld na een update die halverwege stopte. De waarde is wat ze meldt. De migraties draaien bij de start van cf-vaultx; het logboek van die dienst zegt wat er misging."},
				statusPart("vaultx.health.status", "$.status", "ok", "Vault-X"),
			}},
		{template: TemplateCssthema, app: "cssthema", unit: "cf-cssthema-api", everyNode: true, worker: "cf-cssthema-worker", port: 80, path: "/readyz",
			backupUnit: "cf-cssthema-backup.service", backups: "/var/backups/cf-cssthema/cssthema-*/database.dump",
			builtFile: "/var/lib/cssthema/geinstalleerde-commit",
			checksKey: "cssthema.health.checks", checksPath: "$.checks",
			parts: []healthPart{
				databasePart("cssthema.health.database", "$.checks.database", "ok", "cssthema"),
				{key: "cssthema.health.redis", path: "$.checks.redis", good: "ok", window: healthWindow, least: 3, severity: 3, cause: true,
					item: "cssthema: Redis volgens de gezondheidscontrole", rule: "cssthema bereikt Redis niet",
					desc: "De gezondheidscontrole van cssthema op deze node meldt al 5 minuten dat Redis niet in orde is. De waarde is wat ze meldt. Redis draait op de node zelf: kijk of redis-server draait; het logboek van cf-cssthema-api zegt meer."},
				statusPart("cssthema.health.status", "$.status", "ok", "cssthema"),
			}},
		{template: TemplateMedia, app: "Media", unit: "cf-platform", port: 80, path: "/health/ready",
			intro:     " De opslag (SeaweedFS) en de controles die het platform zelf doet, zitten in de template ClusterForge Linux-node.",
			builtItem: "cf.app.version[media-platform]",
			checksKey: "media.health.checks", checksPath: "$.checks",
			parts: []healthPart{
				databasePart("media.health.database", "$.checks.database", "ok", "Media"),
				{key: "media.health.data", path: "$.checks.data", good: "ok", window: healthWindow, least: 3, severity: 3, cause: true,
					item: "Media: gedeelde opslag volgens de gezondheidscontrole", rule: "Media bereikt de gedeelde opslag niet",
					desc: "De gezondheidscontrole van het mediaplatform op deze node meldt al 5 minuten dat het de map met de bestanden niet kan lezen: de koppeling met SeaweedFS. De waarde is wat ze meldt; geen antwoord is een koppeling die hangt, een fout met een nummer een koppeling die weg is. De controles van het platform op deze node (bestanden gemount, SeaweedFS) zeggen meer."},
				statusPart("media.health.status", "$.status", "ok", "Media"),
			}},
	} {
		out = append(out, appTemplate(a, ln, db))
	}
	return append(out, aiVerslagTemplate(ln))
}

func appTemplate(a appSpec, ln, db string) shippedTemplate {
	k := func(key string) string { return "/" + a.template + "/" + key }
	active := "cf.service.active[" + a.unit + "]"
	health := "cf.http.local[" + strconv.Itoa(a.port) + "," + a.path + "]"
	body := "cf.http.local.body[" + strconv.Itoa(a.port) + "," + a.path + ",any]"
	viaVIP := "cf.http.vip[" + ClusterVIPMacro + "," + vipPort + "," + a.path + "]"
	// answered counts the nodes that got an answer through the VIP in the
	// last three minutes. Counting nodes is never unknown, also when no
	// node has a value: the rule then decides, and closes what was open.
	answered := "count(count_foreach(" + k(viaVIP) + ",3m,\"in\",\"" + vipAnswers + "\"),\"gt\",0)"
	// The rule on the answer itself waits behind the rules that say what
	// is wrong with it: causes are the parts that explain it.
	var causes []string
	unhealthyAfter := []string{a.app + " draait niet op de node met de VIP"}
	for _, p := range a.parts {
		if p.cause {
			causes = append(causes, p.rule)
		}
		if p.cause || p.last {
			unhealthyAfter = append(unhealthyAfter, p.rule)
		}
	}
	t := shippedTemplate{
		input: TemplateInput{Name: a.template, Linked: []string{ln, db},
			Description: a.app + " op de nodes van zijn HA-cluster: de dienst, het antwoord van de gezondheidscontrole met wat ze zelf over haar onderdelen zegt, het antwoord via de VIP en de back-up, met clustertriggers over alle nodes. Koppel aan het cluster; brengt ClusterForge Linux-node en ClusterForge database mee." + a.intro},
		items: []ItemInput{
			bi(active, a.app+": API draait", "unsigned", "", "1m"),
			bi("cf.vip.main", "Draagt de hoofd-VIP", "unsigned", "", "30s"),
			{Key: health, Name: a.app + ": antwoord van de gezondheidscontrole", Type: "agent", ValueType: "unsigned", Delay: "1m"},
			{Key: body, Name: a.app + ": inhoud van het gezondheidsantwoord", Type: "agent", ValueType: "text", Delay: "1m"},
			{Key: viaVIP, Name: a.app + ": antwoord via de VIP", Type: "agent", ValueType: "unsigned", Delay: "1m"},
		},
		triggers: []TriggerInput{
			trig(a.app+" draait niet op de node met de VIP", "max("+k(active)+",3m)=0 and min("+k("cf.vip.main")+",3m)=1", 4,
				"De dienst "+a.unit+" staat stil op de node waar de gebruikers uitkomen.", "Agent meldt zich niet"),
			trig(a.app+" antwoordt niet gezond op deze node", "count("+k(health)+",5m,\"eq\",\"200\")=0 and count("+k(health)+",5m)>=3 and min("+k(active)+",5m)=1", 3,
				"De dienst draait, maar "+a.path+" geeft al 5 minuten geen 200: 0 is geen antwoord, 503 meestal een database of worker die niet meedoet. Zegt het antwoord zelf wat er mis is, dan meldt de regel over dat onderdeel het en zwijgt deze.", unhealthyAfter...),
			{Name: a.app + " antwoordt op geen enkele node gezond", Expression: "sum(count_foreach(" + k(health) + ",5m,\"eq\",\"200\"))=0 and sum(count_foreach(" + k(health) + ",5m))>=3",
				Severity: sev(5), Scope: "cluster", Description: a.app + " is onbereikbaar: geen node van het cluster geeft een goed antwoord op " + a.path + "."},
			// Through the VIP: no node gets an answer there, while a node
			// does answer healthy on its own address; without such a node
			// the rule above says it. That node is looked for in a shorter
			// period than the silence of the VIP, so that an application
			// that fails everywhere at once never opens this rule first,
			// however the two items are spread over the minute. Any answer
			// of the web server counts, also a redirect or a refusal: what
			// the application says is judged on the node itself. Once open
			// it stays open until a node gets an answer again or no node
			// asks any more, so that it does not close when the last
			// healthy node fails too. "No node asks any more" is a sum,
			// which is unknown as long as no node has a full period of
			// history: right after a start of the server nobody asked as
			// far as the engine knows, and that must not close a problem.
			{Name: a.app + " is via de VIP niet bereikbaar",
				Expression:         answered + "=0 and count(count_foreach(" + k(viaVIP) + ",3m),\"ge\",2)>0 and count(count_foreach(" + k(health) + ",2m,\"eq\",\"200\"),\"gt\",0)>0",
				RecoveryExpression: answered + ">0 or sum(count_foreach(" + k(viaVIP) + ",3m))=0",
				Severity:           sev(5), Scope: "cluster",
				Description: "Geen node van het cluster krijgt al 3 minuten een antwoord op " + a.path + " via de VIP van het cluster (poort " + vipPort + "), terwijl minstens één node op zijn eigen adres gezond antwoordt. Gebruikers komen dus nergens uit: de VIP staat op geen enkele node, de webserver luistert niet op de VIP, of de node met de VIP is zelf niet gezond en geeft hem niet af. Het item \"" + a.app + ": antwoord via de VIP\" toont per node wat hij kreeg: 0 is geen antwoord, 502 of 503 een dienst die niet meedoet. Kijk naar keepalived en naar de problemen van de node met de VIP. De nodes vragen het zelf; of de VIP ook van buiten het cluster bereikbaar is, bewaakt de plug-in \"VIP van buiten bereikbaar\"."},
		},
	}
	// What the answer says about its parts: every part is an item made
	// from the answer and a rule of its own.
	//
	// fromAnswer is an item made from the answer. A part the answer does
	// not have, or an answer that is not JSON, gives an empty value and no
	// error: the rules on the answer itself say that something is wrong.
	fromAnswer := func(key, name, path string) ItemInput {
		return ItemInput{Key: key, Name: name, Type: "dependent", MasterKey: body, ValueType: "char",
			Preprocessing: []Step{{Type: "JSONPATH", Parameters: []string{path}, ErrorHandler: "CUSTOM_VALUE"}}}
	}
	if a.checksKey != "" {
		t.items = append(t.items, fromAnswer(a.checksKey, a.app+": alle controles van de gezondheidscontrole", a.checksPath))
	}
	for _, p := range a.parts {
		t.items = append(t.items, fromAnswer(p.key, p.item, p.path))
		expr := "count(" + k(p.key) + "," + p.window + ",\"iregexp\",\"^(" + p.good + "|)$\")=0 and count(" + k(p.key) + "," + p.window + ")>=" + strconv.Itoa(p.least) + " and info(" + k(p.key) + ")"
		var after []string
		if p.last {
			after = causes
			if a.checksKey != "" {
				expr += " and info(" + k(a.checksKey) + ")"
			}
		}
		t.triggers = append(t.triggers, trig(p.rule, expr, p.severity, p.desc, after...))
	}
	if a.builtFile != "" || a.builtItem != "" {
		it := bi(a.builtItem, a.app+": gebouwde versie", "char", "", "5m")
		if a.builtFile != "" {
			it = ItemInput{Key: "vfs.file.contents[" + a.builtFile + "]", Name: it.Name, Type: "agent", ValueType: "char", Delay: "15m"}
		}
		t.items = append(t.items, tracked(it))
		t.triggers = append(t.triggers, changed(a.app+": andere versie actief", k(it.Key),
			"Op deze node is een andere versie van "+a.app+" gebouwd dan bij de vorige meting: de app is bijgewerkt of teruggezet. De waarde is wat de app van haar build bijhoudt: de versie, de commit of beide. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand."))
	}
	if !a.everyNode {
		// Five minutes is longer than a failover takes: the node that
		// loses the VIP stops the service while the other starts it.
		t.triggers = append(t.triggers, TriggerInput{Name: a.app + " draait op meer dan één node", Expression: "sum(min_foreach(" + k(active) + ",5m))>1",
			Severity: sev(4), Scope: "cluster", Description: "De dienst " + a.unit + " draait al 5 minuten op meer dan één node tegelijk, terwijl hij alleen op de node met de hoofd-VIP hoort te draaien. Geplande taken lopen dan dubbel en twee keer dezelfde app schrijft in dezelfde database en opslag. Stop de dienst op de nodes zonder de hoofd-VIP en kijk in het logboek van keepalived waarom hij daar niet stopte."})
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

// aiVerslagTemplate is AI-verslag, which runs on one machine without a VIP:
// its two services, the answer and the speed of its API, its four planned
// jobs (timer, result and the time since the last run ended) and Ollama
// with its models.
//
// The worker, the alert watcher and the snapshot to GitHub are not part of
// every installation. Their rules keep silent where the unit is not there:
// the age of a unit that does not exist is not applicable, and the rules on
// the state of such a unit look at whether systemd knows it.
func aiVerslagTemplate(ln string) shippedTemplate {
	const name = TemplateAIVerslag
	k := func(key string) string { return "/" + name + "/" + key }
	const (
		web     = "systemd.unit.info[aiverslag-web.service,ActiveState]"
		watcher = "systemd.unit.info[aiverslag-meldwachter.service,ActiveState]"
		ollama  = "systemd.unit.info[ollama.service,ActiveState]"
		health  = "cf.http.local[8088,/api/app/ping]"
		speed   = "cf.http.local.time[8088,/api/app/ping]"
		tags    = "cf.http.local[11434,/api/tags]"
		models  = "cf.http.local.body[11434,/api/tags]"
		loaded  = "cf.http.local.body[11434,/api/ps]"
	)
	unit := func(key, title string) ItemInput {
		return ItemInput{Key: key, Name: title, Type: "agent", ValueType: "char", Delay: "1m"}
	}
	timer := func(job string) string { return "systemd.unit.info[aiverslag-" + job + ".timer,ActiveState]" }
	result := func(job string) string { return "systemd.unit.info[aiverslag-" + job + ".service,Result]" }
	age := func(job string) string { return "cf.unit.age[aiverslag-" + job + ".service]" }
	since := func(job, title, delay string) ItemInput {
		return ItemInput{Key: age(job), Name: title, Type: "agent", ValueType: "float", Units: "s", Delay: delay}
	}
	// known is whether systemd knows a unit: loaded, not-found or masked.
	known := func(u string) string { return "systemd.unit.info[aiverslag-" + u + ",LoadState]" }
	part := func(u, title string) ItemInput {
		return ItemInput{Key: known(u), Name: title, Type: "agent", ValueType: "char", Delay: "5m"}
	}
	// count gives the number of entries in the list "models" of a status
	// page of Ollama.
	count := func(key, title, delay string) ItemInput {
		return ItemInput{Key: key, Name: title, Type: "agent", ValueType: "unsigned", Delay: delay,
			Preprocessing: []Step{{Type: "JSONPATH", Parameters: []string{"$.models[*].length()"}}}}
	}
	failed := func(job string) string {
		return "find(" + k(result(job)) + ",,\"regexp\",\"^(success|exec-condition)?$\")=0"
	}
	down := func(key string) string {
		return "count(" + k(key) + ",#3,\"regexp\",\"^(active|activating|reloading)$\")=0 and count(" + k(key) + ",#3)=3"
	}
	// there is false for a part that is not installed, or that the
	// administrator masked.
	there := func(u string) string {
		return "find(" + k(known(u)) + ",,\"regexp\",\"^(not-found|masked)$\")=0"
	}
	silent := func(key string) string {
		return "count(" + k(key) + ",5m,\"eq\",\"200\")=0 and count(" + k(key) + ",5m)>=3"
	}
	// overdue is true when no run of a job ended for longer than its
	// macro allows: the last one ended longer ago, or none ended since
	// the machine started and that is longer ago (a negative age).
	overdue := func(job, limit string) string {
		return "(min(" + k(age(job)) + ",10m)>" + limit + " or max(" + k(age(job)) + ",10m)<-" + limit + ") and info(abs(last(" + k(age(job)) + ")),\"s\")"
	}
	return shippedTemplate{
		input: TemplateInput{Name: name, Linked: []string{ln},
			Description: "AI-verslag op zijn eigen machine: de webdienst en de meldwachter, het antwoord en de snelheid van de API, de geplande taken (analyse, inzicht, werker en de momentopname naar GitHub) en Ollama met zijn modellen. De regels van een onderdeel dat niet op de machine staat zwijgen. Koppel aan de host; brengt ClusterForge Linux-node mee. De back-up is die van de gast in Proxmox.",
			Macros: []Macro{
				m("{$AIV.WEB.SLOW}", "3000", "Antwoordtijd van de API in milliseconden waarboven AI-verslag traag is, 10 minuten lang"),
				m("{$AIV.RUN.MAXAGE}", "8400", "Seconden zonder een analyse die eindigde, waarna ze te lang niet gedraaid heeft (ze start elk uur en mag 50 minuten duren)"),
				m("{$AIV.INZICHT.MAXAGE}", "1800", "Seconden zonder een inzicht dat eindigde, waarna het te lang niet gedraaid heeft (het start elke 10 minuten)"),
				m("{$AIV.WERKER.MAXAGE}", "2400", "Seconden zonder een beurt van de werker die eindigde, waarna hij te lang niet gedraaid heeft (hij start elke 5 minuten en mag 30 minuten duren)"),
				m("{$AIV.GITHUB.MAXAGE}", "93600", "Seconden zonder een momentopname naar GitHub die eindigde, waarna ze te lang niet gedraaid heeft (ze start elke nacht)"),
			}},
		items: []ItemInput{
			unit(web, "AI-verslag: webdienst"),
			unit(watcher, "AI-verslag: meldwachter"),
			part("meldwachter.service", "AI-verslag: aanwezigheid van de meldwachter"),
			{Key: health, Name: "AI-verslag: antwoord van de API", Type: "agent", ValueType: "unsigned", Delay: "1m"},
			{Key: speed, Name: "AI-verslag: antwoordtijd van de API", Type: "agent", ValueType: "unsigned", Units: "ms", Delay: "1m"},
			unit(timer("run"), "AI-verslag: planning van de analyses"),
			unit(timer("inzicht"), "AI-verslag: planning van het inzicht"),
			unit(timer("werker"), "AI-verslag: planning van de werker"),
			part("werker.timer", "AI-verslag: aanwezigheid van de werker"),
			unit(timer("github"), "AI-verslag: planning van de momentopname naar GitHub"),
			part("github.timer", "AI-verslag: aanwezigheid van de momentopname naar GitHub"),
			unit(result("run"), "AI-verslag: resultaat van de laatste analyse"),
			unit(result("inzicht"), "AI-verslag: resultaat van het laatste inzicht"),
			unit(result("werker"), "AI-verslag: resultaat van de werker"),
			unit(result("github"), "AI-verslag: resultaat van de laatste momentopname naar GitHub"),
			since("run", "AI-verslag: tijd sinds de laatste analyse eindigde", "1m"),
			since("inzicht", "AI-verslag: tijd sinds het laatste inzicht eindigde", "1m"),
			since("werker", "AI-verslag: tijd sinds de werker eindigde", "1m"),
			since("github", "AI-verslag: tijd sinds de laatste momentopname naar GitHub eindigde", "5m"),
			unit(ollama, "Ollama"),
			{Key: tags, Name: "Ollama: antwoord van de API", Type: "agent", ValueType: "unsigned", Delay: "1m"},
			count(models, "Ollama: geïnstalleerde modellen", "2m"),
			count(loaded, "Ollama: geladen modellen", "1m"),
			tracked(bi("cf.aiverslag.version", "AI-verslag: versie", "char", "", "5m")),
		},
		triggers: []TriggerInput{
			trig("AI-verslag draait niet", down(web), 4, "De dienst aiverslag-web staat stil.", "Agent meldt zich niet"),
			trig("AI-verslag antwoordt niet", silent(health), 4,
				"De webdienst draait, maar /api/app/ping geeft al 5 minuten geen 200.", "AI-verslag draait niet"),
			trig("AI-verslag is traag", "min("+k(speed)+",10m)>{$AIV.WEB.SLOW} and info("+k(speed)+")", 2,
				"De API van AI-verslag doet er al 10 minuten langer over dan {$AIV.WEB.SLOW} milliseconden om te antwoorden. Kijk of de machine het druk heeft: een lopende analyse, weinig geheugen of een trage schijf.", "AI-verslag antwoordt niet", "AI-verslag draait niet"),
			trig("De meldwachter van AI-verslag draait niet", down(watcher)+" and "+there("meldwachter.service"), 4,
				"De dienst aiverslag-meldwachter staat stil: syslog en SNMP-traps worden niet meer verwerkt, en de werker neemt de escalaties over, minder stipt. Op een installatie zonder meldwachter zwijgt deze regel.", "Agent meldt zich niet"),
			trig("AI-verslag plant geen analyses", down(timer("run")), 3, "De timer aiverslag-run staat uit; er komen geen nieuwe verslagen.", "Agent meldt zich niet"),
			trig("AI-verslag plant geen inzichten", down(timer("inzicht")), 3, "De timer aiverslag-inzicht staat uit; het inzicht wordt niet meer bijgewerkt.", "Agent meldt zich niet"),
			trig("AI-verslag plant de werker niet", down(timer("werker"))+" and "+there("werker.timer"), 3,
				"De timer aiverslag-werker staat uit; het werk dat de werker oppakt blijft liggen. Op een installatie zonder werker zwijgt deze regel.", "Agent meldt zich niet"),
			trig("AI-verslag plant geen momentopname naar GitHub", down(timer("github"))+" and "+there("github.timer"), 3,
				"De timer aiverslag-github staat uit; de nachtelijke momentopname naar GitHub komt niet meer. Op een installatie zonder die taak zwijgt deze regel.", "Agent meldt zich niet"),
			trig("AI-verslag: analyse te lang niet gedraaid", overdue("run", "{$AIV.RUN.MAXAGE}"), 3,
				"Er eindigde al langer dan {$AIV.RUN.MAXAGE} seconden geen analyse, of geen enkele sinds de machine zo lang geleden startte. De timer staat aan, dus een run hangt of start niet: het logboek van aiverslag-run zegt meer. De waarde is de tijd zonder een run die eindigde; een run die nog loopt telt niet.", "AI-verslag plant geen analyses", "Agent meldt zich niet"),
			trig("AI-verslag: inzicht te lang niet gedraaid", overdue("inzicht", "{$AIV.INZICHT.MAXAGE}"), 3,
				"Er eindigde al langer dan {$AIV.INZICHT.MAXAGE} seconden geen inzicht, of geen enkel sinds de machine zo lang geleden startte. De timer staat aan, dus een run hangt of start niet: het logboek van aiverslag-inzicht zegt meer. De waarde is de tijd zonder een run die eindigde; een run die nog loopt telt niet.", "AI-verslag plant geen inzichten", "Agent meldt zich niet"),
			trig("AI-verslag: werker te lang niet gedraaid", overdue("werker", "{$AIV.WERKER.MAXAGE}"), 3,
				"Er eindigde al langer dan {$AIV.WERKER.MAXAGE} seconden geen beurt van de werker, of geen enkele sinds de machine zo lang geleden startte. De timer staat aan, dus een beurt hangt of start niet: het logboek van aiverslag-werker zegt meer. De waarde is de tijd zonder een beurt die eindigde; een beurt die nog loopt telt niet.", "AI-verslag plant de werker niet", "Agent meldt zich niet"),
			trig("AI-verslag: momentopname naar GitHub te lang niet gedraaid", overdue("github", "{$AIV.GITHUB.MAXAGE}"), 3,
				"Er eindigde al langer dan {$AIV.GITHUB.MAXAGE} seconden geen momentopname naar GitHub, of geen enkele sinds de machine zo lang geleden startte. De timer staat aan, dus een run hangt of start niet: het logboek van aiverslag-github zegt meer. De waarde is de tijd zonder een run die eindigde; een run die nog loopt telt niet.", "AI-verslag plant geen momentopname naar GitHub", "Agent meldt zich niet"),
			trig("Ollama draait niet", down(ollama), 3, "Zonder Ollama kan AI-verslag niets analyseren.", "Agent meldt zich niet"),
			trig("Ollama antwoordt niet", silent(tags), 3,
				"Ollama draait, maar zijn API op poort 11434 geeft al 5 minuten geen 200: AI-verslag kan niets analyseren. Het logboek van ollama zegt meer.", "Ollama draait niet", "Agent meldt zich niet"),
			trig("Ollama heeft geen modellen", "max("+k(models)+",10m)=0 and count("+k(models)+",10m)>=3", 3,
				"Ollama antwoordt, maar er is geen enkel model geïnstalleerd: AI-verslag kan niets analyseren. Haal het model opnieuw binnen met ollama pull, en kijk of de map met modellen er nog is.", "Ollama antwoordt niet", "Ollama draait niet", "Agent meldt zich niet"),
			trig("Een analyse van AI-verslag mislukte", failed("run")+" or "+failed("inzicht")+" or "+failed("werker")+" or "+failed("github"), 2,
				"De laatste run van aiverslag-run, aiverslag-inzicht, aiverslag-werker of aiverslag-github mislukte; het logboek van die dienst zegt waarom."),
			changed("AI-verslag: andere versie actief", k("cf.aiverslag.version"),
				"AI-verslag meldt een andere versie dan bij de vorige meting: het is bijgewerkt of teruggezet. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand."),
		},
	}
}
