package monitor

// Base templates written for ClusterForge (version 3.0 of the shipped
// templates): Linux through the ClusterForge agent, ICMP ping and a generic
// SNMP device. They are the default; templates of other monitoring
// systems are not shipped, users import their own.

func linuxBaseTemplate(name string) shippedTemplate {
	k := func(key string) string { return "/" + name + "/" + key }
	const (
		linkItem   = "{#IFNAME}: link"
		speedItem  = "{#IFNAME}: snelheid van de link"
		linkDown   = "{#IFNAME}: geen link meer"
		linkSlower = "{#IFNAME}: lagere snelheid dan voorheen"
		linkBusy   = "{#IFNAME}: link bijna vol"
		readOnly   = "cf.fs.readonly[{#FSNAME}]"
		// What changes on the node itself.
		renamed, newOS = "Hostnaam gewijzigd", "Besturingssysteem gewijzigd"
		procsNear      = "Bijna aan de grens voor processen"
		passwd         = "vfs.file.cksum[/etc/passwd,sha256]"
		busyMark       = "{$IF.UTIL.MAX:\"{#IFNAME}\"}"
	)
	link, speed := k("cf.net.link[{#IFNAME},state]"), k("cf.net.link[{#IFNAME},speed]")
	in, out := k("net.if.in[{#IFNAME}]"), k("net.if.out[{#IFNAME}]")
	disk := fill{
		highName: "{#FSNAME}: schijf bijna vol", slowName: "{#FSNAME}: schijf loopt vol",
		fastName: "{#FSNAME}: schijf loopt snel vol", fullName: "{#FSNAME}: schijf is vol",
		item:     k("vfs.fs.size[{#FSNAME},pused]"),
		highMark: "{$VFS.FS.PUSED.MAX.CRIT:\"{#FSNAME}\"}", fullMark: "{$VFS.FS.PUSED.MAX.FULL:\"{#FSNAME}\"}",
		fastTerm: "{$VFS.FS.FULL.TIME.CRIT:\"{#FSNAME}\"}", slowTerm: "{$VFS.FS.FULL.TIME.WARN:\"{#FSNAME}\"}",
		holdHigh: "5m", holdFull: "3m", highSeverity: 4,
		// A dataset of a storage pool is as full as its pool, and the rule
		// of the pool says so once. It only speaks for itself when it is
		// fuller than the pool, which takes a limit of its own, or when
		// the agent does not report the pool.
		highUnless: " and (hasdata(" + k("cf.pool[{#FSPOOL},pused]") + ",10m)=0 or last(" + k("vfs.fs.size[{#FSNAME},pused]") + ")>last(" + k("cf.pool[{#FSPOOL},pused]") + ")+2)",
		highText:   "Ruim op of maak het bestandssysteem groter. De drempel kan per koppelpunt met een macro-context, zoals {$VFS.FS.PUSED.MAX.CRIT:\"/data\"}.",
	}
	return shippedTemplate{
		input: TemplateInput{Name: name,
			Description: "CPU, geheugen, swap, bestandssystemen en netwerkinterfaces van een Linux-node, de grenzen van de kernel voor processen en open bestanden, en wat er aan de node zelf verandert: hostnaam, besturingssysteem, geïnstalleerde pakketten en gebruikers. Alles komt van de ClusterForge-agent. Er is geen andere agent nodig. De template \"ClusterForge Linux-node\" bouwt hierop verder; drempels zijn macro's.",
			Macros: []Macro{
				m("{$CPU.UTIL.CRIT}", "90", "CPU-gebruik in procent, 5 minuten lang"),
				m("{$MEMORY.AVAILABLE.MIN}", "10", "Minimaal beschikbaar geheugen in procent"),
				m("{$SWAP.PFREE.MIN.WARN}", "50", "Minimaal vrije swap in procent"),
				m("{$VFS.FS.PUSED.MAX.WARN}", "80", "Bezetting van een bestandssysteem in procent: waarschuwing"),
				m("{$VFS.FS.PUSED.MAX.CRIT}", "90", "Bezetting van een bestandssysteem in procent: hoog"),
				m("{$VFS.FS.PUSED.MAX.FULL}", "98", "Bezetting van een bestandssysteem in procent waarbij het als vol telt: ramp"),
				m("{$VFS.FS.FULL.TIME.CRIT}", "6h", "Loopt snel vol: in het tempo van het laatste half uur is het bestandssysteem binnen deze tijd vol (ramp); 0 zet de regel uit"),
				m("{$VFS.FS.FULL.TIME.WARN}", "1d", "Loopt vol: in het tempo van de laatste zes uur is het bestandssysteem binnen deze tijd vol (hoog); 0 zet de regel uit"),
				m("{$VFS.FS.INODE.PFREE.MIN.WARN}", "20", "Vrije inodes in procent: waarschuwing"),
				m("{$VFS.FS.INODE.PFREE.MIN.CRIT}", "10", "Vrije inodes in procent: hoog"),
				m("{$VFS.FS.READONLY.CONTROL}", "1", "1 meldt een bestandssysteem dat alleen-lezen werd; 0 zet dat uit, per koppelpunt met een context"),
				m("{$VFS.DEV.UTIL.MAX}", "95", "I/O-bezetting van de drukste schijf in procent, 15 minuten lang"),
				m("{$IF.ERRORS.WARN}", "2", "Fouten per seconde op een netwerkinterface, 5 minuten lang"),
				m("{$IF.LINK.CONTROL}", "1", "1 meldt een netwerkkaart of bond die zijn link verliest; 0 zet dat uit, per interface met een context"),
				m("{$IF.UTIL.MAX}", "90", "Verkeer op een netwerkkaart in procent van de snelheid van haar link, 15 minuten lang; per interface met een context"),
				m("{$KERNEL.MAXFILES.MIN}", "256", "Kleinste aantal open bestanden dat de kernel op het hele systeem moet toelaten (fs.file-max)"),
				m("{$KERNEL.MAXPROC.MIN}", "1024", "Kleinste aantal processen dat de kernel moet toelaten (kernel.pid_max)"),
				m("{$KERNEL.PROC.PUSED.MAX}", "80", "Processen in procent van wat de kernel toelaat"),
				m("{$UPTIME.MIN}", "600", "Seconden sinds de start waaronder de node pas herstart is"),
			}},
		items: []ItemInput{
			bi("system.cpu.util", "CPU-gebruik", "float", "%", "1m"),
			bi("system.cpu.util[,iowait]", "CPU-tijd wachtend op I/O", "float", "%", "1m"),
			bi("system.cpu.util[,steal]", "CPU-tijd afgenomen door de hypervisor", "float", "%", "1m"),
			bi("system.cpu.num", "Aantal CPU's", "unsigned", "", "1h"),
			bi("system.cpu.load[all,avg1]", "Load (1 minuut)", "float", "", "1m"),
			bi("system.cpu.load[all,avg5]", "Load (5 minuten)", "float", "", "1m"),
			bi("system.cpu.load[all,avg15]", "Load (15 minuten)", "float", "", "1m"),
			bi("vm.memory.size[total]", "Geheugen totaal", "unsigned", "B", "1h"),
			bi("vm.memory.size[available]", "Geheugen beschikbaar", "unsigned", "B", "1m"),
			bi("vm.memory.size[pavailable]", "Geheugen beschikbaar (procent)", "float", "%", "1m"),
			bi("vm.memory.utilization", "Geheugengebruik", "float", "%", "1m"),
			bi("system.swap.size[,total]", "Swap totaal", "unsigned", "B", "1h"),
			bi("system.swap.size[,pfree]", "Swap vrij (procent)", "float", "%", "1m"),
			bi("system.uptime", "Tijd sinds de start", "unsigned", "s", "1m"),
			bi("system.hostname", "Hostnaam", "char", "", "1h"),
			// From the agent, which reads the name of the machine. The
			// built-in item above is the name of the node in ClusterForge:
			// it does not change with the machine. A key of its own, so
			// that the first value is not compared with that name.
			tracked(ItemInput{Key: "agent.hostname", Name: "Hostnaam volgens de machine", Type: "agent", ValueType: "char", Delay: "1h"}),
			tracked(bi("system.sw.os", "Besturingssysteem", "char", "", "1h")),
			tracked(ItemInput{Key: "cf.packages.installed", Name: "Geïnstalleerde pakketten", Type: "agent", ValueType: "unsigned", Delay: "1h"}),
			tracked(ItemInput{Key: passwd, Name: "Controlesom van /etc/passwd", Type: "agent", ValueType: "char", Delay: "15m"}),
			{Key: "kernel.maxfiles", Name: "Grens voor open bestanden", Type: "agent", ValueType: "unsigned", Delay: "1h"},
			{Key: "kernel.maxproc", Name: "Grens voor processen", Type: "agent", ValueType: "unsigned", Delay: "1h"},
			{Key: "proc.num", Name: "Aantal processen", Type: "agent", ValueType: "unsigned", Delay: "5m"},
			bi("vfs.dev.util", "I/O-bezetting drukste schijf", "float", "%", "1m"),
		},
		rules: []DiscoveryRuleInput{
			{Key: "vfs.fs.discovery", Name: "Bestandssystemen", Type: "builtin", Delay: "1h", Lifetime: "7d",
				Description: "Echte bestandssystemen op een schijf van de node; shares, tmpfs, overlay en andere pseudobestandssystemen tellen niet. Een ZFS-dataset op de node met de pool krijgt de regels \"loopt vol\" en \"is vol\" niet: die ruimte is van de pool, en wordt daar één keer gemeld. \"Bijna vol\" meldt zo'n dataset alleen als hij voller is dan zijn pool (een quota), of als de agent de pool niet meldt.",
				ItemPrototypes: []ItemInput{
					bi("vfs.fs.size[{#FSNAME},pused]", "{#FSNAME}: bezetting", "float", "%", "1m"),
					bi("vfs.fs.size[{#FSNAME},total]", "{#FSNAME}: grootte", "unsigned", "B", "1h"),
					bi("vfs.fs.size[{#FSNAME},free]", "{#FSNAME}: vrij", "unsigned", "B", "1m"),
					bi("vfs.fs.inode[{#FSNAME},pfree]", "{#FSNAME}: vrije inodes", "float", "%", "5m"),
					bi(readOnly, "{#FSNAME}: alleen-lezen", "unsigned", "", "1m"),
				},
				Overrides: []LLDOverride{{
					Name: "Ruimte van een opslagpool", Step: 1,
					Filter:     LLDFilter{Conditions: []LLDCondition{{Macro: "{#FSPOOL}", Value: ".+"}}},
					Operations: disk.ownSpaceOnly(),
				}},
				TriggerPrototypes: append(disk.triggers(),
					trig("{#FSNAME}: schijf raakt vol", "min("+k("vfs.fs.size[{#FSNAME},pused]")+",5m)>{$VFS.FS.PUSED.MAX.WARN:\"{#FSNAME}\"}"+disk.highUnless, 2, "",
						disk.highName, disk.slowName, disk.fastName, disk.fullName),
					trig("{#FSNAME}: bijna geen inodes meer", "max("+k("vfs.fs.inode[{#FSNAME},pfree]")+",5m)<{$VFS.FS.INODE.PFREE.MIN.CRIT:\"{#FSNAME}\"}", 4,
						"Er kunnen geen bestanden meer bij, ook al is er nog ruimte. Meestal heel veel kleine bestanden (cache, sessies, mail)."),
					trig("{#FSNAME}: weinig inodes vrij", "max("+k("vfs.fs.inode[{#FSNAME},pfree]")+",5m)<{$VFS.FS.INODE.PFREE.MIN.WARN:\"{#FSNAME}\"}", 2, "",
						"{#FSNAME}: bijna geen inodes meer"),
					// The item says 2 for a day; the problem stays until
					// the file system can be written again.
					TriggerInput{Name: "{#FSNAME}: alleen-lezen geworden", Severity: sev(4), ManualClose: true, DependsOn: []string{},
						Expression:         "{$VFS.FS.READONLY.CONTROL:\"{#FSNAME}\"}=1 and last(" + k(readOnly) + ")=2",
						RecoveryExpression: "last(" + k(readOnly) + ")=0 or {$VFS.FS.READONLY.CONTROL:\"{#FSNAME}\"}=0",
						Description:        "Het bestandssysteem was schrijfbaar en is nu alleen-lezen gekoppeld: wat erop draait kan niets meer wegschrijven. Meestal deed de kernel dat zelf na een fout op de schijf of op de opslag eronder. Kijk in het kernel-logboek (in een container: dat van de host) en naar de schijf; daarna volgt een controle van het bestandssysteem en opnieuw koppelen of herstarten. Een bestandssysteem dat al alleen-lezen was toen ClusterForge het voor het eerst zag, geeft geen probleem. Bewust zo gezet? Sluit het probleem met de hand, of zet {$VFS.FS.READONLY.CONTROL:\"{#FSNAME}\"} op 0."},
				)},
			{Key: "net.if.discovery", Name: "Netwerkinterfaces", Type: "builtin", Delay: "1h", Lifetime: "7d",
				Description: "Zonder loopback, de veth-kant van containers en Docker-bruggen. De link zelf bewaakt ClusterForge alleen van een netwerkkaart en van een bond: een brug, een VLAN of een tunnel volgt de kaart eronder, en de interface van een container is een kant van de brug op zijn host.",
				ItemPrototypes: []ItemInput{
					bi("net.if.in[{#IFNAME}]", "{#IFNAME}: inkomend", "float", "bps", "1m"),
					bi("net.if.out[{#IFNAME}]", "{#IFNAME}: uitgaand", "float", "bps", "1m"),
					bi("net.if.in[{#IFNAME},errors]", "{#IFNAME}: fouten inkomend", "float", "", "1m"),
					bi("net.if.out[{#IFNAME},errors]", "{#IFNAME}: fouten uitgaand", "float", "", "1m"),
					{Key: "cf.net.link[{#IFNAME},state]", Name: linkItem, Type: "agent", ValueType: "char", Delay: "1m"},
					{Key: "cf.net.link[{#IFNAME},speed]", Name: speedItem, Type: "agent", ValueType: "unsigned", Units: "bps", Delay: "5m"},
				},
				Overrides: []LLDOverride{
					{Name: "Alleen een netwerkkaart of een bond heeft een eigen link", Step: 1,
						Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#IFKIND}", Value: "^(physical|bond)$", Operator: "NOT_MATCHES_REGEX"}}},
						Operations: append(leaveOut("item_prototype", linkItem, speedItem),
							leaveOut("trigger_prototype", linkDown, linkSlower, linkBusy)...)},
					{Name: "De snelheid van een bond is die van zijn kaarten", Step: 2,
						Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#IFKIND}", Value: "^bond$"}}},
						Operations: append(leaveOut("item_prototype", speedItem),
							leaveOut("trigger_prototype", linkSlower, linkBusy)...)},
				},
				TriggerPrototypes: []TriggerInput{
					trig("{#IFNAME}: veel fouten", "min("+k("net.if.in[{#IFNAME},errors]")+",5m)>{$IF.ERRORS.WARN:\"{#IFNAME}\"} or min("+k("net.if.out[{#IFNAME},errors]")+",5m)>{$IF.ERRORS.WARN:\"{#IFNAME}\"}", 2,
						"Meestal een slechte kabel, een duplex-mismatch of een overbelaste link."),
					{Name: linkDown, Severity: sev(3), ManualClose: true,
						Expression:         "{$IF.LINK.CONTROL:\"{#IFNAME}\"}=1 and find(" + link + ",,\"regexp\",\"^(down|notpresent)$\")=1 and change(" + link + ")=1",
						RecoveryExpression: "find(" + link + ",,\"regexp\",\"^(down|notpresent)$\")=0 or {$IF.LINK.CONTROL:\"{#IFNAME}\"}=0",
						Description:        "De interface had een link en heeft er nu geen meer: kabel los, switchpoort uit, kaart defect of weg (notpresent), of iemand zette de interface uit. In een bond valt zo de reserve weg zonder dat er iets uitvalt. Een poort die al zonder link was, geeft geen probleem. Bewust zo? Sluit het probleem met de hand, of zet {$IF.LINK.CONTROL:\"{#IFNAME}\"} op 0."},
					{Name: linkSlower, Severity: sev(2), ManualClose: true,
						Expression:         "change(" + speed + ")<0 and last(" + speed + ")>0 and info(" + speed + ")",
						RecoveryExpression: "change(" + speed + ")>0",
						Description:        "De kaart onderhandelde een lagere snelheid dan bij de vorige meting, bijvoorbeeld 100 Mbps in plaats van 1 Gbps. Meestal een slechte kabel of stekker, of een switchpoort die anders is ingesteld. Het probleem sluit als de snelheid weer stijgt; is de nieuwe snelheid bewust, sluit het dan met de hand."},
					// Against the speed of the link, so only for a card
					// that has one. It closes a little under the mark, so
					// that traffic around it does not open and close it.
					{Name: linkBusy, Severity: sev(2), ManualClose: true, DependsOn: []string{linkDown},
						Expression:         "(avg(" + in + ",15m)>" + busyMark + "/100*last(" + speed + ") or avg(" + out + ",15m)>" + busyMark + "/100*last(" + speed + ")) and last(" + speed + ")>0",
						RecoveryExpression: "avg(" + in + ",15m)<(" + busyMark + "-3)/100*last(" + speed + ") and avg(" + out + ",15m)<(" + busyMark + "-3)/100*last(" + speed + ")",
						Description:        "Het verkeer op de netwerkkaart ligt al een kwartier boven {$IF.UTIL.MAX}% van de snelheid van haar link, in een van beide richtingen: de link zit bijna vol en alles wat erover gaat wordt traag. Kijk wat het verkeer maakt (een back-up, een kopie, een replicatie) en of dat op dit uur hoort. De drempel kan per interface met een macro-context, zoals {$IF.UTIL.MAX:\"eno1\"}. Het probleem sluit als het verkeer in beide richtingen 3 procentpunten onder de drempel zakt."},
				}},
		},
		triggers: []TriggerInput{
			trig("CPU-gebruik hoog", "min("+k("system.cpu.util")+",5m)>{$CPU.UTIL.CRIT}", 3,
				"De CPU is 5 minuten lang bijna volledig bezet. Kijk welk proces het is; in een container telt alleen wat de container zelf gebruikt."),
			trig("Weinig geheugen vrij", "max("+k("vm.memory.size[pavailable]")+",5m)<{$MEMORY.AVAILABLE.MIN} and last("+k("vm.memory.size[total]")+")>0", 3,
				"Er is bijna geen geheugen meer beschikbaar; de kernel gaat processen stoppen (OOM)."),
			trig("Weinig swap vrij", "max("+k("system.swap.size[,pfree]")+",5m)<{$SWAP.PFREE.MIN.WARN} and last("+k("system.swap.size[,total]")+")>0", 1, "",
				"Weinig geheugen vrij"),
			trig("Schijf-I/O lang verzadigd", "min("+k("vfs.dev.util")+",15m)>{$VFS.DEV.UTIL.MAX}", 2,
				"De drukste schijf is een kwartier lang bijna altijd bezig; alles wat schrijft of leest wacht."),
			trig("Pas herstart", "last("+k("system.uptime")+")<{$UPTIME.MIN}", 1,
				"De node is de laatste minuten gestart. Informatief, er gaat geen melding uit."),
			trig(procsNear, "last("+k("proc.num")+")/last("+k("kernel.maxproc")+")*100>{$KERNEL.PROC.PUSED.MAX}", 2,
				"Het aantal processen op de node is meer dan {$KERNEL.PROC.PUSED.MAX}% van wat de kernel toelaat (kernel.pid_max). Aan de grens start er niets meer: geen dienst, geen taak en geen login. Zoek wat processen blijft aanmaken (ps -eo user,comm | sort | uniq -c | sort -n) of verhoog kernel.pid_max met sysctl."),
			trig("Grens voor processen is laag", "last("+k("kernel.maxproc")+")<{$KERNEL.MAXPROC.MIN}", 1,
				"De kernel laat minder dan {$KERNEL.MAXPROC.MIN} processen toe (kernel.pid_max): er kunnen maar weinig processen tegelijk bestaan. Verhoog kernel.pid_max met sysctl. Informatief, er gaat geen melding uit.", procsNear),
			trig("Grens voor open bestanden is laag", "last("+k("kernel.maxfiles")+")<{$KERNEL.MAXFILES.MIN}", 1,
				"De kernel laat op het hele systeem minder dan {$KERNEL.MAXFILES.MIN} open bestanden toe (fs.file-max). Diensten kunnen dan geen bestand of verbinding meer openen. Verhoog fs.file-max met sysctl; een container toont de grens van zijn host. Informatief, er gaat geen melding uit."),
			changed(renamed, k("agent.hostname"),
				"De machine geeft een andere hostnaam op dan bij de vorige meting: ze is hernoemd, of teruggezet uit een kopie die anders heet. De naam van de node in ClusterForge verandert daar niet door. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand."),
			changed(newOS, k("system.sw.os"),
				"De naam of de versie van het besturingssysteem is anders dan bij de vorige meting: de node is naar een nieuwe versie gebracht, of vervangen. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand.", renamed),
			changed("Aantal geïnstalleerde pakketten gewijzigd", k("cf.packages.installed"),
				"Er is software bijgekomen of verdwenen op de node; een pakket dat alleen een nieuwere versie kreeg telt niet. Na updates is dat gewoon, bijvoorbeeld een nieuwe kernel. Verwacht je het niet, dan zegt /var/log/dpkg.log wat er geïnstalleerd of verwijderd is. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand.", newOS, renamed),
			changed("/etc/passwd gewijzigd", k(passwd),
				"Het bestand met de gebruikers van de node is anders dan bij de vorige meting: er is een gebruiker bijgekomen, verdwenen of aangepast. Een pakket dat een eigen gebruiker aanmaakt doet dat ook. Verwacht je het niet, vergelijk dan met /etc/passwd-, de versie van voor de wijziging. Informatief, er gaat geen melding uit. Het probleem sluit na een halve dag vanzelf, of eerder met de hand.", newOS, renamed),
		},
	}
}

