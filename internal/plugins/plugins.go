// Package plugins houdt bij welke functies van ClusterForge aan staan
// . Een plugin is een functie die niet tot de kern hoort:
// staat hij uit, dan draaien zijn achtergrondlussen niet, geeft zijn API
// 404 plugin_off en verdwijnt hij uit het menu. Zijn gegevens blijven in de
// database, zodat weer aanzetten verdergaat waar hij stopte.
//
// Een plugin zegt in de catalogus:
//   - Requires: andere plugins die eerst aan moeten;
//   - Loops: de namen van zijn achtergrondlussen (main start ze via Go);
//   - API: de padprefixen onder /api/v1 die bij hem horen; met = ervoor
//     alleen dat pad zelf (/security is van de plugin, /security/oidc niet);
//   - Web: de paden in de webinterface (het menu verbergt ze, en de
//     aandachtspunten die ernaar wijzen vallen weg);
//   - Events: prefixen van zijn acties in het logboek (geen meldingen als
//     hij uit staat);
//   - Containers: compose-profielen of containers die hij nodig heeft, als
//     uitleg in de webinterface.
//
// De kern (nodes, agents, clusters, templates, taken, logboek, meldingen,
// instellingen, gebruikers) is geen plugin en staat altijd aan.
package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Plugin is één functie die aan of uit kan.
type Plugin struct {
	Key         string
	Name        string
	Description string
	// Experimental: nog niet stabiel (label in de webinterface, 14/12).
	Experimental bool
	// Default is de stand zonder rij in de tabel plugins.
	Default    bool
	Requires   []string
	Loops      []string
	API        []string
	Web        []string
	Events     []string
	Containers []string
	// Templates zijn de clustertemplates van de plugin: staat hij uit, dan
	// staan ze niet bij Templates en kan er geen nieuw cluster mee
	// uitgerold worden. Bestaande clusters blijven werken (Toepassen,
	// bewaking): uitzetten raakt nooit een draaiende app.
	Templates []string
}

// LegacyOn are the plugins that were on by default before new installations
// started with only the essentials (nodes, clusters, updates, back-ups and
// vulnerabilities). A migration gave every existing installation an explicit
// row for each of them, so their state did not change.
var LegacyOn = []string{"opnsense", "truenas", "pbs", "aiverslag", "zabbix", "crowdsec", "soc", "beveiligingsupdates", "publicatie", "cloudflare", "kubernetes", "gitops", "docker", "losse-containers", "docker-subnetten", "ntfy", "seaweed-controle", "vip-bereik", "zfs", "firewallvereisten", "configbackup", "configbestanden", "databasebeheer", "assistant", "ollama-toegang"}

