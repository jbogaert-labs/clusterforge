package monitor

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The templates that ship with ClusterForge (step 7). They use built-in
// items only, so they work without a Zabbix agent. They are not linked to
// anything by themselves: link them to hosts, clusters or roles. Thresholds
// are macros, to change per host without touching the template.
//
// A new version replaces the items and triggers of the shipped template;
// the links and host macros stay.

const shippedVersion = "4.22"

// serviceIgnoreDefault are the services the port discovery skips by
// default. Besides system services that hold no fixed port, these open
// ports that come and go: pvestatd (RPC clients towards NFS storage),
// docker and containerd (the published ports of containers, which the
// Compose checks already watch) and cf-agent (commands the agent runs sit
// in its cgroup). That they still run is watched by the discovery of
// enabled systemd services and by "Agent meldt zich niet".
const serviceIgnoreDefault = "^(rpcbind|rpc-statd|systemd-.*|chronyd|chrony|avahi-daemon|cups|cups-browsed|pvestatd|docker|containerd|cf-agent)$"

type shippedTemplate struct {
	input    TemplateInput
	items    []ItemInput
	triggers []TriggerInput
	rules    []DiscoveryRuleInput
}

// linuxBase is the base template the ClusterForge Linux-node template
// builds on: CPU, memory, swap, file systems and network interfaces from
// the ClusterForge agent. Up to version 2.0 that was the "Linux by agent"
// template of Zabbix, which is no longer shipped.
const linuxBase = "ClusterForge Linux-basis"

func sev(n int) *int { return &n }

func bi(key, name, vt, units, delay string) ItemInput {
	return ItemInput{Key: key, Name: name, Type: "builtin", ValueType: vt, Units: units, Delay: delay}
}

func trig(name, expr string, severity int, desc string, depends ...string) TriggerInput {
	if depends == nil {
		depends = []string{}
	}
	return TriggerInput{Name: name, Expression: expr, Severity: sev(severity), Description: desc, DependsOn: depends}
}

func m(name, value, desc string) Macro { return Macro{Macro: name, Value: value, Description: desc} }

// changeHeld is how long a value that stays the same goes without being
// kept, for an item a rule reads to see that it changed.
const changeHeld = "12h"

// tracked makes an item one whose changes a rule reports, such as a
// version. An empty value is not kept: a service that says nothing for a
// moment did not change. A value that stays the same is kept once per
// half day, so the problem of a change stays open that long and not only
// until the next measurement.
func tracked(it ItemInput) ItemInput {
	it.Preprocessing = append(it.Preprocessing,
		Step{Type: "MATCHES_REGEX", Parameters: []string{`\S`}, ErrorHandler: "DISCARD_VALUE"},
		Step{Type: "DISCARD_UNCHANGED_HEARTBEAT", Parameters: []string{changeHeld}})
	return it
}

// changed is an informative rule that says a tracked item has another
// value than at the measurement before. ref is the item, as
// /template/key. The problem closes when the item keeps its value the
// next time, half a day later, or by hand.
func changed(name, ref, desc string, depends ...string) TriggerInput {
	t := trig(name, "change("+ref+")<>0", 1, desc, depends...)
	t.ManualClose = true
	return t
}

// onReporter keeps a rule of the self-monitoring template to the host
// that speaks for ClusterForge itself (cf.mon.reporter). The rule reads
// something every node of a ClusterForge cluster sees alike, and would
// open on each of them.
func onReporter(template string, t TriggerInput) TriggerInput {
	t.Expression += " and last(/" + template + "/cf.mon.reporter)=1"
	return t
}

