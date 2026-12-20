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

const shippedVersion = "1.6"

type shippedTemplate struct {
	input    TemplateInput
	items    []ItemInput
	triggers []TriggerInput
}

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

func shippedTemplates() []shippedTemplate {
	const ln, pv, op, pb = "ClusterForge Linux-node", "ClusterForge Proxmox VE", "ClusterForge OPNsense", "ClusterForge PBS"
	const cb, web = "ClusterForge certificaten en back-ups", "ClusterForge website"
	const fw, nd, lg = "OPNsense firewall-logs", "Netwerkontdekking", "ClusterForge logs"
	const sm = "ClusterForge zelfbewaking"
	return []shippedTemplate{
		{
			input: TemplateInput{Name: ln, Description: "CPU, geheugen, schijf, netwerk en systemd van een node met de ClusterForge-agent, uit de metrics die de agent al stuurt.",
				Macros: []Macro{
					m("{$CPU.UTIL.CRIT}", "90", "CPU-gebruik in procent, 5 minuten lang"),
					m("{$CPU.IOWAIT.MAX}", "20", "iowait in procent, 5 minuten lang"),
					m("{$LOAD.PERCPU.MAX}", "1.5", "Load (5 min) per CPU"),
					m("{$MEMORY.UTIL.MAX}", "90", "Geheugengebruik in procent, 5 minuten lang"),
					m("{$SWAP.PFREE.MIN}", "50", "Minimaal vrije swap in procent"),
					m("{$VFS.FS.PUSED.MAX.WARN}", "80", "Bezetting van / in procent: waarschuwing"),
					m("{$VFS.FS.PUSED.MAX.CRIT}", "90", "Bezetting van / in procent: hoog"),
					m("{$VFS.FS.INODE.PFREE.MIN}", "10", "Minimaal vrije inodes van / in procent"),
					m("{$TEMP.MAX}", "85", "Hoogste temperatuur in °C"),
					m("{$BACKUP.AGE.MAX}", "36", "Uren zonder back-up van de gast"),
					m("{$VFS.FS.FULL.DAYS.MIN}", "14", "Dagen tot / vol is in het tempo van de laatste 3 dagen"),
					m("{$BASELINE.DEV.MAX}", "4", "Standaardafwijkingen boven het gewone niveau voor dit tijdstip"),
				}},
			items: []ItemInput{
				bi("agent.ping", "Agent bereikbaar", "unsigned", "", "30s"),
				bi("agent.version", "Agentversie", "char", "", "1h"),
				bi("system.cpu.util", "CPU-gebruik", "float", "%", "1m"),
				bi("system.cpu.util[,iowait]", "CPU iowait", "float", "%", "1m"),
				bi("system.cpu.load[percpu,avg5]", "Load (5 min) per CPU", "float", "", "1m"),
				bi("system.cpu.num", "Aantal CPU's", "unsigned", "", "1h"),
				bi("vm.memory.utilization", "Geheugengebruik", "float", "%", "1m"),
				bi("system.swap.size[,pfree]", "Vrije swap", "float", "%", "1m"),
				bi("vfs.fs.size[/,pused]", "Bezetting /", "float", "%", "1m"),
				bi("vfs.fs.inode[/,pfree]", "Vrije inodes /", "float", "%", "5m"),
				bi("system.uptime", "Uptime", "unsigned", "s", "1m"),
				bi("sensor.temp.max", "Hoogste temperatuur", "float", "°C", "1m"),
				bi("cf.units.failed", "Gefaalde systemd-units", "unsigned", "", "1m"),
				bi("cf.units.failed.list", "Namen gefaalde systemd-units", "text", "", "1m"),
				bi("pve.backup.age", "Uren sinds de laatste back-up", "float", "h", "1h"),
				bi("vfs.fs.full.days[/]", "Dagen tot / vol is", "float", "d", "1h"),
				bi("baseline.dev[cpu]", "CPU tegenover gewoonlijk", "float", "", "5m"),
				bi("baseline.dev[memory]", "Geheugen tegenover gewoonlijk", "float", "", "15m"),
			},
			triggers: []TriggerInput{
				trig("Agent meldt zich niet", "max(/"+ln+"/agent.ping,2m)=0", 1,
					"ClusterForge meldt een node die niet antwoordt al zelf; deze trigger is informatief en dient als afhankelijkheid."),
				trig("CPU-gebruik hoog", "min(/"+ln+"/system.cpu.util,5m)>{$CPU.UTIL.CRIT}", 3, "", "Agent meldt zich niet"),
				trig("Veel iowait", "min(/"+ln+"/system.cpu.util[,iowait],5m)>{$CPU.IOWAIT.MAX}", 2, "De CPU wacht op schijf of netwerkopslag.", "Agent meldt zich niet"),
				trig("Load hoog", "min(/"+ln+"/system.cpu.load[percpu,avg5],5m)>{$LOAD.PERCPU.MAX}", 2,
					"In een LXC-container is dit de load van de Proxmox-host.", "Agent meldt zich niet"),
				trig("Geheugen bijna vol", "min(/"+ln+"/vm.memory.utilization,5m)>{$MEMORY.UTIL.MAX}", 3, "", "Agent meldt zich niet"),
				trig("Weinig vrije swap", "max(/"+ln+"/system.swap.size[,pfree],5m)<{$SWAP.PFREE.MIN}", 2, "", "Agent meldt zich niet"),
				trig("Schijf / bijna vol", "last(/"+ln+"/vfs.fs.size[/,pused])>{$VFS.FS.PUSED.MAX.CRIT}", 4, ""),
				trig("Schijf / raakt vol", "last(/"+ln+"/vfs.fs.size[/,pused])>{$VFS.FS.PUSED.MAX.WARN}", 2, "", "Schijf / bijna vol"),
				trig("Weinig vrije inodes op /", "last(/"+ln+"/vfs.fs.inode[/,pfree])<{$VFS.FS.INODE.PFREE.MIN}", 3, ""),
				trig("Temperatuur hoog", "min(/"+ln+"/sensor.temp.max,5m)>{$TEMP.MAX}", 3, ""),
				trig("Node herstart", "last(/"+ln+"/system.uptime)<600", 1, ""),
				trig("Gefaalde systemd-unit", "last(/"+ln+"/cf.units.failed)>0", 1,
					"ClusterForge meldt gefaalde units al zelf; deze trigger is informatief."),
				trig("Back-up te oud", "last(/"+ln+"/pve.backup.age)>{$BACKUP.AGE.MAX} or last(/"+ln+"/pve.backup.age)=-1", 2,
					"Alleen voor een node die een Proxmox-gast is en in de back-upcontrole staat."),
				trig("Schijf / binnenkort vol", "last(/"+ln+"/vfs.fs.full.days[/])>=0 and last(/"+ln+"/vfs.fs.full.days[/])<{$VFS.FS.FULL.DAYS.MIN}", 2,
					"In het tempo van de laatste 3 dagen is / vol voor de drempel; zie de grafiek van de bezetting.", "Schijf / bijna vol"),
				trig("CPU ongewoon hoog voor dit tijdstip", "min(/"+ln+"/baseline.dev[cpu],15m)>{$BASELINE.DEV.MAX}", 1,
					"Een kwartier lang veel hoger dan hetzelfde kwartier op de vorige dagen, ook onder de vaste drempel.", "CPU-gebruik hoog"),
				trig("Geheugen ongewoon hoog voor dit tijdstip", "min(/"+ln+"/baseline.dev[memory],30m)>{$BASELINE.DEV.MAX}", 1,
					"Mogelijk een lek: geheugen ligt een half uur veel hoger dan gewoonlijk.", "Geheugen bijna vol"),
			},
		},
		{
			input: TemplateInput{Name: pv, Description: "Proxmox VE-nodes uit de inventaris die ClusterForge al bijhoudt. Koppel aan de Proxmox-hosts; de hostnaam is de naam van de Proxmox-node.",
				Macros: []Macro{
					m("{$PVE.CPU.MAX}", "90", "CPU-gebruik van de node in procent, 10 minuten lang"),
					m("{$PVE.MEM.MAX}", "90", "Geheugengebruik van de node in procent, 10 minuten lang"),
					m("{$PVE.SYNC.MAX}", "900", "Seconden zonder nieuwe gegevens van Proxmox"),
				}},
			items: []ItemInput{
				bi("pve.node.status", "Proxmox-node online", "unsigned", "", "1m"),
				bi("pve.node.cpu", "CPU-gebruik Proxmox-node", "float", "%", "1m"),
				bi("pve.node.mem.pused", "Geheugengebruik Proxmox-node", "float", "%", "1m"),
				bi("pve.tasks.failed", "Mislukte Proxmox-taken (24 u)", "unsigned", "", "5m"),
				bi("pve.sync.age", "Leeftijd Proxmox-gegevens", "unsigned", "s", "1m"),
			},
			triggers: []TriggerInput{
				trig("Proxmox-node offline", "max(/"+pv+"/pve.node.status,3m)=0", 4, ""),
				trig("Proxmox-node CPU hoog", "min(/"+pv+"/pve.node.cpu,10m)>{$PVE.CPU.MAX}", 2, "", "Proxmox-node offline"),
				trig("Proxmox-node geheugen bijna vol", "min(/"+pv+"/pve.node.mem.pused,10m)>{$PVE.MEM.MAX}", 3, "", "Proxmox-node offline"),
				trig("Mislukte Proxmox-taak", "last(/"+pv+"/pve.tasks.failed)>0", 2, "Een taak (back-up, migratie, ...) mislukte in de laatste 24 uur; zie Proxmox → Taken."),
				trig("ClusterForge leest Proxmox niet meer", "last(/"+pv+"/pve.sync.age)>{$PVE.SYNC.MAX}", 3, ""),
			},
		},
		{
			input: TemplateInput{Name: op, Description: "CARP en pfsync van een OPNsense-firewall met de ClusterForge-agent.",
				Macros: []Macro{
					m("{$OPN.PFSYNC.EXPECTED}", "1", "1 als deze firewall pfsync hoort te draaien (HA-paar)"),
				}},
			items: []ItemInput{
				bi("opnsense.version", "OPNsense-versie", "char", "", "1h"),
				bi("opnsense.carp.demotion", "CARP-demotion", "unsigned", "", "1m"),
				bi("opnsense.carp.maintenance", "CARP-onderhoudsmodus", "unsigned", "", "1m"),
				bi("opnsense.carp.allow", "CARP aan", "unsigned", "", "1m"),
				bi("opnsense.carp.masters", "CARP-adressen als MASTER", "unsigned", "", "1m"),
				bi("opnsense.pfsync.up", "pfsync loopt", "unsigned", "", "1m"),
			},
			triggers: []TriggerInput{
				trig("CARP zet de firewall terug", "min(/"+op+"/opnsense.carp.demotion,2m)>0", 3, "Een link is weg, pfsync is niet klaar of de onderhoudsmodus staat aan."),
				trig("CARP-onderhoudsmodus staat aan", "last(/"+op+"/opnsense.carp.maintenance)=1", 2, ""),
				trig("CARP staat uit", "last(/"+op+"/opnsense.carp.allow)=0", 3, ""),
				trig("pfsync loopt niet", "max(/"+op+"/opnsense.pfsync.up,3m)=0 and {$OPN.PFSYNC.EXPECTED}=1", 3, ""),
				trig("OPNsense bijgewerkt", "change(/"+op+"/opnsense.version)=1", 1, ""),
			},
		},
		{
			input: TemplateInput{Name: pb, Description: "Proxmox Backup Server met de ClusterForge-agent. Bezetting per datastore: item pbs.datastore.pused[<datastore>] toevoegen."},
			items: []ItemInput{
				bi("pbs.tasks.failed", "Mislukte PBS-taken (24 u)", "unsigned", "", "5m"),
			},
			triggers: []TriggerInput{
				trig("Mislukte PBS-taak", "last(/"+pb+"/pbs.tasks.failed)>0", 2, "Een back-up, verify, prune of sync mislukte in de laatste 24 uur; zie PBS → Taken."),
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
					m("{$WEB.TIME.MAX}", "5", "Seconden voor een antwoord"),
					m("{$WEB.CERT.DAYS.MIN}", "14", "Minimaal dagen geldig van het certificaat"),
				}},
			items: []ItemInput{
				{Key: "http.status[{$WEB.URL}]", Name: "HTTP-status", Type: "http", ValueType: "unsigned", Delay: "1m"},
				{Key: "http.time[{$WEB.URL}]", Name: "Antwoordtijd", Type: "http", ValueType: "float", Units: "s", Delay: "1m"},
				{Key: "tls.cert.days[{HOST.CONN},443]", Name: "Certificaat geldig (dagen)", Type: "simple", ValueType: "float", Units: "d", Delay: "1h"},
			},
			triggers: []TriggerInput{
				trig("Site onbereikbaar", "nodata(/"+web+"/http.status[{$WEB.URL}],5m)=1", 4, "De proxy krijgt geen antwoord."),
				trig("Site geeft een fout", "min(/"+web+"/http.status[{$WEB.URL}],#3)>=400", 3, "", "Site onbereikbaar"),
				trig("Site traag", "min(/"+web+"/http.time[{$WEB.URL}],5m)>{$WEB.TIME.MAX}", 2, "", "Site onbereikbaar"),
				trig("Certificaat van de site verloopt", "last(/"+web+"/tls.cert.days[{HOST.CONN},443])<{$WEB.CERT.DAYS.MIN}", 3, ""),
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
				trig("Mogelijke poortscan", "last(/"+fw+"/fw.dst.ports[block,300])>{$FW.SCAN.PORTS}", 2, "Zie Eigen bewaking → Firewall-logs, gesorteerd op bron."),
				trig("Eén bron wordt massaal geblokkeerd", "last(/"+fw+"/fw.src.max[block,300])>{$FW.SRC.MAX}", 2, ""),
				trig("Golf van blokkades", "min(/"+fw+"/fw.count[block,300],3m)>{$FW.BLOCK.MAX}", 3, ""),
			},
		},
		{
			input: TemplateInput{Name: nd, Description: "De apparaten die de firewall in zijn netwerken ziet (plugin network-discovery). Koppel aan de OPNsense-hosts. Markeer een apparaat als bekend onder Eigen bewaking → Netwerk, dan sluit het probleem.",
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
				trig("Onbekend apparaat in het netwerk", "last(/"+nd+"/net.unknown[{$NET.UNKNOWN.HOURS}])>0", 2, "Zie het item met de lijst, of Eigen bewaking → Netwerk."),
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
				trig("Veel fouten in de logs", "min(/"+lg+"/log.count[level:=error,300],3m)>{$LOG.ERROR.MAX}", 2, "Zie Eigen bewaking → Logs, of de logs bij dit probleem."),
				{Name: "Veel fouten in de logs van het cluster", Expression: "sum(last_foreach(/" + lg + "/log.count[level:=error,300]))>{$LOG.CLUSTER.ERROR.MAX}",
					Severity: sev(3), Scope: "cluster", Description: "Samen over alle nodes van het cluster."},
			},
		},
		{
			input: TemplateInput{Name: sm, Description: "De monitoring bewaakt zichzelf: de proxy, de achterstand in NATS en de schijf van VictoriaMetrics en VictoriaLogs op elke ClusterForge-node, en hoe lang een ronde duurt. Koppel aan de nodes van ClusterForge zelf. Staat de hele monitoring stil, dan meldt de dead man's switch dat via ntfy.",
				Macros: []Macro{
					m("{$CF.MON.DISK.FREE.MIN}", "5368709120", "Minimaal vrije schijf voor VictoriaMetrics en VictoriaLogs, in bytes (5 GiB)"),
					m("{$CF.MON.NATS.PENDING.MAX}", "1000", "Wachtende NATS-berichten bij een proxy, 5 minuten lang"),
					m("{$CF.MON.ROUND.MAX}", "8", "Seconden voor een monitoringronde, 5 minuten lang (een ronde start elke 10 s)"),
				}},
			items: []ItemInput{
				bi("cf.mon.proxy.alive", "Monitoringproxy actief", "unsigned", "", "1m"),
				bi("cf.mon.proxy.stat[nats_pending]", "Wachtende NATS-berichten bij de proxy", "unsigned", "", "1m"),
				bi("cf.mon.proxy.stat[vm_free]", "Vrije schijf VictoriaMetrics", "unsigned", "B", "5m"),
				bi("cf.mon.proxy.stat[vl_free]", "Vrije schijf VictoriaLogs", "unsigned", "B", "5m"),
				bi("cf.mon.engine.round", "Duur van een monitoringronde", "float", "s", "1m"),
			},
			triggers: []TriggerInput{
				trig("Monitoringproxy meldt zich niet", "max(/"+sm+"/cf.mon.proxy.alive,3m)=0", 3,
					"Zijn hosts gaan naar de andere proxies; zonder andere proxy worden apparaten zonder agent niet meer gecontroleerd."),
				trig("VictoriaMetrics: schijf bijna vol", "last(/"+sm+"/cf.mon.proxy.stat[vm_free])<{$CF.MON.DISK.FREE.MIN}", 3,
					"Metingen en grafieken stoppen als de schijf vol is.", "Monitoringproxy meldt zich niet"),
				trig("VictoriaLogs: schijf bijna vol", "last(/"+sm+"/cf.mon.proxy.stat[vl_free])<{$CF.MON.DISK.FREE.MIN}", 3,
					"Firewall-logs en bewaarde logs stoppen als de schijf vol is.", "Monitoringproxy meldt zich niet"),
				trig("Monitoringproxy loopt achter", "min(/"+sm+"/cf.mon.proxy.stat[nats_pending],5m)>{$CF.MON.NATS.PENDING.MAX}", 2,
					"De proxy krijgt meer controles en logregels dan hij kan verwerken.", "Monitoringproxy meldt zich niet"),
				trig("Monitoringronde te traag", "min(/"+sm+"/cf.mon.engine.round,5m)>{$CF.MON.ROUND.MAX}", 2,
					"Rondes duren langer dan de pauze ertussen; alarmen komen later."),
			},
		},
	}
}

// EnsureShipped writes the shipped templates when they are missing or of
// an older version. A template of the user with the same name stays.
func (s *Service) EnsureShipped(ctx context.Context) error {
	for _, t := range shippedTemplates() {
		p := plannedTemplate{input: t.input, items: t.items, triggers: t.triggers, version: shippedVersion, source: "builtin"}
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
		if _, err := s.writeImport(ctx, &p, id); err != nil {
			return err
		}
	}
	return nil
}