// Catalog zijn alle plugins. Een functie komt erbij zodra ze is
// opgesplitst; wat hier niet staat, hoort (nog) bij de kern.
var Catalog = []Plugin{
	{Key: "opnsense", Name: "OPNsense", Description: "Firewallregels, flows en automatische blokkades op OPNsense.",
		Default: false, Loops: []string{"opnsense", "opnflows", "opnauto"}, API: []string{"/opnsense"}, Web: []string{"/opnsense"}, Events: []string{"opnsense."}},
	{Key: "truenas", Name: "TrueNAS", Description: "Pools, shares en snapshots van TrueNAS bewaken.",
		Default: false, Loops: []string{"truenas"}, API: []string{"/truenas"}, Web: []string{"/truenas"}, Events: []string{"truenas."}},
	{Key: "pbs", Name: "Proxmox Backup Server", Description: "Datastores, back-ups en wezen op PBS.",
		Default: false, Loops: []string{"pbs"}, API: []string{"/pbs", "/pbs-orphans"}, Web: []string{"/pbs"}, Events: []string{"pbs."}},
	{Key: "aiverslag", Name: "LabSentry", Description: "Verslagen van LabSentry koppelen.",
		Default: false, Loops: []string{"aiverslag"}, API: []string{"/aiverslag"}, Web: []string{"/aiverslag"}, Events: []string{"aiverslag."}},
	{Key: "zabbix", Name: "Zabbix", Description: "Zabbix-problemen, dashboards en de Zabbix-agent op de nodes.",
		Default: false, Loops: []string{"zabbixmon", "zabbixagent"}, API: []string{"/zabbix", "/zabbix-agents", "/zabbix-problem"}, Web: []string{"/zabbix"}, Events: []string{"zabbix.", "zabbixagent."}},
	{Key: "zabbixtemplates", Name: "Zabbix-templates per app", Description: "Zabbix-templates per app automatisch uitrollen: template importeren, scripts, UserParameters en collector op de nodes zetten en de template aan de hosts koppelen.",
		Default: false, Requires: []string{"zabbix"}, Loops: []string{"zabbixpacks"}, API: []string{"/zabbix-templates"}, Web: []string{"/zabbix/templates"}, Events: []string{"zabbixpacks."}},
	{Key: "crowdsec", Name: "CrowdSec", Description: "CrowdSec op de nodes: collecties, bouncer, gedeelde bans.",
		Default: false, Loops: []string{"crowdsec"}, API: []string{"/crowdsec"}, Web: []string{"/crowdsec"}, Events: []string{"crowdsec."}},
	{Key: "soc", Name: "SOC", Description: "Beveiligingsmeldingen samenvoegen en beoordelen.",
		Default: false, Loops: []string{"soc"}, API: []string{"/soc"}, Web: []string{"/soc"}},
	{Key: "kwetsbaarheden", Name: "Kwetsbaarheden", Description: "CVE's en actief misbruikte lekken per node, verharding, netwerkscans en de scannercontainer.",
		Default: true, Loops: []string{"security"},
		API: []string{"=/security", "/security/refresh", "/security/hardening", "/security/findings", "/security/scopes", "/security/scans",
			"/security/scan-runs", "/security/report", "/security/fixes", "/security/tools", "/security/scanner", "/security/import-tokens"},
		Web:        []string{"/kwetsbaarheden"},
		Events:     []string{"security.import_token", "security.scope", "security.finding", "security.kev", "security.scan"},
		Containers: []string{"scanner (compose-profiel scanner)"}},
	// "kan je dat laten fixen door clusterforge? default door alle agents".
	{Key: "verharding-baseline", Name: "Verharding-baseline", Description: "De veilige verhardingsregels (sysctl, bestandsrechten, SSH: root alleen met sleutel, moderne crypto, MaxAuthTries 3, X11 uit) per soort node (LXC, VM, Proxmox-host) of per cluster: als voorstel (standaard bij een nieuwe installatie) of automatisch, dan dwingt elke agent ze af en herstelt hij drift, ook op nieuwe nodes. SSH met terugdraaitimer en automatische controle (sshd -t, agent bereikbaar, poort 22). Wachtwoorden uitzetten is een aparte opt-in; OPNsense en TrueNAS nooit.",
		Default: true, Requires: []string{"kwetsbaarheden"}, Loops: []string{"baseline"}, API: []string{"/security/baseline"}, Web: []string{"/kwetsbaarheden/baseline"}, Events: []string{"security.baseline"}},
	// beveiligingsupdates via een automatische rolling-ronde per cluster.
	{Key: "beveiligingsupdates", Name: "Beveiligingsupdates", Description: "Per cluster een automatische rolling-ronde die alleen de pakketten met een open, oplosbare CVE bijwerkt: één node tegelijk, de VIP-houder als laatste na een failover, met een snapshot vooraf als het updatebeleid dat vraagt. Pakketten met een KEV-CVE (actief misbruikt) gaan meteen, de rest in het updatevenster van het cluster. Op media-clusters ook de Docker-images. Proxmox-hosts alleen als voorstel; OPNsense en TrueNAS nooit; een cluster met automatisch bijwerken op uit doet niet mee.",
		Default: false, Requires: []string{"kwetsbaarheden"}, Loops: []string{"secupdates"}, API: []string{"/security/updates"}, Web: []string{"/kwetsbaarheden/updates"}, Events: []string{"updates.security"}},
	{Key: "publicatie", Name: "Publicatie", Description: "Apps publiceren via Nginx Proxy Manager en Authentik: proxy hosts, certificaten, CSS-thema, verkeer en logins.",
		Default: false, Loops: []string{"publish", "publish-feeds"}, API: []string{"/publish"}, Web: []string{"/publicatie"}, Events: []string{"publish."}},
	// WAN 80/443 naar NPM alleen nog vanaf Cloudflare.
	{Key: "cloudflare", Experimental: true, Name: "Extern publiceren via Cloudflare", Description: "De firewall laat WAN 80/443 naar NPM alleen toe vanaf Cloudflare. Publiceren maakt of controleert eerst het proxied record (oranje wolk) in Cloudflare, en elke 6 uur kijkt ClusterForge na of alle gepubliceerde namen nog proxied staan. NPM krijgt real_ip: alleen de reeksen van Cloudflare (elke dag opgehaald) zijn vertrouwd en het echte client-IP komt uit CF-Connecting-IP, zodat NPM, zijn logs, CrowdSec en de apps het echte IP zien. CrowdSec bant op de NPM-nodes nooit een adres van Cloudflare. RustDesk, TURN en torrent blijven rechtstreeks.",
		Default: false, Requires: []string{"publicatie"}, Loops: []string{"cloudflare"}, API: []string{"/cloudflare"}, Web: []string{"/publicatie/cloudflare"}, Events: []string{"cloudflare."}},
	// Zone optimisation: read-only first, apply per item after approval,
	// with revert and public verification.
	{Key: "zone-optimalisatie", Experimental: true, Name: "Zone-optimalisatie", Description: "Leest de beveiligingsinstellingen van de publieke DNS-zone bij de provider (eerst Cloudflare) met een API-token dat alleen mag lezen, en toont per onderdeel de huidige waarde, de voorgestelde, waarom en het risico: minimaal TLS 1.2, CAA voor issue en issuewild, DMARC, DNSSEC en de strikte SSL-modus (alleen na een geslaagde certificaatcontrole op elke NPM-node). Toepassen gebeurt per onderdeel na bevestiging, met terugdraaien en een controle via publieke DNS en TLS. HSTS en Always Use HTTPS worden alleen getoond, nooit aangepast.",
		Default: false, Requires: []string{"publicatie"}, Loops: []string{"zoneopt"}, API: []string{"/zoneopt"}, Web: []string{"/publicatie/zone-optimalisatie"}, Events: []string{"zoneopt."}},
	// LookForge fetches the static files of a website through ClusterForge.
	{Key: "lookforge", Experimental: true, Name: "LookForge: websitebestanden ophalen", Description: "LookForge haalt met een API-sleutel die alleen dit mag (scope lookforge.fetch) de statische bestanden van een website op (HTML, CSS, JavaScript, beelden en lettertypes) om er een thema van te maken. Alleen mappen die een beheerder hier goedkeurde, op de host of in een volume van een container. De agent leest alleen, volgt geen symbolische koppelingen en slaat verborgen bestanden, source maps en andere JSON dan manifesten en vertalingen over. Hoogstens 2000 bestanden en 50 MB per pakket, 10 ophalingen per uur per sleutel en per app; elk pakket verdwijnt na 24 uur en elke ophaling staat in het logboek.",
		Default: false, Requires: []string{"publicatie"}, Loops: []string{"lookforge"}, API: []string{"/lookforge"}, Web: []string{"/publicatie/lookforge"}, Events: []string{"lookforge."}},
	{Key: "kubernetes", Experimental: true, Name: "Kubernetes", Description: "k3s-clusters uitrollen en bewaken.",
		Default: false, Loops: []string{"kub"}, API: []string{"/kubernetes"}, Web: []string{"/kubernetes"}, Events: []string{"kube."}},
	{Key: "gitops", Name: "GitOps", Description: "Wijzigingen lezen uit en schrijven naar Git.",
		Default: false, Loops: []string{"git"}, API: []string{"/gitops"}, Web: []string{"/gitops"}, Events: []string{"gitops."}},
	{Key: "docker", Name: "Docker", Description: "Containers en stacks op de nodes.",
		Default: false, Loops: []string{"docker"}, API: []string{"/docker"}, Web: []string{"/docker", "/containers"}, Events: []string{"docker."}},
	{Key: "losse-containers", Name: "Losse containers naast ClusterForge", Description: "Containers op de nodes van het mediacluster die niet van ClusterForge zijn (een oude stack ernaast) melden, met dubbele bovenaan, en ze na bevestiging opruimen.",
		Default: false, Requires: []string{"docker"}, Web: []string{"/docker/los"}},
	// Bug 8/12: Docker gaf een compose-netwerk 192.168.16.0/20 en de node
	// routeerde VLAN 25/30 via die bridge.
	{Key: "docker-subnetten", Name: "Docker-subnetten buiten 192.168", Description: "Op elke node met Docker default-address-pools buiten 192.168.0.0/16 in daemon.json (samengevoegd met de rest), ongebruikte bridges in 192.168 opruimen en gebruikte opnieuw maken in een vrij subnet. Docker herstart alleen als het veilig is (geen containers, live-restore) of in het updatevenster; anders met een knop.",
		Default: false, Requires: []string{"docker"}, Loops: []string{"dockernet"}, API: []string{"/docker-subnets"}, Web: []string{"/docker/subnetten"}, Events: []string{"dockernet."}},
	{Key: "ntfy", Name: "ntfy", Description: "Een ntfy-server op de Postfix-relay voor pushmeldingen, en de meldingen van ClusterForge erheen sturen.",
		Default: false, Loops: []string{"ntfyenv", "ntfysync"}, API: []string{"/ntfy"}, Events: []string{"ntfy."}},
	// Plan één centraal meldingsysteem (ntfy op de relay).
	{Key: "centrale-meldingen", Name: "Centrale meldingen", Description: "Elke inframelding gaat naar het ntfy-kanaal van de app waar ze over gaat (media plat naar media), als probleem met een vaste ID: herhalingen tellen, Opgelost vervangt de melding. Vaste prioriteiten 1-5, mail via de relay als vangnet, ntfy zelf bewaakt, en van Zabbix alleen wat ClusterForge niet ziet.",
		Default: false, Requires: []string{"ntfy"}, Loops: []string{"centralemeldingen"}, API: []string{"/notify-central"}, Web: []string{"/instellingen/meldingen"}, Events: []string{"meldcentrum."}},
	// 32 bestanden in het media-SeaweedFS misten chunks op alle
	// kopieën (EIO bij lezen). Zien voor een app het merkt; nooit wissen.
	{Key: "seaweed-controle", Name: "SeaweedFS-controle", Description: "Elke week (zondag 10:00) per SeaweedFS-cluster een read-only volume.fsck die bestanden zoekt waarvan chunks ontbreken, met de lijst en een melding (Opgelost zodra ze weg zijn). Elke 5 min het journal van weed mount: een storm van 404's of een harde herstart van de mount is een alarm, met een extra controle. ClusterForge wist of herstelt nooit zelf iets (geen purge, geen reallyDelete).",
		Default: false, Loops: []string{"seaweedfsck", "seaweedmount"}, API: []string{"/seaweed-check"}, Web: []string{"/back-ups/seaweed"}, Events: []string{"seaweed."}},
	// Incident 13/12: media-VIP na een failover van buiten onbereikbaar
	// (verouderde ARP-entry op OPNsense).
	{Key: "vip-bereik", Name: "VIP van buiten bereikbaar", Description: "Elke minuut vraagt de server elk VIP op via TCP (de poorten die ooit antwoordden). Antwoordt het twee keer niet terwijl het op de houder wel antwoordt, dan stuurt de houder een gratuitous ARP (arping wordt zo nodig geïnstalleerd); helpt dat niet, dan volgt een alarm tot het VIP weer bereikbaar is. Elke 6 uur ook arping op alle nodes van een cluster met een VIP.",
		Default: false, Loops: []string{"vipbereik"}, Events: []string{"vipreach."}},
	{Key: "zfs", Name: "ZFS-instellingen", Description: "ZFS op de Proxmox-hosts: de dnode-limiet van de ARC beheren en een alarm als arc_prune de CPU opeet.",
		Default: false, Loops: []string{"zfstune"}, API: []string{"/zfs"}, Web: []string{"/proxmox/zfs"}, Events: []string{"zfs."}},
	{Key: "firewallvereisten", Experimental: true, Name: "Firewall-vereisten per app", Description: "Elke rol zegt wat hij op de firewall nodig heeft (uitgaande namen en poorten, LAN-toegang, port forwards, publiceren via NPM). ClusterForge toont het verschil met OPNsense als voorbeeld en checklist en zet het na bevestiging als aliassen en regels, met herstelpunt en terugdraaitimer. Beheertoegang (anti-lockout, Proxmox, ClusterForge, SSH, VLAN 90) raakt het nooit.",
		Default: false, Requires: []string{"opnsense"}, Loops: []string{"netreqs"}, API: []string{"/firewall-requirements"}, Web: []string{"/opnsense/vereisten"}, Events: []string{"netreqs."}},
	// config-back-up van hosts en OPNsense.
	{Key: "configbackup", Name: "Config-back-up", Description: "De configuratie van de nodes via de agent (Proxmox /etc/pve, /etc/network/interfaces, keepalived, ...) en van OPNsense-firewalls via de API: versleuteld bewaard met versies, verschil, vastzetten en terugzetten. Een ongewijzigde configuratie geeft geen nieuwe versie.",
		Default: false, Loops: []string{"configbackup"}, API: []string{"/config-backups"}, Web: []string{"/config-backup"}, Events: []string{"configbackup."}},
	// de configbestanden van de clusters beheren.
	{Key: "configbestanden", Experimental: true, Name: "Configbestanden beheren", Description: "Per cluster en node de configbestanden uit de config-back-up: welke tussen de nodes verschillen, live bekijken, geschiedenis, vergelijken (versies, nu, tussen nodes) en bewerken of een oude inhoud terugzetten als taak, met kopie vooraf, controle (nginx -t, keepalived -t, haproxy -c, sshd -t, ...) en herladen; bij een fout staat de vorige inhoud terug.",
		Default: false, Requires: []string{"configbackup"}, API: []string{"/config-files"}, Web: []string{"/configbestanden"}, Events: []string{"configfile."}},
	// veiligheidskopie vóór updates.
	{Key: "veiligheidskopie", Name: "Veiligheidskopie vóór updates", Description: "Bij Bijwerken de vinkjes Snapshot vooraf en Dump vooraf. Bij een update die de database kan migreren (nieuwe versie, cluster met database) staan ze standaard aan: een dump (pg_dump of mariadb-dump) onder 5 GB, daarboven alleen de Proxmox-snapshot. Ook updates uit Git krijgen dan vanzelf een kopie. Dumps volgen de bewaardagen van de database; snapshots van ClusterForge ouder dan 7 dagen ruimt de plugin op.",
		Default: true, Loops: []string{"precopy"}, API: []string{"/precopies"}},
	// Instellingen → Over & updates (versie, releases,
	// documentatie, koffielink, bijwerken met één klik).
	{Key: "over-updates", Name: "Over & updates", Description: "Instellingen → Over & updates: de versie (versie, commit, builddatum), nieuwe releases met release-notes (GitHub Releases, URL instelbaar), bijwerken met één klik via de zelfupdate (back-up vooraf, healthcheck, terugdraaien), een link naar de documentatie en een bescheiden koffielink. Zonder release-URL kijkt ClusterForge nergens naar buiten.",
		Default: true, Loops: []string{"releasecheck"}, API: []string{"/about"}, Web: []string{"/instellingen/over"}, Events: []string{"about."}},
	// "een tool om de databases te managen, queries draaien,
	// iets als DBeaver maar speciaal voor de ClusterForge-omgeving, met
	// agents die het afspreken en uitvoeren, en een live log van alle 3".
	{Key: "databasebeheer", Experimental: true, Name: "Databasebeheer", Description: "Een SQL-console voor de databases van de clusters (MariaDB Galera en PostgreSQL met Patroni), zoals DBeaver: schema, query-editor en resultaten. De agents van de datanodes spreken eerst af wie uitvoert (de Synced node met het VIP, of de primary), die voert de query uit, en na een schrijfquery bevestigen de andere dat de wijziging bij hen is. Per node een live log met de stappen van de agent en het journal van de database. Standaard alleen-lezen; schrijven alleen voor admins, op prod met de slug ter bevestiging, en elke schrijfquery komt in het logboek.",
		Default: false, API: []string{"/database-console"}, Web: []string{"/databases/beheer"}, Events: []string{"cluster.database_query"}},
	{Key: "assistant", Name: "Assistent", Description: "De assistent die vragen over de omgeving beantwoordt.",
		Default: false, API: []string{"/assistant"}, Web: []string{"/assistent"}, Events: []string{"assistant."}},
	// AI met het lokale model op de AI-machine (Ollama, Qwen).
	// Standaard uit; ClusterForge werkt volledig zonder.
	{Key: "ai", Experimental: true, Name: "AI-assistent en AI-scan (lokaal model)", Description: "Vragen over ClusterForge aan het lokale model (Ollama op de AI-machine), een AI-scan van de hele toestand met impact en fixes, en de AI-API met scopes. De AI stelt acties alleen voor: elke actie pas na bevestiging, met auditlog. Vragen wachten op de GPU-vensters.",
		Default: false, Loops: []string{"aiqueue"}, API: []string{"/ai"}, Web: []string{"/ai"}, Events: []string{"ai."}},
	// diagnose van het hele systeem met vijf ernstniveaus en
	// een Ja/Nee per fix. De AI leest alleen; de vangrails (kill-switch,
	// nooit firewall of SSH, nooit twee clusterleden tegelijk, snapshot
	// vooraf) gelden voor elke fix van de AI.
	{Key: "ai-diagnose", Experimental: true, Name: "AI-diagnose (alleen lezen, Ja/Nee per fix)", Description: "Een diagnose van het hele systeem door de AI (lokale Ollama, of optioneel de API van Anthropic): bevindingen in vijf ernstniveaus (info, laag, middel, hoog, kritiek) met oorzaak, impact en een fix met het exacte commando of de diff. De AI leest alleen; een fix gebeurt pas na Ja, als gewone taak met een snapshot vooraf, nooit op twee clusterleden tegelijk en nooit aan firewall of SSH. Met kill-switch. Ook de AI-CVE-check: elke nacht weegt de AI de open kwetsbaarheden (apt, images, app-mappen, pentest): uitbuitbaar, prioriteit en fix, met een knop Oplossen (rolling update met snapshot; Proxmox-hosts en PBS alleen advies).",
		Default: false, Requires: []string{"ai"}, API: []string{"/ai/diagnose", "/ai/cve"}, Web: []string{"/ai/diagnose", "/kwetsbaarheden/ai"},
		Events: []string{"ai.diagnose_", "ai.cve_"}},
	{Key: "ollama-toegang", Experimental: true, Name: "Toegang tot Ollama", Description: "De nodes van een mediacluster met de AI-assistent (en ClusterForge zelf met de plugin AI) mogen naar Ollama op de AI-machine: eigen firewallregels daar, alleen de Ollama-poort en alleen vanaf die nodes. Ollama zelf beheert ClusterForge niet.",
		Default: false, Loops: []string{"ollamatoegang"}, API: []string{"/ollama-access"}, Web: []string{"/firewall/ollama"}, Events: []string{"ollama_access."}},
	// ModLab (repo game-modding, game-modding-werkbank) als app
	// op één standalone host, met .env-geheimen, updates per commit-tag en
	// een kopie vooraf. Later Lokale AI erbij op dezelfde host.
	{Key: "modlab", Experimental: true, Name: "ModLab", Description: "ModLab (game-modding) op één standalone host uitrollen en beheren: de template modlab, updates per commit-tag uit GHCR (of lokaal gebouwd) met een kopie van modlab.db en de kleine gegevens vooraf en terugzetten, en de .env-geheimen (zoals de Freesound-sleutel of de SMB-gegevens naar de game-pc) versleuteld in ClusterForge, alleen de laatste 4 tekens zichtbaar. Een bestaande installatie (map met docker-compose.yaml en data/) neemt hij over zonder dataverlies.",
		Default: false, Loops: []string{"modlabsecrets"}, API: []string{"/modlab"}, Web: []string{"/apps/modlab"}, Events: []string{"modlab."}, Templates: []string{"modlab"}},
	// Lokale AI (repo lokale-ai) als app op één standalone host,
	// de laatste app vóór online gaan; samen met ModLab op dezelfde host via
	// modlab 1.1.0 (parameter lokale_ai). Ollama op die host beheert
	// ClusterForge nooit.
	{Key: "lokale-ai", Experimental: true, Name: "HomeNeuron", Description: "HomeNeuron (de webinterface van de lokale AI-machine) op één standalone host uitrollen en beheren: de template lokale-ai (of naast ModLab met de template modlab), installeren en bijwerken met install.sh van een vaste release met --managed-by clusterforge, een kopie van de database vooraf en vanzelf terug bij een mislukte update, en de geheimen (zoals het OIDC client secret) versleuteld in ClusterForge, alleen de laatste 4 tekens zichtbaar. Een bestaande installatie neemt hij over zonder dataverlies. Ollama en Docker op die host herstart hij nooit.",
		Default: false, Loops: []string{"lokaleaisecrets"}, API: []string{"/lokale-ai"}, Web: []string{"/apps/lokale-ai"}, Events: []string{"lokale_ai."}, Templates: []string{"lokale-ai"}},
	// Plan 20/12: ClusterForge's own monitoring, a main function
	// that works on its own; it can run next to an existing monitoring
	// system and take over from it host by host. Templates, items, triggers and
	// problems; values come from the agents through the cf-monproxy
	// containers and are stored in VictoriaMetrics and VictoriaLogs.
	{Key: "clusterforge-monitoring", Experimental: true, Name: "ClusterForge Monitoring", Description: "Monitoring van ClusterForge zelf: hosts, templates met items en triggers, problemen met ernst 0-5, clustertriggers over alle nodes van een cluster, dashboards, alarmacties, logs en rapporten. De waarden komen van de cf-agents die er al staan en van checks zonder agent (ping, HTTP, SNMP, ...). Werkt op zichzelf; wie al een ander monitoringsysteem heeft, kan templates en hosts importeren en per host overstappen.",
		Default: false, Loops: []string{"monitor", "monengine", "montrends", "monsubnets", "monbootstrap"}, API: []string{"/monitor"}, Web: []string{"/monitor"}, Events: []string{"monitor."}},
	// Firewall logs (step 10 of the monitoring plan): OPNsense sends its
	// filter log over syslog to the monitoring proxies, which keep it in
	// VictoriaLogs; the page searches and counts it, the fw.* items feed
	// triggers.
	{Key: "firewall-logs", Experimental: true, Name: "Firewall-logs", Description: "De monitoringproxy's ontvangen syslog (UDP en TCP, poort 5514) en bewaren het filterlog van OPNsense 30 dagen in VictoriaLogs. Zoek per bron, doel, poort en interface, zie wie het meest geblokkeerd wordt, en laat triggers alarmeren bij een poortscan of een golf blokkades.",
		Default: false, Requires: []string{"clusterforge-monitoring"}, API: []string{"/monitor/firewall-logs"}, Web: []string{"/monitor/firewall"}},
	// Network discovery (step 11 of the monitoring plan): the devices the
	// OPNsense firewalls see, per VLAN, with triggers on unknown devices.
	{Key: "network-discovery", Experimental: true, Name: "Netwerkontdekking", Description: "Elke 5 minuten leest ClusterForge de ARP- en NDP-tabel en de DHCP-leases van de OPNsense-firewalls: elk apparaat per VLAN met MAC-adres, fabrikant, naam, eerst en laatst gezien. Een ping-sweep vanaf de monitoringproxy vindt ook stille apparaten. Triggers melden een onbekend apparaat, een bekend apparaat in een ander VLAN en een IP-conflict. De eerste scan geldt als basis: alles wat er dan is, is bekend.",
		Default: false, Requires: []string{"clusterforge-monitoring", "opnsense"}, Loops: []string{"netdisc"}, API: []string{"/monitor/network"}, Web: []string{"/monitor/network"}},
	// Stored logs (step 12 of the monitoring plan): node logs collected into
	// VictoriaLogs, searchable, with log items for triggers.
	{Key: "monitoring-logs", Experimental: true, Name: "Bewaarde logs", Description: "ClusterForge haalt elke minuut de nieuwe logregels van de nodes op (journaal, een unit, een bestand onder /var/log of een container; de agent maskeert geheimen) en bewaart ze 30 dagen in VictoriaLogs. Zoek met LogsQL over alle nodes, bekijk de logs rond een probleem en laat triggers alarmeren op logregels, ook over een heel cluster. Standaard: waarschuwingen en fouten uit het journaal van elke node.",
		Default: false, Requires: []string{"clusterforge-monitoring"}, Loops: []string{"monlogs"}, API: []string{"/monitor/logs", "/monitor/log-rules"}, Web: []string{"/monitor/logs"}},
	// One list of problems: the alerts of ClusterForge itself are problems
	// in the list of the monitoring too (internal/kernproblemen).
	{Key: "kernproblemen", Experimental: true, Name: "Eén probleemlijst", Description: "Wat ClusterForge zelf meldt (een dienst of cluster plat, split-brain, een systemd-dienst die een uur gefaald is, een schijffout, een VIP dat van buiten niet antwoordt, een replica die niet repliceert) staat ook als probleem bij Monitoring → Problemen, op de host of het cluster waar het over gaat. Zo is er één lijst, telt het mee in de SLA van een dienst en volgen de latere stappen van de alarmacties: een escalatie na een tijd en een herinnering tot iemand het bevestigt. De eerste melding en het bericht dat het voorbij is stuurt ClusterForge zoals altijd zelf: niets komt dubbel en niets valt weg.",
		Default: false, Requires: []string{"clusterforge-monitoring"}},
	// Buttons in the notification: acknowledge a problem, keep it quiet
	// for an hour or start its remedy from the phone (internal/meldknoppen).
	{Key: "meldknoppen", Experimental: true, Name: "Knoppen in de melding", Description: "Een melding van de monitoring op ntfy krijgt knoppen: Bevestigen, 1 uur stil en, voor een herstel waar je dat toeliet, Herstellen. Zo handel je een probleem af vanop je telefoon, zonder in te loggen. Een knop doet alleen die ene actie op dat ene probleem, werkt één keer en hoogstens 24 uur. Wie de melding kan lezen, kan de knop gebruiken: gebruik een ntfy-server en een topic die alleen jij leest. Vul bij Instellingen → Meldingen het adres in waarop je telefoon ClusterForge bereikt; zonder adres komen er geen knoppen. Met de plugin Eén probleemlijst aan krijgen ook de meldingen van ClusterForge zelf de knoppen.",
		Default: false, Requires: []string{"clusterforge-monitoring"}, API: []string{"/notify/button"}},
	// Cause above consequence: one problem for an outage, and what follows
	// from it below that problem (internal/monitor/cause.go).
	{Key: "oorzaakgevolg", Experimental: true, Name: "Oorzaak boven gevolg", Description: "Valt een Proxmox-host, de firewall of een dienst uit waar andere van afhangen, dan komt er één probleem voor die uitval, en hangt wat eruit volgt eronder in de lijst zonder zelf te melden: de problemen van de gasten op de host, van alles achter de firewall, en van de apps die de dienst nodig hebben. Het probleem van de uitval is zo ernstig als het ergste gevolg en meldt opnieuw als er iets ergers bij komt. ClusterForge leest de uitval uit wat het al weet: welke gast op welke host draait, welke firewall de gateway van een node is en welke dienst van welke afhangt. Gepland onderhoud of een taak op de oorzaak houdt alles eronder stil. Is de uitval voorbij, dan krijgt wat eruit volgde vijf minuten om terug te komen; wat er dan nog is, meldt alsnog.",
		Default: false, Requires: []string{"clusterforge-monitoring"}},
	// Missed runs of scheduled tasks: a timer or a line of cron that did
	// not start on time opens an incident (internal/cronjobs/missed.go).
	{Key: "takenbewaking", Experimental: true, Name: "Geplande taken bewaken", Description: "Een geplande taak die niet op tijd liep, geeft een incident, zoals een taak die mislukt dat al doet; een melding komt er als Incidenten bij de meldingen op Alle incidenten staat. Een systemd-timer telt als gemist wanneer het moment dat systemd beloofde voorbij is zonder run: de machine stond toen uit en de timer haalt niet in, of de timer staat aan maar is gestopt. Een regel van cron telt als gemist wanneer de vorige run op het schema viel en de volgende uitbleef, bijvoorbeeld omdat cron niet meer draait. Een beheerde cronjob telt als gemist wanneer geen enkele node hem op het geplande moment startte. Het incident blijft open tot de taak weer loopt. Taken van pakketten tellen niet mee, en een cronregel waarvan ClusterForge nog nooit een run zag ook niet. Cronregels vragen een agent die de tijdzone van zijn node meldt: werk de agents bij na deze update. Het scherm Cronjobs toont bij elke taak welke run uitbleef.",
		Default: false},
	// What changed shortly before a problem, and the runbook of its
	// cluster, below the alert (internal/meldcontext).
	{Key: "meldcontext", Experimental: true, Name: "Laatste wijziging in de melding", Description: "Een melding over een probleem noemt wat er in het half uur voor het probleem veranderde op die node of in dat cluster, en het adres van het draaiboek van het cluster. Zo zie je op je telefoon meteen of er net iets uitgerold, bijgewerkt of herstart werd. ClusterForge haalt de wijzigingen uit zijn logboek (wat het zelf deed) en uit het journaal van de agent (pakketten, configuratiebestanden, diensten en herstarts, ook buiten ClusterForge om) en rangschikt ze met dezelfde analyse als bij een incident: hoogstens drie, de meest waarschijnlijke oorzaak eerst. Veranderde er niets, dan staat dat er ook. Komt de melding later dan het probleem, zoals bij een dienst die al een uur gefaald is of een volgende stap van een alarmactie, dan telt het half uur terug vanaf het begin van het probleem. Een herinnering krijgt alleen het draaiboek. De regels gaan mee naar de kanalen die je instelde, met de namen van nodes, pakketten en bestanden. Het draaiboek krijgt het adres dat bij Instellingen → Meldingen staat; zonder adres komt er geen regel met het draaiboek.",
		Default: false},
	// The monitoring templates a cluster template names are linked to every
	// cluster rolled out from it (internal/monitor/autolink.go).
	{Key: "sjabloonmonitoring", Experimental: true, Name: "Monitoring in de clustertemplate", Description: "De template waarmee ClusterForge een cluster uitrolt, noemt de monitoringtemplate van zijn app. Met deze plugin aan koppelt ClusterForge die vanzelf aan elk cluster uit die template, en de template ClusterForge database aan elk cluster waarop het een database zette. Clusters die er al zijn, worden gekoppeld binnen een minuut nadat je de plugin aanzet; een nieuw cluster binnen een minuut nadat het uitrollen gelukt is. Zo krijgt een nieuw cluster zijn controles zonder dat iemand eraan moet denken, en koppel je de templates van de apps niet meer met de hand. ClusterForge koppelt een template één keer per cluster: haal je de koppeling weg, dan blijft ze weg. De plugin uitzetten haalt geen koppeling weg. De controles van de machine zelf komen van de templates per soort node.",
		Default: false, Requires: []string{"clusterforge-monitoring"}},
	// A website check for every name ClusterForge publishes through NPM
	// (internal/monitor/publications.go).
	{Key: "publicatiecheck", Experimental: true, Name: "Elke publicatie een websitecheck", Description: "Wat ClusterForge via NPM publiceert, is wat je bezoekers gebruiken. Met deze plugin aan krijgt elke naam van een proxy host die ClusterForge beheert vanzelf een host in de monitoring met de template ClusterForge website: antwoordt de site, hoe snel, en hoe lang is het certificaat nog geldig. Publicaties die er al zijn, krijgen hun controle binnen twee minuten nadat je de plugin aanzet; een nieuwe publicatie binnen twee minuten nadat ze aan staat. Zet je een publicatie uit in NPM, of publiceert ClusterForge ze niet meer, dan gaat de controle uit, en weer aan als de publicatie terug is; ClusterForge verwijdert nooit een host. Wat je zelf beslist, blijft: een controle die je weghaalt komt niet terug, een host die je zelf uit of aan zet wordt niet teruggezet, en een site die al een websitecheck had krijgt er geen tweede. Staat er een toegangslijst van NPM voor de publicatie, dan tellen 401 en 403 ook als goed. Gaat dezelfde controle op veel sites tegelijk af, zoals wanneer NPM zelf uitvalt, dan voegt de monitoring ze samen tot één melding: zie Samenvoegen vanaf onder Monitoring → Ruis. Een monitoringproxy meet de controles; zolang er geen leeft, komen er geen nieuwe bij. De plugin uitzetten haalt niets weg.",
		Default: false, Requires: []string{"clusterforge-monitoring", "publicatie"}},
	// The weekly drill of the alert chain: a drill problem that goes through
	// the alert actions and that someone has to acknowledge
	// (internal/monitor/drill.go).
	{Key: "meldoefening", Experimental: true, Name: "Vaste oefening van de meldketen", Description: "Een melding die niet aankomt, merk je pas als het ernst is: een token dat verliep, een telefoon die zijn abonnement kwijt is, een alarmactie die niet meer past. Met deze plugin aan opent ClusterForge elke week op een vast moment een oefenprobleem. Het gaat de weg van een echt probleem van de ernst die je kiest: door je alarmacties, met hun stappen en herinneringen. Iemand bevestigt het, in de lijst of met de knop in de melding, en de oefening is voorbij. Blijft de bevestiging uit, dan volgen de latere stappen van je alarmacties, zoals het tweede kanaal, en na de wachttijd blijft in de lijst het probleem Meldketen niet bewezen staan tot een latere oefening wel bevestigd is. Monitoring → Alarmacties toont wanneer de oefening loopt, wie de laatste bevestigde en hoe snel, en op welke kanalen ze aankwam; je kiest daar de dag, het uur, de ernst en de wachttijd, en start er een oefening met de hand. De plugin uitzetten sluit een lopende oefening zonder melding.",
		Default: false, Requires: []string{"clusterforge-monitoring"}},
	// A change freeze: a period in which ClusterForge starts no planned
	// change by itself (internal/freeze). Off, no service asks it anything.
	{Key: "wijzigingsstop", Experimental: true, Name: "Wijzigingsstop", Description: "Wie twee weken weg is, wil niet dat een automatische update, een onderhoudsbeurt of een failovertest misloopt terwijl niemand kijkt. Met deze plugin aan plan je een wijzigingsstop: een periode waarin ClusterForge geen geplande wijziging uit zichzelf begint. Automatisch bijwerken, beveiligingsupdates, automatisch onderhoud, het bijwerken van agents, geplande failovertests en het automatisch toepassen van de firewall, CrowdSec, de hardening-baseline, OPNsense, Zabbix en de Docker-subnetten wachten tot de stop voorbij is. Updates voor lekken die actief misbruikt worden, gaan door tenzij je dat anders kiest; per stop kies je wat nog mag. Bewaking en meldingen, back-ups, zelfherstel, het blokkeren van aanvallers en alles wat je zelf met de hand start, lopen gewoon door, en een taak die al bezig is, loopt uit. Onderhoud → Wijzigingsstop toont de stop die loopt, wat hij tegenhield en wat gepland staat; een balk bovenaan elke pagina zegt tot wanneer hij duurt. De plugin uitzetten laat alles weer door; een geplande stop blijft staan voor als je hem weer aanzet.",
		Default: false, Loops: []string{"wijzigingsstop"}, API: []string{"/change-freeze"}, Web: []string{"/onderhoud/wijzigingsstop"}, Events: []string{"change_freeze."}},
	// The disaster recovery plan: what is lost in which disaster, how long
	// recovery takes and what to do in which order (internal/drp). It reads
	// what the other parts already know and starts nothing by itself.
	{Key: "rampenplan", Experimental: true, Name: "Rampenplan (DRP)", Description: "Een rampenplan zegt vooraf wat je kwijt bent, hoe lang herstel duurt en wat je in welke volgorde doet. Per app kies je het belang (kritiek, belangrijk of kan wachten), hoe lang ze plat mag liggen (RTO) en hoeveel data ze mag verliezen (RPO); ClusterForge stelt de waarden voor uit de afhankelijkheden en zegt waarom. Voor negen soorten rampen rekent het plan uit wat uitvalt en wat blijft werken, de herstelstappen in volgorde met hun duur, en hoeveel data er weg is. Per opslag met back-ups geef je aan of ze buitenshuis staat en of een server hier ze kan wissen. De gaten tonen wat vandaag ontbreekt: back-ups die de RPO niet halen, geen geslaagde hersteltest, geen kopie buitenshuis of alles op één host. Een app is een cluster of een node zonder cluster, en de doelen van een cluster zijn dezelfde als die van zijn DR-repetitie. Het plan start niets en raakt geen back-up aan: het bewaart alleen wat je kiest.",
		Default: false, API: []string{"/drp"}, Web: []string{"/rampenplan"}, Events: []string{"drp."}},
}

