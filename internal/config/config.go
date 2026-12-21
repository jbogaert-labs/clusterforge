// Package config leest de configuratie van clusterforge-server uit
// omgevingsvariabelen. Alles heeft een veilige standaardwaarde behalve de
// databaseverbinding.
package config

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/planner"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

type Config struct {
	// DatabaseURL is een PostgreSQL-connectiestring (CF_DATABASE_URL).
	DatabaseURL string
	// Listen is het adres van de HTTP-server (CF_LISTEN, standaard ":8080").
	Listen string
	// TLSListen is the address of the server's own HTTPS listener
	// (CF_TLS_LISTEN, for example ":8443"; empty is off). It serves the same
	// interface and API with the NATS certificate, so agents can enrol over
	// HTTPS with the key pinned (security review CF-03).
	TLSListen string
	// SecureCookies zet de Secure-vlag op cookies (CF_SECURE_COOKIES,
	// standaard true). Alleen uitzetten voor lokale ontwikkeling zonder TLS.
	SecureCookies bool
	// SessionTTL is hoe lang een sessie zonder activiteit geldig blijft
	// (CF_SESSION_TTL, standaard 12h).
	SessionTTL time.Duration
	// SessionMaxAge is hoe lang een sessie hoogstens bestaat, ook als ze
	// steeds gebruikt wordt (CF_SESSION_MAX_AGE, standaard 720h = 30 dagen).
	// Daarna moet je opnieuw inloggen, met TOTP.
	SessionMaxAge time.Duration
	// TrustProxyHeaders laat de server het client-IP uit het laatste adres in
	// X-Forwarded-For halen (CF_TRUST_PROXY_HEADERS, standaard false). Alleen
	// aanzetten als de server uitsluitend via je eigen reverse proxy bereikbaar is.
	TrustProxyHeaders bool
	// TrustedProxies (CF_TRUSTED_PROXIES): addresses or networks of the
	// reverse proxies whose X-Forwarded-For counts. Setting it turns
	// TrustProxyHeaders on (security review CF-10).
	TrustedProxies []netip.Prefix
	// LogLevel is debug, info, warn of error (CF_LOG_LEVEL, standaard info).
	LogLevel string
	// NATSListen is het adres waarop agents met NATS verbinden (CF_NATS_LISTEN,
	// standaard ":4222").
	NATSListen string
	// NATSAdvertise is host:poort van NATS zoals agents die bereiken
	// (CF_NATS_ADVERTISE). Leeg betekent: de hostnaam waarmee de agent zich
	// aanmeldt, met de poort van NATSListen.
	NATSAdvertise string
	// AgentDir bevat de cf-agent-binaries die de server aanbiedt om te
	// downloaden (CF_AGENT_DIR, standaard /usr/share/clusterforge/agents).
	AgentDir string
	// AgentPubKey is de publieke minisign-sleutel waarmee de agents in
	// AgentDir ondertekend moeten zijn (CF_AGENT_PUBKEY). Leeg: minisign.pub
	// in AgentDir.
	AgentPubKey string
	// AgentMinProtocol is het laagste agentprotocol dat de server nog
	// aanvaardt (CF_AGENT_MIN_PROTOCOL, nooit lager dan
	// protocol.MinSupported).
	AgentMinProtocol int
	// ScannerDir is de map die de server met de scannercontainer deelt; daar
	// zet "Scannercontainer koppelen" het aanmeldbestand (fase 27).
	ScannerDir string
	// ScannerServerURL is het adres waarop de scannercontainer (network_mode
	// host) de server bereikt.
	ScannerServerURL string
	// HTTPBind is het host-adres waarop docker compose de webserver
	// publiceert (CF_HTTP_BIND, uit CF_BIND). Op 127.0.0.1 kunnen agents de
	// server niet rechtstreeks op het interne adres bereiken.
	HTTPBind string
	// VictoriaMetricsURL is het adres van VictoriaMetrics, bijvoorbeeld
	// http://victoriametrics:8428 (CF_VICTORIAMETRICS_URL). Leeg zet de
	// grafieken uit.
	VictoriaMetricsURL string
	// GrafanaNodeURL en GrafanaClusterURL zijn links naar Grafana-dashboards
	// met plaatshouders zoals {hostname} en {cluster} (CF_GRAFANA_NODE_URL,
	// CF_GRAFANA_CLUSTER_URL). Leeg verbergt de link.
	GrafanaNodeURL    string
	GrafanaClusterURL string
	// MasterKey versleutelt geheimen in de database, zoals Proxmox-tokens
	// (CF_MASTER_KEY of CF_MASTER_KEY_FILE, 32 bytes in base64 of hex). Zonder
	// sleutel kun je geen Proxmox koppelen.
	MasterKey []byte
	// DriftInterval is hoe vaak de server elke node op drift controleert
	// (CF_DRIFT_INTERVAL, standaard 15m). 0 zet de controles op de
	// achtergrond uit; Nu controleren blijft werken.
	DriftInterval time.Duration
	// SandboxStorage is de Proxmox-storage waarop de back-upcontrole een
	// back-up terugzet (CF_SANDBOX_STORAGE). Leeg kiest per controle de
	// storage met content images en de meeste vrije ruimte.
	SandboxStorage string
	// SandboxBootTimeout is hoe lang een teruggezette VM mag doen over het
	// opstarten tot de guest agent antwoordt (CF_SANDBOX_BOOT_TIMEOUT,
	// standaard 10m).
	SandboxBootTimeout time.Duration
	// TestWindow is het venster waarin geplande failovertests en
	// back-upcontroles draaien, op de klok van de tijdzone van de server
	// (CF_TEST_WINDOW, standaard "zo 03:00-05:00"; de tijdzone komt uit TZ).
	TestWindow planner.Window
	// ResetCommand is het commando dat de loginpagina toont onder "Kan niet
	// inloggen?", met {code} voor de herstelcode. Leeg = de standaard
	// voor Docker Compose en voor het ClusterForge-cluster.
	ResetCommand string
	// JournalLogins bewaart SSH-logins in het journaal
	// (CF_JOURNAL_SSH_LOGINS, standaard aan).
	JournalLogins bool
	// DocsUsernames zet bij elke revisie in de documentatie wie hem maakte
	// (CF_DOCS_USERNAMES, standaard aan).
	DocsUsernames bool
}

