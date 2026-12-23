// Package firewall beheert ufw op de nodes (fase 16): de catalogus met
// software en poorten, het plan per node, de taak firewall.apply, de poller
// en de monitoring van verkeer naar dichte poorten.
package firewall

import (
	"slices"
	"strings"
)

// Bronklassen: voor wie een poort open gaat.
const (
	ClassAny        = "any"
	ClassLAN        = "lan"
	ClassCluster    = "cluster"
	ClassAdmin      = "admin"
	ClassContainers = "containers"
	// ClassSSH volgt de instelling "SSH vanaf".
	ClassSSH = "ssh"
	// ClassZabbix: de Zabbix-server en -proxy's (pentest 13/12: 10050 alleen
	// van wie de agent bevraagt). Dat zijn de adressen bij Server van
	// Zabbix-agents en de nodes van clusters met het template zabbix; zonder
	// die adressen het eigen netwerk.
	ClassZabbix = "zabbix"
	// ClassParamPrefix: "param:<naam>" opent een poort voor de adressen in
	// die parameter van het cluster (spaties of komma's), zoals mynetworks
	// van de Postfix-relay. Leeg of onbekend = het eigen netwerk.
	ClassParamPrefix = "param:"
	// ClassParamOnlyPrefix: "param-only:<naam>" zoals param:, maar leeg is
	// dicht (alleen wat een andere regel al toelaat), voor een poort die
	// zonder parameter niemand buiten het cluster nodig heeft.
	ClassParamOnlyPrefix = "param-only:"
	// ClassPeers: the other members of the cluster, like ClassCluster, but
	// the LAN when ClusterForge knows no members. For software that keeps
	// a cluster of its own outside ClusterForge (corosync of Proxmox VE):
	// closing it would break that cluster.
	ClassPeers = "peers"
	// ClassIgnore: niet openzetten en niet als onbekend tonen (ufw laat
	// het zelf toe, zoals DHCP en mDNS, of het is uitgaand).
	ClassIgnore = "ignore"
)

// Classes zijn de klassen die een eigen regel mag gebruiken.
var Classes = []string{ClassAny, ClassLAN, ClassCluster, ClassAdmin, ClassContainers}

// ContainerNets zijn de netwerken van Docker (bridge en compose).
var ContainerNets = []string{"172.16.0.0/12"}

type portSpec struct {
	Proto string `json:"proto"`
	Port  string `json:"port"`
	Class string `json:"class"`
	Label string `json:"label,omitempty"`
}

// Software is een regel van de catalogus.
type Software struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Procs zijn procesnamen (comm, hoogstens 15 tekens; begin volstaat),
	// Units systemd-units (naam@ volstaat voor postgresql@16-main), Images
	// stukken van een Docker-image.
	Procs  []string `json:"procs,omitempty"`
	Units  []string `json:"units,omitempty"`
	Images []string `json:"images,omitempty"`
	// Ports zijn de bekende poorten met hun klasse.
	Ports []portSpec `json:"ports"`
	// Fixed: de bekende poorten gaan open zodra de unit enabled of actief
	// is, ook als er (nog) niets luistert.
	Fixed bool `json:"fixed,omitempty"`
	// Default is de klasse voor andere poorten van dit proces; leeg volgt
	// de instelling voor onbekende poorten.
	Default string `json:"default,omitempty"`
	// VRRP: keepalived; VRRP gaat open voor de clusterleden.
	VRRP bool `json:"vrrp,omitempty"`
}

func ports(class string, proto string, ps ...string) []portSpec {
	out := make([]portSpec, 0, len(ps))
	for _, p := range ps {
		out = append(out, portSpec{Proto: proto, Port: p, Class: class})
	}
	return out
}

func tcp(class string, ps ...string) []portSpec { return ports(class, "tcp", ps...) }
func udp(class string, ps ...string) []portSpec { return ports(class, "udp", ps...) }

func lbl(label string, ps []portSpec) []portSpec {
	for i := range ps {
		ps[i].Label = label
	}
	return ps
}