// LoopOwner geeft de plugin van een achtergrondlus, of "" voor de kern.
func LoopOwner(loop string) string {
	for _, p := range Catalog {
		if slices.Contains(p.Loops, loop) {
			return p.Key
		}
	}
	return ""
}

// WebOwner geeft de plugin waartoe een pagina (href, met of zonder query)
// hoort, of "" voor de kern.
func WebOwner(href string) string {
	path, _, _ := strings.Cut(href, "?")
	path, _, _ = strings.Cut(path, "#")
	return longest(path, func(p Plugin) []string { return p.Web })
}

// EventOwner geeft de plugin waartoe een actie in het logboek hoort.
func EventOwner(action string) string {
	for _, p := range Catalog {
		for _, prefix := range p.Events {
			if strings.HasPrefix(action, prefix) {
				return p.Key
			}
		}
	}
	return ""
}

// Off zegt of key een plugin is die uit staat; de kern ("") nooit.
func (s *Service) Off(key string) bool {
	return key != "" && !s.Enabled(key)
}

// renamed maps the old key of a renamed plugin to its current key, so API
// calls and scripts with the old key keep working. Migration 00280 moved
// the stored state.
var renamed = map[string]string{"monitoring": "clusterforge-monitoring"}

// canonical gives the current key for key.
func canonical(key string) string {
	if k, ok := renamed[key]; ok {
		return k
	}
	return key
}

