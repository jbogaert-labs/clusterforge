// Package httpapi bevat de HTTP-server: de REST-API onder /api/v1 en de
// ingebedde webinterface op alle andere paden.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/about"
	"github.com/Jonasz1996/clusterforge/internal/agentconf"
	"github.com/Jonasz1996/clusterforge/internal/agentdist"
	"github.com/Jonasz1996/clusterforge/internal/agents"
	"github.com/Jonasz1996/clusterforge/internal/agentupgrade"
	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/aiverslag"
	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/backups"
	"github.com/Jonasz1996/clusterforge/internal/bootorder"
	"github.com/Jonasz1996/clusterforge/internal/branding"
	"github.com/Jonasz1996/clusterforge/internal/capacity"
	"github.com/Jonasz1996/clusterforge/internal/cloudflare"
	"github.com/Jonasz1996/clusterforge/internal/commands"
	"github.com/Jonasz1996/clusterforge/internal/components"
	"github.com/Jonasz1996/clusterforge/internal/config"
	"github.com/Jonasz1996/clusterforge/internal/configbackup"
	"github.com/Jonasz1996/clusterforge/internal/crashreport"
	"github.com/Jonasz1996/clusterforge/internal/cronjobs"
	"github.com/Jonasz1996/clusterforge/internal/crowdsec"
	"github.com/Jonasz1996/clusterforge/internal/databases"
	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/disaster"
	"github.com/Jonasz1996/clusterforge/internal/diskwatch"
	"github.com/Jonasz1996/clusterforge/internal/dockerhost"
	"github.com/Jonasz1996/clusterforge/internal/dockernet"
	"github.com/Jonasz1996/clusterforge/internal/docs"
	"github.com/Jonasz1996/clusterforge/internal/drift"
	"github.com/Jonasz1996/clusterforge/internal/eventarchive"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/eventseal"
	"github.com/Jonasz1996/clusterforge/internal/failover"
	"github.com/Jonasz1996/clusterforge/internal/firewall"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/gitops"
	"github.com/Jonasz1996/clusterforge/internal/haproxymon"
	"github.com/Jonasz1996/clusterforge/internal/heal"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/inventory"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/kube"
	"github.com/Jonasz1996/clusterforge/internal/kubelessons"
	"github.com/Jonasz1996/clusterforge/internal/kubenodes"
	"github.com/Jonasz1996/clusterforge/internal/lifecycle"
	"github.com/Jonasz1996/clusterforge/internal/live"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/logs"
	"github.com/Jonasz1996/clusterforge/internal/lokaleai"
	"github.com/Jonasz1996/clusterforge/internal/lookforge"
	"github.com/Jonasz1996/clusterforge/internal/mailrelay"
	"github.com/Jonasz1996/clusterforge/internal/meldcentrum"
	"github.com/Jonasz1996/clusterforge/internal/meldknoppen"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/modlab"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/netreqs"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/ollamaaccess"
	"github.com/Jonasz1996/clusterforge/internal/opnsense"
	"github.com/Jonasz1996/clusterforge/internal/pbs"
	"github.com/Jonasz1996/clusterforge/internal/plugins"
	"github.com/Jonasz1996/clusterforge/internal/precopy"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/publish"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/recipes"
	"github.com/Jonasz1996/clusterforge/internal/replace"
	"github.com/Jonasz1996/clusterforge/internal/reports"
	"github.com/Jonasz1996/clusterforge/internal/resources"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/rollout"
	"github.com/Jonasz1996/clusterforge/internal/seaweedcheck"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/secupdates"
	"github.com/Jonasz1996/clusterforge/internal/security"
	"github.com/Jonasz1996/clusterforge/internal/selfhost"
	"github.com/Jonasz1996/clusterforge/internal/soc"
	"github.com/Jonasz1996/clusterforge/internal/stacks"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/syslogfwd"
	"github.com/Jonasz1996/clusterforge/internal/topo"
	"github.com/Jonasz1996/clusterforge/internal/truenas"
	"github.com/Jonasz1996/clusterforge/internal/updates"
	"github.com/Jonasz1996/clusterforge/internal/upkeep"
	"github.com/Jonasz1996/clusterforge/internal/webui"
	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
	"github.com/Jonasz1996/clusterforge/internal/zabbixpacks"
	"github.com/Jonasz1996/clusterforge/internal/zfsops"
	"github.com/Jonasz1996/clusterforge/internal/zfstune"
	"github.com/Jonasz1996/clusterforge/internal/zoneopt"
)