func icmpTemplate(name string) shippedTemplate {
	k := func(key string) string { return "/" + name + "/" + key }
	return shippedTemplate{
		input: TemplateInput{Name: name,
			Description: "Bereikbaarheid, pakketverlies en antwoordtijd met ping vanaf de monitoringproxy. Voor elk apparaat met een IP-adres, ook zonder agent.",
			Macros: []Macro{
				m("{$ICMP.LOSS.WARN}", "20", "Pakketverlies in procent"),
				m("{$ICMP.RESPONSE.TIME.WARN}", "0.15", "Gemiddelde antwoordtijd in seconden"),
			}},
		items: []ItemInput{
			{Key: "icmpping", Name: "Antwoordt op ping", Type: "simple", ValueType: "unsigned", Delay: "1m"},
			{Key: "icmppingloss", Name: "Pakketverlies", Type: "simple", ValueType: "float", Units: "%", Delay: "1m"},
			{Key: "icmppingsec", Name: "Antwoordtijd", Type: "simple", ValueType: "float", Units: "s", Delay: "1m"},
		},
		triggers: []TriggerInput{
			trig("Niet bereikbaar met ping", "max("+k("icmpping")+",#3)=0", 4,
				"Drie keer na elkaar geen antwoord op ping van de monitoringproxy."),
			trig("Veel pakketverlies", "min("+k("icmppingloss")+",5m)>{$ICMP.LOSS.WARN} and min("+k("icmppingloss")+",5m)<100", 2, "",
				"Niet bereikbaar met ping"),
			trig("Trage antwoordtijd", "avg("+k("icmppingsec")+",5m)>{$ICMP.RESPONSE.TIME.WARN}", 2, "",
				"Niet bereikbaar met ping", "Veel pakketverlies"),
		},
	}
}