// Find geeft de plugin met key.
func Find(key string) (Plugin, bool) {
	key = canonical(key)
	i := slices.IndexFunc(Catalog, func(p Plugin) bool { return p.Key == key })
	if i < 0 {
		return Plugin{}, false
	}
	return Catalog[i], true
}

// ErrUnknown: geen plugin met die sleutel.
var ErrUnknown = errors.New("onbekende plugin")

// ConflictError: aan- of uitzetten kan niet door een afhankelijkheid.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// State is een plugin met zijn stand.
type State struct {
	Plugin
	Enabled   bool
	UpdatedAt *time.Time
	// Group is the group of the plugin in the list (GroupOf).
	Group string
	// New: the plugin came with an update, nobody turned it on or off yet
	// and no administrator marked the new plugins as seen.
	New bool
	// AddedAt and AddedIn: when the plugin came with an update, and the
	// version of the server that brought it. Empty for a plugin that was
	// there from the start.
	AddedAt *time.Time
	AddedIn string
}

// NewFor is how long a plugin that came with an update counts as new.
const NewFor = 60 * 24 * time.Hour

// Service leest en zet de stand. Enabled leest uit een cache die bij elke
// wijziging en om de Refresh ververst wordt, zodat de middleware en de
// lussen de database niet bij elke aanvraag lezen.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	// Refresh: hoe vaak de stand opnieuw gelezen wordt (een andere server
	// kan hem gewijzigd hebben).
	Refresh time.Duration

	mu      sync.RWMutex
	state   map[string]bool
	changed chan struct{}
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	return &Service{pool: pool, ev: ev, log: log, Refresh: 15 * time.Second, changed: make(chan struct{})}
}