// Catalog is de software die ClusterForge kent.
var Catalog = []Software{
	{Key: "ssh", Name: "SSH", Procs: []string{"sshd"}, Units: []string{"ssh", "sshd"}, Ports: tcp(ClassSSH, "22"), Default: ClassSSH},
	{Key: "keepalived", Name: "Keepalived (VRRP)", Procs: []string{"keepalived"}, Units: []string{"keepalived"}, VRRP: true, Default: ClassCluster},
	{Key: "nginx", Name: "nginx", Procs: []string{"nginx"}, Units: []string{"nginx"}, Ports: tcp(ClassAny, "80", "443"), Default: ClassLAN},
	{Key: "apache", Name: "Apache", Procs: []string{"apache2", "httpd"}, Units: []string{"apache2"}, Ports: tcp(ClassAny, "80", "443"), Default: ClassLAN},
	{Key: "caddy", Name: "Caddy", Procs: []string{"caddy"}, Units: []string{"caddy"}, Images: []string{"caddy"}, Ports: append(tcp(ClassAny, "80", "443"), udp(ClassAny, "443")...), Default: ClassAdmin},
	{Key: "traefik", Name: "Traefik", Procs: []string{"traefik"}, Units: []string{"traefik"}, Images: []string{"traefik"}, Ports: tcp(ClassAny, "80", "443"), Default: ClassAdmin},
	{Key: "haproxy", Name: "HAProxy", Procs: []string{"haproxy"}, Units: []string{"haproxy"},
		Ports: slices.Concat(tcp(ClassAny, "80", "443"), lbl("statistieken", tcp(ClassAdmin, "7000", "8404"))), Default: ClassLAN},
	{Key: "npm", Name: "Nginx Proxy Manager", Images: []string{"jc21/nginx-proxy-manager"}, Units: []string{"cf-npm"},
		Ports: slices.Concat(tcp(ClassAny, "80", "443"), lbl("beheer", tcp(ClassAdmin, "81"))), Fixed: true, Default: ClassLAN},
	{Key: "mariadb", Name: "MariaDB / Galera", Procs: []string{"mariadbd", "mysqld"}, Units: []string{"mariadb", "mysql"},
		Ports: slices.Concat(tcp(ClassLAN, "3306", "3307"), lbl("Galera", tcp(ClassCluster, "4567", "4568", "4444")), lbl("Galera", udp(ClassCluster, "4567"))),
		Fixed: true, Default: ClassLAN},
	{Key: "garb", Name: "Galera-scheidsrechter (garb)", Procs: []string{"garbd"}, Units: []string{"garb"}, Ports: tcp(ClassCluster, "4567"), Fixed: true, Default: ClassCluster},
	{Key: "postgresql", Name: "PostgreSQL", Procs: []string{"postgres"}, Units: []string{"postgresql@", "postgresql"}, Ports: tcp(ClassLAN, "5432", "5433"), Default: ClassLAN},
	{Key: "patroni", Name: "Patroni", Procs: []string{"patroni"}, Units: []string{"patroni"},
		Ports: slices.Concat(lbl("REST", tcp(ClassCluster, "8008")), tcp(ClassLAN, "5432")), Fixed: true, Default: ClassCluster},
	{Key: "etcd", Name: "etcd", Procs: []string{"etcd"}, Units: []string{"etcd"}, Ports: tcp(ClassCluster, "2379", "2380"), Fixed: true, Default: ClassCluster},
	{Key: "redis", Name: "Redis", Procs: []string{"redis-server", "redis-sentinel", "keydb-server"}, Units: []string{"redis-server", "redis-sentinel"}, Images: []string{"redis", "valkey"},
		Ports: tcp(ClassCluster, "6379", "26379"), Default: ClassCluster},
	{Key: "authentik", Name: "Authentik", Images: []string{"goauthentik/server"}, Units: []string{"cf-authentik"},
		Ports: slices.Concat(tcp(ClassLAN, "9000", "9443"), lbl("metrics", tcp(ClassAdmin, "9300"))), Fixed: true, Default: ClassLAN},
	{Key: "rustdesk", Name: "RustDesk-server", Images: []string{"rustdesk/rustdesk-server", "rustdesk-server-s6", "rustdesk-api"},
		Procs: []string{"hbbs", "hbbr"}, Units: []string{"cf-rustdesk"},
		Ports: slices.Concat(tcp(ClassAny, "21115", "21116", "21117"), udp(ClassAny, "21116"), lbl("websocket (webclient)", tcp(ClassLAN, "21118", "21119")),
			lbl("API-server", tcp(ClassLAN, "21114"))), Fixed: true, Default: ClassAny},
	{Key: "moonlight-web", Name: "Moonlight Web", Images: []string{"moonlight-web-stream"}, Units: []string{"cf-moonlight"},
		Ports: slices.Concat(tcp(ClassLAN, "8080"), lbl("WebRTC", udp(ClassLAN, "40000:40100"))), Fixed: true, Default: ClassLAN},
	{Key: "vaultx", Name: "Vault-X", Units: []string{"cf-vaultx", "vaultx"}, Ports: tcp(ClassLAN, "80", "443"), Fixed: true, Default: ClassLAN},
	{Key: "ntfy", Name: "ntfy", Procs: []string{"ntfy"}, Units: []string{"cf-ntfy", "ntfy"}, Ports: tcp(ClassLAN, "80"), Fixed: true, Default: ClassLAN},
	{Key: "cssthema", Name: "LookForge", Units: []string{"cf-cssthema-api", "cssthema-api"}, Ports: tcp(ClassLAN, "80"), Fixed: true, Default: ClassLAN},
	{Key: "homepage", Name: "LabBeacon", Units: []string{"cf-homepage-api", "homepage-api"},
		Ports: slices.Concat(tcp(ClassLAN, "80", "443"), lbl("syslog", tcp(ClassLAN, "514")), lbl("syslog", udp(ClassLAN, "514"))), Fixed: true, Default: ClassLAN},
	{Key: "home-assistant", Name: "Home Assistant", Images: []string{"home-assistant"}, Procs: []string{"hass"}, Units: []string{"cf-homeassistant", "home-assistant"},
		Ports: tcp(ClassLAN, "8123"), Fixed: true, Default: ClassLAN},
	{Key: "zabbix-server", Name: "Zabbix-server", Procs: []string{"zabbix_server", "zabbix_proxy"}, Units: []string{"zabbix-server", "cf-zabbix-server", "zabbix-proxy", "cf-zabbix-proxy"},
		Ports: tcp(ClassLAN, "10051"), Fixed: true, Default: ClassLAN},
	{Key: "zabbix-agent", Name: "Zabbix-agent", Procs: []string{"zabbix_agentd", "zabbix_agent2"}, Units: []string{"zabbix-agent", "zabbix-agent2"},
		Ports: tcp(ClassZabbix, "10050"), Fixed: true, Default: ClassZabbix},
	{Key: "grafana", Name: "Grafana", Procs: []string{"grafana", "grafana-server"}, Units: []string{"grafana-server"}, Images: []string{"grafana/grafana"}, Ports: tcp(ClassLAN, "3000"), Default: ClassLAN},
	{Key: "prometheus", Name: "Prometheus / exporters", Procs: []string{"prometheus", "node_exporter", "prometheus-node"}, Ports: tcp(ClassLAN, "9090", "9100"), Default: ClassLAN},
	{Key: "victoriametrics", Name: "VictoriaMetrics", Procs: []string{"victoria-metrics"}, Images: []string{"victoria-metrics"}, Ports: tcp(ClassLAN, "8428"), Default: ClassLAN},
	{Key: "plex", Name: "Plex", Procs: []string{"Plex Media Serv", "Plex DLNA Serve"}, Units: []string{"plexmediaserver"}, Images: []string{"plex"},
		Ports: slices.Concat(tcp(ClassAny, "32400"), udp(ClassLAN, "1900", "5353", "32410", "32412", "32413", "32414"), tcp(ClassLAN, "32469")), Fixed: true, Default: ClassLAN},
	{Key: "proxmox", Name: "Proxmox VE", Procs: []string{"pveproxy", "spiceproxy", "pvedaemon"}, Units: []string{"pveproxy"},
		Ports: tcp(ClassAdmin, "8006", "3128"), Fixed: true, Default: ClassAdmin},
	{Key: "clusterforge", Name: "ClusterForge-server", Procs: []string{"clusterforge-se"}, Images: []string{"clusterforge-server"},
		Ports: slices.Concat(lbl("agents (NATS)", tcp(ClassLAN, "4222")), lbl("web", tcp(ClassLAN, "8080")), lbl("web (HTTPS)", tcp(ClassLAN, "8443"))), Default: ClassLAN},
	{Key: "crowdsec", Name: "CrowdSec", Procs: []string{"crowdsec", "crowdsec-firew"}, Units: []string{"crowdsec"}, Default: ClassAdmin},
	{Key: "dns", Name: "DNS", Procs: []string{"named", "unbound", "pihole-FTL", "dnsmasq", "coredns"}, Ports: append(tcp(ClassLAN, "53"), udp(ClassLAN, "53")...), Default: ClassLAN},
	// Proxmox VE cluster communication (corosync/knet) and rpcbind, which
	// Proxmox hosts run for NFS storage. An NFS server opens 111 for the
	// LAN through its unit (entry nfs below).
	{Key: "corosync", Name: "Corosync (Proxmox-cluster)", Procs: []string{"corosync"}, Units: []string{"corosync"},
		Ports: udp(ClassPeers, "5404", "5405", "5406", "5407", "5408", "5409", "5410", "5411", "5412"), Default: ClassPeers},
	{Key: "rpcbind", Name: "rpcbind", Procs: []string{"rpcbind"}, Units: []string{"rpcbind", "rpcbind.socket"},
		Ports: append(tcp(ClassPeers, "111"), udp(ClassPeers, "111")...), Default: ClassPeers},
	{Key: "nfs", Name: "NFS", Procs: []string{"rpc.mountd", "rpc.statd"}, Units: []string{"nfs-server"}, Ports: append(tcp(ClassLAN, "111", "2049"), udp(ClassLAN, "111")...), Default: ClassLAN},
	{Key: "samba", Name: "Samba", Procs: []string{"smbd"}, Units: []string{"smbd"}, Ports: tcp(ClassLAN, "139", "445"), Default: ClassLAN},
	{Key: "rsync", Name: "rsync-daemon", Procs: []string{"rsync"}, Units: []string{"rsync"}, Ports: tcp(ClassCluster, "873"), Default: ClassCluster},
	{Key: "k3s", Name: "k3s", Procs: []string{"k3s-server", "k3s-agent", "k3s"}, Units: []string{"k3s", "k3s-agent"},
		Ports: slices.Concat(lbl("API", tcp(ClassLAN, "6443")), tcp(ClassCluster, "10250", "2379", "2380"), lbl("flannel", udp(ClassCluster, "8472", "51820"))), Fixed: true, Default: ClassCluster},
	{Key: "seaweedfs", Name: "SeaweedFS", Procs: []string{"weed"}, Units: []string{"cf-seaweedfs"},
		Ports: tcp(ClassCluster, "9333", "19333", "8080", "18080", "8888", "18888", "8081"), Default: ClassCluster},
	{Key: "mosquitto", Name: "Mosquitto (MQTT)", Procs: []string{"mosquitto"}, Units: []string{"mosquitto"}, Images: []string{"eclipse-mosquitto"}, Ports: tcp(ClassLAN, "1883", "8883"), Default: ClassLAN},
	// Wat ufw zelf toelaat of uitgaand is.
	{Key: "system", Name: "Systeem (DHCP, mDNS, tijd)", Procs: []string{"dhclient", "systemd-network", "avahi-daemon", "nmbd", "cf-agent", "systemd-resolve", "chronyd", "systemd-timesyn"}, Default: ClassIgnore},
}

