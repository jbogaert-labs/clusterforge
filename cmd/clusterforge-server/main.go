// Command clusterforge-server is de centrale server van ClusterForge.
//
//	clusterforge-server serve                     start de server (voert migraties uit)
//	clusterforge-server migrate                   voert alleen de migraties uit
//	clusterforge-server admin create -username X  maakt een beheerder aan
//	clusterforge-server version                   toont de versie
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	// De tijdzones zitten in de binary, ook in een image zonder tzdata: het
	// testvenster rekent met zomer- en wintertijd.
	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"

	"github.com/Jonasz1996/clusterforge/internal/about"
	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/agentconf"
	"github.com/Jonasz1996/clusterforge/internal/agentdist"
	"github.com/Jonasz1996/clusterforge/internal/agents"
	"github.com/Jonasz1996/clusterforge/internal/agentupgrade"
	"github.com/Jonasz1996/clusterforge/internal/aiops"
	"github.com/Jonasz1996/clusterforge/internal/aiverslag"
	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/autobrake"
	"github.com/Jonasz1996/clusterforge/internal/backups"
	"github.com/Jonasz1996/clusterforge/internal/branding"
	"github.com/Jonasz1996/clusterforge/internal/capacity"
	"github.com/Jonasz1996/clusterforge/internal/certs"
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
	"github.com/Jonasz1996/clusterforge/internal/httpapi"
	"github.com/Jonasz1996/clusterforge/internal/incidents"
	"github.com/Jonasz1996/clusterforge/internal/inventory"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/journal"
	"github.com/Jonasz1996/clusterforge/internal/kernproblemen"
	"github.com/Jonasz1996/clusterforge/internal/kube"
	"github.com/Jonasz1996/clusterforge/internal/kubenodes"
	"github.com/Jonasz1996/clusterforge/internal/lifecycle"
	"github.com/Jonasz1996/clusterforge/internal/live"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"github.com/Jonasz1996/clusterforge/internal/logs"
	"github.com/Jonasz1996/clusterforge/internal/lokaleai"
	"github.com/Jonasz1996/clusterforge/internal/lookforge"
	"github.com/Jonasz1996/clusterforge/internal/mailrelay"
	"github.com/Jonasz1996/clusterforge/internal/meldcentrum"
	"github.com/Jonasz1996/clusterforge/internal/meldcontext"
	"github.com/Jonasz1996/clusterforge/internal/meldknoppen"
	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/modlab"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/monproxy"
	"github.com/Jonasz1996/clusterforge/internal/netreqs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/npmfill"
	"github.com/Jonasz1996/clusterforge/internal/oidc"
	"github.com/Jonasz1996/clusterforge/internal/ollamaaccess"
	"github.com/Jonasz1996/clusterforge/internal/opnsense"
	"github.com/Jonasz1996/clusterforge/internal/pbs"
	"github.com/Jonasz1996/clusterforge/internal/planner"
	"github.com/Jonasz1996/clusterforge/internal/plugins"
	"github.com/Jonasz1996/clusterforge/internal/precopy"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/publish"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/recipes"
	"github.com/Jonasz1996/clusterforge/internal/replace"
	"github.com/Jonasz1996/clusterforge/internal/reports"
	"github.com/Jonasz1996/clusterforge/internal/risk"
	"github.com/Jonasz1996/clusterforge/internal/rollout"
	"github.com/Jonasz1996/clusterforge/internal/sealing"
	"github.com/Jonasz1996/clusterforge/internal/seaweedcheck"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/secupdates"
	"github.com/Jonasz1996/clusterforge/internal/security"
	"github.com/Jonasz1996/clusterforge/internal/selfhost"
	"github.com/Jonasz1996/clusterforge/internal/soc"
	"github.com/Jonasz1996/clusterforge/internal/stacks"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/syslogfwd"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/internal/topo"
	"github.com/Jonasz1996/clusterforge/internal/truenas"
	"github.com/Jonasz1996/clusterforge/internal/unitfail"
	"github.com/Jonasz1996/clusterforge/internal/updates"
	"github.com/Jonasz1996/clusterforge/internal/upkeep"
	"github.com/Jonasz1996/clusterforge/internal/vipreach"
	"github.com/Jonasz1996/clusterforge/internal/whatbroke"
	"github.com/Jonasz1996/clusterforge/internal/zabbixagent"
	"github.com/Jonasz1996/clusterforge/internal/zabbixmon"
	"github.com/Jonasz1996/clusterforge/internal/zabbixpacks"
	"github.com/Jonasz1996/clusterforge/internal/zfsops"
	"github.com/Jonasz1996/clusterforge/internal/zfstune"
	"github.com/Jonasz1996/clusterforge/internal/zoneopt"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// version wordt bij het bouwen gezet met -ldflags "-X main.version=...".
var version = "dev"

// commit en buildDate (RFC 3339) zet de build mee (-X main.commit=...,
// -X main.buildDate=...); zonder vult buildInfo ze aan (Over & updates).
var (
	commit    = ""
	buildDate = ""
)

// buildInfo geeft versie, commit en builddatum voor Over & updates.
func buildInfo() about.Build {
	b := about.Build{Version: version, Commit: commit, BuildDate: buildDate}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, st := range bi.Settings {
			switch {
			case st.Key == "vcs.revision" && b.Commit == "":
				b.Commit = st.Value
			case st.Key == "vcs.time" && b.BuildDate == "":
				b.BuildDate = st.Value
			}
		}
	}
	if b.Commit == "" && commitLike.MatchString(version) {
		b.Commit = version
	}
	if b.BuildDate == "" {
		if exe, err := os.Executable(); err == nil {
			if st, err := os.Stat(exe); err == nil {
				b.BuildDate = st.ModTime().UTC().Format(time.RFC3339)
			}
		}
	}
	return b
}

var commitLike = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

func main() {
	if err := run(os.Args[1:]); err != nil {
		// Fouten uit de pakketten zijn nog Nederlands: de CLI is Engels.
		fmt.Fprintln(os.Stderr, "error:", locale.Translate("en", err.Error()))
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usage()
	}
	switch args[0] {
	case "serve":
		return serveSafe()
	case "migrate":
		return migrateOnly()
	case "healthcheck":
		return healthcheck()
	case "monproxy":
		// The monitoring proxy (plugin monitoring), in its own container.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return monproxy.Run(ctx, monproxy.FromEnv(version), newLogger(os.Getenv("CF_LOG_LEVEL")))
	case "monproxy-bootstrap":
		// Before the monitoring proxy starts on a node without the server:
		// the NATS certificate and a one-time enrollment code in its state
		// directory, so the proxy needs no database access (CF-06).
		if len(args) != 2 {
			return errors.New("usage: clusterforge-server monproxy-bootstrap <dir>")
		}
		return monproxyBootstrap(args[1])
	case "update-script":
		// Installaties zonder agent (docs/updating.md, één bepaalde versie): het script
		// van de zelfupdate (back-up, nieuw image, healthcheck,
		// terugdraaien), om op de host met sh te draaien.
		if len(args) != 2 {
			return errors.New("usage: clusterforge-server update-script <image>")
		}
		fmt.Print(selfhost.UpdateScript(args[1], 7*time.Minute, false))
		return nil
	case "admin":
		if len(args) < 2 || args[1] != "create" {
			return usage()
		}
		return adminCreate(args[2:])
	case "user":
		if len(args) < 2 {
			return usage()
		}
		switch args[1] {
		case "reset":
			return userReset(args[2:])
		case "list":
			return userList()
		case "create":
			return userCreate(args[2:])
		case "break-glass":
			return userBreakGlass(args[2:])
		case "unblock":
			return userUnblock(args[2:])
		}
		return usage()
	case "db":
		if len(args) < 2 || args[1] != "selfheal" {
			return usage()
		}
		return dbSelfHeal(args[2:])
	case "version":
		fmt.Println(version)
		return nil
	default:
		return usage()
	}
}

func usage() error {
	return errors.New(`usage: clusterforge-server <command>

  serve                                   run the server
  migrate                                 run the database migrations
  admin create -username <name> [-role admin|viewer]
                                          create an account with a password you type (admins set up 2FA at first login)
  user create <name> [-role admin|viewer] [-valid 24h]
                                          create an account with a one-time temporary password
  user reset <recovery code> | -user <name>
                                          reset a locked-out account
  user list                               list all accounts
  user break-glass <name> on|off          mark the break-glass account
  user unblock <name>|<name|address>|-ip <address>
                                          lift a sign-in block (too many failed attempts)
  db selfheal [<cluster> auto|notify|off] show or set MariaDB self-healing
  healthcheck                             exit 0 when the server is healthy
  monproxy                                run a monitoring proxy (plugin monitoring)
  monproxy-bootstrap <dir>                write the NATS certificate and a one-time enrollment code for the proxy on this node
  update-script <image>                   print the update script for that image
  version                                 print the version`)
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}