// Load leest de stand uit de database.
func (s *Service) Load(ctx context.Context) error {
	st := map[string]bool{}
	for _, p := range Catalog {
		st[p.Key] = p.Default
	}
	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `SELECT key, enabled FROM plugins`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var k string
			var on bool
			if err := rows.Scan(&k, &on); err != nil {
				rows.Close()
				return err
			}
			if _, ok := st[k]; ok {
				st[k] = on
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	old := s.state
	s.state = st
	diff := old == nil || !mapsEqual(old, st)
	if diff {
		close(s.changed)
		s.changed = make(chan struct{})
	}
	s.mu.Unlock()
	return nil
}

func mapsEqual(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// Enabled zegt of de plugin aan staat. Een onbekende sleutel is de kern:
// altijd aan.
func (s *Service) Enabled(key string) bool {
	if s == nil {
		return true
	}
	key = canonical(key)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state == nil {
		p, ok := Find(key)
		return !ok || p.Default
	}
	on, ok := s.state[key]
	return !ok || on
}

// watch geeft een kanaal dat sluit bij de volgende wijziging.
func (s *Service) watch() <-chan struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.changed
}

// Run ververst de stand om de Refresh.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.Refresh)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Load(ctx); err != nil && ctx.Err() == nil {
				s.log.Debug("reading plugins failed", "err", err)
			}
		}
	}
}