func shippedTemplates() []shippedTemplate {
	const ln, pv, op, pb = "ClusterForge Linux-node", "ClusterForge Proxmox VE", "ClusterForge OPNsense", "ClusterForge PBS"
	const cb, web = "ClusterForge certificaten en back-ups", TemplateWebsite
	const fw, nd, lg = "OPNsense firewall-logs", "Netwerkontdekking", "ClusterForge logs"
	const sm = "ClusterForge zelfbewaking"
	const dockerAnswers, dockerSilent = "cf.docker.answers", "Docker antwoordt niet"
	const ct, vm, db, cfz = "ClusterForge LXC-container", "ClusterForge VM", TemplateDatabase, "ClusterForge zelf (HA)"
	const base, icmp, snmp = linuxBase, TemplatePing, TemplateSNMP
	no := false
	pgMacros, pgItems, pgTriggers := postgresChecks(db)
	// The storage of a Proxmox node. While the agent of the node reports
	// the pool or the file system the storage is on, that rule alerts: it
	// sees the same space and names what fills it.
	storage := fill{
		highName: "Opslag {#STORAGE} op {#NODE} bijna vol", slowName: "Opslag {#STORAGE} op {#NODE} loopt vol",
		fastName: "Opslag {#STORAGE} op {#NODE} loopt snel vol", fullName: "Opslag {#STORAGE} op {#NODE} is vol",
		item:     "/" + pv + "/pve.storage.pused[{#NODE},{#STORAGE}]",
		highMark: "{$PVE.STORAGE.PUSED.MAX:\"{#STORAGE}\"}", fullMark: "{$PVE.STORAGE.PUSED.MAX.FULL:\"{#STORAGE}\"}",
		fastTerm: "{$PVE.STORAGE.FULL.TIME.CRIT:\"{#STORAGE}\"}", slowTerm: "{$PVE.STORAGE.FULL.TIME.WARN:\"{#STORAGE}\"}",
		holdHigh: "15m", holdFull: "5m", highSeverity: 4,
		unless:   " and hasdata(/" + pv + "/cf.pool[{#POOL},pused],10m)=0 and hasdata(/" + pv + "/vfs.fs.size[{#FSNAME},pused],10m)=0",
		depends:  []string{"Proxmox-node offline"},
		highText: "Een volle opslag stopt back-ups en kan VM's en containers laten vastlopen.",
	}
	return append([]shippedTemplate{
		linuxBaseTemplate(base),
		icmpTemplate(icmp),
		snmpTemplate(snmp),
		windowsTemplate(TemplateWindows),
		etcdTemplate(),
		containersTemplate(),
		trueNASTemplate(),
		{
			input: TemplateInput{Name: ln, Linked: []string{base},
				Description: "Wat ClusterForge weet van een node met de ClusterForge-agent, bovenop de basistemplate \"ClusterForge Linux-basis\" (CPU, geheugen, schijven en netwerk): updates en herstart, gefaalde units, vastgelopen processen en koppelpunten, processen die de kernel stopte wegens geheugentekort, certificaten, controles van de apps, Compose-projecten, containers die niet gezond zijn of blijven herstarten, Docker dat niet antwoordt, opslagpools (ZFS en thin pools van LVM) met hun fouten en hun scrub, de gezondheid van de schijven, grafische kaarten, temperatuur, back-ups en afwijkingen van het gewone niveau.",
				Macros: append(append([]Macro{
					m("{$TEMP.MAX}", "85", "Hoogste temperatuur in °C; per chip met een context, zoals {$TEMP.MAX:\"nvme\"}"),
					m("{$CF.UNIT.IGNORE}", "^(systemd-.*|getty@.*|serial-getty@.*|console-getty|container-getty@.*|emergency|rescue)\\.service$", "Ingeschakelde systemd-diensten die niet hoeven te draaien (reguliere expressie)"),
					m("{$CF.SERVICE.IGNORE}", serviceIgnoreDefault, "Diensten die de dienstenontdekking overslaat (reguliere expressie)"),
					m("{$APP.STATUS.AGE.MAX}", "600", "Seconden die de stand van een app oud mag zijn; per app met een context, zoals {$APP.STATUS.AGE.MAX:\"media-platform\"}"),
					m("{$BACKUP.AGE.MAX}", "36", "Uren zonder back-up van de gast"),
					m("{$VFS.FS.FULL.DAYS.MIN}", "14", "Dagen tot / vol is in het tempo van de laatste 3 dagen"),
					m("{$BASELINE.DEV.MAX}", "4", "Standaardafwijkingen boven het gewone niveau voor dit tijdstip"),
					m("{$UPGRADES.SECURITY.MAX}", "0", "Beveiligingsupdates die mogen wachten"),
					m("{$APT.AGE.MAX}", "72", "Uren zonder verse pakketlijst"),
					m("{$CERT.DAYS.WARN}", "14", "Dagen tot een certificaat op de node verloopt: waarschuwing"),
					m("{$CERT.DAYS.CRIT}", "3", "Dagen tot een certificaat op de node verloopt: hoog"),
					m("{$DOCKER.RESTARTS.MAX}", "3", "Automatische herstarts van containers in een kwartier"),
					m("{$LOAD_AVG_PER_CPU.MAX.WARN}", "1.5", "Load per CPU, 5 minuten lang; een container ziet de load van zijn host en heeft deze regel niet"),
					m("{$CLOCK.OFFSET.WARN}", "5", "Seconden die de klok van de node mag afwijken van die van ClusterForge, 10 minuten lang: waarschuwing"),
					m("{$CLOCK.OFFSET.MAX}", "60", "Seconden die de klok van de node mag afwijken van die van ClusterForge, 5 minuten lang: gemiddeld"),
				}, append(poolMacros(), agentMacros()...)...), gpuMacros()...)},
			items: []ItemInput{
				bi("agent.ping", "Agent bereikbaar", "unsigned", "", "30s"),
				bi("agent.version", "Agentversie", "char", "", "1h"),
				{Key: agentConnsKey, Name: "Open verbindingen van de agent", Type: "agent", ValueType: "unsigned", Delay: "1m"},
				{Key: agentConnsTopKey, Name: "Open verbindingen van de agent: waarheen", Type: "agent", ValueType: "text", Delay: "1m"},
				bi("cf.clock.offset", "Klok tegenover die van ClusterForge", "float", "s", "1m"),
				bi("system.cpu.load[percpu,avg1]", "Load per CPU (1 minuut)", "float", "", "1m"),
				bi("sensor.temp.max", "Hoogste temperatuur", "float", "°C", "1m"),
				bi("sensor.temp.max.source", "Sensor met de hoogste temperatuur", "char", "", "1m"),
				bi("cf.units.failed", "Gefaalde systemd-units", "unsigned", "", "1m"),
				bi("cf.units.failed.list", "Namen gefaalde systemd-units", "text", "", "1m"),
				bi("pve.backup.age", "Uren sinds de laatste back-up", "float", "h", "1h"),
				bi("vfs.fs.full.days[/]", "Dagen tot / vol is", "float", "d", "1h"),
				bi("baseline.dev[cpu]", "CPU tegenover gewoonlijk", "float", "", "5m"),
				bi("baseline.dev[memory]", "Geheugen tegenover gewoonlijk", "float", "", "15m"),
				bi("cf.reboot.required", "Herstart nodig", "unsigned", "", "15m"),
				bi("cf.kernel.pending", "Nieuwere kernel geïnstalleerd", "unsigned", "", "15m"),
				bi("cf.upgrades[total]", "Klaarstaande updates", "unsigned", "", "15m"),
				bi("cf.upgrades[security]", "Klaarstaande beveiligingsupdates", "unsigned", "", "15m"),
				bi("cf.apt.age", "Leeftijd pakketlijst", "float", "h", "1h"),
				bi("cf.faults", "Fouten volgens de agent", "unsigned", "", "1m"),
				bi("cf.faults.list", "Fouten volgens de agent (lijst)", "text", "", "1m"),
				bi("cf.stuck[processes]", "Vastgelopen processen", "unsigned", "", "1m"),
				bi("cf.stuck[mounts]", "Koppelpunten die niet antwoorden", "unsigned", "", "1m"),
				bi("cf.oom.kills", "Processen gestopt wegens geheugentekort, laatste uur", "unsigned", "", "1m"),
				bi("cf.oom.list", "Processen gestopt wegens geheugentekort: welke", "text", "", "1m"),
				bi("cf.certs.local.days", "Dagen tot het eerste certificaat op de node verloopt", "float", "d", "1h"),
				bi("cf.fs.pused.max", "Bezetting volste bestandssysteem", "float", "%", "5m"),
				bi("cf.fs.pused.max.name", "Volste bestandssysteem", "char", "", "5m"),
				{Key: "cf.seaweed.roundtrip", Name: "Bestand schrijven en teruglezen in SeaweedFS", Type: "agent", ValueType: "text", Delay: "5m"},
				bi("cf.app.checks.failed", "Mislukte controles van apps", "unsigned", "", "1m"),
				bi("cf.docker.containers", "Docker-containers", "unsigned", "", "5m"),
				{Key: dockerAnswers, Name: "Docker antwoordt", Type: "agent", ValueType: "unsigned", Delay: "1m"},
				tracked(bi("cf.docker.version", "Versie van Docker", "char", "", "1h")),
				bi("cf.docker.projects.down.list", "Compose-projecten die niet draaien", "text", "", "1m"),
				{Key: "cf.docker.health[unhealthy]", Name: "Containers met een falende gezondheidscontrole", Type: "agent", ValueType: "unsigned", Delay: "1m"},
				{Key: "cf.docker.health[unhealthy.list]", Name: "Containers met een falende gezondheidscontrole: welke", Type: "agent", ValueType: "text", Delay: "1m"},
				{Key: "cf.docker.health[restarting]", Name: "Containers die Docker opnieuw probeert te starten", Type: "agent", ValueType: "unsigned", Delay: "1m"},
				{Key: "cf.docker.health[restarting.list]", Name: "Containers die opnieuw starten: welke", Type: "agent", ValueType: "text", Delay: "1m"},
				// A counter per container that starts again at 0 when the
				// container is made anew: kept as the change.
				{Key: "cf.docker.health[restarts]", Name: "Automatische herstarts van containers", Type: "agent", ValueType: "unsigned", Delay: "1m",
					Preprocessing: []Step{{Type: "SIMPLE_CHANGE", Parameters: []string{}}}},
			},
			rules: []DiscoveryRuleInput{
				{Key: "sensor.temp.discovery", Name: "Temperatuurchips", Type: "builtin", Delay: "1h", Lifetime: "7d",
					ItemPrototypes: []ItemInput{
						bi("sensor.temp.max[{#CHIP}]", "Hoogste temperatuur {#CHIP}", "float", "°C", "1m"),
						bi("sensor.temp.max.source[{#CHIP}]", "Sensor met de hoogste temperatuur {#CHIP}", "char", "", "5m"),
					},
					TriggerPrototypes: []TriggerInput{
						trig("Temperatuur hoog: {#CHIP}", "min(/"+ln+"/sensor.temp.max[{#CHIP}],5m)>{$TEMP.MAX:\"{#CHIP}\"}", 3,
							"Welke sensor het is, staat in het item ernaast. De drempel kan per host en per chip met een macro-context, zoals {$TEMP.MAX:\"nvme\"}. Een container meet niets: de host meldt het één keer.", "Agent meldt zich niet"),
					}},
				// Every two minutes, not ten: a check that is only there while
				// something is wrong has to be found while it still is.
				{Key: "cf.app.discovery", Name: "Controles van de apps", Type: "builtin", Delay: "2m", Lifetime: "1d",
					Description: "Elke controle die een app zelf doet en in haar stand op de node meldt. De agent stuurt die stand elk kwartier door, en meteen als een controle omslaat, erbij komt of verdwijnt.",
					ItemPrototypes: []ItemInput{
						bi("cf.app.check[{#APP},{#CHECK}]", "{#APP}: {#LABEL}", "unsigned", "", "1m"),
						bi("cf.app.check.detail[{#APP},{#CHECK}]", "{#APP}: {#LABEL} (toelichting)", "text", "", "1m"),
					},
					TriggerPrototypes: []TriggerInput{
						// Counted, not a maximum: an app reports some checks only
						// while they mean something, and what the node with the VIP
						// checks moves with the VIP. Such a check gives no values
						// any more. A maximum over nothing is unknown, which would
						// leave the problem open until the item is removed a day
						// later; a count over nothing is 0, so it closes.
						trig("{#APP}: {#LABEL} niet in orde",
							"count(/"+ln+"/cf.app.check[{#APP},{#CHECK}],3m,\"eq\",\"1\")=0 and count(/"+ln+"/cf.app.check[{#APP},{#CHECK}],3m)>=2 and info(/"+ln+"/cf.app.check.detail[{#APP},{#CHECK}])", 3,
							"Een controle die de app zelf doet, is al 3 minuten niet in orde. De waarde is haar toelichting. Meldt de app de controle niet meer, bijvoorbeeld omdat de VIP naar een andere node ging, dan sluit het probleem vanzelf.", "Agent meldt zich niet"),
					}},
				{Key: "cf.app.discovery[apps]", Name: "Apps met een eigen stand", Type: "builtin", Delay: "10m", Lifetime: "1d",
					Description: "Elke app die haar stand op de node schrijft (/var/lib/clusterforge/app-status). Haar controles zijn zo vers als die stand.",
					ItemPrototypes: []ItemInput{
						bi("cf.app.age[{#APP}]", "{#APP}: leeftijd van de stand", "unsigned", "s", "1m"),
					},
					TriggerPrototypes: []TriggerInput{
						trig("{#APP}: de stand is verouderd",
							"count(/"+ln+"/cf.app.age[{#APP}],5m,\"le\",{$APP.STATUS.AGE.MAX:\"{#APP}\"})=0 and count(/"+ln+"/cf.app.age[{#APP}],5m)>=3 and info(/"+ln+"/cf.app.age[{#APP}])", 3,
							"De app schrijft haar stand op deze node niet meer bij: wat haar controles tonen, is van toen, en een fout die nu ontstaat ziet niemand. De waarde is hoe oud de stand was toen de agent ze het laatst doorstuurde. Meestal draait de timer van haar statusscript niet meer of blijft het script hangen (systemctl list-timers, journalctl van die dienst). Is de app van deze node weg, verwijder dan haar bestand in /var/lib/clusterforge/app-status. De grens kan per app met een macro-context, zoals {$APP.STATUS.AGE.MAX:\"media-platform\"}.", "Agent meldt zich niet"),
					}},
				{Key: "cf.service.discovery", Name: "Diensten die luisteren", Type: "builtin", Delay: "10m", Lifetime: "1d",
					Description: "Elke systemd-dienst die op een vaste poort luistert, zoals de agent hem ziet. Dienst uitsluiten: {$CF.SERVICE.IGNORE} (reguliere expressie) op de host of de template.",
					Filter:      LLDFilter{EvalType: "AND", Conditions: []LLDCondition{{Macro: "{#SERVICE}", Value: "{$CF.SERVICE.IGNORE}", Operator: "NOT_MATCHES_REGEX"}}},
					ItemPrototypes: []ItemInput{
						bi("cf.service.listening[{#SERVICE},{#PROTO},{#PORT}]", "{#SERVICE} luistert op {#PROTO}/{#PORT}", "unsigned", "", "1m"),
					},
					TriggerPrototypes: []TriggerInput{
						trig("{#SERVICE} luistert niet meer op {#PROTO}/{#PORT}", "max(/"+ln+"/cf.service.listening[{#SERVICE},{#PROTO},{#PORT}],5m)=0", 3,
							"De dienst luisterde hier eerder en nu al 5 minuten niet meer: gestopt, gecrasht of anders ingesteld. Bewust weg? Na een dag verdwijnen het item en het probleem vanzelf.", "Agent meldt zich niet"),
					}},
				{Key: "systemd.unit.discovery[service]", Name: "Ingeschakelde systemd-diensten", Type: "agent", Delay: "1h", Lifetime: "1d",
					Description: "Elke systemd-dienst die bij het opstarten aan staat (enabled) en blijft draaien: geen oneshot, niet gestart door een timer, socket of pad, en niet tegengehouden door een startvoorwaarde. Dienst uitsluiten: {$CF.UNIT.IGNORE} (reguliere expressie) op de host of de template. Vraagt agentversie met protocol 74.",
					Filter: LLDFilter{EvalType: "AND", Conditions: []LLDCondition{
						{Macro: "{#UNIT.UNITFILESTATE}", Value: "^enabled$"},
						{Macro: "{#UNIT.SERVICETYPE}", Value: "^oneshot$", Operator: "NOT_MATCHES_REGEX"},
						{Macro: "{#UNIT.TRIGGEREDBY}", Value: "^$"},
						{Macro: "{#UNIT.CONDITION}", Value: "^no$", Operator: "NOT_MATCHES_REGEX"},
						{Macro: "{#UNIT.NAME}", Value: "{$CF.UNIT.IGNORE}", Operator: "NOT_MATCHES_REGEX"},
					}},
					ItemPrototypes: []ItemInput{
						{Key: "systemd.unit.info[{#UNIT.NAME},ActiveState]", Name: "{#UNIT.NAME}: toestand", Type: "agent", ValueType: "char", Delay: "5m"},
						{Key: "systemd.unit.info[{#UNIT.NAME},Result]", Name: "{#UNIT.NAME}: resultaat", Type: "agent", ValueType: "char", Delay: "5m"},
					},
					TriggerPrototypes: []TriggerInput{
						trig("{#UNIT.NAME} draait niet", "count(/"+ln+"/systemd.unit.info[{#UNIT.NAME},ActiveState],#2,\"regexp\",\"^(active|activating|reloading)$\")=0 and count(/"+ln+"/systemd.unit.info[{#UNIT.NAME},ActiveState],#2)=2 and last(/"+ln+"/systemd.unit.info[{#UNIT.NAME},Result])<>\"exec-condition\"", 3,
							"De dienst staat aan bij het opstarten (enabled) maar draait al twee metingen na elkaar niet: gestopt, gecrasht of nooit gestart. Een dienst die zijn eigen startcontrole (ExecCondition) bewust tegenhoudt, zoals op een stand-by-node, telt niet. Hoort hij niet te draaien? Schakel hem uit (systemctl disable) of zet hem in {$CF.UNIT.IGNORE}.", "Agent meldt zich niet"),
					}},
				poolRule(ln),
				diskRule(ln),
				gpuRule(ln),
				{Key: "cf.vrrp.discovery", Name: "Keepalived-instanties", Type: "builtin", Delay: "10m", Lifetime: "1d",
					ItemPrototypes: []ItemInput{
						{Key: "cf.keepalived.state[{#INSTANCE}]", Name: "Keepalived {#INSTANCE}: toestand", Type: "agent", ValueType: "char", Delay: "1m"},
					},
					TriggerPrototypes: []TriggerInput{
						trig("Keepalived {#INSTANCE} staat in FAULT", "count(/"+ln+"/cf.keepalived.state[{#INSTANCE}],#3,\"eq\",\"FAULT\")=3", 4,
							"Een controle van keepalived mislukt of de interface is weg: deze node kan de VIP niet dragen of overnemen. Het logboek van keepalived zegt welke controle het is.", "Agent meldt zich niet"),
					}},
				{Key: "cf.docker.discovery", Name: "Compose-projecten", Type: "builtin", Delay: "10m", Lifetime: "1d",
					ItemPrototypes: []ItemInput{
						bi("cf.docker.project.up[{#PROJECT}]", "Compose-project {#PROJECT} draait", "unsigned", "", "1m"),
						bi("cf.docker.project.standby[{#PROJECT}]", "Compose-project {#PROJECT} is een stand-by", "unsigned", "", "1m"),
					},
					TriggerPrototypes: []TriggerInput{
						trig("Compose-project {#PROJECT} draait niet helemaal", "max(/"+ln+"/cf.docker.project.up[{#PROJECT}],5m)=0 and last(/"+ln+"/cf.docker.project.standby[{#PROJECT}])=0", 3,
							"Een of meer containers van het project draaien niet, of een compose-bestand ontbreekt. Een project dat helemaal stilstaat op een node zonder de hoofd-VIP van zijn cluster is een stand-by en telt niet.", dockerSilent, "Agent meldt zich niet"),
					}},
			},
			triggers: []TriggerInput{
				{Name: "Nodes kunnen niet in SeaweedFS schrijven en teruglezen", Expression: "max(count_foreach(/" + ln + "/cf.seaweed.roundtrip,#2,\"ne\",\"ok\"))=2",
					Severity: sev(4), Scope: "cluster", Description: "Minstens één node van het mediacluster kan twee keer na elkaar geen klein bestand schrijven, teruglezen en opruimen bij alle volume servers. Diensten kunnen gewoon draaien terwijl dit misgaat, bijvoorbeeld als een node na een nieuwe sleutel niet herstartte. Het item \"Bestand schrijven en teruglezen in SeaweedFS\" zegt per node wat er misging."},
				trig("Agent meldt zich niet", "max(/"+ln+"/agent.ping,2m)=0", 1,
					"ClusterForge meldt een node die niet antwoordt al zelf; deze trigger is informatief en dient als afhankelijkheid."),
				trig("Gefaalde systemd-unit", "last(/"+ln+"/cf.units.failed)>0", 1,
					"ClusterForge meldt gefaalde units al zelf; deze trigger is informatief."),
				agentConnsTrigger(ln),
				trig("Klok wijkt sterk af", "(min(/"+ln+"/cf.clock.offset,5m)>{$CLOCK.OFFSET.MAX} or max(/"+ln+"/cf.clock.offset,5m)<-{$CLOCK.OFFSET.MAX}) and count(/"+ln+"/cf.clock.offset,5m)>=3 and info(abs(last(/"+ln+"/cf.clock.offset)),\"s\")", 3,
					"De klok van de node loopt al minuten meer dan een minuut voor of achter op die van ClusterForge. Inloggen met een code (TOTP), certificaten en de volgorde in logboeken gaan daardoor fout, en een databasecluster kan de node weigeren. Kijk naar de tijdsynchronisatie op de node: timedatectl en chronyc tracking. Het item ernaast zegt de richting: positief is voor. Wijken alle nodes evenveel af, dan loopt de klok van de ClusterForge-server zelf fout.", "Agent meldt zich niet"),
				trig("Klok wijkt af", "(min(/"+ln+"/cf.clock.offset,10m)>{$CLOCK.OFFSET.WARN} or max(/"+ln+"/cf.clock.offset,10m)<-{$CLOCK.OFFSET.WARN}) and count(/"+ln+"/cf.clock.offset,10m)>=5 and info(abs(last(/"+ln+"/cf.clock.offset)),\"s\")", 2,
					"De klok van de node loopt al 10 minuten enkele seconden voor of achter op die van ClusterForge: de tijdsynchronisatie werkt niet goed. Kijk op de node naar timedatectl en chronyc tracking. Het item ernaast zegt de richting: positief is voor. Een container deelt de klok van zijn host en heeft deze regel niet: de host meldt het.", "Klok wijkt sterk af", "Agent meldt zich niet"),
				trig("Load hoog", "min(/"+ln+"/system.cpu.load[percpu,avg1],5m)>{$LOAD_AVG_PER_CPU.MAX.WARN}", 2,
					"Er wachten al 5 minuten meer taken op CPU of schijf dan de machine cores heeft. Kijk welk proces rekent of op de schijf wacht (top, iotop). Op een Proxmox-host voelen alle containers en VM's het: kijk daar welke gast het meeste CPU gebruikt. Een container ziet de load van zijn host en heeft deze regel niet.", "Agent meldt zich niet"),
				trig("Agentversie gewijzigd", "change(/"+ln+"/agent.version)=1", 1,
					"De ClusterForge-agent op de node is bijgewerkt of teruggezet; informatief. Het probleem sluit bij de volgende meting met dezelfde versie."),
				trig("Back-up te oud", "last(/"+ln+"/pve.backup.age)>{$BACKUP.AGE.MAX} or last(/"+ln+"/pve.backup.age)=-1", 2,
					"Alleen voor een node die een Proxmox-gast is en in de back-upcontrole staat."),
				trig("Schijf / binnenkort vol", "last(/"+ln+"/vfs.fs.full.days[/])>=0 and last(/"+ln+"/vfs.fs.full.days[/])<{$VFS.FS.FULL.DAYS.MIN}", 2,
					"In het tempo van de laatste 3 dagen is / vol voor de drempel; zie de grafiek van de bezetting."),
				trig("CPU ongewoon hoog voor dit tijdstip", "min(/"+ln+"/baseline.dev[cpu],15m)>{$BASELINE.DEV.MAX}", 1,
					"Een kwartier lang veel hoger dan hetzelfde kwartier op de vorige dagen, ook onder de vaste drempel.", "CPU-gebruik hoog"),
				trig("Geheugen ongewoon hoog voor dit tijdstip", "min(/"+ln+"/baseline.dev[memory],30m)>{$BASELINE.DEV.MAX}", 1,
					"Mogelijk een lek: geheugen ligt een half uur veel hoger dan gewoonlijk.", "Weinig geheugen vrij"),
				trig("Herstart nodig", "last(/"+ln+"/cf.reboot.required)=1", 1,
					"De node wacht op een herstart, bijvoorbeeld na een kernelupdate. Plan hem via Onderhoud; informatief, er gaat geen melding uit."),
				trig("Beveiligingsupdates klaar", "last(/"+ln+"/cf.upgrades[security])>{$UPGRADES.SECURITY.MAX}", 2,
					"Installeer ze via Updates; ClusterForge maakt eerst een back-up.", "Agent meldt zich niet"),
				trig("Pakketlijst niet ververst", "last(/"+ln+"/cf.apt.age)>{$APT.AGE.MAX}", 1,
					"apt update lukt niet meer: geen updates zichtbaar. Kijk naar DNS, de proxy of de bronnen.", "Agent meldt zich niet"),
				trig("De agent vindt fouten op de node", "last(/"+ln+"/cf.faults)>0", 2, "Zie het item met de lijst.", "Agent meldt zich niet"),
				trig("Vastgelopen processen", "min(/"+ln+"/cf.stuck[processes],5m)>0", 3,
					"Processen hangen in de kernel (D-toestand), meestal door netwerkopslag die niet antwoordt.", "Agent meldt zich niet"),
				trig("Koppelpunt antwoordt niet", "min(/"+ln+"/cf.stuck[mounts],5m)>0", 3,
					"Een NFS-, CIFS- of FUSE-koppelpunt hangt.", "Agent meldt zich niet"),
				// Shorter than the rule on a Compose project, which waits
				// behind it: Docker that is gone is one problem, not one
				// per project.
				trig(dockerSilent, "max(/"+ln+"/"+dockerAnswers+",3m)=0 and count(/"+ln+"/"+dockerAnswers+",3m)>=2", 3,
					"Docker staat op deze node, maar geeft al 3 minuten geen antwoord: de dienst is gestopt of hangt. De containers van de node draaien dan niet of zijn niet te bereiken, en ClusterForge kan hun toestand niet meer lezen. Kijk naar systemctl status docker en naar het logboek (journalctl -u docker). Op een node waar Docker bewust uit staat, met de dienst uitgeschakeld, zwijgt deze regel.", "Agent meldt zich niet"),
				changed("Versie van Docker gewijzigd", "/"+ln+"/cf.docker.version",
					"Docker op de node heeft een andere versie dan bij de vorige meting: het is bijgewerkt of teruggezet. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand."),
				// Both name the containers in the alert, with info().
				trig("Container is niet gezond", "min(/"+ln+"/cf.docker.health[unhealthy],5m)>0 and info(/"+ln+"/cf.docker.health[unhealthy.list])", 3,
					"Een container draait, maar zijn eigen gezondheidscontrole (healthcheck) faalt al 5 minuten. De melding noemt de containers; het logboek van de container zegt waarom.", "Agent meldt zich niet"),
				trig("Container blijft herstarten", "(min(/"+ln+"/cf.docker.health[restarting],3m)>0 or sum(/"+ln+"/cf.docker.health[restarts],15m)>={$DOCKER.RESTARTS.MAX}) and info(/"+ln+"/cf.docker.health[restarting.list])", 3,
					"Docker start een container telkens opnieuw omdat hij meteen weer stopt. De melding noemt de containers en hoe vaak; het logboek van de container zegt waarom.", "Agent meldt zich niet"),
				trig("Proces gestopt wegens geheugentekort (OOM)", "last(/"+ln+"/cf.oom.kills)>0", 3,
					"De kernel stopte in het laatste uur een proces omdat het geheugen op was: dat van de node, of dat van een container of dienst met een eigen limiet. Het item ernaast zegt welk proces. Geef meer geheugen of zoek wat groeit. Het probleem sluit een uur na de laatste keer."),
				trig("Certificaat op de node verloopt bijna", "last(/"+ln+"/cf.certs.local.days)>=0 and last(/"+ln+"/cf.certs.local.days)<{$CERT.DAYS.CRIT}", 4, ""),
				trig("Certificaat op de node verloopt binnenkort", "last(/"+ln+"/cf.certs.local.days)>=0 and last(/"+ln+"/cf.certs.local.days)<{$CERT.DAYS.WARN}", 2, "",
					"Certificaat op de node verloopt bijna"),
			},
		},
		{
			input: TemplateInput{Name: ct, Linked: []string{ln},
				Description: "Een LXC-container op Proxmox met de ClusterForge-agent. Bovenop ClusterForge Linux-node: status, geheugen en CPU zoals Proxmox ze ziet, tegenover de limieten van de container. Load en klok in een container zijn die van de Proxmox-host: de host meldt ze zelf, één keer.",
				Macros: []Macro{
					m("{$GUEST.MEM.MAX}", "90", "Geheugen van de container tegenover zijn limiet in Proxmox, in procent"),
					m("{$GUEST.CPU.MAX}", "90", "CPU van de container tegenover zijn limiet (cores) in Proxmox, in procent, 15 minuten lang"),
				}},
			items: []ItemInput{
				bi("pve.guest.status", "Status volgens Proxmox", "unsigned", "", "1m"),
				bi("pve.guest.mem.pused", "Geheugen tegenover de limiet (Proxmox)", "float", "%", "1m"),
				bi("pve.guest.cpu", "CPU tegenover de limiet (Proxmox)", "float", "%", "1m"),
			},
			triggers: []TriggerInput{
				trig("Container draait niet volgens Proxmox", "max(/"+ct+"/pve.guest.status,3m)=0", 4, ""),
				trig("Container zit aan zijn geheugenlimiet", "min(/"+ct+"/pve.guest.mem.pused,10m)>{$GUEST.MEM.MAX}", 3,
					"Verhoog het geheugen van de container in Proxmox of zoek wat groeit.", "Container draait niet volgens Proxmox"),
				trig("Container zit aan zijn CPU-limiet", "min(/"+ct+"/pve.guest.cpu,15m)>{$GUEST.CPU.MAX}", 2,
					"De container gebruikt een kwartier lang bijna al zijn cores; hij wordt afgeremd. Geef hem meer cores in Proxmox of zoek welk proces rekent.", "Container draait niet volgens Proxmox"),
			},
		},
		{
			input: TemplateInput{Name: vm, Linked: []string{ln},
				Description: "Een virtuele machine op Proxmox met de ClusterForge-agent. Bovenop ClusterForge Linux-node: status en geheugen zoals Proxmox ze ziet, en CPU-stelen door een drukke host.",
				Macros: []Macro{
					m("{$GUEST.MEM.MAX}", "95", "Geheugen van de VM volgens Proxmox, in procent"),
					m("{$GUEST.CPU.MAX}", "95", "CPU van de VM tegenover zijn vCPU's in Proxmox, in procent, 15 minuten lang"),
					m("{$VM.STEAL.MAX}", "20", "CPU-stelen in procent, 10 minuten lang: de host heeft te weinig CPU"),
				}},
			items: []ItemInput{
				bi("pve.guest.status", "Status volgens Proxmox", "unsigned", "", "1m"),
				bi("pve.guest.mem.pused", "Geheugen volgens Proxmox", "float", "%", "1m"),
				bi("pve.guest.cpu", "CPU tegenover de vCPU's (Proxmox)", "float", "%", "1m"),
				bi("system.cpu.util[,steal]", "CPU-stelen", "float", "%", "1m"),
			},
			triggers: []TriggerInput{
				trig("VM draait niet volgens Proxmox", "max(/"+vm+"/pve.guest.status,3m)=0", 4, ""),
				trig("VM-geheugen vol volgens Proxmox", "min(/"+vm+"/pve.guest.mem.pused,10m)>{$GUEST.MEM.MAX}", 2, "", "VM draait niet volgens Proxmox"),
				trig("VM zit aan zijn CPU-limiet", "min(/"+vm+"/pve.guest.cpu,15m)>{$GUEST.CPU.MAX}", 2,
					"De VM gebruikt een kwartier lang bijna al zijn vCPU's. Geef hem meer vCPU's of zoek welk proces rekent.", "VM draait niet volgens Proxmox"),
				trig("Host steelt CPU van de VM", "min(/"+vm+"/system.cpu.util[,steal],10m)>{$VM.STEAL.MAX}", 2,
					"De Proxmox-host heeft te weinig CPU voor zijn gasten; verhuis een gast of geef de VM minder vCPU's."),
			},
		},
		{
			input: TemplateInput{Name: db, Linked: []string{TemplateEtcd},
				Description: "PostgreSQL (Patroni) of MariaDB (Galera) op een node met de ClusterForge-agent, uit de metingen die de agent al stuurt. Koppel aan de databasenodes of hun rol; de clustertriggers kijken over alle nodes van het cluster. Brengt ClusterForge etcd mee, voor de etcd van Patroni.",
				Macros: append([]Macro{
					m("{$DB.CONN.PUSED.MAX}", "80", "Open verbindingen in procent van max_connections, 5 minuten lang"),
					m("{$DB.LAG.MAX}", "30", "Seconden dat een replica achter mag lopen, 5 minuten lang"),
					m("{$DB.CACHE.HIT.MIN}", "90", "Minimaal aandeel leesopdrachten uit de cache, in procent, 30 minuten lang"),
					m("{$GALERA.SIZE.MIN}", "3", "Nodes in het Galera-cluster"),
					m("{$GALERA.FLOW.MAX}", "10", "Procent van de tijd dat Galera schrijven pauzeert, 10 minuten lang"),
				}, pgMacros...)},
			items: append([]ItemInput{
				bi("cf.db.up", "Database antwoordt", "unsigned", "", "1m"),
				bi("cf.db.primary", "Primaire database", "unsigned", "", "1m"),
				bi("cf.db.connections", "Open verbindingen", "unsigned", "", "1m"),
				bi("cf.db.connections.pused", "Verbindingen tegenover het maximum", "float", "%", "1m"),
				bi("cf.db.replication.lag", "Achterstand replica", "float", "s", "1m"),
				bi("cf.db.timeline", "Timeline (Patroni)", "unsigned", "", "1m"),
				bi("cf.db.cache.hit", "Leesopdrachten uit de cache", "float", "%", "5m"),
				bi("cf.db.tps", "Transacties per seconde", "float", "", "1m"),
				bi("cf.db.size", "Grootte van de databases", "float", "B", "15m"),
				bi("cf.db.vip.misplaced", "VIP van de database niet bij de leider", "unsigned", "", "1m"),
				bi("cf.db.dump.bad", "Databases met een mislukte of te oude dump", "unsigned", "", "5m"),
				bi("cf.db.dump.missing", "Databases zonder dump", "unsigned", "", "15m"),
				bi("cf.db.dump.age", "Uren sinds de laatste goede dump", "float", "h", "15m"),
				bi("cf.db.dump.list", "Databases met een probleem met de dump", "text", "", "5m"),
				bi("cf.db.galera.synced", "Galera gesynchroniseerd", "unsigned", "", "1m"),
				bi("cf.db.galera.size", "Galera-clustergrootte", "unsigned", "", "1m"),
				bi("cf.db.galera.recv_queue", "Galera-ontvangstwachtrij", "float", "", "1m"),
				bi("cf.db.galera.flow_control", "Galera flow control", "float", "%", "1m"),
			}, pgItems...),
			triggers: append([]TriggerInput{
				trig("Database antwoordt niet", "max(/"+db+"/cf.db.up,3m)=0 and info(/"+db+"/cf.db.down) and info(/"+db+"/cf.patroni[state.problem])", 4,
					"Een database op deze node antwoordt al 3 minuten niet. Op een node met MariaDB en PostgreSQL noemt de melding welke. Voor PostgreSQL staat erbij wat Patroni zegt: starting, start failed, stopped, crashed, of creating replica als de replica opnieuw wordt opgebouwd. Staat de dienst zelf stil, dan meldt de controle van de diensten dat."),
				trig("Bijna alle databaseverbindingen in gebruik", "min(/"+db+"/cf.db.connections.pused,5m)>{$DB.CONN.PUSED.MAX}", 3,
					"Nieuwe verbindingen worden straks geweigerd (fout 500 in de apps). ClusterForge breekt lege verbindingen zelf af; zoek welke app er zoveel opent.", "Database antwoordt niet"),
				trig("Replica loopt achter", "min(/"+db+"/cf.db.replication.lag,5m)>{$DB.LAG.MAX}", 3, "", "Database antwoordt niet"),
				trig("Weinig leesopdrachten uit de cache", "max(/"+db+"/cf.db.cache.hit,30m)<{$DB.CACHE.HIT.MIN}", 1,
					"De database leest veel van schijf; meer shared_buffers of innodb_buffer_pool_size kan helpen.", "Database antwoordt niet"),
				trig("Galera-node niet gesynchroniseerd", "max(/"+db+"/cf.db.galera.synced,3m)=0", 4, "", "Database antwoordt niet"),
				trig("Galera-cluster te klein", "max(/"+db+"/cf.db.galera.size,3m)<{$GALERA.SIZE.MIN}", 3,
					"Een Galera-node viel weg; met minder dan de helft verliest het cluster quorum.", "Database antwoordt niet"),
				trig("Galera pauzeert schrijven", "min(/"+db+"/cf.db.galera.flow_control,10m)>{$GALERA.FLOW.MAX}", 2,
					"Een trage node remt het hele cluster (flow control).", "Database antwoordt niet"),
				{Name: "VIP van de database staat niet bij de Patroni-leider", Expression: "max(min_foreach(/" + db + "/cf.db.vip.misplaced,5m))=1",
					Severity: sev(4), Scope: "cluster", Description: "De apps verbinden via het VIP en komen al 5 minuten uit bij een node die niet mag schrijven, of het VIP is nergens. Kijk naar keepalived op de leider."},
				{Name: "Databasedump mislukt of te oud", Expression: "max(last_foreach(/" + db + "/cf.db.dump.bad))>0",
					Severity: sev(3), Scope: "cluster", Description: "De nachtelijke dump van minstens één database mislukte, of de laatste goede is ouder dan 26 uur. Het item \"Databases met een probleem met de dump\" noemt ze."},
				{Name: "Database zonder dump", Expression: "max(last_foreach(/" + db + "/cf.db.dump.missing))>0",
					Severity: sev(2), Scope: "cluster", Description: "Minstens één database heeft nog geen goede dump. Bij een nieuwe database lost dit na de eerste nacht vanzelf op."},
				{Name: "Geen primaire database in het cluster", Expression: "sum(last_foreach(/" + db + "/cf.db.primary))=0 and sum(last_foreach(/" + db + "/cf.db.up))>0",
					Severity: sev(4), Scope: "cluster", Description: "Patroni koos geen leider: schrijven lukt nergens."},
				{Name: "Replica op een andere timeline dan de leider", Expression: "max(min_foreach(/" + db + "/cf.db.timeline,5m))>min(max_foreach(/" + db + "/cf.db.timeline,5m))",
					Severity: sev(4), Scope: "cluster", Description: "Na een failover volgt een replica de nieuwe leider niet: hij staat al 5 minuten op een oudere timeline en krijgt geen wijzigingen meer. Herstel hem met een Patroni-reinit; ClusterForge doet dat zelf als het replicaherstel aan staat."},
				{Name: "Meer dan één primaire database (split-brain)", Expression: "sum(last_foreach(/" + db + "/cf.db.primary))>1",
					Severity: sev(5), Scope: "cluster", Description: "Twee nodes nemen schrijfopdrachten aan; de gegevens lopen uiteen."},
			}, pgTriggers...),
		},
		{
			input: TemplateInput{Name: cfz, Linked: []string{ln, db, sm},
				Description: "ClusterForge zelf, op de nodes van zijn HA-cluster: de diensten, de API, de VIP, NATS en de database, met clustertriggers over alle nodes. Brengt ClusterForge Linux-node, ClusterForge database en de zelfbewaking van de monitoring mee. Zet {$CF.URL} op het adres van ClusterForge.",
				Macros: []Macro{
					m("{$CF.URL}", "", "Adres van ClusterForge, zoals https://clusterforge.example.org"),
					m("{$CF.API.TIME.MAX}", "3", "Seconden voor een antwoord van de API, 5 minuten lang"),
				}},
			items: []ItemInput{
				bi("cf.service.active[cf-clusterforge]", "ClusterForge-dienst actief", "unsigned", "", "1m"),
				bi("cf.service.active[cf-clusterforge-vm]", "VictoriaMetrics actief", "unsigned", "", "1m"),
				bi("cf.service.active[keepalived]", "keepalived actief", "unsigned", "", "1m"),
				bi("cf.listen[8080,tcp]", "Webpoort 8080 luistert", "unsigned", "", "1m"),
				bi("cf.listen[4222,tcp]", "NATS-poort 4222 luistert", "unsigned", "", "1m"),
				bi("cf.vrrp.vips", "VIP's op deze node", "unsigned", "", "30s"),
				bi("cf.vip.main", "Draagt de hoofd-VIP", "unsigned", "", "30s"),
				bi("cf.vrrp.vip.nodes.max", "Hoogste aantal nodes met dezelfde VIP", "unsigned", "", "30s"),
				bi("cf.certs.expiring[14]", "Certificaten die binnen 14 dagen verlopen", "unsigned", "", "1h"),
				bi("cf.backups.stale", "Gasten met een te oude back-up", "unsigned", "", "1h"),
				bi("cf.watch.paths", "Wegen om te melden dat ClusterForge zelf plat ligt", "unsigned", "", "5m"),
				{Key: "http.status[{$CF.URL}/api/v1/health]", Name: "API-status", Type: "http", ValueType: "unsigned", Delay: "1m"},
				{Key: "http.time[{$CF.URL}/api/v1/health]", Name: "API-antwoordtijd", Type: "http", ValueType: "float", Units: "s", Delay: "1m"},
			},
			triggers: []TriggerInput{
				trig("ClusterForge-dienst staat stil op deze node", "max(/"+cfz+"/cf.service.active[cf-clusterforge],3m)=0 and last(/"+cfz+"/cf.vip.main)=1", 3,
					"Alleen op de node met de hoofd-VIP: de stand-by-nodes draaien de server bewust niet. De clustertriggers zeggen of ClusterForge nog ergens draait.", "Agent meldt zich niet"),
				trig("VictoriaMetrics staat stil", "max(/"+cfz+"/cf.service.active[cf-clusterforge-vm],3m)=0", 3, "Grafieken en ingebouwde items vallen weg.", "Agent meldt zich niet"),
				trig("keepalived staat stil", "max(/"+cfz+"/cf.service.active[keepalived],3m)=0", 4, "Zonder keepalived neemt deze node de VIP niet over.", "Agent meldt zich niet"),
				trig("API antwoordt niet goed", "max(/"+cfz+"/http.status[{$CF.URL}/api/v1/health],3m)<>200", 4,
					"/api/v1/health geeft een fout: de database, NATS of VictoriaMetrics antwoordt niet."),
				trig("API traag", "min(/"+cfz+"/http.time[{$CF.URL}/api/v1/health],5m)>{$CF.API.TIME.MAX}", 2, "", "API antwoordt niet goed"),
				{Name: "Certificaten verlopen binnenkort", Expression: "max(last_foreach(/" + cfz + "/cf.certs.expiring[14]))>0",
					Severity: sev(2), Scope: "cluster", Description: "Zie Certificaten."},
				{Name: "Back-ups te oud", Expression: "max(last_foreach(/" + cfz + "/cf.backups.stale))>0",
					Severity: sev(2), Scope: "cluster", Description: "Zie Back-ups."},
				{Name: "Niemand meldt het als ClusterForge zelf plat ligt", Expression: "max(max_foreach(/" + cfz + "/cf.watch.paths,30m))=0",
					Severity: sev(2), Scope: "cluster", Description: "Er is geen node die de wacht houdt en geen ntfy-kanaal met de dead man's switch. Kies nodes onder Monitoring → Proxies → Wacht buiten ClusterForge."},
				{Name: "ClusterForge draait op geen enkele node", Expression: "sum(last_foreach(/" + cfz + "/cf.listen[8080,tcp]))=0",
					Severity: sev(5), Scope: "cluster", Description: "Geen node van het ClusterForge-cluster luistert op 8080."},
				{Name: "Geen node draagt de VIP van ClusterForge", Expression: "sum(last_foreach(/" + cfz + "/cf.vrrp.vips))=0",
					Severity: sev(5), Scope: "cluster", Description: "ClusterForge is via zijn VIP onbereikbaar."},
				{Name: "VIP op meer dan één node (split-brain)", Expression: "max(last_foreach(/" + cfz + "/cf.vrrp.vip.nodes.max))>1",
					Severity: sev(5), Scope: "cluster", Description: "Twee nodes dragen dezelfde VIP; verkeer gaat afwisselend naar beide. Elke VIP telt apart: een app-VIP en een database-VIP op verschillende nodes is normaal."},
			},
		},
		{
			input: TemplateInput{Name: pv, Linked: []string{ln}, Description: "Proxmox VE-nodes uit de inventaris die ClusterForge al bijhoudt. Koppel aan de Proxmox-hosts; de hostnaam is de naam van de Proxmox-node.",
				Macros: []Macro{
					m("{$PVE.CPU.MAX}", "90", "CPU-gebruik van de node in procent, 10 minuten lang"),
					m("{$PVE.MEM.MAX}", "90", "Geheugengebruik van de node in procent, 10 minuten lang"),
					m("{$PVE.SYNC.MAX}", "900", "Seconden zonder nieuwe gegevens van Proxmox"),
					m("{$PVE.STORAGE.PUSED.MAX}", "90", "Bezetting van een opslag in procent; per opslag met een context"),
					m("{$PVE.STORAGE.PUSED.MAX.FULL}", "98", "Bezetting van een opslag in procent waarbij ze als vol telt: ramp; per opslag met een context"),
					m("{$PVE.STORAGE.FULL.TIME.CRIT}", "6h", "Loopt snel vol: in het tempo van het laatste half uur is de opslag binnen deze tijd vol (ramp); 0 zet de regel uit"),
					m("{$PVE.STORAGE.FULL.TIME.WARN}", "1d", "Loopt vol: in het tempo van de laatste zes uur is de opslag binnen deze tijd vol (hoog); 0 zet de regel uit"),
				}},
			items: []ItemInput{
				bi("pve.node.status", "Proxmox-node online", "unsigned", "", "1m"),
				bi("pve.node.cpu", "CPU-gebruik Proxmox-node", "float", "%", "1m"),
				bi("pve.node.mem.pused", "Geheugengebruik Proxmox-node", "float", "%", "1m"),
				bi("pve.tasks.failed", "Mislukte Proxmox-taken (24 u)", "unsigned", "", "5m"),
				bi("pve.sync.age", "Leeftijd Proxmox-gegevens", "unsigned", "s", "1m"),
				bi("pve.cluster.quorate", "Proxmox-cluster heeft quorum", "unsigned", "", "1m"),
				bi("pve.ha.problems", "HA-resources in fout", "unsigned", "", "1m"),
				bi("pve.guests.count[io-error,internal-error]", "Gasten die stilstaan met een fout", "unsigned", "", "1m"),
				bi("pve.guests.list[io-error,internal-error]", "Gasten die stilstaan met een fout (lijst)", "text", "", "1m"),
				bi("pve.guests.count[paused]", "Gasten op pauze", "unsigned", "", "1m"),
				bi("pve.guests.list[paused]", "Gasten op pauze (lijst)", "text", "", "1m"),
			},
			rules: []DiscoveryRuleInput{
				{Key: "pve.storage.discovery", Name: "Opslag van de node", Type: "builtin", Delay: "10m", Lifetime: "7d",
					Description: "Elke opslag die Proxmox op de node kent. Staat de opslag op een opslagpool of een bestandssysteem dat de agent van de node zelf meldt, dan zwijgen deze regels zolang die melding er is: dezelfde ruimte geeft één probleem.",
					ItemPrototypes: []ItemInput{
						bi("pve.storage.pused[{#NODE},{#STORAGE}]", "Opslag {#STORAGE}: bezetting", "float", "%", "1m"),
					},
					Overrides: []LLDOverride{
						{Name: "Een gedeelde opslag meldt op één node", Step: 1,
							Filter:     LLDFilter{Conditions: []LLDCondition{{Macro: "{#PRIMARY}", Value: "^0$"}}},
							Operations: []LLDOperation{{Object: "trigger_prototype", Operator: "LIKE", Value: "Opslag ", Enabled: &no}}},
						{Name: "LVM zonder thin pool: toegewezen ruimte is geen volle schijf", Step: 2,
							Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#TYPE}", Value: "^lvm$"}}},
							Operations: append(storage.ownSpaceOnly(),
								LLDOperation{Object: "trigger_prototype", Operator: "EQUAL", Value: storage.highName, Severity: sev(3)})},
					},
					TriggerPrototypes: storage.triggers()},
			},
			triggers: []TriggerInput{
				trig("Proxmox-node offline", "max(/"+pv+"/pve.node.status,3m)=0", 4, ""),
				trig("Proxmox-node CPU hoog", "min(/"+pv+"/pve.node.cpu,10m)>{$PVE.CPU.MAX}", 2, "", "Proxmox-node offline"),
				trig("Proxmox-node geheugen bijna vol", "min(/"+pv+"/pve.node.mem.pused,10m)>{$PVE.MEM.MAX}", 3, "", "Proxmox-node offline"),
				trig("Mislukte Proxmox-taak", "last(/"+pv+"/pve.tasks.failed)>0", 2, "Een taak (back-up, migratie, ...) mislukte in de laatste 24 uur; zie Proxmox → Taken."),
				trig("ClusterForge leest Proxmox niet meer", "last(/"+pv+"/pve.sync.age)>{$PVE.SYNC.MAX}", 3, ""),
				trig("Proxmox-cluster zonder quorum", "max(/"+pv+"/pve.cluster.quorate,3m)=0", 4,
					"Zonder quorum start of verplaatst het cluster geen gasten en is /etc/pve alleen-lezen.", "Proxmox-node offline"),
				trig("HA-resource in fout", "last(/"+pv+"/pve.ha.problems)>0", 3,
					"Een HA-resource staat in error, fence of recovery; zie Proxmox → Datacenter → HA.", "Proxmox-cluster zonder quorum"),
				trig("Gast staat stil met een fout", "min(/"+pv+"/pve.guests.count[io-error,internal-error],2m)>0 and info(/"+pv+"/pve.guests.list[io-error,internal-error])", 4,
					"Een VM is door QEMU stilgezet. Bij io-error kan ze niet meer naar haar schijf schrijven, bijna altijd omdat de opslag vol is: maak ruimte vrij en hervat de VM in Proxmox (Resume). De melding noemt de gasten. Dit ziet ook een VM zonder agent.", "Proxmox-node offline"),
				trig("Gast staat op pauze", "min(/"+pv+"/pve.guests.count[paused],15m)>0 and info(/"+pv+"/pve.guests.list[paused])", 2,
					"Een VM staat al een kwartier op pauze. Tijdens een back-up in de modus suspend is dat bedoeld; anders hervat je ze in Proxmox (Resume).", "Proxmox-node offline", "Gast staat stil met een fout"),
			},
		},
		{
			input: TemplateInput{Name: op, Description: "Een OPNsense-firewall met de ClusterForge-agent: CARP en pfsync, en via de lokale API de gateways, de diensten, het geheugen en de firmware-updates. ClusterForge leest de API via de agent; er is geen API-sleutel in een macro nodig.",
				Macros: []Macro{
					m("{$OPN.PFSYNC.EXPECTED}", "1", "1 als deze firewall pfsync hoort te draaien (HA-paar)"),
					m("{$OPN.GW.LOSS.MAX}", "20", "Pakketverlies naar een gateway in procent, 5 minuten lang; per gateway met een context"),
					m("{$OPN.GW.DELAY.MAX}", "0.25", "Antwoordtijd van een gateway in seconden, 5 minuten lang; per gateway met een context"),
					m("{$OPN.MEM.MAX}", "90", "Geheugengebruik in procent, 10 minuten lang"),
				}},
			items: []ItemInput{
				bi("opnsense.version", "OPNsense-versie", "char", "", "1h"),
				bi("opnsense.carp.demotion", "CARP-demotion", "unsigned", "", "1m"),
				bi("opnsense.carp.maintenance", "CARP-onderhoudsmodus", "unsigned", "", "1m"),
				bi("opnsense.carp.allow", "CARP aan", "unsigned", "", "1m"),
				bi("opnsense.carp.masters", "CARP-adressen als MASTER", "unsigned", "", "1m"),
				bi("opnsense.pfsync.up", "pfsync loopt", "unsigned", "", "1m"),
				bi("opnsense.api.up", "API van de firewall leesbaar", "unsigned", "", "1m"),
				bi("opnsense.services.stopped", "Diensten die niet draaien", "unsigned", "", "2m"),
				bi("opnsense.services.stopped.list", "Diensten die niet draaien (lijst)", "text", "", "2m"),
				bi("opnsense.firmware.updates", "Firmware-updates klaar", "unsigned", "", "6h"),
				bi("opnsense.memory.pused", "Geheugengebruik", "float", "%", "1m"),
			},
			rules: []DiscoveryRuleInput{
				{Key: "opnsense.gateway.discovery", Name: "Gateways", Type: "builtin", Delay: "1h", Lifetime: "7d",
					ItemPrototypes: []ItemInput{
						bi("opnsense.gateway.state[{#GATEWAY}]", "Gateway {#GATEWAY}: toestand", "char", "", "1m"),
						bi("opnsense.gateway.up[{#GATEWAY}]", "Gateway {#GATEWAY}: bereikbaar", "unsigned", "", "1m"),
						bi("opnsense.gateway.loss[{#GATEWAY}]", "Gateway {#GATEWAY}: pakketverlies", "float", "%", "1m"),
						bi("opnsense.gateway.delay[{#GATEWAY}]", "Gateway {#GATEWAY}: antwoordtijd", "float", "s", "1m"),
					},
					TriggerPrototypes: []TriggerInput{
						trig("Gateway {#GATEWAY} is down", "max(/"+op+"/opnsense.gateway.up[{#GATEWAY}],3m)=0", 4,
							"dpinger krijgt geen antwoord meer van de gateway; verkeer via deze gateway valt weg of gaat naar een andere.", "API van de firewall niet leesbaar"),
						trig("Gateway {#GATEWAY}: veel pakketverlies", "min(/"+op+"/opnsense.gateway.loss[{#GATEWAY}],5m)>{$OPN.GW.LOSS.MAX:\"{#GATEWAY}\"}", 2, "",
							"Gateway {#GATEWAY} is down"),
						trig("Gateway {#GATEWAY}: trage antwoordtijd", "min(/"+op+"/opnsense.gateway.delay[{#GATEWAY}],5m)>{$OPN.GW.DELAY.MAX:\"{#GATEWAY}\"}", 2, "",
							"Gateway {#GATEWAY} is down"),
					}},
			},
			triggers: []TriggerInput{
				trig("CARP zet de firewall terug", "min(/"+op+"/opnsense.carp.demotion,2m)>0", 3, "Een link is weg, pfsync is niet klaar of de onderhoudsmodus staat aan."),
				trig("CARP-onderhoudsmodus staat aan", "last(/"+op+"/opnsense.carp.maintenance)=1", 2, ""),
				trig("CARP staat uit", "last(/"+op+"/opnsense.carp.allow)=0", 3, ""),
				trig("pfsync loopt niet", "max(/"+op+"/opnsense.pfsync.up,3m)=0 and {$OPN.PFSYNC.EXPECTED}=1", 3, ""),
				trig("OPNsense bijgewerkt", "change(/"+op+"/opnsense.version)=1", 1, ""),
				trig("API van de firewall niet leesbaar", "max(/"+op+"/opnsense.api.up,5m)=0", 2,
					"ClusterForge krijgt via de agent geen antwoord van de lokale API van OPNsense."),
				trig("Dienst gestopt op de firewall", "last(/"+op+"/opnsense.services.stopped)>0", 3,
					"Welke dienst, staat in het item met de lijst; starten kan in OPNsense onder System → Diagnostics → Services.", "API van de firewall niet leesbaar"),
				trig("Geheugen van de firewall bijna vol", "min(/"+op+"/opnsense.memory.pused,10m)>{$OPN.MEM.MAX}", 3, "", "API van de firewall niet leesbaar"),
				trig("Firmware-update beschikbaar", "last(/"+op+"/opnsense.firmware.updates)=1", 1,
					"Bijwerken kan via OPNsense → Firmware in ClusterForge, eerst de back-up firewall."),
			},
		},
		{
			input: TemplateInput{Name: pb, Description: "Proxmox Backup Server met de ClusterForge-agent: bereikbaarheid, mislukte taken en per datastore de bezetting en wanneer hij vol is.",
				Macros: []Macro{
					m("{$PBS.DS.PUSED.MAX}", "85", "Bezetting van een datastore in procent; per datastore met een context"),
					m("{$PBS.DS.FULL.DAYS.MIN}", "30", "Dagen tot een datastore vol is volgens PBS"),
				}},
			items: []ItemInput{
				bi("pbs.api.up", "PBS leesbaar", "unsigned", "", "1m"),
				bi("pbs.tasks.failed", "Mislukte PBS-taken (24 u)", "unsigned", "", "5m"),
			},
			rules: []DiscoveryRuleInput{
				{Key: "pbs.datastore.discovery", Name: "Datastores", Type: "builtin", Delay: "1h", Lifetime: "7d",
					ItemPrototypes: []ItemInput{
						bi("pbs.datastore.pused[{#DATASTORE}]", "Datastore {#DATASTORE}: bezetting", "float", "%", "15m"),
						bi("pbs.datastore.full_days[{#DATASTORE}]", "Datastore {#DATASTORE}: dagen tot vol", "float", "d", "1h"),
					},
					TriggerPrototypes: []TriggerInput{
						trig("Datastore {#DATASTORE} bijna vol", "last(/"+pb+"/pbs.datastore.pused[{#DATASTORE}])>{$PBS.DS.PUSED.MAX:\"{#DATASTORE}\"}", 3,
							"Ruim op met prune en garbage collection, of maak de datastore groter.", "PBS niet leesbaar"),
						trig("Datastore {#DATASTORE} binnenkort vol", "last(/"+pb+"/pbs.datastore.full_days[{#DATASTORE}])>=0 and last(/"+pb+"/pbs.datastore.full_days[{#DATASTORE}])<{$PBS.DS.FULL.DAYS.MIN}", 2,
							"Volgens de groei die PBS zelf berekent.", "Datastore {#DATASTORE} bijna vol", "PBS niet leesbaar"),
					}},
			},
			triggers: []TriggerInput{
				trig("Mislukte PBS-taak", "last(/"+pb+"/pbs.tasks.failed)>0", 2, "Een back-up, verify, prune of sync mislukte in de laatste 24 uur; zie PBS → Taken.", "PBS niet leesbaar"),
				trig("PBS niet leesbaar", "max(/"+pb+"/pbs.api.up,10m)=0", 3, "ClusterForge kan de Proxmox Backup Server niet lezen via zijn agent."),
			},
		},
		{
			input: TemplateInput{Name: cb, Description: "Alle certificaten en back-ups die ClusterForge kent, als items. Koppel aan één host, bijvoorbeeld een node van het ClusterForge-cluster.",
				Macros: []Macro{m("{$CERT.DAYS.WARN}", "21", "Waarschuw zoveel dagen voor een certificaat verloopt")}},
			items: []ItemInput{
				bi("cf.certs.expiring[{$CERT.DAYS.WARN}]", "Certificaten die binnenkort verlopen", "unsigned", "", "1h"),
				bi("cf.backups.stale", "Gasten met een te oude back-up", "unsigned", "", "15m"),
				bi("cf.backups.missing", "Gasten zonder back-up", "unsigned", "", "15m"),
			},
			triggers: []TriggerInput{
				trig("Certificaat verloopt binnenkort", "last(/"+cb+"/cf.certs.expiring[{$CERT.DAYS.WARN}])>0", 2, "Zie Instellingen → Certificaten. ClusterForge meldt zelf nog eens als het minder dan 7 dagen is."),
				trig("Back-up te oud", "last(/"+cb+"/cf.backups.stale)>0", 2, "Zie Back-ups → Controle."),
				trig("Gast zonder back-up", "last(/"+cb+"/cf.backups.missing)>0", 2, "Zie Back-ups → Controle."),
			},
		},
		{
			input: TemplateInput{Name: web, Description: "Bereikbaarheid van een website zoals een bezoeker hem ziet, gemeten door de monitoringproxy. Zet {$WEB.URL} op de host.",
				Macros: []Macro{
					m("{$WEB.URL}", "https://{HOST.CONN}/", "Adres van de site"),
					m("{$WEB.STATUS.OK}", "200-399", "HTTP-codes die goed zijn: getallen en reeksen met komma's, zoals 200-399,403 voor een site die van buiten alleen 403 geeft"),
					m("{$WEB.TIME.MAX}", "5", "Seconden voor een antwoord"),
					m("{$WEB.CERT.DAYS.MIN}", "14", "Minimaal dagen geldig van het certificaat"),
				}},
			items: []ItemInput{
				{Key: "http.status[{$WEB.URL}]", Name: "HTTP-status", Type: "http", ValueType: "unsigned", Delay: "1m"},
				{Key: "http.time[{$WEB.URL}]", Name: "Antwoordtijd", Type: "http", ValueType: "float", Units: "s", Delay: "1m"},
				{Key: "tls.cert.days[{$WEB.URL}]", Name: "Certificaat geldig (dagen)", Type: "simple", ValueType: "float", Units: "d", Delay: "1h"},
			},
			triggers: []TriggerInput{
				trig("Site onbereikbaar", "nodata(/"+web+"/http.status[{$WEB.URL}],5m)=1", 4, "De proxy krijgt geen antwoord."),
				trig("Site geeft een fout", "count(/"+web+"/http.status[{$WEB.URL}],#3,\"in\",{$WEB.STATUS.OK})=0", 3,
					"De laatste drie antwoorden hadden een HTTP-code buiten {$WEB.STATUS.OK}.", "Site onbereikbaar"),
				trig("Site traag", "min(/"+web+"/http.time[{$WEB.URL}],5m)>{$WEB.TIME.MAX}", 2, "", "Site onbereikbaar"),
				trig("Certificaat van de site verloopt", "last(/"+web+"/tls.cert.days[{$WEB.URL}])<{$WEB.CERT.DAYS.MIN}", 3, ""),
			},
		},
		{
			input: TemplateInput{Name: fw, Description: "Het filterlog dat de firewall via syslog naar de monitoringproxy's stuurt (plugin firewall-logs). Koppel aan de OPNsense-hosts; de host wordt herkend aan zijn adres of zijn syslog-naam.",
				Macros: []Macro{
					m("{$FW.SCAN.PORTS}", "50", "Verschillende doelpoorten van één bron in 5 minuten: poortscan"),
					m("{$FW.SRC.MAX}", "5000", "Geblokkeerde regels van één bron in 5 minuten"),
					m("{$FW.BLOCK.MAX}", "50000", "Geblokkeerde regels in totaal in 5 minuten"),
				}},
			items: []ItemInput{
				bi("fw.count[block,300]", "Geblokkeerd (5 min)", "unsigned", "", "1m"),
				bi("fw.count[all,900]", "Firewall-logregels (15 min)", "unsigned", "", "5m"),
				bi("fw.src.max[block,300]", "Meeste blokkades van één bron (5 min)", "unsigned", "", "1m"),
				bi("fw.dst.ports[block,300]", "Meeste doelpoorten van één bron (5 min)", "unsigned", "", "1m"),
			},
			triggers: []TriggerInput{
				trig("Geen firewall-logs meer", "last(/"+fw+"/fw.count[all,900])=0", 2, "De proxy's kregen 15 minuten niets van deze firewall: kijk de syslog-bestemming na."),
				trig("Mogelijke poortscan", "last(/"+fw+"/fw.dst.ports[block,300])>{$FW.SCAN.PORTS}", 2, "Zie Monitoring → Firewall-logs, gesorteerd op bron."),
				trig("Eén bron wordt massaal geblokkeerd", "last(/"+fw+"/fw.src.max[block,300])>{$FW.SRC.MAX}", 2, ""),
				trig("Golf van blokkades", "min(/"+fw+"/fw.count[block,300],3m)>{$FW.BLOCK.MAX}", 3, ""),
			},
		},
		{
			input: TemplateInput{Name: nd, Description: "De apparaten die de firewall in zijn netwerken ziet (plugin network-discovery). Koppel aan de OPNsense-hosts. Markeer een apparaat als bekend onder Monitoring → Netwerk, dan sluit het probleem.",
				Macros: []Macro{
					m("{$NET.UNKNOWN.HOURS}", "24", "Uren dat een onbekend apparaat meetelt"),
				}},
			items: []ItemInput{
				bi("net.unknown[{$NET.UNKNOWN.HOURS}]", "Onbekende apparaten", "unsigned", "", "5m"),
				bi("net.unknown.list[{$NET.UNKNOWN.HOURS}]", "Onbekende apparaten (lijst)", "text", "", "5m"),
				bi("net.moved[{$NET.UNKNOWN.HOURS}]", "Apparaten in een ander VLAN", "unsigned", "", "5m"),
				bi("net.ip.conflicts", "IP-conflicten", "unsigned", "", "5m"),
				bi("net.ip.conflicts.list", "IP-conflicten (lijst)", "text", "", "5m"),
				bi("net.devices", "Apparaten in het netwerk", "unsigned", "", "5m"),
				bi("net.scan.age", "Tijd sinds de laatste scan", "unsigned", "s", "5m"),
			},
			triggers: []TriggerInput{
				trig("Onbekend apparaat in het netwerk", "last(/"+nd+"/net.unknown[{$NET.UNKNOWN.HOURS}])>0", 2, "Zie het item met de lijst, of Monitoring → Netwerk."),
				trig("Bekend apparaat in een ander VLAN", "last(/"+nd+"/net.moved[{$NET.UNKNOWN.HOURS}])>0", 3, ""),
				trig("IP-conflict", "last(/"+nd+"/net.ip.conflicts)>0", 3, "Twee apparaten gebruiken hetzelfde IP-adres."),
				trig("Netwerkscan loopt niet", "last(/"+nd+"/net.scan.age)>1800 or last(/"+nd+"/net.scan.age)<0", 2, "De firewall is al een half uur niet gelezen."),
			},
		},
		{
			input: TemplateInput{Name: lg, Description: "Foutregels in de logs die ClusterForge bewaart (plugin monitoring-logs). Koppel aan de nodes of clusters waarvan je de logs bewaart.",
				Macros: []Macro{
					m("{$LOG.ERROR.MAX}", "50", "Foutregels van één node in 5 minuten"),
					m("{$LOG.CLUSTER.ERROR.MAX}", "200", "Foutregels van het hele cluster in 5 minuten"),
				}},
			items: []ItemInput{
				bi("log.count[level:=error,300]", "Foutregels (5 min)", "unsigned", "", "1m"),
				bi("log.last[level:=error,3600]", "Laatste foutregel", "text", "", "1m"),
			},
			triggers: []TriggerInput{
				trig("Veel fouten in de logs", "min(/"+lg+"/log.count[level:=error,300],3m)>{$LOG.ERROR.MAX}", 2, "Zie Monitoring → Logs, of de logs bij dit probleem."),
				{Name: "Veel fouten in de logs van het cluster", Expression: "sum(last_foreach(/" + lg + "/log.count[level:=error,300]))>{$LOG.CLUSTER.ERROR.MAX}",
					Severity: sev(3), Scope: "cluster", Description: "Samen over alle nodes van het cluster."},
			},
		},
		{
			input: TemplateInput{Name: sm, Description: "De monitoring bewaakt zichzelf: de proxy, de achterstand in NATS en de schijf van VictoriaMetrics en VictoriaLogs op elke ClusterForge-node, of NATS zelf werkt, hoe lang een ronde duurt, welke hosts geen template hebben en welke versie van ClusterForge draait. Koppel aan de nodes van ClusterForge zelf. Staat de hele monitoring stil, dan melden de nodes die de wacht houden en de dead man's switch op ntfy dat.",
				Macros: []Macro{
					m("{$CF.MON.DISK.FREE.MIN}", "5368709120", "Minimaal vrije schijf voor VictoriaMetrics en VictoriaLogs, in bytes (5 GiB)"),
					m("{$CF.MON.NATS.PENDING.MAX}", "1000", "Wachtende NATS-berichten bij een proxy, 5 minuten lang"),
					m("{$CF.MON.ROUND.MAX}", "8", "Seconden voor een monitoringronde, 5 minuten lang (een ronde start elke 10 s)"),
					m("{$CF.MON.ITEMS.FAILING.MAX}", "0", "Aantal items zonder waarde dat zo mag blijven; meer dan dit, een kwartier lang, geeft een probleem"),
				}},
			items: []ItemInput{
				bi("cf.mon.proxy.alive", "Monitoringproxy actief", "unsigned", "", "1m"),
				bi("cf.mon.proxy.stat[nats_pending]", "Wachtende NATS-berichten bij de proxy", "unsigned", "", "1m"),
				bi("cf.mon.proxy.stat[vm_free]", "Vrije schijf VictoriaMetrics", "unsigned", "B", "5m"),
				bi("cf.mon.proxy.stat[vl_free]", "Vrije schijf VictoriaLogs", "unsigned", "B", "5m"),
				bi("cf.mon.engine.round", "Duur van een monitoringronde", "float", "s", "1m"),
				bi("cf.mon.nats.down", "NATS van ClusterForge werkt niet", "unsigned", "", "1m"),
				tracked(bi("cf.mon.version", "Versie van ClusterForge", "char", "", "5m")),
				bi("cf.mon.reporter", "Meldt voor ClusterForge zelf", "unsigned", "", "1m"),
				bi("cf.mon.hosts.untemplated", "Hosts zonder template", "unsigned", "", "5m"),
				bi("cf.mon.hosts.untemplated.list", "Hosts zonder template: de namen", "text", "", "5m"),
				bi("cf.mon.items.failing", "Items zonder waarde", "unsigned", "", "5m"),
				bi("cf.mon.items.failing.list", "Items zonder waarde: de hosts", "text", "", "5m"),
			},
			triggers: []TriggerInput{
				trig("NATS van ClusterForge werkt niet", "min(/"+sm+"/cf.mon.nats.down,3m)=1", 4,
					"De ingebouwde NATS-server draait niet of ClusterForge is er zelf niet mee verbonden. Agents en proxies bereiken de server niet: wat een agent meet komt niet binnen, taken op de nodes lopen niet en elke node lijkt offline, terwijl de webinterface gewoon werkt. Het logboek van de server zegt waarom, zoals een bezette poort 4222 of een certificaat dat niet klopt; een herstart van de server start NATS opnieuw."),
				trig("Monitoringproxy meldt zich niet", "max(/"+sm+"/cf.mon.proxy.alive,3m)=0", 3,
					"Zijn hosts gaan naar de andere proxies; zonder andere proxy worden apparaten zonder agent niet meer gecontroleerd.", "NATS van ClusterForge werkt niet"),
				trig("VictoriaMetrics: schijf bijna vol", "last(/"+sm+"/cf.mon.proxy.stat[vm_free])<{$CF.MON.DISK.FREE.MIN}", 3,
					"Metingen en grafieken stoppen als de schijf vol is.", "Monitoringproxy meldt zich niet"),
				trig("VictoriaLogs: schijf bijna vol", "last(/"+sm+"/cf.mon.proxy.stat[vl_free])<{$CF.MON.DISK.FREE.MIN}", 3,
					"Firewall-logs en bewaarde logs stoppen als de schijf vol is.", "Monitoringproxy meldt zich niet"),
				trig("Monitoringproxy loopt achter", "min(/"+sm+"/cf.mon.proxy.stat[nats_pending],5m)>{$CF.MON.NATS.PENDING.MAX}", 2,
					"De proxy krijgt meer controles en logregels dan hij kan verwerken.", "Monitoringproxy meldt zich niet"),
				onReporter(sm, changed("Versie van ClusterForge gewijzigd", "/"+sm+"/cf.mon.version",
					"ClusterForge zelf draait een andere versie dan bij de vorige meting: het is bijgewerkt of teruggezet. In een cluster staat het probleem op de node met de hoofd-VIP, waar de server draait. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand.")),
				trig("Monitoringronde te traag", "min(/"+sm+"/cf.mon.engine.round,5m)>{$CF.MON.ROUND.MAX}", 2,
					"Rondes duren langer dan de pauze ertussen; alarmen komen later."),
				trig("Hosts zonder template", "min(/"+sm+"/cf.mon.hosts.untemplated,30m)>0", 2,
					"Op een of meer hosts is al een half uur geen enkele template van toepassing: ClusterForge controleert er niets. Het item met de namen zegt welke. Koppel een template aan de host, aan zijn cluster of aan zijn soort node; Monitoring → Hosts biedt de standaardtemplates aan."),
				trig("Items zonder waarde", "min(/"+sm+"/cf.mon.items.failing,15m)>{$CF.MON.ITEMS.FAILING.MAX} and info(/"+sm+"/cf.mon.items.failing.list)", 2,
					"Een of meer items geven al minstens een half uur geen waarde omdat hun controle mislukt. Een regel op zo'n item meldt niets, dus daar kijkt ClusterForge niet meer. Het probleem noemt per host het aantal en het eerste item met zijn fout; de pagina Laatste waarden van de host toont ze allemaal. Meestal is de agent te oud voor het item, bestaat de dienst of het pad niet op die host, of ontbreken rechten. Los de fout op of zet het item uit op die host. Mag een vast aantal zo blijven, verhoog dan {$CF.MON.ITEMS.FAILING.MAX}."),
			},
		},
	}, appTemplates(ln, db)...)
}