type Server struct {
	cfg config.Config
	ro  *store.ReadOnlyMonitor
	// writeProbe is the last write test of the health of the monitoring
	// (monitor_watch.go).
	writeProbe struct {
		mu    sync.Mutex
		at    time.Time
		state string
	}
	// attnCache en attnTTL: korte cache voor "Wat moet ik doen" (backlog 9).
	attnCache    attnCache
	attnTTL      time.Duration
	log          *slog.Logger
	pool         *pgxpool.Pool
	q            *store.Queries
	ev           *events.Writer
	auth         *auth.Service
	audit        *audit.Service
	inv          *inventory.Service
	agents       *agents.Service
	bus          AgentBus
	hub          *live.Hub
	metrics      *metrics.Client
	pve          *proxmox.Service
	jobs         *jobs.Runner
	life         *lifecycle.Service
	deploy       *deploy.Service
	backups      *backups.Service
	drift        *drift.Service
	failover     *failover.Service
	disaster     *disaster.Service
	deps         *deps.Service
	rollout      *rollout.Service
	git          *gitops.Service
	assistant    *assistant.Service
	risk         *risk.Service
	topo         *topo.Service
	docs         *docs.Service
	reports      *reports.Service
	kube         *kube.Service
	databases    *databases.Service
	cronjobs     *cronjobs.Service
	heal         *heal.Service
	components   *components.Service
	kubeNodes    *kubenodes.Service
	lessons      *kubelessons.Engine
	version      string
	upgrades     *agentupgrade.Service
	agentConf    *agentconf.Service
	selfHost     *selfhost.Service
	about        *about.Service
	branding     *branding.Service
	crash        *crashreport.Recorder
	locale       *locale.Service
	replace      *replace.Service
	mailrelay    *mailrelay.Service
	meldcentrum  *meldcentrum.Service
	buttons      *meldknoppen.Service
	zfs          *zfstune.Service
	zfsOps       *zfsops.Service
	dockerNet    *dockernet.Service
	seaweedCheck *seaweedcheck.Service
	monitor      *monitor.Service
	modlab       *modlab.Service
	lokaleai     *lokaleai.Service
	cloudflare   *cloudflare.Service
	zoneopt      *zoneopt.Service
	lookforge    *lookforge.Service
	netreqs      *netreqs.Service
	configBackup *configbackup.Service
	updates      *updates.Service
	crowdsec     *crowdsec.Service
	notify       *notify.Service
	archive      *eventarchive.Service
	retention    *jobs.Retention
	seal         *eventseal.Service
	disk         *diskwatch.Service
	upkeep       *upkeep.Service
	plugins      *plugins.Service
	freeze       *freeze.Service
	bootOrder    *bootorder.Service
	precopy      *precopy.Service
	zabbixAgents *zabbixagent.Service
	zabbixPacks  *zabbixpacks.Service
	zabbixMon    *zabbixmon.Service
	soc          *soc.Service
	security     *security.Service
	secUpdates   *secupdates.Service
	stacks       *stacks.Service
	logs         *logs.Service
	firewall     *firewall.Service
	pvehosts     *pvehost.Service
	capacity     *capacity.Service
	syslog       *syslogfwd.Service
	haproxy      *haproxymon.Service
	resources    *resources.Service
	pbs          *pbs.Service
	truenas      *truenas.Service
	aiverslag    *aiverslag.Service
	opnsense     *opnsense.Service
	publish      *publish.Service
	docker       *dockerhost.Service
	commands     *commands.Service
	recipes      *recipes.Service
	loginLimiter *ipLimiter
	// Separate budgets per kind of credential (security review CF-10): a
	// scanner with a wrong import key or an SSO loop does not use up the
	// sign-in attempts of the same address.
	ssoLimiter       *ipLimiter
	badTokenLimiter  *ipLimiter
	badImportLimiter *ipLimiter
	// tokenLimiter remt per API-token (backlog 46): een dashboard of
	// scraper die op hol slaat, kan de server niet platleggen.
	tokenLimiter *ipLimiter
	// tokenLimiterHigh remt tokens met rate high (backlog 88).
	tokenLimiterHigh *ipLimiter
	// tokenLimited telt per token de geremde aanvragen (backlog 58).
	tokenLimited *hourCounter
	// tokenUsage telt aanvragen per API-token voor het weekrapport (backlog 98).
	tokenUsage *tokenUsage
	// importLimiter remt per importsleutel (cfi_, backlog 69).
	importLimiter *ipLimiter
	// importLimiterHigh: voor sleutels met de ruime rem (backlog 97).
	importLimiterHigh *ipLimiter
	// routes meet per API-route de duur van de aanvragen (backlog 67).
	routes *routeStats
	// metricsRead: de laatste lezing van /metrics (backlog 122).
	metricsRead metricsReads
	// dataReads: lezingen van /api/v1/data per tabel (backlog 217).
	dataReads dataReads
	// loginTimeout en sessionTimeout begrenzen het databasewerk van een login
	// en van de sessiecontrole voor elke API-call. Een volle pool of een slot
	// in PostgreSQL geeft dan een fout in plaats van een request die blijft
	// hangen.
	loginTimeout   time.Duration
	sessionTimeout time.Duration
	// consoleCheck is how often an open console checks its session again.
	consoleCheck time.Duration
	// recoveryLimiter remt "Kan niet inloggen?".
	recoveryLimiter *ipLimiter
	// enrollLimiter remt het raden van enrollmenttokens.
	enrollLimiter *ipLimiter
	// buttonLimiter slows down guessing the key of a notification button.
	buttonLimiter *ipLimiter
	// throttle remt events die een aanvaller gratis kan laten schrijven.
	throttle *events.Throttle
	// dashCache houdt de cijfers van de dashboard-API even bij.
	dashCache dashboardCache
	// homeCache houdt de apps van de homepage-API v2 even bij (fase 36).
	homeCache homeAppsCache
	homeStats appStatsCache
	// box versleutelt het clientgeheim van Authentik; nil zonder
	// CF_MASTER_KEY.
	box *secrets.Box
	// oidc praat met Authentik voor inloggen via OIDC.
	oidc oidcState
	// ai is de plugin ai (7/12): de AI-assistent en de AI-scan met het
	// lokale model; nil zet de /ai-endpoints en de AI-API uit.
	ai *aiops.Service
	// ollamaAccess opent de Ollama-poort voor de media-nodes en
	// ClusterForge (plugin ollama-toegang, 7/12); nil zet het uit.
	ollamaAccess *ollamaaccess.Service
	// inner is de router waarmee een bevestigde AI-actie en de AI-API de
	// gewone API aanroepen, met dezelfde controles maar zonder cookie;
	// innerOnce bouwt hem één keer.
	inner     http.Handler
	innerOnce sync.Once
}