func snmpItem(key, name, oid, vt, units, delay string, pre ...Step) ItemInput {
	if pre == nil {
		pre = []Step{}
	}
	return ItemInput{Key: key, Name: name, Type: "snmp", ValueType: vt, Units: units, Delay: delay,
		Params: map[string]any{"snmp_oid": oid}, Preprocessing: pre}
}

func perSecond(multiplier string) []Step {
	steps := []Step{{Type: "CHANGE_PER_SECOND", Parameters: []string{}}}
	if multiplier != "" {
		steps = append(steps, Step{Type: "MULTIPLIER", Parameters: []string{multiplier}})
	}
	return steps
}

func snmpTemplate(name string) shippedTemplate {
	k := func(key string) string { return "/" + name + "/" + key }
	status := k("net.if.status[ifOperStatus.{#SNMPINDEX}]")
	return shippedTemplate{
		input: TemplateInput{Name: name,
			Description: "Een switch, UPS, printer of ander apparaat met SNMP (MIB-2 en IF-MIB): beschrijving, tijd sinds de start, en per interface status, verkeer en fouten. Zet de SNMP-instellingen met de macro's {$CF.SNMP.*} en {$SNMP_COMMUNITY} op de host.",
			Macros: []Macro{
				m("{$IF.ERRORS.WARN}", "2", "Fouten per seconde op een interface, 5 minuten lang"),
				m("{$UPTIME.MIN}", "600", "Seconden sinds de start waaronder het apparaat pas herstart is"),
			}},
		items: []ItemInput{
			snmpItem("system.descr[sysDescr.0]", "Beschrijving", "1.3.6.1.2.1.1.1.0", "text", "", "1h"),
			snmpItem("system.name[sysName.0]", "Naam", "1.3.6.1.2.1.1.5.0", "char", "", "1h"),
			snmpItem("system.location[sysLocation.0]", "Locatie", "1.3.6.1.2.1.1.6.0", "char", "", "1h"),
			snmpItem("system.uptime[sysUpTime.0]", "Tijd sinds de start", "1.3.6.1.2.1.1.3.0", "unsigned", "s", "1m",
				Step{Type: "MULTIPLIER", Parameters: []string{"0.01"}}),
		},
		rules: []DiscoveryRuleInput{
			{Key: "net.if.discovery", Name: "Interfaces", Type: "snmp", Delay: "1h", Lifetime: "7d",
				Params:      map[string]any{"snmp_oid": "discovery[{#IFNAME},1.3.6.1.2.1.31.1.1.1.1,{#IFALIAS},1.3.6.1.2.1.31.1.1.1.18,{#IFADMINSTATUS},1.3.6.1.2.1.2.2.1.7]"},
				Description: "Alleen interfaces die administratief aan staan.",
				Filter:      LLDFilter{EvalType: "AND_OR", Conditions: []LLDCondition{{Macro: "{#IFADMINSTATUS}", Value: "^1$", Operator: "MATCHES_REGEX"}}},
				ItemPrototypes: []ItemInput{
					snmpItem("net.if.status[ifOperStatus.{#SNMPINDEX}]", "{#IFNAME}: status", "1.3.6.1.2.1.2.2.1.8.{#SNMPINDEX}", "unsigned", "", "1m"),
					snmpItem("net.if.in[ifHCInOctets.{#SNMPINDEX}]", "{#IFNAME}: inkomend", "1.3.6.1.2.1.31.1.1.1.6.{#SNMPINDEX}", "float", "bps", "1m", perSecond("8")...),
					snmpItem("net.if.out[ifHCOutOctets.{#SNMPINDEX}]", "{#IFNAME}: uitgaand", "1.3.6.1.2.1.31.1.1.1.10.{#SNMPINDEX}", "float", "bps", "1m", perSecond("8")...),
					snmpItem("net.if.in.errors[ifInErrors.{#SNMPINDEX}]", "{#IFNAME}: fouten inkomend", "1.3.6.1.2.1.2.2.1.14.{#SNMPINDEX}", "float", "", "1m", perSecond("")...),
					snmpItem("net.if.out.errors[ifOutErrors.{#SNMPINDEX}]", "{#IFNAME}: fouten uitgaand", "1.3.6.1.2.1.2.2.1.20.{#SNMPINDEX}", "float", "", "1m", perSecond("")...),
				},
				TriggerPrototypes: []TriggerInput{
					{Name: "{#IFNAME} ({#IFALIAS}) is uitgevallen", Severity: sev(3), DependsOn: []string{"Geen antwoord via SNMP"},
						Expression:         "last(" + status + ")=2 and last(" + status + ",#1)<>last(" + status + ",#2)",
						RecoveryExpression: "last(" + status + ")<>2",
						Description:        "De interface ging van werkend naar down. Een poort die al down was (niets aangesloten) geeft geen probleem."},
					trig("{#IFNAME}: veel fouten", "min("+k("net.if.in.errors[ifInErrors.{#SNMPINDEX}]")+",5m)>{$IF.ERRORS.WARN:\"{#IFNAME}\"} or min("+k("net.if.out.errors[ifOutErrors.{#SNMPINDEX}]")+",5m)>{$IF.ERRORS.WARN:\"{#IFNAME}\"}", 2,
						"Meestal een slechte kabel, een duplex-mismatch of een overbelaste link.", "Geen antwoord via SNMP"),
				}},
		},
		triggers: []TriggerInput{
			trig("Geen antwoord via SNMP", "nodata("+k("system.uptime[sysUpTime.0]")+",5m)=1", 3,
				"Al 5 minuten geen antwoord op SNMP: het apparaat is uit, onbereikbaar, of de community of de SNMPv3-gegevens kloppen niet."),
			trig("Pas herstart", "last("+k("system.uptime[sysUpTime.0]")+")<{$UPTIME.MIN}", 1,
				"Het apparaat is de laatste minuten gestart. Informatief, er gaat geen melding uit.", "Geen antwoord via SNMP"),
		},
	}
}