// Templates zijn de poorten die een clustertemplate nodig heeft, ook als
// de dienst nog niet draait (etcd moet open staan vóór het een cluster
// vormt).
var Templates = map[string][]portSpec{
	// Security review CF-04: the metrics, trends and log stores of the
	// ClusterForge HA cluster only between its nodes (they also ask for a
	// login with the parameter store_login), and its database like the
	// other templates with Patroni.
	"clusterforge": slices.Concat(lbl("ClusterForge VictoriaMetrics", tcp(ClassCluster, "8428")),
		lbl("ClusterForge trends", tcp(ClassCluster, "8429")), lbl("ClusterForge VictoriaLogs", tcp(ClassCluster, "9428")),
		lbl("etcd", tcp(ClassCluster, "2379", "2380")), lbl("Patroni", tcp(ClassCluster, "8008")),
		lbl("PostgreSQL", tcp(ClassCluster, "5432"))),
	"authentik": slices.Concat(lbl("etcd", tcp(ClassCluster, "2379", "2380")), lbl("Patroni", tcp(ClassCluster, "8008")),
		// Hardening 13/12: PostgreSQL alleen van de clusternodes en de eigen containers.
		lbl("PostgreSQL", tcp(ClassCluster, "5432")), lbl("PostgreSQL vanuit de containers", tcp(ClassContainers, "5432")),
		lbl("Redis", tcp(ClassCluster, "6379")), lbl("Authentik", tcp(ClassLAN, "9000", "9443")),
		// Pentest 13/12: de LDAP-outpost alleen voor de clusternodes en de
		// netten in ldap_allow (de clients met LDAP, zoals network.ingress_lan
		// van het template). In Docker schermt ldapfw.sh (DOCKER-USER) af.
		lbl("LDAP-outpost", tcp(ClassCluster, "3389", "6636")), lbl("LDAP-outpost", tcp(ClassParamOnlyPrefix+"ldap_allow", "3389", "6636"))),
	"keepalived-nginx":    lbl("web", tcp(ClassAny, "80", "443")),
	"nginx-proxy-manager": slices.Concat(lbl("web", tcp(ClassAny, "80", "443")), lbl("NPM-beheer", tcp(ClassAdmin, "81"))),
	// Pentest 13/12: MariaDB (Galera op de nodes) alleen van de clusternodes;
	// Home Assistant draait in het hostnetwerk en verbindt via het VIP.
	"home-assistant": slices.Concat(lbl("Home Assistant", tcp(ClassLAN, "8123")), lbl("MariaDB", tcp(ClassCluster, "3306"))),
	// Pentest 13/12: SMTP alleen van de netwerken die mogen relayen
	// (mynetworks); al de rest weigert Postfix toch.
	"postfix-relay": slices.Concat(lbl("SMTP (relay)", tcp(ClassParamPrefix+"mynetworks", "25")), lbl("ntfy", tcp(ClassLAN, "80"))),
	"rustdesk": slices.Concat(lbl("RustDesk", tcp(ClassAny, "21115", "21116", "21117")), lbl("RustDesk", udp(ClassAny, "21116")),
		lbl("websocket (webclient)", tcp(ClassLAN, "21118", "21119")), lbl("RustDesk-API", tcp(ClassLAN, "21114")), lbl("SSH (syncs)", tcp(ClassCluster, "22")),
		// Remote & Gaming (1.1.0): Moonlight Web en de RustDesk-webclient
		// met hun standaardpoorten, alleen het eigen netwerk.
		lbl("Moonlight Web", tcp(ClassLAN, "8080")), lbl("Moonlight Web (WebRTC)", udp(ClassLAN, "40000:40100")),
		lbl("RustDesk-webclient (noVNC)", tcp(ClassLAN, "6080"))),
	"vaultx": slices.Concat(lbl("etcd", tcp(ClassCluster, "2379", "2380")), lbl("Patroni", tcp(ClassCluster, "8008")),
		lbl("PostgreSQL", tcp(ClassCluster, "5432")), lbl("Vault-X", tcp(ClassLAN, "80", "443"))),
	"cssthema": slices.Concat(lbl("etcd", tcp(ClassCluster, "2379", "2380")), lbl("Patroni", tcp(ClassCluster, "8008")),
		lbl("PostgreSQL", tcp(ClassCluster, "5432")), lbl("SSH (syncs)", tcp(ClassCluster, "22")), lbl("LookForge", tcp(ClassLAN, "80"))),
	"homepage": slices.Concat(lbl("etcd", tcp(ClassCluster, "2379", "2380")), lbl("Patroni", tcp(ClassCluster, "8008")),
		lbl("PostgreSQL", tcp(ClassCluster, "5432")), lbl("SSH (syncs)", tcp(ClassCluster, "22")), lbl("LabBeacon", tcp(ClassLAN, "80")),
		// Hardening 13/12: syslog alleen van de clusternodes.
		lbl("syslog", tcp(ClassCluster, "514")), lbl("syslog", udp(ClassCluster, "514"))),
	// Pentest 13/12: MariaDB (Galera, server en webinterface via het VIP)
	// alleen van de clusternodes; de webinterface alleen vanaf web_toegang
	// (leeg = het eigen netwerk). De agents sturen naar 10051.
	"zabbix": slices.Concat(lbl("Zabbix-server", tcp(ClassLAN, "10051")), lbl("Zabbix-web", tcp(ClassParamPrefix+"web_toegang", "80", "443")),
		lbl("MariaDB", tcp(ClassCluster, "3306"))),
	"media-platform": slices.Concat(lbl("web", tcp(ClassLAN, "80", "443")),
		lbl("SeaweedFS", tcp(ClassCluster, "9333", "19333", "8080", "18080", "8888", "18888", "8081")),
		// Security 13/12: PostgreSQL (Patroni op de nodes zelf) alleen van de
		// clusternodes en de containers van het platform, zoals pg_hba; etcd
		// en de REST van Patroni alleen van de clusternodes.
		lbl("PostgreSQL", tcp(ClassCluster, "5432")), lbl("PostgreSQL vanuit de containers", tcp(ClassContainers, "5432")),
		lbl("etcd", tcp(ClassCluster, "2379", "2380")), lbl("Patroni", tcp(ClassCluster, "8008")),
		// /beheer → Systeemstatus vraagt de eigen node na vanuit het
		// Docker-netwerk van de app. Security MP-03 (21/12): alleen nog de
		// REST van Patroni (lezen; schrijven vraagt een wachtwoord). etcd en de
		// HTTP-API's van SeaweedFS zijn niet bereikbaar vanuit de containers
		// (docs/cluster-contract.md).
		lbl("Systeemstatus van de app (eigen node)", tcp(ClassContainers, "8008")),
		lbl("Virusscan: clamd (plugin, eigen node)", tcp(ClassContainers, "3310")),
		// Het platform als NAS (plugins nas-sftp, nas-ftp, nas-nfs, nas-smb;
		// standaard uit): de app publiceert de poorten altijd, maar er luistert
		// pas iets als de plugin aan staat. Alleen het eigen netwerk.
		lbl("SFTP (plugin)", tcp(ClassLAN, "2222")), lbl("FTP en FTPS (plugin)", tcp(ClassLAN, "2121", "30000:30009")),
		lbl("NFS (plugin)", tcp(ClassLAN, "2049")), lbl("SMB (plugin)", tcp(ClassLAN, "445")),
		// De printserver (plugin printserver, parameter printserver, 13/12): de
		// app publiceert IPP 631, LPD 515 en raw 9100-9109 (alleen met de
		// parameter); de aankondiger van AirPrint (mDNS) draait in het
		// hostnetwerk op 5353/udp. Alleen het eigen netwerk.
		lbl("Printserver: IPP en AirPrint (plugin)", tcp(ClassLAN, "631")), lbl("Printserver: LPD (plugin)", tcp(ClassLAN, "515")),
		lbl("Printserver: raw/JetDirect (plugin)", tcp(ClassLAN, "9100:9109")), lbl("Printserver: mDNS (plugin)", udp(ClassLAN, "5353")),
		// Synchroniseren (plugin sync, Syncthing-protocol): de app publiceert
		// 22000/tcp op elke node, dus ook op het VIP. 21027/udp is de lokale
		// ontdekking (broadcast, alleen hetzelfde VLAN; testronde media 8/12).
		lbl("Synchroniseren (Syncthing)", tcp(ClassLAN, "22000")), lbl("Synchroniseren: lokale ontdekking", udp(ClassLAN, "21027")),
		// Gaming (parameter gaming, 8/12): Moonlight Web op de VIP-node, de
		// WebRTC-stream op het IP van de node. Alleen het eigen netwerk.
		lbl("Gaming: Moonlight Web", tcp(ClassLAN, "8080")), lbl("Gaming: Moonlight WebRTC", udp(ClassLAN, "40000:40100")),
		// De camera-opnemer op de camera-node (rol camera, 7/12): alleen het
		// platform (een clusterlid) praat met hem.
		lbl("Camera-opnemer (rol camera)", tcp(ClassCluster, "8640")),
		// De browser-container (parameter browser, 8/12) op de browser-node:
		// alleen het platform op de VIP-node praat ermee.
		lbl("Browser (Chromium), van het platform", tcp(ClassCluster, "3000")),
		// De TURN-server van Gesprekken (parameter turn, 7/12): van buiten
		// (de router stuurt door naar het VIP), alleen actief op de node met
		// het VIP; elders luistert er niets.
		lbl("TURN (Gesprekken, van buiten)", tcp(ClassAny, "3478")), lbl("TURN (Gesprekken, van buiten)", udp(ClassAny, "3478", "49160:49200"))),
	// ModLab (plugin modlab, 13/12): de webinterface voor NPM en de LAN, de
	// telemetrie van de game-pc (FH6 Data Out), standaardpoorten.
	// Vanaf modlab 1.1.0 kan Lokale AI op dezelfde host (parameter
	// lokale_ai): er luistert pas iets als die aan staat.
	"modlab": slices.Concat(lbl("ModLab", tcp(ClassLAN, "8000")), lbl("ModLab: telemetrie (FH6 Data Out)", udp(ClassLAN, "5685")),
		lbl("HomeNeuron (als aan)", tcp(ClassLAN, "8095")), lbl("HomeNeuron: meetproxy naar Ollama (als aan)", tcp(ClassLAN, "11435"))),
	// Lokale AI (plugin lokale-ai, 13/12): de webinterface voor NPM en de
	// LAN, de meetproxy (alleen als LAI_PROXY_ENABLED). Ollama zelf (11434)
	// hoort niet bij de rol.
	"lokale-ai": slices.Concat(lbl("HomeNeuron", tcp(ClassLAN, "8095")), lbl("HomeNeuron: meetproxy naar Ollama", tcp(ClassLAN, "11435"))),
	"kubernetes": slices.Concat(lbl("k3s API", tcp(ClassLAN, "6443")), lbl("k3s", tcp(ClassCluster, "10250", "2379", "2380")),
		lbl("flannel", udp(ClassCluster, "8472", "51820"))),
}