var _ gen.ServerInterface = (*Server)(nil)

// Deps zijn de onderdelen die de server gebruikt; main maakt ze aan en
// start hun achtergrondwerk.
type Deps struct {
	// AttentionCache is hoe lang "Wat moet ik doen" in de cache blijft;
	// 0 zet de cache uit.
	AttentionCache time.Duration
	Config         config.Config
	Log            *slog.Logger
	Pool           *pgxpool.Pool
	// ReadOnly zegt of de database alleen lezen toelaat (HA 6/12, punt 2);
	// nil: nooit.
	ReadOnly *store.ReadOnlyMonitor
	Auth     *auth.Service
	Bus      AgentBus
	Hub      *live.Hub
	Proxmox  *proxmox.Service
	Jobs     *jobs.Runner
	// Lifecycle voert acties op nodes uit via hun agent.
	Lifecycle *lifecycle.Service
	// Deploy rolt clusters uit templates uit.
	Deploy *deploy.Service
	// Backups leest de back-ups uit Proxmox en bewaakt hun versheid.
	Backups *backups.Service
	// Drift vergelijkt de nodes met de gewenste staat.
	Drift *drift.Service
	// Failover voert failovertests uit.
	Failover *failover.Service
	// Disaster voert rampoefeningen uit.
	Disaster *disaster.Service
	// Deps beheert diensten en afhankelijkheden.
	Deps *deps.Service
	// Rollout past wijzigingen toe met cluster.apply, zoals herstel.
	Rollout *rollout.Service
	// GitOps leest clusters uit een Git-repository en plant wijzigingen.
	GitOps *gitops.Service
	// Assistant beantwoordt vragen met de Anthropic API; de server geeft
	// hem zijn tools.
	Assistant *assistant.Service
	// Risk rekent de health score.
	Risk *risk.Service
	// Topo leest de infrastructuur voor de wat-als.
	Topo *topo.Service
	// Docs schrijft en bewaart de documentatie.
	Docs *docs.Service
	// Reports maakt de rapporten op /rapporten.
	Reports *reports.Service
	// Kube praat met de Kubernetes-clusters via de kube-brug.
	Kube *kube.Service
	// KubeNodes haalt workers weg uit een Kubernetes-cluster.
	KubeNodes *kubenodes.Service
	// Databases leest de MariaDB- en PostgreSQL-servers op de nodes.
	Databases *databases.Service
	Cronjobs  *cronjobs.Service
	// Heal is Zelfherstel: problemen met de databases vaststellen en
	// herstellen.
	Heal *heal.Service
	// Components zet een database op de nodes van een cluster.
	Components *components.Service
	// Upgrades werkt de agents bij.
	Upgrades *agentupgrade.Service
	// AgentConf bepaalt het adres voor agents en zet agents om.
	AgentConf *agentconf.Service
	// SelfHost: ClusterForge zelf bijwerken en verhuizen (fase 45).
	SelfHost *selfhost.Service
	// About: Instellingen → Over & updates (plugin over-updates, 13/12).
	About *about.Service
	// Branding is the house style (accent colour, logo, background).
	Branding *branding.Service
	// Crash: de crashreporter (Instellingen → Crashreporter, 19/12).
	Crash *crashreport.Recorder
	// Locale: de taal per gebruiker en de standaardtaal (13/12).
	Locale *locale.Service
	// Replace: losse installatie vervangen en later opruimen (fase 48).
	Replace *replace.Service
	// MailRelay: de Postfix-relayclusters (testlijst 3, N30).
	MailRelay *mailrelay.Service
	// MeldCentrum: de centrale meldingen (plugin centrale-meldingen, 8/12).
	MeldCentrum *meldcentrum.Service
	// Buttons: the buttons in a notification (plugin meldknoppen).
	Buttons *meldknoppen.Service
	// ZFS: de ZFS-instellingen van de Proxmox-hosts (bugs 7/12 punt 2).
	ZFS *zfstune.Service
	// ZFSOps: the fixed list of ZFS actions for API clients (scope zfs).
	ZFSOps *zfsops.Service
	// DockerNet: Docker-subnetten buiten 192.168 (plugin docker-subnetten, 8/12).
	DockerNet *dockernet.Service
	// SeaweedCheck: kapotte bestanden in SeaweedFS (plugin seaweed-controle, 8/12).
	SeaweedCheck *seaweedcheck.Service
	// ModLab: de geheimen van ModLab op één host (plugin modlab, 13/12).
	ModLab *modlab.Service
	// LokaleAI: de geheimen van Lokale AI op één host (plugin lokale-ai, 13/12).
	LokaleAI *lokaleai.Service
	// Cloudflare: extern publiceren via Cloudflare (plugin cloudflare, 13/12).
	Cloudflare *cloudflare.Service
	// ZoneOpt: zone optimisation at the DNS provider (plugin zone-optimalisatie).
	ZoneOpt *zoneopt.Service
	// LookForge: the fetch API for website files (plugin lookforge).
	LookForge *lookforge.Service
	// NetReqs: de firewall-vereisten per rol (plugin firewallvereisten, 7/12).
	NetReqs *netreqs.Service
	// ConfigBackup: config-back-up van nodes en OPNsense (plugin configbackup, 8/12).
	ConfigBackup *configbackup.Service
	// Updates en Commands werken de nodes bij en draaien eigen commando's
	// (fase 10).
	Updates  *updates.Service
	Commands *commands.Service
	// CrowdSec beheert CrowdSec op de nodes (fase 14).
	CrowdSec *crowdsec.Service
	// Notify stuurt de meldingen van ClusterForge; nil zet ze uit.
	Notify *notify.Service
	// Archive archiveert oude maanden van het logboek; nil zet het uit.
	Archive *eventarchive.Service
	// Retention removes old finished tasks; nil makes one (tests).
	Retention *jobs.Retention
	// Seal legt de hashketen over het logboek (backlog 75); nil zet het uit.
	Seal *eventseal.Service
	// Disk bewaakt de schijfruimte en ruimt veilig op (fase 41).
	Disk *diskwatch.Service
	// Upkeep: automatisch onderhoud door de agents (fase 46).
	Upkeep *upkeep.Service
	// Plugins: nil laat alles aan (tests).
	Plugins *plugins.Service
	// Freeze: the change freeze (plugin wijzigingsstop); nil turns it off.
	Freeze *freeze.Service
	// BootOrder: the start order of the guests per Proxmox host (plugin
	// opstartvolgorde); nil turns it off.
	BootOrder *bootorder.Service
	// PreCopy: de veiligheidskopie vóór updates (plugin veiligheidskopie);
	// nil laat de vinkjes weg.
	PreCopy *precopy.Service
	// ZabbixAgents zet zabbix-agent2 met een eigen PSK op de nodes.
	ZabbixAgents *zabbixagent.Service
	// Monitor is the monitoring plugin (Zabbix-style, plan 20/12).
	Monitor *monitor.Service
	// ZabbixPacks rolt Zabbix-templates per app uit (plugin zabbixtemplates).
	ZabbixPacks *zabbixpacks.Service
	// ZabbixMon leest de Zabbix-API voor de dashboards (fase 33).
	ZabbixMon *zabbixmon.Service
	// SOC is het beveiligingsoverzicht (fase 25).
	SOC *soc.Service
	// Security is de kwetsbaarheids- en verhardingsmodule (fase 27).
	Security *security.Service
	// SecUpdates is de plugin beveiligingsupdates (13/12).
	SecUpdates *secupdates.Service
	// Stacks beheert de Docker-stacks van de clusters (fase 21).
	Stacks *stacks.Service
	// Logs leest de logs op de nodes (fase 23).
	Logs *logs.Service
	// Firewall beheert ufw op de nodes (fase 16).
	Firewall *firewall.Service
	PVEHosts *pvehost.Service
	// Capacity is de capaciteitsplanning (backlog 4).
	Capacity *capacity.Service
	// Syslog stuurt het logboek door naar syslog (backlog 27).
	Syslog *syslogfwd.Service
	// HAProxy bewaakt de backends van HAProxy (backlog 30).
	HAProxy *haproxymon.Service
	// PBS beheert de Proxmox Backup Servers (fase 32).
	PBS *pbs.Service
	// TrueNAS beheert TrueNAS SCALE (fase 37).
	TrueNAS *truenas.Service
	// AIVerslag koppelt met AI-verslag (fase 38).
	AIVerslag *aiverslag.Service
	// OPNsense beheert de OPNsense-firewalls (fase 34).
	OPNsense *opnsense.Service
	// Publish beheert NPM en Authentik (fase 35).
	Publish *publish.Service
	// Docker is Docker zoals Portainer (fase 28).
	Docker *dockerhost.Service
	// AI: de AI-assistent en AI-scan met het lokale model (plugin ai,
	// 7/12); nil zet ze uit.
	AI *aiops.Service
	// OllamaAccess: de firewallregels naar Ollama (plugin ollama-toegang);
	// nil zet ze uit.
	OllamaAccess *ollamaaccess.Service
	// Box versleutelt geheimen in de database (CF_MASTER_KEY); mag nil zijn.
	Box     *secrets.Box
	Version string
}

