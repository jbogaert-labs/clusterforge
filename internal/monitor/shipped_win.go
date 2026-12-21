package monitor

// The shipped template for Windows machines with the monitoring agent
// (cf-monagent). The windows.* keys are read by that agent; the triggers
// depend on "Agent meldt zich niet", so a machine that is off raises one
// problem, not one per disk and service.

func ag(key, name, vt, units, delay string) ItemInput {
	return ItemInput{Key: key, Name: name, Type: "agent", ValueType: vt, Units: units, Delay: delay}
}

func windowsTemplate(name string) shippedTemplate {
	k := func(key string) string { return "/" + name + "/" + key }
	const silent = "Agent meldt zich niet"
	return shippedTemplate{
		input: TemplateInput{Name: name,
			Description: "Een Windows-machine met de ClusterForge-monitoringagent (cf-monagent): CPU, geheugen, schijven, automatisch startende diensten en fouten in het systeemlogboek. Eigen controles: een goedgekeurd PowerShell-script als item cf.script[naam].",
			Macros: []Macro{
				m("{$MONAGENT.AGE.MAX}", "300", "Seconden zonder bericht van de agent"),
				m("{$CPU.UTIL.CRIT}", "90", "CPU-gebruik in procent, 5 minuten lang"),
				m("{$MEMORY.UTIL.MAX}", "90", "Geheugengebruik in procent, 5 minuten lang"),
				m("{$VFS.FS.PUSED.MAX.WARN}", "80", "Bezetting van een schijf in procent: waarschuwing"),
				m("{$VFS.FS.PUSED.MAX.CRIT}", "90", "Bezetting van een schijf in procent: hoog"),
				m("{$WIN.SERVICE.IGNORE}", "^(gupdate|gupdatem|edgeupdate|edgeupdatem|GoogleUpdater.*|MapsBroker|sppsvc|RemoteRegistry|tiledatamodelsvc|CDPSvc|WbioSrvc|BITS|TrustedInstaller|UsoSvc|wuauserv|dmwappushservice|clr_optimization_.*|DoSvc|WaaSMedicSvc|ShellHWDetection|camsvc)$", "Diensten die de dienstenontdekking overslaat (reguliere expressie op de dienstnaam)"),
				m("{$WIN.EVENTLOG.ERRORS.MAX}", "20", "Fouten in het systeemlogboek per 15 minuten"),
				m("{$UPTIME.MIN}", "600", "Seconden sinds de start waaronder de machine pas herstart is"),
			}},
		items: []ItemInput{
			bi("cf.monagent.age", "Seconden sinds de agent zich meldde", "float", "s", "1m"),
			bi("cf.monagent.version", "Versie van de monitoringagent", "char", "", "1h"),
			ag("windows.os", "Besturingssysteem", "char", "", "1h"),
			ag("windows.cpu.util", "CPU-gebruik", "float", "%", "1m"),
			ag("windows.cpu.num", "Aantal CPU's", "unsigned", "", "1h"),
			ag("windows.memory[total]", "Geheugen totaal", "unsigned", "B", "1h"),
			ag("windows.memory[available]", "Geheugen beschikbaar", "unsigned", "B", "1m"),
			ag("windows.memory[pused]", "Geheugengebruik", "float", "%", "1m"),
			ag("windows.uptime", "Tijd sinds de start", "unsigned", "s", "1m"),
			ag("windows.eventlog.count[System,error,15]", "Fouten in het systeemlogboek (15 minuten)", "unsigned", "", "5m"),
		},
		rules: []DiscoveryRuleInput{
			{Key: "windows.fs.discovery", Name: "Schijven", Type: "agent", Delay: "1h", Lifetime: "7d",
				Description: "Vaste schijven met een stationsletter.",
				ItemPrototypes: []ItemInput{
					ag("windows.fs.size[{#FSNAME},pused]", "{#FSNAME}: bezetting", "float", "%", "1m"),
					ag("windows.fs.size[{#FSNAME},total]", "{#FSNAME}: grootte", "unsigned", "B", "1h"),
					ag("windows.fs.size[{#FSNAME},free]", "{#FSNAME}: vrij", "unsigned", "B", "1m"),
				},
				TriggerPrototypes: []TriggerInput{
					trig("{#FSNAME}: schijf bijna vol", "min("+k("windows.fs.size[{#FSNAME},pused]")+",5m)>{$VFS.FS.PUSED.MAX.CRIT:\"{#FSNAME}\"}", 4,
						"Ruim op of maak de schijf groter. De drempel kan per schijf met een macro-context, zoals {$VFS.FS.PUSED.MAX.CRIT:\"D:\"}.", silent),
					trig("{#FSNAME}: schijf raakt vol", "min("+k("windows.fs.size[{#FSNAME},pused]")+",5m)>{$VFS.FS.PUSED.MAX.WARN:\"{#FSNAME}\"}", 2, "",
						"{#FSNAME}: schijf bijna vol", silent),
				}},
			{Key: "windows.service.discovery", Name: "Automatische diensten", Type: "agent", Delay: "1h", Lifetime: "1d",
				Description: "Diensten die automatisch starten. Dienst uitsluiten: {$WIN.SERVICE.IGNORE} (reguliere expressie) op de host of de template.",
				Filter:      LLDFilter{EvalType: "AND", Conditions: []LLDCondition{{Macro: "{#SERVICE}", Value: "{$WIN.SERVICE.IGNORE}", Operator: "NOT_MATCHES_REGEX"}}},
				ItemPrototypes: []ItemInput{
					ag("windows.service.state[{#SERVICE}]", "Dienst {#DISPLAYNAME} draait", "unsigned", "", "1m"),
				},
				TriggerPrototypes: []TriggerInput{
					trig("Dienst {#DISPLAYNAME} draait niet", "max("+k("windows.service.state[{#SERVICE}]")+",5m)=0", 3,
						"Een dienst die automatisch hoort te starten, staat al 5 minuten stil. Bewust uit? Zet hem op handmatig of voeg hem toe aan {$WIN.SERVICE.IGNORE}.", silent),
				}},
		},
		triggers: []TriggerInput{
			trig(silent, "last("+k("cf.monagent.age")+")>{$MONAGENT.AGE.MAX}", 4,
				"De monitoringagent stuurde al een tijd niets: de machine staat uit, het netwerk is weg of de dienst ClusterForge Monitoring Agent draait niet."),
			trig("CPU-gebruik hoog", "min("+k("windows.cpu.util")+",5m)>{$CPU.UTIL.CRIT}", 3,
				"De CPU is 5 minuten lang bijna volledig bezet. Kijk in Taakbeheer welk proces het is.", silent),
			trig("Weinig geheugen vrij", "min("+k("windows.memory[pused]")+",5m)>{$MEMORY.UTIL.MAX}", 3,
				"Het geheugen is 5 minuten lang bijna vol; Windows gaat veel naar het wisselbestand schrijven.", silent),
			trig("Veel fouten in het systeemlogboek", "last("+k("windows.eventlog.count[System,error,15]")+")>{$WIN.EVENTLOG.ERRORS.MAX}", 2,
				"Meer fouten dan gewoonlijk in het Windows-logboek Systeem; bekijk ze in Logboeken (Event Viewer).", silent),
			trig("Pas herstart", "last("+k("windows.uptime")+")<{$UPTIME.MIN}", 1,
				"De machine is de laatste minuten gestart. Informatief, er gaat geen melding uit.", silent),
		},
	}
}