// seen is the row of a plugin in plugin_seen.
type seen struct {
	at      time.Time
	version string
	initial bool
	acked   bool
}

// Register notes which plugins this installation sees for the first time,
// with the version of the server that brings them. The first time (a new
// installation, or the update that started to keep track) every plugin
// counts as known; a plugin that comes later is new in the list until
// someone turns it on or off or marks the new plugins as seen.
func (s *Service) Register(ctx context.Context, version string) error {
	if s.pool == nil {
		return nil
	}
	keys := make([]string, 0, len(Catalog))
	for _, p := range Catalog {
		keys = append(keys, p.Key)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The servers of an HA pair start at the same time: one at a time,
		// so both agree on what was there first.
		if _, err := tx.Exec(ctx, `LOCK TABLE plugin_seen IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		// A renamed plugin is the same plugin.
		for from, to := range renamed {
			if _, err := tx.Exec(ctx, `UPDATE plugin_seen SET key = $2 WHERE key = $1 AND NOT EXISTS (SELECT 1 FROM plugin_seen WHERE key = $2)`, from, to); err != nil {
				return err
			}
		}
		var known int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM plugin_seen`).Scan(&known); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO plugin_seen (key, version, initial)
			SELECT k, $2, $3 FROM unnest($1::text[]) AS k ON CONFLICT (key) DO NOTHING`, keys, version, known == 0)
		return err
	})
}

// MarkSeen marks the new plugins as seen: none of them is new any more.
func (s *Service) MarkSeen(ctx context.Context) error {
	if s.pool == nil {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE plugin_seen SET acked_at = now() WHERE acked_at IS NULL AND NOT initial`)
	return err
}