// SoftwareByKey zoekt in de catalogus.
func SoftwareByKey(k string) (Software, bool) {
	i := slices.IndexFunc(Catalog, func(s Software) bool { return s.Key == k })
	if i < 0 {
		return Software{}, false
	}
	return Catalog[i], true
}

func (s Software) matchProc(p string) bool {
	return p != "" && slices.ContainsFunc(s.Procs, func(x string) bool { return strings.HasPrefix(p, x) })
}

func (s Software) matchUnit(u string) bool {
	return u != "" && slices.ContainsFunc(s.Units, func(x string) bool {
		if strings.HasSuffix(x, "@") {
			return strings.HasPrefix(u, x)
		}
		return u == x
	})
}

func (s Software) matchImage(img string) bool {
	if img == "" {
		return false
	}
	img = strings.ToLower(img)
	return slices.ContainsFunc(s.Images, func(x string) bool {
		// Het deel van het image na de registry en vóór de tag.
		name := img
		if i := strings.LastIndexByte(name, '@'); i >= 0 {
			name = name[:i]
		}
		if i := strings.LastIndexByte(name, ':'); i > strings.LastIndexByte(name, '/') {
			name = name[:i]
		}
		return name == x || strings.HasSuffix(name, "/"+x) || strings.Contains(x, "/") && strings.HasSuffix(name, x)
	})
}