func serve() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	if cfg.TrustProxyHeaders && len(cfg.TrustedProxies) == 0 {
		log.Warn("CF_TRUST_PROXY_HEADERS trusts X-Forwarded-For from every client; anyone who reaches this server directly can choose the address that throttling and the audit log see. Set CF_TRUSTED_PROXIES to the address of your reverse proxy.")
	}
	if v, _ := strconv.ParseBool(os.Getenv("CF_OIDC_ALLOW_HTTP")); v {
		oidc.AllowInsecureIssuer = true
		log.Warn("CF_OIDC_ALLOW_HTTP: an http:// SSO issuer is allowed; keys and tokens cross the network in clear text")
	}
	// Crashreporter: fouten en panics uit het log, en een
	// harde crash van de vorige keer, komen in Instellingen → Crashreporter.
	// Ook slog.Default (taken loggen hun panics daarmee) gaat erlangs.
	hostname, _ := os.Hostname()
	crash := crashreport.New(version, hostname, log)
	log = slog.New(crash.Handler(log.Handler()))
	slog.SetDefault(log)
	if err := crash.CaptureFatal(""); err != nil {
		log.Warn("crashreporter: cannot capture hard crashes", "err", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Incident 9/12: de database onbereikbaar bij de start (de node zat
	// achter een kapotte firewall) gaf exit 1 en daarna een panic. Nu
	// wacht de server en probeert hij opnieuw; zolang faalt de health, dus
	// keepalived geeft het VIP af.
	pool, err := openDBRetry(ctx, log, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	// HA 6/12, punt 2: laat de database alleen lezen toe (de meerderheid van
	// het eigen cluster is weg), dan start de server toch, leesbaar, en
	// wachten de migraties tot de primary terug is.
	roMon := store.NewReadOnlyMonitor(pool, log)
	roMon.Check(ctx)
	if roMon.ReadOnly() {
		log.Warn("the database is read-only: the server starts read-only; migrations follow once the primary is back")
		var migrating atomic.Bool
		roMon.OnWritable(func(context.Context) {
			if migrating.Swap(true) {
				return
			}
			// In the background, with the context of the server and new
			// attempts: a migration can take longer than one check, and the
			// database can turn read-only again in between.
			go func() {
				defer migrating.Store(false)
				wait := 5 * time.Second
				for attempt := 1; ; attempt++ {
					err := migrateRetry(ctx, log, pool)
					if err == nil {
						log.Info("migrations after read-only done")
						return
					}
					log.Error("migrations after read-only", "attempt", attempt, "err", err)
					if attempt >= 10 {
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(wait):
					}
					wait = min(wait*2, dbRetryMax)
				}
			}()
		})
	} else if err := migrateRetry(ctx, log, pool); err != nil {
		return err
	}
	go roMon.Run(ctx, 5*time.Second)
	crash.Attach(ctx, pool)

	q := store.New(pool)
	ev := events.NewWriter(q, log)
	plg := plugins.NewService(pool, ev, log)
	authSvc, err := auth.NewService(q, ev, cfg.SessionTTL)
	if err != nil {
		return err
	}
	authSvc.SetMaxAge(cfg.SessionMaxAge)
	// Whoever signed in while the database was read-only has a session in
	// memory; it moves to the database once that can write again.
	roMon.OnWritable(authSvc.StoreMemSessions)
	if n, err := q.CountUsers(ctx); err == nil && n == 0 {
		log.Warn("no users exist yet; create an admin with: clusterforge-server admin create -username <name>")
	}

	var box *secrets.Box
	if n, err := authSvc.HashCSRFTokens(ctx); err != nil {
		log.Warn("CSRF tokens of existing sessions", "err", err)
	} else if n > 0 {
		log.Info("CSRF tokens of existing sessions are now stored as hashes in the database", "count", n)
	}
	if cfg.MasterKey != nil {
		if box, err = secrets.New(cfg.MasterKey); err != nil {
			return err
		}
		// Security review CF-12: TOTP secrets are sealed with the master key;
		// the ones stored before are sealed once here.
		authSvc.SetBox(box)
		if n, err := authSvc.SealTOTPSecrets(ctx); err != nil {
			log.Warn("TOTP-geheimen versleutelen", "err", err)
		} else if n > 0 {
			log.Info("TOTP secrets encrypted with the master key", "count", n)
		}
	} else {
		log.Warn("CF_MASTER_KEY is not set; linking Proxmox needs a master key")
	}

	sealer := sealing.New(box)
	if err := sealer.Begin(ctx, pool); err != nil {
		log.Warn("preparing encryption of secrets in the database", "err", err)
	}

	eval := status.NewEvaluator(pool, ev, log)
	ingest := metrics.NewIngester(cfg.VictoriaMetricsURL, q, log)
	// In het eigen cluster (fase 45) schrijft de server ook naar
	// VictoriaMetrics op de andere nodes.
	ingest.SetMirrors(os.Getenv("CF_VICTORIAMETRICS_MIRRORS"))
	if !ingest.Enabled() {
		log.Warn("CF_VICTORIAMETRICS_URL is not set; agent metrics are not stored")
	}
	bus, err := agentbus.Start(ctx, cfg.NATSListen, pool, ev, log, agentbus.Hooks{
		Metrics: func(ctx context.Context, nodeID uuid.UUID, m protocol.Metrics) error {
			return ingest.Ingest(ctx, nodeID, m, time.Now())
		},
		Changed: eval.Kick,
		Sealer:  sealer,
	})
	if err != nil {
		return err
	}
	defer bus.Close()
	bus.SetFingerprintKey(box.Derive(secrets.PurposeFile))
	bus.SetMinProtocol(cfg.AgentMinProtocol)
	bus.SetJournalLogins(cfg.JournalLogins)
	hub := live.NewHub(pool, log)
	runner := jobs.NewRunner(pool, ev, log)
	runner.Paused = roMon.ReadOnly
	pve := proxmox.NewService(pool, ev, log, box, runner)
	pve.Changed = eval.Kick
	life := lifecycle.NewService(pool, ev, log, runner, bus)
	life.Changed = eval.Kick
	dep := deploy.NewService(pool, ev, log, runner, box, pve, bus)
	dep.Changed = eval.Kick
	dep.Diag = &noderun.Runner{Bus: bus, Offline: 10 * time.Second}
	// Kubernetes via de kube-brug van de agents; ook de controle kube_ready
	// na een uitrol.
	kub := kube.NewService(pool, bus, log)
	kub.EnableDrain(runner, ev)
	kub.Metrics, kub.Changed = ingest, eval.Kick
	dep.Kube = kub
	// Een node van een Kubernetes-cluster gaat eerst leeg voor onderhoud of
	// een herstart.
	life.Kube = kub
	// Een worker weghalen: leegmaken, de VM uit en weg, en de node uit
	// ClusterForge.
	kinv := inventory.NewService(pool, ev)
	kinv.Disconnect = bus.Disconnect
	kn := kubenodes.NewService(pool, ev, runner, kub, pve, kinv, dep)
	// De MariaDB- en PostgreSQL-servers op de nodes, via agentprotocol 9.
	dbs := databases.NewService(pool, bus, log)
	dbs.Events = ev
	// De cronjobs en timers op de nodes, via agentprotocol 16.
	crons := cronjobs.NewService(pool, bus, ev, log)
	bus.SetCronRuns(crons.HandleRuns)
	// Missed runs (plugin takenbewaking): a task that did not start on time
	// opens an incident, like one that failed.
	crons.Missed = func() bool { return plg.Enabled(cronjobs.MissedPlugin) }
	// Zelfherstel: elke minuut heal inspect op elke node met een
	// databaseserver, via agentprotocol 22.
	hl := heal.NewService(pool, bus, dbs.Overview, log)
	hl.EnableRun(runner, ev)
	hl.Changed = func() { eval.Kick(); dbs.Kick() }
	// Agents bijwerken: met de knop, en vanzelf na een serverupdate.
	upg := agentupgrade.NewService(pool, ev, log, runner, bus, cfg.AgentDir, version)
	// Ondertekende agents (14/12): één keer bij de start nakijken.
	switch m, err := agentdist.VerifyDir(cfg.AgentDir, cfg.AgentPubKey); {
	case err == nil:
		upg.Signed = &m
		log.Info("agents ondertekend, handtekening klopt", "version", m.Version, "protocol", m.Protocol, "binaries", len(m.SHA256))
	case errors.Is(err, agentdist.ErrUnsigned):
		log.Warn("agents are not signed: install.sh only checks the sha256 (see docs: Signed agents)")
	default:
		upg.SignErr = err
		log.Error("agent signature does NOT match; agent updates are off", "err", err)
	}
	upg.Changed = eval.Kick
	// Tussenfase: het adres voor agents en agents omzetten (protocol 47).
	acf := agentconf.NewService(pool, ev, log, runner, bus)
	acf.Advertise, acf.HTTPPort, acf.NATSPort = cfg.NATSAdvertise, agentconf.PortOf(cfg.Listen, 8080), bus.Port()
	acf.HTTPLoopback = cfg.HTTPBindLoopback()
	if cfg.TLSListen != "" {
		acf.TLSPort, acf.Pin = agentconf.PortOf(cfg.TLSListen, 8443), bus.WebPin()
	}
	acf.Changed = eval.Kick
	dep.PinFor = acf.PinFor
	// Bug 8/12: een agent achter de publieke naam haalt de nieuwe agent
	// eerst via het interne adres.
	upg.URLFix = acf
	// Versie latest van een template (vaultx, homepage, ...) wordt bij de
	// uitrol de nieuwste release van zijn repo bij jbogaert-labs.
	gh := templates.NewGitHubReleases()
	templates.Releases = gh
	// A release tag that moved upstream is confirmed before it is built
	// (security review CF-31).
	templates.Commits = gh
	// Fase 45: ClusterForge werkt zichzelf bij vanuit de webinterface en
	// verhuist naar een eigen cluster (template clusterforge).
	self := selfhost.NewService(pool, ev, log, runner, bus, bus, box, acf)
	self.PinFor = acf.PinFor
	self.Web = bus
	self.Version, self.Image, self.Cluster, self.Advertise = version, os.Getenv("CF_IMAGE"), os.Getenv("CF_SELF_CLUSTER"), cfg.NATSAdvertise
	self.MasterKey, self.VMURL = cfg.MasterKey, cfg.VictoriaMetricsURL
	self.LoadSettings()
	// Instellingen → Over & updates (plugin over-updates).
	abt := about.NewService(pool, ev, log, buildInfo())
	abt.Build.Image = self.CurrentImage()
	abt.Self = self
	// Settings → House style: accent colour, logo and background.
	brd := branding.NewService(pool, ev, log)
	loc := locale.NewService(pool)
	go loc.Watch(ctx)
	go self.WatchSchema(ctx, 2*time.Minute)
	go self.WatchStandbys(ctx, 2*time.Minute, roMon.ReadOnly)
	// Fase 10: pakketten en Docker bijwerken, en eigen commando's draaien.
	upd := updates.NewService(pool, ev, runner, bus)
	upd.SelfCluster = os.Getenv("CF_SELF_CLUSTER")
	cmds := commands.NewService(pool, ev, runner, bus, upd)
	cmds.SelfCluster = os.Getenv("CF_SELF_CLUSTER")
	// Fase 14: CrowdSec op de nodes, via agentprotocol 28 en runs.
	brake := autobrake.New(pool, ev)
	csec := crowdsec.NewService(pool, ev, runner, bus, log)
	csec.Brake = brake
	csec.Box = box
	// Fase 41: schijfbewaking en veilig opruimen, via scripttaken.
	dsk := diskwatch.NewService(pool, ev, runner, bus, log)
	// Fase 46: automatisch onderhoud door de agents (schijf en databases),
	// per cluster rolling met het clusterslot, via scripttaken.
	upk := upkeep.NewService(pool, ev, runner, bus, log)
	upk.Nodes, upk.Disk, upk.DB = upd.Overview, dsk.Full, dbs.Overview
	// Zabbix-agents: zabbix-agent2 met een eigen PSK per node, via runs en de Zabbix API.
	zba := zabbixagent.NewService(pool, ev, runner, bus, log)
	zbm := zabbixmon.NewService(pool, ev, zba, log)
	zba.Box = box
	zbp := zabbixpacks.NewService(pool, ev, runner, bus, zba, log)
	// ClusterForge Monitoring (plugin clusterforge-monitoring, plan 20/12).
	mon := monitor.NewService(pool, ev, log)
	mon.SetSealer(sealer)
	mon.SetConn(bus.Conn())
	mon.SetBusHealth(bus.Healthy)
	mon.SetVersion(version)
	mon.SetEnabled(func() bool { return plg.Enabled(monitor.Plugin) })
	mon.SetZabbixInUse(func() bool {
		_, _, configured := zbm.Current()
		return plg.Enabled("zabbix") && configured
	})
	mon.SetMetrics(metrics.NewClient(cfg.VictoriaMetricsURL))
	// Item values go to VictoriaMetrics for graphs; hourly trends to a
	// second VictoriaMetrics that keeps two years (CF_MON_TRENDS_URL).
	mon.SetValueWriter(ingest.Write)
	trendIngest := metrics.NewIngester(os.Getenv("CF_MON_TRENDS_URL"), nil, log)
	trendIngest.SetMirrors(os.Getenv("CF_MON_TRENDS_MIRRORS"))
	if trendIngest.Enabled() {
		mon.SetTrends(trendIngest.Write, metrics.NewClient(os.Getenv("CF_MON_TRENDS_URL")))
	}
	if err := mon.LoadProxyToken(ctx); err != nil {
		log.Warn("monitoring: reading the proxy token failed; proxies cannot connect", "err", err)
	}
	bus.SetProxyAuth(mon.ProxyAuth)
	bus.SetProxyKeyAuth(mon.ProxyKeyAuth)
	bus.SetProxyKeyed(mon.KeyedProxies)
	bus.SetProxyEnrollAuth(mon.ProxyEnrollAuth)
	mon.SetDisconnectKey(bus.Disconnect)
	mon.SetDisconnectShared(bus.DisconnectSharedProxies)
	// Fase 21: Docker-stacks via agentprotocol 33 en runs.
	stk := stacks.NewService(pool, ev, runner, bus, log)
	stk.Box = box
	stk.Syncs = crons
	// Fase 23: logs lezen via agentprotocol 34.
	lgs := logs.NewService(pool, ev, bus, log)
	// Fase 16: ufw op de nodes, via agentprotocol 30.
	fw := firewall.NewService(pool, ev, runner, bus, log)
	fw.Brake = brake
	// Pentest 13/12: poorten met de bron "param:<naam>" (mynetworks van de
	// Postfix-relay, web_toegang van Zabbix) volgen die parameter.
	fw.Params = func(ctx context.Context, cluster uuid.UUID) (map[string]any, error) {
		d, err := dep.Desired(ctx, cluster)
		if err != nil {
			return nil, err
		}
		c, err := d.Context()
		if err != nil {
			return nil, err
		}
		return c.Params, nil
	}
	// Fase 25: het beveiligingsoverzicht (SOC) over CrowdSec, de firewall
	// en de logins heen; elk kwartier een momentopname voor de trend.
	socs := soc.NewService(pool, log)
	// Fase 27: kwetsbaarheden (Debian Security Tracker, CISA KEV) via agentprotocol 40.
	secs := security.NewService(pool, ev, bus, log)
	secs.SelfCluster = os.Getenv("CF_SELF_CLUSTER")
	// Een eigen spiegel van de feeds, bijvoorbeeld als de server niet zelf naar buiten mag.
	if u := os.Getenv("CF_SECURITY_DEBIAN_URL"); u != "" {
		secs.DebianURL = u
	}
	if u := os.Getenv("CF_SECURITY_KEV_URL"); u != "" {
		secs.KEVURL = u
	}
	// Het SOC telt de kwetsbaarheden en de verharding mee.
	socs.Vulns = secs.SOCVulns
	// Fase 33: wat Zabbix ziet, in de dekking en "Nu belangrijk".
	socs.Zabbix = zbm.SOC
	// Fase 17: de agent op de Proxmox-hosts (pct, qm, pveam), via
	// agentprotocol 32; een uitrol maakt er nieuwe CT's mee.
	pvh := pvehost.NewService(pool, ev, log, runner, bus, agents.NewService(pool, ev, bus))
	pvh.PinFor = acf.PinFor
	// Docker zoals Portainer (fase 28): lezen en wijzigen via de agent.
	dkr := dockerhost.NewService(pool, ev, log, runner, bus)
	dkr.StraysOn = func() bool { return plg.Enabled("losse-containers") }
	upd.Containers = dkr.Running
	pvh.Sync = pve
	pvh.AgentSHA256 = func() map[string]string { return upg.Offer().SHA256 }
	pvh.Box = box
	// Fase 32: Proxmox Backup Server via de agent (protocol 49).
	pbsSvc := pbs.NewService(pool, ev, log, runner, bus)
	pbsSvc.Box, pbsSvc.Hosts = box, pvh
	mon.SetProxmoxAPI(pve.GetRaw)
	mon.SetPBS(func(ctx context.Context, node uuid.UUID) (monitor.PBSStatus, error) {
		o, err := pbsSvc.Overview(ctx, node)
		if err != nil {
			return monitor.PBSStatus{}, err
		}
		st := monitor.PBSStatus{Datastores: map[string]monitor.PBSDatastore{}, FailedTasks: len(o.Failed)}
		for _, d := range o.Datastores {
			st.Datastores[d.Store] = monitor.PBSDatastore{Used: d.Used, Total: d.Total, FullAt: d.EstimatedFull}
		}
		return st, nil
	})
	opnSvc := opnsense.NewService(pool, ev, log, runner, bus)
	// Monitoring reads the local API of the firewalls through their agent.
	mon.SetOPNsenseAPI(func(ctx context.Context, node uuid.UUID, path string) (json.RawMessage, error) {
		return opnSvc.Get(ctx, node, path, true)
	})
	tnSvc := truenas.NewService(pool, ev, log, runner, bus)
	mon.SetTrueNAS(func(node uuid.UUID) (monitor.TrueNASStatus, bool) {
		if !plg.Enabled("truenas") {
			return monitor.TrueNASStatus{}, false
		}
		for _, sum := range tnSvc.Cached() {
			if sum.Server.NodeID != node {
				continue
			}
			st := monitor.TrueNASStatus{At: sum.At, Error: sum.Error}
			for _, w := range sum.Warnings {
				st.Warnings = append(st.Warnings, monitor.TrueNASWarning{ID: w.ID, Name: w.Name, Text: w.Text, Critical: w.Level == "critical"})
			}
			return st, true
		}
		return monitor.TrueNASStatus{}, false
	})
	aivSvc := aiverslag.NewService(pool, ev, log, runner, bus)
	aivSvc.Version = version
	// Plugin ai: de AI-assistent en de AI-scan met het lokale
	// model op de AI-machine, standaard uit. ClusterForge hangt er nooit
	// van af: zonder de plugin draait er niets van.
	aiSvc := aiops.NewService(pool, ev, log)
	// Plugin ollama-toegang: de media-nodes (en met de plugin ai
	// ClusterForge zelf) mogen naar de Ollama-poort, de rest niet. Ollama
	// zelf beheert ClusterForge niet.
	oac := ollamaaccess.NewService(pool, fw, ev, log)
	oac.AIOn = func() bool { return plg.Enabled("ai") }
	oac.AIURL = func(ctx context.Context) string {
		st, err := aiSvc.Settings(ctx)
		if err != nil {
			return ""
		}
		return st.OllamaURL
	}
	oac.Self = func(ctx context.Context) []string {
		return ollamaaccess.SelfAddrs(ctx, pool, cfg.NATSAdvertise, os.Getenv("CF_SELF_CLUSTER"))
	}
	oac.Enabled = func() bool { return plg.Enabled("ollama-toegang") }
	pub := publish.NewService(pool, ev, log, runner, bus, box)
	// Meldingen van ClusterForge zelf: incidenten, mislukte acties en
	// certificaten naar ntfy, Discord, Slack, Telegram of een webhook.
	ntf := notify.NewService(pool, ev, log)
	// Archief van het logboek: oude maanden gecomprimeerd, standaard uit.
	arch := eventarchive.NewService(pool, ev, log)
	jret := jobs.NewRetention(pool, ev, log)
	// Backlog 75: hashketen over het logboek.
	seal := eventseal.NewService(pool, log)
	ntf.Box = box
	ntf.Muted = func(action string) bool { return plg.Off(plugins.EventOwner(action)) }
	// Dead man's switch of the monitoring, on the ntfy channels.
	mon.SetHeartbeat(ntf.Heartbeat, ntf.CancelHeartbeat)
	ntf.Certs = func(ctx context.Context) ([]notify.CertAlert, error) {
		src, err := certs.Read(ctx, store.New(pool), pub)
		if err != nil {
			return nil, err
		}
		var out []notify.CertAlert
		for _, it := range certs.Build(src, time.Now()).Items {
			if it.Status == certs.StatusExpired || it.Status == certs.StatusUrgent {
				out = append(out, notify.CertAlert{Name: it.Name, Where: it.Where, Days: it.Days})
			}
		}
		return out, nil
	}
	mon.SetCerts(func(ctx context.Context) ([]monitor.CertInfo, error) {
		src, err := certs.Read(ctx, store.New(pool), pub)
		if err != nil {
			return nil, err
		}
		var out []monitor.CertInfo
		for _, it := range certs.Build(src, time.Now()).Items {
			out = append(out, monitor.CertInfo{Name: it.Name, DNSNames: it.DNSNames, NodeID: it.NodeID, Days: it.Days, Known: it.NotAfter != nil})
		}
		return out, nil
	})
	// Agent items: Zabbix keys and UserParameters read by the agents.
	mon.SetZabbixAPI(func(ctx context.Context) (monitor.ZabbixCaller, error) {
		c, _, err := zba.APIClient(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	})
	mon.SetAgentItems(func(ctx context.Context, node uuid.UUID, req protocol.ItemsRequest) (protocol.ItemsResponse, error) {
		r, err := bus.Items(ctx, node, req)
		if errors.Is(err, agentbus.ErrAgentOffline) {
			return r, monitor.ErrAgentUnreachable
		}
		return r, err
	})
	// Outside watch: nodes outside ClusterForge that raise the alarm
	// themselves when ClusterForge is down.
	mon.SetWatch(func(ctx context.Context, node uuid.UUID, req protocol.WatchRequest) (protocol.WatchResponse, error) {
		r, err := bus.Watch(ctx, node, req)
		if errors.Is(err, agentbus.ErrAgentOffline) {
			return r, monitor.ErrAgentUnreachable
		}
		return r, err
	}, ntf.WatchMessages, os.Getenv("CF_SELF_CLUSTER"))
	// Stored logs (plugin monitoring-logs): the agents read the lines.
	mon.SetLogReader(func(ctx context.Context, node uuid.UUID, src protocol.LogSource, f protocol.LogFilter) ([]protocol.LogEntry, error) {
		r, err := bus.Logs(ctx, node, protocol.LogsRequest{Op: protocol.LogsOpRead, Source: src, Filter: f})
		if err != nil {
			return nil, err
		}
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Entries, nil
	})
	// Network discovery (plugin network-discovery): the neighbours of the
	// OPNsense firewalls.
	mon.SetNeighbours(func(ctx context.Context) ([]monitor.NetSet, error) {
		sets, err := opnSvc.Neighbours(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]monitor.NetSet, 0, len(sets))
		for _, s := range sets {
			ns := monitor.NetSet{Firewall: s.Firewall, NodeID: s.NodeID, Own: s.Own, Error: s.Error}
			for _, n := range s.Nets {
				ns.Nets = append(ns.Nets, monitor.NetNet{Interface: n.Interface, Descr: n.Descr, VLAN: n.VLAN, CIDR: n.CIDR})
			}
			for _, d := range s.Devices {
				ns.Devices = append(ns.Devices, monitor.NetSeen{MAC: d.MAC, IP: d.IP, Interface: d.Interface, Vendor: d.Vendor,
					Hostname: d.Hostname, Source: d.Source, Permanent: d.Permanent})
			}
			out = append(out, ns)
		}
		return out, nil
	})
	// Dienst plat (testronde 30/11): kritieke push als een cluster plat
	// ligt of een container met onboot=1 een kwartier uit staat.
	// Backlog 32: een Authentik-outpost die zich niet meldt, is ook een
	// dienst die plat ligt (inloggen via die outpost werkt niet).
	ntf.Down = notify.CombineDown(notify.ServiceDown(store.New(pool), time.Now), func(ctx context.Context) ([]notify.DownAlert, error) {
		dead, err := pub.DeadOutposts(ctx)
		out := make([]notify.DownAlert, 0, len(dead))
		for _, d := range dead {
			out = append(out, notify.DownAlert{Key: "ak-outpost:" + d.PK, Title: "Authentik-outpost " + d.Name,
				Body: "De outpost meldt zich niet meer bij Authentik; inloggen via die outpost werkt niet.", Path: "/publicatie/authentik"})
		}
		return out, err
	})
	// Spelmodus (testronde 30/11, punt 13): herinnering als de tijd om is.
	ntf.Due = pvh.GameModeReminders
	upd.Snaps = pvehost.UpdateSnapshots{S: pvh}
	// Remedies from a monitoring trigger: a task with a snapshot of the
	// guest first, the same kind as before an update.
	mon.SetRemedies(runner, bus, func(ctx context.Context, l noderun.Log, node, job uuid.UUID) (string, bool, error) {
		name := updates.SnapshotName(time.Now())
		_, ok, err := pvehost.UpdateSnapshots{S: pvh}.Take(ctx, l, node, job, name)
		return name, ok, err
	})
	capa := capacity.NewService(pool, log)
	// Backlog 27: het logboek doorsturen naar syslog.
	sfw := syslogfwd.NewService(pool, audit.NewService(q), ev, log)
	// Backlog 30: de backends van HAProxy bewaken (alleen lezen).
	hap := haproxymon.NewService(pool, &noderun.Runner{Bus: bus}, log)
	pub.Sync = crons
	pub.Run = &noderun.Runner{Bus: bus}
	// Extern publiceren via Cloudflare (plugin cloudflare, 13/12): WAN
	// 80/443 komt alleen nog van Cloudflare. Publiceren maakt eerst het
	// proxied record; NPM krijgt de real_ip (CF-Connecting-IP); CrowdSec
	// bant op de NPM-nodes nooit een adres van Cloudflare.
	cfl := cloudflare.NewService(pool, ev, log, box, &noderun.Runner{Bus: bus})
	cfl.Enabled = func() bool { return plg.Enabled(cloudflare.Plugin) }
	pub.DNS = cfl
	csec.ExtraWhitelist = func(ctx context.Context, n crowdsec.Node) []string { return cfl.Whitelist(ctx, n.NodeID) }
	// Zone optimisation (plugin zone-optimalisatie): read the zone's security
	// settings, apply per item after approval, revert and verify publicly.
	zop := zoneopt.NewService(pool, ev, log, box)
	zop.Enabled = func() bool { return plg.Enabled(zoneopt.Plugin) }
	csec.IsNPM = cfl.IsNPMNode
	pub.Edge = func(ctx context.Context) (bool, string) {
		if !plg.Enabled("crowdsec") {
			return false, "plugin"
		}
		return csec.EdgeReady(ctx)
	}
	// LookForge pulls website files from approved directories (plugin
	// lookforge).
	lkf := lookforge.NewService(pool, ev, log, bus)
	lkf.Enabled = func() bool { return plg.Enabled(lookforge.Plugin) }
	// Fase 48: een losse installatie vervangen door een cluster en de oude
	// later opruimen.
	rpl := replace.NewService(pool, ev, log, runner, &noderun.Runner{Bus: bus})
	rpl.Pub, rpl.PVE = pub, pvh
	// Testlijst 3, N30: de Postfix-relays volgen en testmails sturen.
	mrl := mailrelay.NewService(pool, ev, log, runner, &noderun.Runner{Bus: bus})
	mrl.Specs, mrl.Notify = dep, ntf
	// Centrale meldingen (plugin centrale-meldingen, 8/12): kanaal per app,
	// probleem-ID met Opgelost, prioriteitentabel, mailvangnet, ntfy
	// bewaken en Zabbix zonder overlap.
	mcs := meldcentrum.NewService(pool, ev, log)
	mcs.Relay, mcs.Zabbix, mcs.Notify = mrl, zbm, ntf
	mcs.ZabbixOn = func() bool { return plg.Enabled("zabbix") }
	ntf.SetCentral(mcs, func() bool { return plg.Enabled(meldcentrum.Plugin) })
	// One list of problems (plugin kernproblemen): what ClusterForge
	// itself alerts about is a problem in the list of the monitoring too.
	mon.SetCore(kernproblemen.Source{Alerts: ntf, Central: func() bool { return plg.Enabled(meldcentrum.Plugin) }},
		func() bool { return plg.Enabled(kernproblemen.Plugin) })
	// Cause above consequence (plugin oorzaakgevolg): one problem for an
	// outage, and what follows from it hangs below that one.
	mon.SetCauses(func() bool { return plg.Enabled(monitor.CausePlugin) })
	// Monitoring in the cluster template: the monitoring templates a cluster
	// template names are linked to every cluster rolled out from it, and
	// the database template to every cluster with a database.
	mon.SetClusterTemplates(func() bool { return plg.Enabled(monitor.TemplatePlugin) }, templates.BuiltinRegistry().MonitoringOf)
	// A website check for every publication: each name of a proxy host
	// that ClusterForge manages in NPM gets a host with the website template.
	mon.SetPublications(func() bool { return plg.Enabled(monitor.PublicationPlugin) }, func(ctx context.Context) ([]monitor.Publication, error) {
		names, err := pub.PublishedNames(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]monitor.Publication, len(names))
		for i, n := range names {
			out[i] = monitor.Publication{Domain: n.Domain, HTTPS: n.HTTPS, Guarded: n.Guarded, Known: n.Known, On: n.On}
		}
		return out, nil
	})
	// The weekly drill of the alert chain: a drill problem that goes the way
	// of a real one and that someone has to acknowledge.
	mon.SetDrill(func() bool { return plg.Enabled(monitor.DrillPlugin) })
	// Buttons in the notification (plugin meldknoppen): acknowledge a
	// problem, keep its reminders quiet for an hour or start its remedy,
	// from the phone. The key of a button is signed with a key derived
	// from the master key; without a master key there are no buttons.
	btn := meldknoppen.New(pool, box.Derive(meldknoppen.Purpose), mon, log)
	btn.On = func() bool { return plg.Enabled(meldknoppen.Plugin) }
	btn.Core = func() bool { return plg.Enabled(kernproblemen.Plugin) }
	btn.Link = func(ctx context.Context) string {
		st, err := ntf.Settings(ctx)
		if err != nil {
			return ""
		}
		return st.Rules.Link
	}
	ntf.Buttons = btn.Buttons
	// The last change in the alert (plugin meldcontext): an alert about a
	// problem names what changed shortly before on its node or cluster, and
	// the runbook of the cluster.
	mctx := meldcontext.New(pool, log)
	mctx.On = func() bool { return plg.Enabled(meldcontext.Plugin) }
	ntf.Context = mctx.Lines
	ntf.Mailer = mcs.MailTo
	// Bugs 7/12 punt 2: ZFS-instellingen van de Proxmox-hosts (plugin zfs).
	zfs := zfstune.NewService(pool, ev, log, &noderun.Runner{Bus: bus}, pvh)
	zfsOps := zfsops.NewService(ev, log, &noderun.Runner{Bus: bus}, pvh)
	// Bug 8/12: Docker-subnetten buiten 192.168 (plugin docker-subnetten);
	// Docker herstart buiten het updatevenster alleen als het veilig is.
	dnet := dockernet.NewService(ev, log, &noderun.Runner{Bus: bus}, dkr, func(ctx context.Context, h dockerhost.Host) planner.Window {
		return upd.WindowFor(ctx, h.ClusterID, h.Environment)
	})
	dnet.Pool = pool
	// Kapotte bestanden in SeaweedFS (plugin seaweed-controle):
	// wekelijks een read-only volume.fsck en het journal van weed mount.
	swc := seaweedcheck.NewService(pool, ev, log, &noderun.Runner{Bus: bus})
	// ModLab op één host (plugin modlab): de geheimen van de
	// .env versleuteld, als secrets.env op de host.
	mlab := modlab.NewService(pool, ev, log, box, bus)
	// Lokale AI op één host (plugin lokale-ai): de geheimen,
	// in /etc/lokale-ai.env via lokale-ai-ctl.sh.
	lai := lokaleai.NewService(pool, ev, log, box, bus)
	// VIP van buiten bereikbaar (plugin vip-bereik, incident 13/12): GARP
	// vanaf de houder als het VIP intern wel en extern niet antwoordt.
	vrb := vipreach.NewService(pool, ev, log, &noderun.Runner{Bus: bus})
	// Firewall-vereisten per rol op OPNsense (plugin firewallvereisten, 7/12).
	nrq := netreqs.NewService(pool, ev, opnSvc, nil, log)
	// Config-back-up van nodes en OPNsense (plugin configbackup, 8/12).
	cfb := configbackup.NewService(pool, ev, bus, box, log)
	cfb.UseJobs(runner)
	opnSvc.Box = box
	dep.Hosts = pvh
	// Een database als onderdeel van een cluster: MariaDB Galera op de
	// nodes die er al zijn, met het geheugengebruik uit VictoriaMetrics in
	// het plan.
	cmps := components.NewService(pool, ev, log, runner, bus, dep)
	cmps.Changed = eval.Kick
	mon.SetDBDumps(func(ctx context.Context) ([]monitor.DBDump, error) {
		list, err := cmps.DatabaseBackups(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]monitor.DBDump, 0, len(list))
		for _, b := range list {
			d := monitor.DBDump{ClusterID: b.ClusterID, Database: b.Database, Off: b.Freshness == components.DumpOff, Stale: b.Freshness == components.DumpStale, Failed: b.Failed != nil}
			if b.Latest != nil {
				d.Latest = &b.Latest.StartedAt
			}
			out = append(out, d)
		}
		return out, nil
	})
	cmps.DBChanged = dbs.Kick
	// Een replica van Patroni die niet repliceert: eerst een back-up op de
	// primary, dan opnieuw opbouwen, dan een melding (opdracht 7/12).
	dbs.Reinit = cmps.AutoReinit
	// Een database verhuizen begint bij een server onder Databases.
	cmps.Overview = dbs.Overview
	memory := metrics.NewClient(cfg.VictoriaMetricsURL)
	if memory.Enabled() {
		// Backlog 23: geheugentrend van de Proxmox-hosts.
		capa.Mem = capacity.VMMemPeaks(memory.DailyPeak)
		// Backlog 34: CPU-trend.
		capa.CPU = capacity.VMCPUPeaks(memory.DailyPeak)
	}
	cmps.Memory = func(ctx context.Context) (map[uuid.UUID]float64, error) { return memory.MemoryP95(ctx, time.Now()) }
	runner.OnFinished(components.Kind, func(context.Context, store.Job) { dbs.Kick() })
	// Onderhoud en herstarten van een node met een database: eerst
	// overschakelen, daarna wachten tot de node weer meedoet.
	life.DB = cmps
	// Fase 15: de failover van de master schakelt bij Patroni eerst over.
	upd.DB = cmps
	secu := secupdates.NewService(pool, upd, ev)
	kn.Changed = eval.Kick
	// Zelf samengestelde clusters (fase 9) staan als template in de
	// database; ze komen in het register voor de controle hieronder.
	if err := recipes.NewService(pool, ev).LoadBlueprints(ctx); err != nil {
		log.Error("loading composed templates failed", "err", err)
	}
	// Een cluster rendert alleen met de templateversie waarmee het is
	// uitgerold; zit die niet in deze binary, dan moet de beheerder dat weten.
	if missing, err := dep.MissingTemplates(ctx); err != nil {
		log.Error("checking template versions failed", "err", err)
	} else {
		for _, m := range missing {
			log.Error("template version missing in this server; roll the server back to a version that knows it", "cluster", m)
		}
	}
	bk := backups.NewService(pool, ev, log, pve)
	bk.SandboxStorage, bk.BootTimeout, bk.Window = cfg.SandboxStorage, cfg.SandboxBootTimeout, cfg.TestWindow
	bk.Running = dep.Running
	bk.EnableVerify(runner, bus)
	drf := drift.NewService(pool, ev, log, bus, dep, box.Derive(secrets.PurposeFile))
	drf.Interval = cfg.DriftInterval
	drf.Components = cmps
	// Na een uitrol, een node- of VM-actie meteen opnieuw kijken; na een
	// rampoefening in elk cluster dat ze raakte.
	recheck := func(ctx context.Context, j store.Job) {
		switch {
		case j.NodeID != nil:
			drf.KickNode(*j.NodeID)
		case j.ClusterID != nil:
			for _, id := range append([]uuid.UUID{*j.ClusterID}, j.SlotClusters...) {
				if err := drf.Kick(ctx, &id); err != nil {
					log.Warn("scheduling a drift check after a task failed", "job", j.ID, "err", err)
				}
			}
		}
	}
	fo := failover.NewService(pool, ev, log, runner, bus)
	fo.Changed = eval.Kick
	fo.Proxmox, fo.Window, fo.DB = pve, cfg.TestWindow, cmps
	// De assistent; zonder masterkey kan hij niet aan en zeggen de
	// instellingen waarom.
	asst := assistant.NewService(pool, ev, log, box)
	// Fase 15: release notes voor Fix voorstellen, en na een mislukte
	// automatische Docker-update vanzelf een voorstel.
	upd.Notes = &updates.Sources{}
	upd.Assist = upd.AutoFix(asst)
	// De health score rekent elke minuut; de planner legt elke dag een
	// momentopname vast voor de trend.
	rsk := risk.NewService(pool, ev, log, metrics.NewClient(cfg.VictoriaMetricsURL), bk)
	// Het rapport Herstelbaarheid; de planner bewaart elke eerste van de
	// maand dat van de maand ervoor.
	rep := reports.NewService(pool, log)
	rep.Backups, rep.Risk = bk, rsk
	// Geplande failovertests, back-upcontroles en DR-repetities; als een
	// test klaar is en het testslot vrijkomt, kijkt de planner meteen of er
	// een wacht.
	var dis *disaster.Service
	sched := planner.NewScheduler(pool, log,
		planner.Task{Name: "failovertests", Tick: fo.RunScheduled},
		planner.Task{Name: "automatisch bijwerken", Tick: upd.AutoTick},
		planner.Task{Name: "automatisch onderhoud", Tick: upk.Tick},
		planner.Task{Name: "back-upcontroles", Tick: bk.RunScheduled},
		planner.Task{Name: "DR-repetities", Tick: func(ctx context.Context, now time.Time) error { return dis.RunScheduled(ctx, now) }},
		planner.Task{Name: "journaal opruimen", Tick: journal.NewPruner(q).Tick},
		planner.Task{Name: "gesprekken opruimen", Tick: asst.Prune},
		planner.Task{Name: "incidenten automatisch analyseren", Tick: asst.AutoAnalyze},
		planner.Task{Name: "health score vastleggen", Tick: func(ctx context.Context, now time.Time) error { return rsk.Snapshot(ctx, now) }},
		planner.Task{Name: "rapport Herstelbaarheid bewaren", Tick: rep.Save})
	sched.Paused = roMon.ReadOnly
	// Rampoefeningen in lab en test; de wat-als voorspelt, de meting kijkt
	// of het klopte.
	dis = disaster.NewService(pool, ev, log, runner, bus)
	dis.Changed, dis.Probes = eval.Kick, fo.ProbeFor
	dis.Proxmox, dis.World = pve, rsk.World
	// De DR-repetitie draait als back-upcontrole van een heel cluster, ook
	// gepland in het testvenster.
	dis.Backups, dis.Window = bk, cfg.TestWindow
	for _, kind := range []string{failover.KindTest, backups.KindVerify, disaster.KindRun, backups.KindRehearsal} {
		runner.OnFinished(kind, func(context.Context, store.Job) { sched.Kick() })
	}
	ro := rollout.NewService(pool, ev, log, runner, bus, dep, drf)
	ro.Changed = eval.Kick
	ro.PVE = pvh
	ro.Snaps = pvehost.UpdateSnapshots{S: pvh}
	// Plugin veiligheidskopie: Dump vooraf maakt de dumps van
	// de databases van het cluster.
	ro.Dumps = cmps
	pcs := precopy.NewService(pool, log)
	pcs.DeleteSnapshot = pvh.DeleteUpdateSnapshot
	// Syncs die de template vraagt (fase 11, zoals Nginx Proxy Manager):
	// na een gelukte uitrol of wijziging als beheerde cronjob.
	templateSyncs := func(ctx context.Context, j store.Job) {
		if j.ClusterID == nil || j.Status != store.JobStatusSucceeded {
			return
		}
		syncs, err := dep.TemplateSyncs(ctx, *j.ClusterID)
		if err != nil {
			log.Error("reading the template syncs failed", "cluster", *j.ClusterID, "err", err)
			return
		}
		ts := make([]cronjobs.TemplateSync, len(syncs))
		for i, sy := range syncs {
			ts[i] = cronjobs.TemplateSync{Name: sy.Name, Schedule: sy.Schedule, Source: sy.Source, Target: sy.Target, Before: sy.Before,
				Delete: sy.Delete, Exclude: sy.Exclude, Alert: sy.Alert, TimeoutSeconds: sy.TimeoutSeconds}
		}
		crons.EnsureTemplateSyncs(ctx, *j.ClusterID, ts)
	}
	dep.OnFinished(templateSyncs)
	ro.OnFinished(templateSyncs)
	// Een node die een nieuwe k3s krijgt, gaat eerst leeg.
	ro.Kube = kub
	for _, kind := range []string{deploy.Kind, lifecycle.KindNodeAction, proxmox.KindVMAction, failover.KindTest, failover.KindRestore,
		disaster.KindRun, disaster.KindRestore, components.Kind} {
		runner.OnFinished(kind, recheck)
	}
	// De status en impact van de diensten, en daarna de incidenten, rekenen
	// na elke ronde van de evaluator, na diens commit.
	dps := deps.NewService(pool, ev, log)
	// De wat-als en de SPOF's lezen de infrastructuur uit de Proxmox-sync en
	// de afhankelijkheden.
	tp := topo.NewService(pool, ev, log, cfg.NATSAdvertise)
	// Verbindingen naar NATS en de webinterface worden nooit een
	// afhankelijkheid.
	dps.Self = func(ctx context.Context) deps.Skip {
		urls, _ := q.ListGitServerURLs(ctx)
		return deps.SelfSkip(tp.OwnIPs(ctx), deps.Ports(append([]string{cfg.Listen, cfg.NATSListen, cfg.NATSAdvertise}, urls...)...))
	}
	rsk.Topo, rsk.Deps = tp, dps
	// De wat-als kent de meerderheid van Galera en etcd.
	rsk.DB = cmps
	det := incidents.NewDetector(pool, ev, log)
	eval.After = func(ctx context.Context) error {
		return errors.Join(dps.Evaluate(ctx), det.Detect(ctx))
	}
	// What Broke rekent de oorzaak van elk incident, meteen als de detector
	// iets veranderde en daarna elke 30 s tot een uur na het einde.
	analyzer := whatbroke.NewAnalyzer(pool, metrics.NewClient(cfg.VictoriaMetricsURL), log)
	// De health score rekent ook meteen als een incident opende,
	// veranderde of sloot.
	det.Changed = func() {
		analyzer.Kick()
		rsk.Kick()
	}
	// GitOps leest de gekoppelde repository elke minuut; na een uitrol of
	// toepassing kijkt het meteen of een plan verouderd is.
	git := gitops.NewService(pool, ev, log, box, dep, ro)
	git.PreCopy = pcs.ForApply(func() bool { return plg.Enabled(precopy.Plugin) })
	// Een nieuwe versie van een samengesteld cluster met alleen een extra
	// DATABASE verandert op geen node iets; de instructies lopen dan toch.
	git.Applied = cmps.RecipeDatabaseFor
	git.DefaultServerURL = func(ctx context.Context) string {
		e, err := acf.Endpoints(ctx, "")
		if err != nil {
			return ""
		}
		return e.ServerURL
	}
	for _, kind := range []string{deploy.Kind, rollout.Kind} {
		runner.OnFinished(kind, func(context.Context, store.Job) { git.Kick(false) })
	}
	// De documentatie schrijft zichzelf opnieuw tien minuten na een
	// wijziging en elke nacht.
	dcs := docs.NewService(pool, log)
	dcs.Deploy, dcs.GitOps, dcs.Backups, dcs.Risk, dcs.Box, dcs.Events = dep, git, bk, rsk, box, ev
	dcs.Components = cmps
	dcs.Opts = docs.Opts{Usernames: cfg.DocsUsernames}
	// Change freeze (plugin wijzigingsstop): every service that starts a
	// planned change by itself asks its gate first. With the plugin off the
	// gates hold nothing back.
	frz := freeze.NewService(pool, ev, log)
	frz.On = func() bool { return plg.Enabled(freeze.Plugin) }
	if err := frz.Wire(map[string]*freeze.Gate{
		freeze.Updates: &upd.Freeze, freeze.SecUpdates: &secu.Freeze, freeze.KEVUpdates: &secu.FreezeKEV,
		freeze.Upkeep: &upk.Freeze, freeze.Agents: &upg.Freeze, freeze.FailoverTest: &fo.Freeze,
		freeze.Firewall: &fw.Freeze, freeze.CrowdSec: &csec.Freeze, freeze.Baseline: &secs.Freeze,
		freeze.OPNsense: &opnSvc.Freeze, freeze.ZabbixAgent: &zba.Freeze, freeze.ZabbixPacks: &zbp.Freeze,
		freeze.DockerNet: &dnet.Freeze,
	}); err != nil {
		return err
	}
	// Plugins: de lus van een plugin die uit staat,
	// draait niet; aan- en uitzetten start of stopt hem meteen.
	if err := plg.Load(ctx); err != nil {
		log.Warn("reading plugins failed; the default applies", "err", err)
	}
	// A plugin this installation sees for the first time shows as new in
	// the list.
	if err := plg.Register(ctx, version); err != nil {
		log.Warn("noting the new plugins failed", "err", err)
	}
	goLoop(ctx, log, "plugins", plg.Run)
	startLoop := func(c context.Context, name string, run func(context.Context)) { goLoop(c, log, name, run) }
	loop := func(name string, run func(context.Context)) {
		plg.Go(ctx, plugins.LoopOwner(name), name, startLoop, run)
	}
	goLoop(ctx, log, "sealing", func(c context.Context) { sealer.Run(c, pool, log) })
	loop("hub", hub.Run)
	loop("monitor", mon.Run)
	if trendIngest.Enabled() {
		loop("montrends", trendIngest.Run)
	}
	loop("monengine", mon.RunEngine)
	// The NATS certificate and a one-time enrollment code for the proxy on
	// this node, so it needs no database access (security review CF-06).
	if dir := os.Getenv("CF_MON_BOOTSTRAP_DIR"); dir != "" {
		loop("monbootstrap", func(c context.Context) { mon.RunBootstrap(c, dir) })
	}
	loop("netdisc", mon.RunNetDiscovery)
	loop("monsubnets", mon.RunSubnetRulesLoop)
	loop("monlogs", mon.RunLogCollector)
	loop("releasecheck", abt.Loop)
	loop("eval", eval.Run)
	loop("ingest", ingest.Run)
	loop("pve", pve.Run)
	loop("bk", bk.Run)
	loop("drf", drf.Run)
	// Beheerde scripts van een oudere template vanzelf bijwerken (test 19/12).
	loop("scripts", ro.ScriptRepairLoop)
	loop("sched", sched.Run)
	loop("dps", dps.Run)
	loop("analyzer", analyzer.Run)
	// The trusted proxies of apps follow the nodes of Nginx Proxy Manager
	// (plugin publicatie).
	npmFill := npmfill.New(pool, dep.Templates, git, log)
	npmFill.Enabled = func() bool { return plg.Enabled("publicatie") }
	loop("npmfill", npmFill.Run)
	loop("rsk", rsk.Run)
	loop("dcs", dcs.Run)
	loop("kub", kub.Run)
	loop("dbs", dbs.Run)
	uf := unitfail.NewService(pool, log)
	uf.Events = ev
	loop("unitfail", uf.Run)
	loop("crons", crons.Run)
	loop("heal", hl.Run)
	loop("upg", upg.Run)
	loop("cmps", cmps.Run)
	loop("crowdsec", csec.Loop)
	loop("zabbixagent", zba.Loop)
	loop("zabbixpacks", zbp.Loop)
	loop("opnsense", opnSvc.Loop)
	loop("opnflows", opnSvc.FlowsLoop)
	loop("opnauto", opnSvc.AutoLoop)
	loop("publish", pub.Loop)
	loop("notify", ntf.Loop)
	loop("eventarchive", arch.Loop)
	loop("jobretention", jret.Loop)
	loop("eventseal", seal.Loop)
	loop("publish-feeds", pub.FeedLoop)
	loop("zabbixmon", zbm.Loop)
	loop("firewall", fw.Loop)
	loop("security", secs.Loop)
	loop("baseline", secs.BaselineLoop)
	loop("secupdates", secu.Loop)
	loop("soc", socs.Run)
	loop("docker", dkr.Loop)
	loop("pbs", pbsSvc.Watch)
	loop("truenas", tnSvc.Watch)
	loop("aiverslag", aivSvc.Watch)
	loop("mailrelay", mrl.Watch)
	loop("ntfyenv", mrl.WatchEnv)
	// Bug 13/12: gebruikers en tokens van ntfy gelijk op elke relay-node.
	loop("ntfysync", mrl.WatchAuth)
	loop("centralemeldingen", mcs.Loop)
	loop("zfstune", zfs.Watch)
	loop("dockernet", dnet.Watch)
	loop("seaweedfsck", swc.FsckLoop)
	loop("seaweedmount", swc.MountLoop)
	loop("modlabsecrets", mlab.Loop)
	loop("lokaleaisecrets", lai.Loop)
	loop("vipbereik", vrb.Loop)
	loop("netreqs", nrq.Loop)
	loop("configbackup", cfb.Loop)
	loop("precopy", pcs.Loop)
	loop("aiqueue", aiSvc.Loop)
	loop("ollamatoegang", oac.Loop)
	loop("cloudflare", cfl.Loop)
	loop("zoneopt", zop.Loop)
	loop("lookforge", lkf.Loop)
	loop("wijzigingsstop", frz.Loop)
	// Stond de plugin ollama-toegang uit terwijl de server niet draaide,
	// dan kunnen er nog regels van hem staan.
	go oac.CleanupIfOff()
	go cfl.CleanupIfOff()
	// SSD-slijtage van de Proxmox-hosts (testronde 30/11, punt 15).
	loop("diskwear", pvh.DiskWearLoop)
	// Backlog 43: de datastores van de Proxmox Backup Servers.
	capa.PBS = func(ctx context.Context) ([]capacity.ExtStore, error) {
		list, err := pbsSvc.Usage(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]capacity.ExtStore, 0, len(list))
		for _, u := range list {
			out = append(out, capacity.ExtStore{Key: u.Server.NodeID.String() + ":" + u.Store, Label: u.Store,
				Location: u.Server.Hostname + " · Backup Server", Href: "/pbs", Used: u.Used, Size: u.Total, Days: u.Days})
		}
		return out, nil
	}
	loop("capacity", capa.Loop)
	loop("syslog", sfw.Loop)
	loop("haproxy", hap.Loop)
	if git.Enabled() {
		loop("git", git.Run)
	}
	jobsDone := make(chan struct{})
	go func() {
		defer close(jobsDone)
		// Een panic in de taken haalt de server niet onderuit (9/12).
		for ctx.Err() == nil && runLoop(ctx, log, "jobs", runner.Run) {
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
		}
	}()

	log.Info("testvenster", "window", cfg.TestWindow.String(), "tijdzone", time.Local.String())

	api := httpapi.New(httpapi.Deps{
		Plugins:        plg,
		Freeze:         frz,
		PreCopy:        pcs,
		ReadOnly:       roMon,
		AttentionCache: 15 * time.Second,
		Config:         cfg, Log: log, Pool: pool, Auth: authSvc, Bus: bus, Hub: hub, Proxmox: pve, Jobs: runner,
		Lifecycle: life, Deploy: dep, Backups: bk, Drift: drf, Failover: fo, Disaster: dis, Deps: dps, Rollout: ro,
		GitOps: git, Assistant: asst, Risk: rsk, Topo: tp, Docs: dcs, Reports: rep, Kube: kub, KubeNodes: kn, Databases: dbs, Cronjobs: crons, Heal: hl,
		Components: cmps, Upgrades: upg, AgentConf: acf, SelfHost: self, About: abt, Branding: brd, Crash: crash, Locale: loc, Replace: rpl, MailRelay: mrl, MeldCentrum: mcs, Buttons: btn, ZFS: zfs, ZFSOps: zfsOps, DockerNet: dnet, SeaweedCheck: swc, ModLab: mlab, LokaleAI: lai, NetReqs: nrq, ConfigBackup: cfb, Updates: upd, Commands: cmds, CrowdSec: csec, Notify: ntf, Archive: arch, Retention: jret, Seal: seal, Disk: dsk, Upkeep: upk, ZabbixAgents: zba, ZabbixPacks: zbp, Monitor: mon, ZabbixMon: zbm, SOC: socs, Security: secs, SecUpdates: secu, Stacks: stk, Logs: lgs, Firewall: fw, PVEHosts: pvh, Capacity: capa, Syslog: sfw, HAProxy: hap, PBS: pbsSvc, TrueNAS: tnSvc, AIVerslag: aivSvc, AI: aiSvc, OllamaAccess: oac, OPNsense: opnSvc, Publish: pub, Cloudflare: cfl, ZoneOpt: zop, LookForge: lkf, Docker: dkr, Box: box, Version: version,
	})
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go cleanupSessions(ctx, log, authSvc)

	errc := make(chan error, 2)
	go func() {
		log.Info("clusterforge-server started", "listen", cfg.Listen, "version", version)
		errc <- srv.ListenAndServe()
	}()
	// The HTTPS listener (CF_TLS_LISTEN) serves the same handler with the
	// NATS certificate; agents pin its key when they enrol (CF-03).
	var tlsSrv *http.Server
	if cfg.TLSListen != "" {
		tlsSrv = &http.Server{
			Addr:              cfg.TLSListen,
			Handler:           srv.Handler,
			ReadHeaderTimeout: srv.ReadHeaderTimeout,
			ReadTimeout:       srv.ReadTimeout,
			WriteTimeout:      srv.WriteTimeout,
			IdleTimeout:       srv.IdleTimeout,
			TLSConfig:         &tls.Config{Certificates: []tls.Certificate{bus.Certificate()}, MinVersion: tls.VersionTLS12},
		}
		go func() {
			log.Info("HTTPS started", "listen", cfg.TLSListen, "pin", "sha256//"+bus.WebPin())
			errc <- tlsSrv.ListenAndServeTLS("", "")
		}()
	}

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("afsluiten")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if tlsSrv != nil {
			_ = tlsSrv.Shutdown(shutdownCtx)
		}
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		// Backlog 102: wat nog in het geheugen geteld staat, wegschrijven.
		if err := api.Flush(shutdownCtx); err != nil {
			log.Warn("afsluiten: tellers wegschrijven", "err", err)
		}
		// Lopende taken zetten zichzelf terug in de wachtrij en gaan na de
		// herstart verder.
		select {
		case <-jobsDone:
		case <-shutdownCtx.Done():
		}
	}
	return nil
}