// List geeft de catalogus met de stand.
func (s *Service) List(ctx context.Context) ([]State, error) {
	at := map[string]time.Time{}
	first := map[string]seen{}
	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `SELECT key, updated_at FROM plugins`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k string
			var t time.Time
			if err := rows.Scan(&k, &t); err != nil {
				rows.Close()
				return nil, err
			}
			at[k] = t
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		rows.Close()
		rows, err = s.pool.Query(ctx, `SELECT key, seen_at, version, initial, acked_at IS NOT NULL FROM plugin_seen`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k string
			var f seen
			if err := rows.Scan(&k, &f.at, &f.version, &f.initial, &f.acked); err != nil {
				rows.Close()
				return nil, err
			}
			first[k] = f
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		rows.Close()
	}
	now := time.Now()
	out := make([]State, 0, len(Catalog))
	for _, p := range Catalog {
		st := State{Plugin: p, Enabled: s.Enabled(p.Key), Group: GroupOf(p.Key)}
		t, switched := at[p.Key]
		if switched {
			st.UpdatedAt = &t
		}
		if f, ok := first[p.Key]; ok && !f.initial {
			st.AddedAt, st.AddedIn = &f.at, f.version
			st.New = !f.acked && !switched && now.Sub(f.at) < NewFor
		}
		out = append(out, st)
	}
	return out, nil
}