func FromEnv() (Config, error) {
	c := Config{
		DatabaseURL:        os.Getenv("CF_DATABASE_URL"),
		Listen:             envOr("CF_LISTEN", ":8080"),
		SecureCookies:      true,
		JournalLogins:      true,
		DocsUsernames:      true,
		SessionTTL:         12 * time.Hour,
		SessionMaxAge:      30 * 24 * time.Hour,
		DriftInterval:      15 * time.Minute,
		SandboxBootTimeout: 10 * time.Minute,
		SandboxStorage:     strings.TrimSpace(os.Getenv("CF_SANDBOX_STORAGE")),
		ResetCommand:       strings.TrimSpace(os.Getenv("CF_RESET_COMMAND")),
		LogLevel:           envOr("CF_LOG_LEVEL", "info"),
		NATSListen:         envOr("CF_NATS_LISTEN", ":4222"),
		NATSAdvertise:      os.Getenv("CF_NATS_ADVERTISE"),
		AgentDir:           envOr("CF_AGENT_DIR", "/usr/share/clusterforge/agents"),
		AgentPubKey:        strings.TrimSpace(os.Getenv("CF_AGENT_PUBKEY")),
		AgentMinProtocol:   protocol.MinProtocol(os.Getenv("CF_AGENT_MIN_PROTOCOL")),
		ScannerDir:         envOr("CF_SCANNER_DIR", "/var/lib/clusterforge/scanner"),
		ScannerServerURL:   envOr("CF_SCANNER_SERVER_URL", "http://127.0.0.1:8080"),
		HTTPBind:           os.Getenv("CF_HTTP_BIND"),
		TLSListen:          strings.TrimSpace(os.Getenv("CF_TLS_LISTEN")),

		VictoriaMetricsURL: os.Getenv("CF_VICTORIAMETRICS_URL"),
		GrafanaNodeURL:     os.Getenv("CF_GRAFANA_NODE_URL"),
		GrafanaClusterURL:  os.Getenv("CF_GRAFANA_CLUSTER_URL"),
	}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("CF_DATABASE_URL is niet gezet")
	}
	for name, v := range map[string]string{
		"CF_VICTORIAMETRICS_URL": c.VictoriaMetricsURL, "CF_GRAFANA_NODE_URL": c.GrafanaNodeURL,
		"CF_GRAFANA_CLUSTER_URL": c.GrafanaClusterURL,
	} {
		if v != "" && !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
			return c, fmt.Errorf("%s moet met http:// of https:// beginnen", name)
		}
	}
	if err := c.readMasterKey(); err != nil {
		return c, err
	}
	if v := os.Getenv("CF_SECURE_COOKIES"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return c, fmt.Errorf("CF_SECURE_COOKIES: %w", err)
		}
		c.SecureCookies = b
	}
	if v := os.Getenv("CF_TRUST_PROXY_HEADERS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return c, fmt.Errorf("CF_TRUST_PROXY_HEADERS: %w", err)
		}
		c.TrustProxyHeaders = b
	}
	if v := strings.TrimSpace(os.Getenv("CF_TRUSTED_PROXIES")); v != "" {
		for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
			p, err := netip.ParsePrefix(f)
			if err != nil {
				a, aerr := netip.ParseAddr(f)
				if aerr != nil {
					return c, fmt.Errorf("CF_TRUSTED_PROXIES: %q is no address or network", f)
				}
				p = netip.PrefixFrom(a, a.BitLen())
			}
			c.TrustedProxies = append(c.TrustedProxies, p.Masked())
		}
		c.TrustProxyHeaders = true
	}
	if v := os.Getenv("CF_JOURNAL_SSH_LOGINS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return c, fmt.Errorf("CF_JOURNAL_SSH_LOGINS: %w", err)
		}
		c.JournalLogins = b
	}
	if v := os.Getenv("CF_DOCS_USERNAMES"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return c, fmt.Errorf("CF_DOCS_USERNAMES: %w", err)
		}
		c.DocsUsernames = b
	}
	if v := os.Getenv("CF_SESSION_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return c, fmt.Errorf("CF_SESSION_TTL: %w", err)
		}
		if d < time.Minute {
			return c, fmt.Errorf("CF_SESSION_TTL moet minstens 1m zijn")
		}
		c.SessionTTL = d
	}
	if v := os.Getenv("CF_SESSION_MAX_AGE"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return c, fmt.Errorf("CF_SESSION_MAX_AGE: %w", err)
		}
		if d < time.Hour {
			return c, fmt.Errorf("CF_SESSION_MAX_AGE moet minstens 1h zijn")
		}
		c.SessionMaxAge = d
	}
	if c.SessionMaxAge < c.SessionTTL {
		c.SessionMaxAge = c.SessionTTL
	}
	if v := os.Getenv("CF_DRIFT_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return c, fmt.Errorf("CF_DRIFT_INTERVAL: %w", err)
		}
		if d != 0 && d < time.Minute {
			return c, fmt.Errorf("CF_DRIFT_INTERVAL moet 0 of minstens 1m zijn")
		}
		c.DriftInterval = d
	}
	if v := os.Getenv("CF_SANDBOX_BOOT_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return c, fmt.Errorf("CF_SANDBOX_BOOT_TIMEOUT: %w", err)
		}
		if d < 30*time.Second || d > time.Hour {
			return c, fmt.Errorf("CF_SANDBOX_BOOT_TIMEOUT moet tussen 30s en 1h liggen")
		}
		c.SandboxBootTimeout = d
	}
	c.TestWindow = planner.DefaultWindow
	if v := strings.TrimSpace(os.Getenv("CF_TEST_WINDOW")); v != "" {
		w, err := planner.ParseWindow(v)
		if err != nil {
			return c, fmt.Errorf("CF_TEST_WINDOW: %w", err)
		}
		c.TestWindow = w
	}
	return c, nil
}

func (c *Config) readMasterKey() error {
	v, name := os.Getenv("CF_MASTER_KEY"), "CF_MASTER_KEY"
	if f := os.Getenv("CF_MASTER_KEY_FILE"); f != "" {
		if v != "" {
			return fmt.Errorf("zet CF_MASTER_KEY of CF_MASTER_KEY_FILE, niet allebei")
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("CF_MASTER_KEY_FILE: %w", err)
		}
		v, name = string(b), "CF_MASTER_KEY_FILE"
	}
	if strings.TrimSpace(v) == "" {
		return nil
	}
	key, err := secrets.ParseKey(v)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	c.MasterKey = key
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// HTTPBindLoopback is true als de webserver op de host alleen op loopback
// gepubliceerd is.
func (c Config) HTTPBindLoopback() bool {
	h := strings.Trim(strings.TrimSpace(c.HTTPBind), "[]")
	return h == "localhost" || strings.HasPrefix(h, "127.") || h == "::1"
}