func cleanupSessions(ctx context.Context, log *slog.Logger, a *auth.Service) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := a.CleanupSessions(ctx); err != nil {
				log.Error("verlopen sessies opruimen", "err", err)
			} else if n > 0 {
				log.Info("verlopen sessies opgeruimd", "count", n)
			}
		}
	}
}

// goLoop draait een achtergrondlus in een eigen goroutine. Een panic in de
// lus haalt niet de hele server (met NATS en alle agents) onderuit: hij
// wordt gelogd en de lus start na even wachten opnieuw.
func goLoop(ctx context.Context, log *slog.Logger, name string, run func(context.Context)) {
	go func() {
		for ctx.Err() == nil {
			if !runLoop(ctx, log, name, run) {
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
		}
	}()
}

// serveSafe draait serve; een panic tijdens het starten of afsluiten wordt
// een nette fout met de stack in het log, geen crash (incident 9/12).
func serveSafe() (err error) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(os.Stderr, "panic in the server: %v\n%s", p, debug.Stack())
			// De crashreporter toont hem bij de volgende start.
			crashreport.WriteFatal(p, debug.Stack())
			err = fmt.Errorf("panic in the server: %v", p)
		}
	}()
	return serve()
}

// dbRetryMax is de langste wachttijd tussen twee pogingen om de database
// te bereiken.
const dbRetryMax = 30 * time.Second