// Set zet een plugin aan of uit. Aanzetten kan alleen als wat hij nodig
// heeft aan staat; uitzetten alleen als geen andere plugin die aan staat
// hem nodig heeft.
func (s *Service) Set(ctx context.Context, actor events.Actor, key string, on bool) (State, error) {
	p, ok := Find(key)
	if !ok {
		return State{}, ErrUnknown
	}
	if err := s.check(p, on); err != nil {
		return State{}, err
	}
	if err := s.change(ctx, actor, []Plugin{p}, on); err != nil {
		return State{}, err
	}
	return State{Plugin: p, Enabled: on, Group: GroupOf(p.Key)}, nil
}

// SetWith turns a plugin on together with the plugins it needs, or off
// together with the plugins that need it. It gives the plugins that changed,
// in the order they changed: what is needed first when turning on, what
// needs it first when turning off. The plugin itself is the last one.
func (s *Service) SetWith(ctx context.Context, actor events.Actor, key string, on bool) ([]State, error) {
	p, ok := Find(key)
	if !ok {
		return nil, ErrUnknown
	}
	todo := s.Chain(p.Key, on)
	if err := s.change(ctx, actor, todo, on); err != nil {
		return nil, err
	}
	out := make([]State, 0, len(todo))
	for _, q := range todo {
		out = append(out, State{Plugin: q, Enabled: on, Group: GroupOf(q.Key)})
	}
	return out, nil
}

// Chain gives the plugins that change when the plugin with key goes on
// together with what it needs (on), or off together with what needs it: the
// ones that are not in that state yet, and the plugin itself as the last.
func (s *Service) Chain(key string, on bool) []Plugin {
	p, ok := Find(key)
	if !ok {
		return nil
	}
	var out []Plugin
	done := map[string]bool{}
	var walk func(q Plugin)
	walk = func(q Plugin) {
		if done[q.Key] {
			return
		}
		done[q.Key] = true
		if on {
			for _, r := range q.Requires {
				if rp, ok := Find(r); ok {
					walk(rp)
				}
			}
		} else {
			for _, d := range Catalog {
				if slices.Contains(d.Requires, q.Key) {
					walk(d)
				}
			}
		}
		if q.Key == p.Key || s.Enabled(q.Key) != on {
			out = append(out, q)
		}
	}
	walk(p)
	return out
}

// change stores the new state of the plugins in one transaction, with a line
// in the log for each plugin that really changed.
func (s *Service) change(ctx context.Context, actor events.Actor, todo []Plugin, on bool) error {
	var by *uuid.UUID
	if id, err := uuid.Parse(actor.ID); err == nil && actor.Type == store.ActorTypeUser {
		by = &id
	}
	action := "plugin.disabled"
	if on {
		action = "plugin.enabled"
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, p := range todo {
			old := s.Enabled(p.Key)
			if _, err := tx.Exec(ctx, `INSERT INTO plugins (key, enabled, updated_by) VALUES ($1, $2, $3)
				ON CONFLICT (key) DO UPDATE SET enabled = excluded.enabled, updated_by = excluded.updated_by, updated_at = now()`, p.Key, on, by); err != nil {
				return err
			}
			if old == on || s.ev == nil {
				continue
			}
			if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "plugin", SubjectID: p.Key, Action: action,
				Payload: map[string]any{"key": p.Key, "name": p.Name}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.Load(ctx)
}

func (s *Service) check(p Plugin, on bool) error {
	if on {
		var off []string
		for _, r := range p.Requires {
			if !s.Enabled(r) {
				off = append(off, name(r))
			}
		}
		if len(off) > 0 {
			return &ConflictError{fmt.Sprintf("%s heeft %s nodig; zet die eerst aan", p.Name, strings.Join(off, " en "))}
		}
		return nil
	}
	var need []string
	for _, q := range Catalog {
		if slices.Contains(q.Requires, p.Key) && s.Enabled(q.Key) {
			need = append(need, q.Name)
		}
	}
	if len(need) > 0 {
		return &ConflictError{fmt.Sprintf("%s nodig voor %s; zet die eerst uit", p.Name, strings.Join(need, " en "))}
	}
	return nil
}

func name(key string) string {
	if p, ok := Find(key); ok {
		return p.Name
	}
	return key
}

// TemplateOwner geeft de plugin van een clustertemplate; leeg voor een
// template van de kern.
func TemplateOwner(name string) string {
	for _, p := range Catalog {
		if slices.Contains(p.Templates, name) {
			return p.Key
		}
	}
	return ""
}

// Owner geeft de plugin waartoe een API-pad (zonder /api/v1) hoort, of ""
// voor de kern.
func Owner(path string) string {
	return longest(path, func(p Plugin) []string { return p.API })
}

func longest(path string, prefixes func(Plugin) []string) string {
	best, bestLen := "", 0
	for _, p := range Catalog {
		for _, prefix := range prefixes(p) {
			if exact, ok := strings.CutPrefix(prefix, "="); ok {
				if path == exact && len(exact) > bestLen {
					best, bestLen = p.Key, len(exact)
				}
				continue
			}
			if (path == prefix || strings.HasPrefix(path, strings.TrimSuffix(prefix, "/")+"/")) && len(prefix) > bestLen {
				best, bestLen = p.Key, len(prefix)
			}
		}
	}
	return best
}

// Middleware geeft 404 plugin_off voor de API van een plugin die uit staat.
// base is het prefix van de API, zoals /api/v1.
func (s *Service) Middleware(base string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := strings.TrimPrefix(r.URL.Path, base)
			if key := Owner(path); key != "" && !s.Enabled(key) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = fmt.Fprintf(w, `{"error":"plugin_off","message":%q}`, fmt.Sprintf("de plugin %s staat uit (Instellingen → Plugins)", name(key)))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Go start de lus run van plugin key zolang die aan staat: uitzetten
// stopt hij (zijn context wordt afgebroken), aanzetten start hem opnieuw.
// start is de manier waarop main een lus draait (met panic-herstel); een
// lege key is de kern: altijd.
func (s *Service) Go(ctx context.Context, key, loop string, start func(ctx context.Context, name string, run func(context.Context)), run func(context.Context)) {
	if key == "" || s == nil {
		start(ctx, loop, run)
		return
	}
	go func() {
		for ctx.Err() == nil {
			ch := s.watch()
			if !s.Enabled(key) {
				select {
				case <-ctx.Done():
					return
				case <-ch:
				}
				continue
			}
			lctx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			start(lctx, loop, func(c context.Context) {
				defer func() {
					select {
					case <-done:
					default:
						close(done)
					}
				}()
				run(c)
			})
			// Wachten tot de plugin uit gaat of de server stopt.
			for ctx.Err() == nil && s.Enabled(key) {
				select {
				case <-ctx.Done():
				case <-s.watch():
				}
			}
			cancel()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				s.log.Warn("plugin loop does not stop within 30 s", "plugin", key, "loop", loop)
			}
		}
	}()
}