// EnsureShipped writes the shipped templates when they are missing or of
// an older version. A template of the user with the same name stays.
func (s *Service) EnsureShipped(ctx context.Context) error {
	for _, t := range shippedTemplates() {
		p := plannedTemplate{input: t.input, items: t.items, triggers: t.triggers, rules: t.rules, version: shippedVersion, source: "builtin"}
		if err := p.input.normalize(); err != nil {
			return err
		}
		for i := range p.items {
			if err := p.items[i].normalize(); err != nil {
				return err
			}
		}
		for i := range p.triggers {
			if err := p.triggers[i].normalize(); err != nil {
				return err
			}
		}
		for i := range p.rules {
			if err := p.rules[i].normalize(); err != nil {
				return err
			}
		}
		var id uuid.UUID
		var source, version string
		err := s.pool.QueryRow(ctx, `SELECT id, source, version FROM mon_templates WHERE name = $1`, t.input.Name).Scan(&id, &source, &version)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			id = uuid.Nil
		case err != nil:
			return err
		case source != "builtin" || version == shippedVersion:
			continue
		}
		created := id == uuid.Nil
		if id, err = s.writeImport(ctx, &p, id); err != nil {
			return err
		}
		if !created {
			continue
		}
		// A template that is new here starts linked to its kind of node, so
		// monitoring works without setting anything up. An installation
		// that already had the template keeps the links it chose.
		for _, k := range NodeKinds() {
			if k.Template == t.input.Name {
				if _, _, err := s.linkKind(ctx, id, k.Kind); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