// openDBRetry opent de database en probeert opnieuw (2 s, oplopend tot
// 30 s) zolang ze niet antwoordt, tot ctx afloopt (SIGTERM). Een fout in de
// URL zelf stopt meteen.
func openDBRetry(ctx context.Context, log *slog.Logger, url string) (*pgxpool.Pool, error) {
	wait := 2 * time.Second
	for try := 1; ; try++ {
		pool, err := store.Open(ctx, url)
		if err == nil {
			if try > 1 {
				log.Info("database weer bereikbaar", "attempts", try)
			}
			return pool, nil
		}
		if _, perr := pgxpool.ParseConfig(url); perr != nil {
			return nil, err
		}
		log.Warn("database unreachable; retrying", "attempt", try, "over", wait.String(), "err", err)
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(wait):
		}
		wait = min(wait*2, dbRetryMax)
	}
}

// migrateRetry voert de migraties uit en probeert opnieuw als de database
// onderweg wegvalt; een fout in een migratie zelf stopt meteen.
func migrateRetry(ctx context.Context, log *slog.Logger, pool *pgxpool.Pool) error {
	wait := 2 * time.Second
	for {
		err := store.Migrate(ctx, pool)
		if err == nil {
			return nil
		}
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		perr := pool.Ping(pctx)
		cancel()
		if perr == nil {
			return err
		}
		log.Warn("migrations: database gone; retrying", "over", wait.String(), "err", err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		wait = min(wait*2, dbRetryMax)
	}
}

// runLoop geeft true terug als de lus door een panic stopte.
func runLoop(ctx context.Context, log *slog.Logger, name string, run func(context.Context)) (panicked bool) {
	defer func() {
		if p := recover(); p != nil {
			log.Error("panic in background loop; it restarts", "loop", name, "panic", p, "stack", string(debug.Stack()))
			panicked = true
		}
	}()
	run(ctx)
	return false
}

// healthcheck vraagt /api/v1/health aan de eigen server, voor de
// healthcheck van Docker: het image heeft geen curl of wget.
func healthcheck() error {
	listen := os.Getenv("CF_LISTEN")
	if listen == "" {
		listen = ":8080"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("CF_LISTEN: %w", err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/api/v1/health")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", resp.Status)
	}
	return nil
}

func migrateOnly() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		return err
	}
	fmt.Println("migrations done")
	return nil
}