// identify zoekt de software achter een proces, unit of image.
func identify(proc, unit, image string) (Software, bool) {
	for _, s := range Catalog {
		if s.matchImage(image) {
			return s, true
		}
	}
	for _, s := range Catalog {
		if s.matchProc(proc) || s.matchUnit(unit) {
			return s, true
		}
	}
	return Software{}, false
}

// catalogEntry returns the catalog entry with this key.
func catalogEntry(key string) Software {
	for _, s := range Catalog {
		if s.Key == key {
			return s
		}
	}
	return Software{}
}

// socketOwners are processes that hold a listening socket for another
// service (socket activation): systemd opens 111 for rpcbind before
// rpcbind runs, and the listener then shows systemd.
var socketOwners = map[string]bool{"systemd": true, "init": true}

// identifyPort recognises a port by number when the process does not
// tell: a socket systemd holds, or a listener without a process.
func identifyPort(proc, proto, port string) (Software, bool) {
	if proc != "" && !socketOwners[proc] {
		return Software{}, false
	}
	for _, key := range []string{"rpcbind", "corosync"} {
		for _, s := range Catalog {
			if s.Key != key {
				continue
			}
			for _, p := range s.Ports {
				if p.Proto == proto && p.Port == port {
					return s, true
				}
			}
		}
	}
	return Software{}, false
}