// Flush schrijft weg wat de server nog in het geheugen telt (backlog 102);
// main roept het op na het stoppen van de HTTP-server.
func (s *Server) Flush(ctx context.Context) error {
	if s.tokenUsage == nil {
		return nil
	}
	return s.tokenUsage.flush(ctx, s.pool)
}

func New(d Deps) *Server {
	ev := events.NewWriter(store.New(d.Pool), d.Log)
	inv := inventory.NewService(d.Pool, ev)
	inv.Disconnect = d.Bus.Disconnect
	s := &Server{
		attnTTL:      d.AttentionCache,
		cfg:          d.Config,
		log:          d.Log,
		pool:         d.Pool,
		ro:           d.ReadOnly,
		q:            store.New(d.Pool),
		ev:           ev,
		auth:         d.Auth,
		audit:        audit.NewService(store.New(d.Pool)),
		inv:          inv,
		agents:       agents.NewService(d.Pool, ev, d.Bus),
		bus:          d.Bus,
		hub:          d.Hub,
		metrics:      metrics.NewClient(d.Config.VictoriaMetricsURL),
		pve:          d.Proxmox,
		jobs:         d.Jobs,
		life:         d.Lifecycle,
		deploy:       d.Deploy,
		backups:      d.Backups,
		drift:        d.Drift,
		failover:     d.Failover,
		disaster:     d.Disaster,
		deps:         d.Deps,
		rollout:      d.Rollout,
		git:          d.GitOps,
		version:      d.Version,
		upgrades:     d.Upgrades,
		agentConf:    d.AgentConf,
		selfHost:     d.SelfHost,
		about:        d.About,
		branding:     d.Branding,
		crash:        d.Crash,
		locale:       d.Locale,
		replace:      d.Replace,
		mailrelay:    d.MailRelay,
		meldcentrum:  d.MeldCentrum,
		buttons:      d.Buttons,
		zfs:          d.ZFS,
		zfsOps:       d.ZFSOps,
		dockerNet:    d.DockerNet,
		seaweedCheck: d.SeaweedCheck,
		modlab:       d.ModLab,
		lokaleai:     d.LokaleAI,
		cloudflare:   d.Cloudflare,
		zoneopt:      d.ZoneOpt,
		lookforge:    d.LookForge,
		netreqs:      d.NetReqs,
		configBackup: d.ConfigBackup,
		updates:      d.Updates,
		commands:     d.Commands,
		crowdsec:     d.CrowdSec,
		notify:       d.Notify,
		archive:      d.Archive,
		seal:         d.Seal,
		disk:         d.Disk,
		upkeep:       d.Upkeep,
		plugins:      d.Plugins,
		freeze:       d.Freeze,
		bootOrder:    d.BootOrder,
		precopy:      d.PreCopy,
		zabbixAgents: d.ZabbixAgents,
		zabbixPacks:  d.ZabbixPacks,
		monitor:      d.Monitor,
		zabbixMon:    d.ZabbixMon,
		soc:          d.SOC,
		stacks:       d.Stacks,
		logs:         d.Logs,
		firewall:     d.Firewall,
		security:     d.Security,
		secUpdates:   d.SecUpdates,
		pvehosts:     d.PVEHosts,
		capacity:     d.Capacity,
		syslog:       d.Syslog,
		haproxy:      d.HAProxy,
		pbs:          d.PBS,
		truenas:      d.TrueNAS,
		aiverslag:    d.AIVerslag,
		opnsense:     d.OPNsense,
		publish:      d.Publish,
		docker:       d.Docker,
		recipes:      recipes.NewService(d.Pool, ev),
		box:          d.Box,
		// 10 pogingen direct, daarna één per 6 seconden per IP-adres.
		loginLimiter:     newIPLimiter(6*time.Second, 10),
		ssoLimiter:       newIPLimiter(6*time.Second, 10),
		badTokenLimiter:  newIPLimiter(6*time.Second, 10),
		badImportLimiter: newIPLimiter(6*time.Second, 10),
		// 60 aanvragen direct, daarna twee per seconde per API-token.
		tokenLimiter:      newIPLimiter(time.Second/2, 60),
		tokenLimiterHigh:  newIPLimiter(time.Second/10, 300),
		tokenLimited:      newHourCounter(),
		tokenUsage:        newTokenUsage(),
		importLimiter:     newIPLimiter(time.Second, 30),
		importLimiterHigh: newIPLimiter(time.Second/10, 300),
		routes:            newRouteStats(),
		loginTimeout:      20 * time.Second,
		sessionTimeout:    10 * time.Second,
		consoleCheck:      15 * time.Second,
		enrollLimiter:     newIPLimiter(6*time.Second, 20),
		// A person presses a button now and then; 30 at once, then one
		// every two seconds per address.
		buttonLimiter: newIPLimiter(2*time.Second, 30),
		// 5 aanvragen direct, daarna één per 20 seconden per IP-adres.
		recoveryLimiter: newIPLimiter(20*time.Second, 5),
		throttle:        events.NewThrottle(ev),
		assistant:       d.Assistant,
		risk:            d.Risk,
		topo:            d.Topo,
		docs:            d.Docs,
		reports:         d.Reports,
		kube:            d.Kube,
		databases:       d.Databases,
		cronjobs:        d.Cronjobs,
		heal:            d.Heal,
		components:      d.Components,
		kubeNodes:       d.KubeNodes,
		ai:              d.AI,
		ollamaAccess:    d.OllamaAccess,
	}
	s.resources = resources.NewService(d.Pool, ev)
	s.retention = d.Retention
	if s.retention == nil {
		s.retention = jobs.NewRetention(d.Pool, ev, d.Log)
	}
	s.resources.Metrics = s.metrics
	if d.PVEHosts != nil {
		s.resources.PVE = d.PVEHosts
	}
	if d.Docker != nil {
		s.resources.Docker = d.Docker
	}
	s.assistant.Tools = slices.Concat(s.assistantTools(), s.kubeTools(), s.databaseTools(), s.cronTools(), s.healTools())
	// Plugin ai (7/12): het lokale model leest met dezelfde tools en de
	// toestand van de server, en voert pas iets uit na bevestiging.
	if s.ai != nil {
		s.ai.Tools = s.aiTools()
		s.ai.Resolver = aiResolver{s}
		s.ai.Snapshot = s.aiSnapshot
		s.ai.Brief = s.aiBrief
		s.ai.CallerOf = s.aiCallerOf
		s.ai.RouteOff = s.aiRouteOff
		// Plugin ai-diagnose (13/12): de sleutel van het cloudmodel, de
		// taal van de tekst en de snapshot vóór een fix.
		s.ai.Box = s.box
		s.ai.Language = s.aiLanguage
		if s.pvehosts != nil {
			s.ai.TakeSnapshot = s.aiTakeSnapshot
		}
	}
	if s.ollamaAccess != nil && s.ollamaAccess.Kick == nil && s.firewall != nil {
		s.ollamaAccess.Kick = s.kickFirewall
	}
	s.lessons = kubelessons.New(s.kube, s.q)
	// Backlog 19: het dagoverzicht van de meldingen leest Wat moet ik doen.
	if d.Notify != nil {
		d.Notify.SetDaily(s.dailyDigest)
		// Backlog 26: de weekmelding leest het weekrapport.
		d.Notify.SetWeekly(s.weeklyDigest)
		// Backlog 50: herinnering als iets rood blijft.
		d.Notify.SetRemind(s.attentionRemind)
	}
	return s
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	if s.cfg.TrustProxyHeaders {
		r.Use(forwardedClientIP(s.cfg.TrustedProxies))
	}
	r.Use(s.recoverPanics)
	r.Use(requestLogger(s.log))
	r.Use(s.routes.middleware)
	r.Use(securityHeaders)
	r.Use(s.refuseWhenReadOnly)

	r.Route("/api/v1", func(api chi.Router) {
		api.Use(middleware.NoCache)
		// gzip JSON and text answers; outside localize, so that translation
		// sees the plain JSON. Streams (text/event-stream) stay uncompressed.
		api.Use(middleware.Compress(5, "application/json", "text/plain", "text/csv", "application/yaml"))
		api.Use(localize)
		if s.plugins != nil {
			api.Use(s.plugins.Middleware("/api/v1"))
		}
		api.Use(s.clearAttentionOnWrite)
		// De console (fase 26 M7) is een websocket, buiten de OpenAPI.
		// Homepage-apps (fase 36), buiten de OpenAPI.
		// TrueNAS (fase 37), buiten de OpenAPI.
		// AI-verslag (fase 38), buiten de OpenAPI.
		// ClusterForge zelf (fase 45), buiten de OpenAPI.
		// Vervangen en opruimen, voorstellen naar het VIP (fase 48), buiten de OpenAPI.
		// Automatisch onderhoud (fase 46), buiten de OpenAPI.
		// Backlog 37: dag- of weekoverzicht meteen sturen.
		// Pentest-inventaris voor de orchestrator, achter een los alleen-lezen
		// API-token (cfa_) i.p.v. de sessiecookie of de cfi_-importsleutel.
		// Least-privilege: enkel lezen (requireAPIToken dwingt GET-only af),
		// apart in te trekken, los van de import/schrijfsleutel. De scope
		// 'pentest' is verplicht (allowUnscoped=false): zo kan geen enkel
		// ongescoped of dashboard-token de inventaris lezen.
		api.With(s.requireAPIToken, s.requireScope("pentest", false)).Get("/pentest/nodes", s.pentestNodesAPI)
		// de pentest-interface stuurt zijn bevindingen met
		// hetzelfde soort token (scope pentest, nu ook schrijven, alleen
		// dit endpoint); de AI-CVE-check weegt ze mee.
		api.With(s.apiToken(true), s.requireScope("pentest", false)).Post("/pentest/findings", s.pentestFindingsAPI)
		// Backlog 45: metrics van ClusterForge zelf voor een scraper; enkel
		// met de scope 'metrics' (ook een ongescoped token mag niet).
		// ZFS actions for the disk management of media (plugin zfs): only
		// with the scope 'zfs', never with an unscoped token.
		api.With(s.requireAPIToken, s.requireScope("zfs", false), requireAllClusters).Get("/zfs/hosts", s.zfsHostsAPI)
		api.With(s.requireAPIToken, s.requireScope("zfs", false), requireAllClusters).Get("/zfs/hosts/{node}", s.zfsStateAPI)
		api.With(s.apiToken(true), s.requireScope("zfs", false), requireAllClusters).Post("/zfs/hosts/{node}/actions", s.zfsActionAPI)
		// LookForge pulls website files (plugin lookforge): only with the
		// scope lookforge.fetch, never with an unscoped token.
		lf := api.With(s.lookforgeAuth)
		lf.Get("/lookforge/apps", s.lookforgeAppsAPI)
		lf.Post("/lookforge/apps/{appId}/fetch", s.lookforgeFetchAPI)
		lf.Get("/lookforge/fetches/{fetchId}", s.lookforgeFetchStatusAPI)
		lf.Get("/lookforge/fetches/{fetchId}/bundle", s.lookforgeBundleAPI)
		lf.Delete("/lookforge/fetches/{fetchId}", s.lookforgeDeleteAPI)
		// Values for trapper items of the monitoring plugin, sent in by
		// scripts; only with the scope monitor.send.
		api.With(s.apiToken(true), s.requireScope("monitor.send", false)).Post("/monitor/sender", s.monitorSenderAPI)
		// The monitoring agent for machines without the ClusterForge agent
		// (Windows); it signs in with the key of its own host (cfm_).
		api.Get("/monitor/agent/config", s.monitorAgentConfigAPI)
		api.Post("/monitor/agent/values", s.monitorAgentValuesAPI)
		// The compatible JSON-RPC API of the monitoring plugin; it checks
		// the token itself (scope monitor.api), as apiinfo.version needs
		// none.
		api.Post("/monitor/jsonrpc", s.monitorCompatAPI)
		// The read-only OData feed for BI tools; it checks the token
		// itself (scope monitor.bi), also from HTTP Basic authentication.
		api.Get("/monitor/odata", s.monitorOData)
		api.Get("/monitor/odata/", s.monitorOData)
		api.Get("/monitor/odata/{set}", s.monitorOData)
		api.Get("/monitor/odata/{set}/{op}", s.monitorOData)
		api.Get("/monitor/bi-files/{exportId}", s.monitorBIFile)
		api.With(s.requireAPIToken, s.requireScope("metrics", false)).Get("/metrics", s.promMetrics)
		// dezelfde scope geeft de geschiedenis als
		// tabellen voor Power BI of Excel.
		api.With(s.requireAPIToken, s.requireScope("metrics", false)).Get("/data", s.dataIndex)
		api.With(s.requireAPIToken, s.requireScope("metrics", false)).Get("/data/{set}", s.dataSetHandler)
		gen.HandlerWithOptions(s, gen.ChiServerOptions{
			BaseRouter:  api,
			Middlewares: []gen.MiddlewareFunc{s.requireSession},
			ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
				writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			},
		})
		api.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusNotFound, "not_found", "onbekend endpoint")
		})
		api.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "methode niet toegestaan")
		})
	})
	r.Route(importBase, func(api chi.Router) {
		api.Use(middleware.NoCache)
		api.Post("/nmap", s.importNmap)
		api.Get("/runs", s.importRuns)
		api.Get("/runs/{runId}", s.importRun)
		api.Get("/nodes", s.importNodes)
		api.Post("/findings", s.importFindings)
	})
	r.Route(dashboardBase, func(api chi.Router) {
		api.Use(middleware.NoCache)
		s.dashboardRoutes(api)
	})
	// De AI-API (7/12): lezen, tools en voorstellen voor een AI buiten
	// ClusterForge, met een API-token met de scopes ai.*.
	r.Route(aiAPIBase, func(api chi.Router) {
		api.Use(middleware.NoCache)
		s.aiAPIRoutes(api)
	})
	// Zonder middleware.NoCache: die wist If-None-Match, en de homepage
	// vraagt de indeling met een ETag. Cache-Control: no-store zet
	// requireAPIToken zelf.
	r.Route(dashboardV2Base, func(api chi.Router) {
		s.dashboardV2Routes(api)
	})
	// De nieuwe VIP-node haalt hier bij een verhuizing (fase 45) de dump en
	// de hoofdsleutel, met de eenmalige sleutel van de taak.
	// Clients of the compatible monitoring API that add this path to the
	// base address themselves.
	r.With(middleware.NoCache, s.compatPluginOn).Post("/api_jsonrpc.php", s.monitorCompatAPI)
	r.Get("/.well-known/security.txt", securityTxt(time.Now))
	// The logo and background of the house style; public, like the sign-in page.
	r.Get("/branding/{part}", s.brandingImage)
	// The key goes in an Authorization header (security review CF-08);
	// the path form is kept for nodes that still have an older script.
	r.Get("/selfexport/{what}", s.selfExport)
	r.Get("/install/agent.sh", agentdist.InstallScript(s.cfg.AgentDir, s.cfg.AgentPubKey))
	r.Get("/install/monagent.ps1", agentdist.MonAgentScript(s.cfg.AgentDir, s.cfg.AgentPubKey))
	r.Get("/install/golden-image.sh", agentdist.GoldenImageScript)
	r.Get("/install/ct-template.sh", agentdist.CTTemplateScript)
	r.Get("/downloads/*", agentdist.Downloads(s.cfg.AgentDir))
	r.Head("/downloads/*", agentdist.Downloads(s.cfg.AgentDir))
	r.Handle("/*", webui.Handler())
	return r
}