func adminCreate(args []string) error {
	fs := flag.NewFlagSet("admin create", flag.ContinueOnError)
	username := fs.String("username", "", "username (required)")
	role := fs.String("role", "admin", "role: admin or viewer")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *username == "" {
		return errors.New("-username is required, e.g. admin create -username admin")
	}
	password, err := readPassword()
	if err != nil {
		return err
	}
	if n := len([]rune(password)); n < auth.MinPasswordLength {
		return fmt.Errorf("the password has %d characters; use at least %d", n, auth.MinPasswordLength)
	}

	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	ctx := context.Background()
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		return err
	}
	q := store.New(pool)
	authSvc, err := auth.NewService(q, events.NewWriter(q, log), cfg.SessionTTL)
	if err != nil {
		return err
	}
	u, err := authSvc.CreateUser(ctx, events.System(), *username, password, store.UserRole(*role))
	if err != nil {
		return err
	}
	// Beheerders zonder tweede factor kunnen niet verder: bij de eerste
	// login stellen ze eerst TOTP in (testronde 14/12).
	if u.Role == store.UserRoleAdmin {
		if _, err := pool.Exec(ctx, "UPDATE users SET must_setup_totp = true, updated_at = now() WHERE id = $1", u.ID); err != nil {
			return err
		}
	}
	fmt.Printf("user %s created with role %s\n", u.Username, u.Role)
	if u.Role == store.UserRoleAdmin {
		fmt.Println("At the first sign-in, this account sets up two-factor authentication (an authenticator app) before it can do anything else.")
	}
	return nil
}

// userReset herstelt een account waar de gebruiker niet meer in kan: TOTP
// uit, een tijdelijk wachtwoord dat één keer werkt, en bij de volgende login
// verplicht een nieuw wachtwoord en een nieuwe TOTP. Normaal met de
// herstelcode van de loginpagina; -gebruiker is de noodweg als de
// webinterface niet bereikbaar is.
func userReset(args []string) error {
	fs := flag.NewFlagSet("user reset", flag.ContinueOnError)
	ttl := fs.Duration("valid", auth.TempPasswordTTL, "how long the temporary password works (at most 24h)")
	fs.DurationVar(ttl, "geldig", auth.TempPasswordTTL, "same as -valid")
	byName := fs.String("user", "", "emergency way without a code: reset this username")
	fs.StringVar(byName, "gebruiker", "", "same as -user")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: clusterforge-server user reset <recovery code>")
		fmt.Fprintln(os.Stderr, "   or: clusterforge-server user reset -user <name>   (when the sign-in page is not reachable)")
		fs.PrintDefaults()
	}
	// De code mag voor of na de vlaggen staan.
	var code string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		code, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if code == "" && fs.NArg() > 0 {
		code = fs.Arg(0)
	}
	switch {
	case code == "" && *byName == "":
		fs.Usage()
		return errors.New("give the recovery code from the sign-in page")
	case code != "" && *byName != "":
		return errors.New("give a recovery code or -user, not both")
	case code != "" && !auth.LooksLikeCode(code):
		return fmt.Errorf("%q is not a recovery code (it looks like name.ABCD-EFGH-JKLM-NPQR); the user requests one with \"Forgot your password or cannot sign in?\" on the sign-in page, or use -user <name>", code)
	}

	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	ctx := context.Background()
	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		return err
	}
	q := store.New(pool)
	authSvc, err := auth.NewService(q, events.NewWriter(q, log), cfg.SessionTTL)
	if err != nil {
		return err
	}
	var res auth.ResetResult
	name := *byName
	if code != "" {
		res, name, err = authSvc.ResetByCode(ctx, code, *ttl)
	} else {
		res, err = authSvc.ResetUser(ctx, name, *ttl)
	}
	switch {
	case errors.Is(err, auth.ErrUnknownCode):
		return errors.New("this recovery code is unknown, expired (after 24 hours) or already used; let the user request a new one")
	case errors.Is(err, auth.ErrUnknownUser) && code != "":
		return fmt.Errorf("there is no account %q; the code is now used up", name)
	case errors.Is(err, auth.ErrUnknownUser):
		return fmt.Errorf("user %q does not exist (clusterforge-server user list)", name)
	case err != nil:
		return err
	}
	fmt.Printf("Account %s has been reset.\n\n", res.User.Username)
	fmt.Printf("  Temporary password: %s\n", res.TempPassword)
	fmt.Printf("  Valid until:        %s (works once)\n\n", res.ExpiresAt.Local().Format("2006-01-02 15:04 MST"))
	fmt.Println("Two-factor authentication is off and all sessions have ended.")
	fmt.Println("At the next sign-in, the user sets a new password and a new authenticator (TOTP).")
	fmt.Println("The reset is in the audit log (user.reset).")
	return nil
}

// readPassword vraagt het wachtwoord twee keer in een terminal, of leest één
// regel van stdin als die geen terminal is (handig in scripts). De vraag
// staat altijd op stderr, ook zonder terminal (testronde 14/12).
func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		fmt.Fprintln(os.Stderr, "Password (one line on standard input, at least 12 characters):")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password on standard input. Run it in a terminal (docker compose exec without -T, or with -it), or pipe the password: echo 'your password' | docker compose exec -T server clusterforge-server admin create -username admin")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, "Password: ")
	p1, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat password: ")
	p2, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(p1) != string(p2) {
		return "", errors.New("the passwords do not match")
	}
	return string(p1), nil
}
