package opnsense

// Welke aanroepen van de OPNsense-API ClusterForge doet (fase 34). De agent
// voert elke wijziging uit die er goed uitziet; hier staat wat de GUI mag:
// pad, velden, welk onderdeel opnieuw geladen wordt en of de wijziging de
// toegang kan raken (dan tik je de naam van het cluster over).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	segUUID  = `(?P<uuid>[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`
	aliasKey = `enabled|name|type|proto|interface|counters|updatefreq|content|path_expression|authtype|username|password|categories|description`
)

// Level zegt hoe voorzichtig een wijziging is.
const (
	// LevelNormal: herstelpunt, timer en proeven.
	LevelNormal = "normal"
	// LevelAccess: kan de toegang tot de firewall raken (regels, NAT,
	// interfaces, CARP); je tikt de naam van het cluster over.
	LevelAccess = "access"
)

type rule struct {
	path *regexp.Regexp
	// root is de enige sleutel van het lichaam ("alias"); leeg is een
	// aanroep zonder lichaam.
	root  string
	keys  *regexp.Regexp
	title func(m map[string]string, body map[string]any) string
	// apply is de aanroep die de wijziging actief maakt.
	apply string
	level string
	// each: niet gesynchroniseerd, dus op elke firewall apart (plugins).
	each bool
}

func rl(path, root, keys, apply, level string, title func(m map[string]string, body map[string]any) string) *rule {
	x := &rule{path: regexp.MustCompile("^" + path + "$"), root: root, apply: apply, level: level, title: title}
	if keys != "" {
		x.keys = regexp.MustCompile("^(" + keys + ")$")
	}
	return x
}

func (x *rule) onEach() *rule {
	x.each = true
	return x
}

// field geeft een veld uit het lichaam als tekst.
func field(body map[string]any, root, key string) string {
	m, _ := body[root].(map[string]any)
	if m == nil {
		return ""
	}
	return fmt.Sprint(m[key])
}

// Velden van firewall- en NAT-regels verschillen per versie; de wortel
// ("rule") en het pad houden ze binnen dat onderdeel.
const ruleKey = `[a-z][a-z0-9_-]{0,40}`

func ruleTitle(what, verb string) func(map[string]string, map[string]any) string {
	return func(_ map[string]string, b map[string]any) string {
		d := field(b, "rule", "description")
		if d == "" || d == "<nil>" {
			d = field(b, "rule", "descr")
		}
		if d != "" && d != "<nil>" {
			return what + " \u201c" + d + "\u201d " + verb
		}
		return what + " " + verb
	}
}

func toggleTitle(what string) func(map[string]string, map[string]any) string {
	return func(m map[string]string, _ map[string]any) string {
		switch m["on"] {
		case "1":
			return what + " aanzetten"
		case "0":
			return what + " uitzetten"
		}
		return what + " aan/uit"
	}
}

// natRules zijn de regels voor één soort regels (filter, d_nat ...): elk
// raakt mogelijk de toegang.
func natRules(ctrl, what string) []*rule {
	apply := "firewall/" + ctrl + "/apply"
	return []*rule{
		rl(`firewall/`+ctrl+`/addRule`, "rule", ruleKey, apply, LevelAccess, ruleTitle(what, "toevoegen")),
		rl(`firewall/`+ctrl+`/setRule/`+segUUID, "rule", ruleKey, apply, LevelAccess, ruleTitle(what, "wijzigen")),
		rl(`firewall/`+ctrl+`/delRule/`+segUUID, "", "", apply, LevelAccess,
			func(map[string]string, map[string]any) string { return what + " verwijderen" }),
		rl(`firewall/`+ctrl+`/toggleRule/`+segUUID+`(/(?P<on>[01]))?`, "", "", apply, LevelAccess, toggleTitle(what)),
	}
}

// items zijn de regels voor een lijst in een MVC-model met
// add<X>/set<X>/del<X>/toggle<X> (zoals unbound/settings/addHostOverride).
func items(base, x, root, what, apply, level string) []*rule {
	named := func(verb string) func(map[string]string, map[string]any) string {
		return func(_ map[string]string, b map[string]any) string {
			for _, k := range []string{"description", "descr", "hostname", "host", "name", "domain", "network", "vlanif", "subnet"} {
				if v := field(b, root, k); v != "" && v != "<nil>" {
					return what + " " + v + " " + verb
				}
			}
			return what + " " + verb
		}
	}
	out := []*rule{
		rl(base+`/add`+x, root, ruleKey, apply, level, named("toevoegen")),
		rl(base+`/set`+x+`/`+segUUID, root, ruleKey, apply, level, named("wijzigen")),
		rl(base+`/del`+x+`/`+segUUID, "", "", apply, level,
			func(map[string]string, map[string]any) string { return what + " verwijderen" }),
	}
	if x != "Item" || !strings.HasPrefix(base, "interfaces/") {
		out = append(out, rl(base+`/toggle`+x+`/`+segUUID+`(/(?P<on>[01]))?`, "", "", apply, level, toggleTitle(what)))
	}
	return out
}

// netRules zijn M3: netwerk, routering, DHCP en DNS.
var netRules = slices.Concat(
	items("interfaces/vip_settings", "Item", "vip", "VIP", "interfaces/vip_settings/reconfigure", LevelAccess),
	items("interfaces/vlan_settings", "Item", "vlan", "VLAN", "interfaces/vlan_settings/reconfigure", LevelAccess),
	items("routing/settings", "Gateway", "gateway_item", "gateway", "routing/settings/reconfigure", LevelAccess),
	items("routes/routes", "route", "route", "statische route", "routes/routes/reconfigure", LevelAccess),
	items("unbound/settings", "HostOverride", "host", "DNS-override", "unbound/service/reconfigure", LevelNormal),
	items("unbound/settings", "HostAlias", "alias", "DNS-alias", "unbound/service/reconfigure", LevelNormal),
	items("unbound/settings", "DomainOverride", "domain", "domein-override", "unbound/service/reconfigure", LevelNormal),
	items("kea/dhcpv4", "Reservation", "reservation", "DHCP-reservatie", "kea/service/reconfigure", LevelNormal),
	items("dnsmasq/settings", "Host", "host", "Dnsmasq-host", "dnsmasq/service/reconfigure", LevelNormal),
	// Fase 40 M4: DHCP-bereiken, DNS-doorsturing, syslog en cron.
	items("kea/dhcpv4", "Subnet", "subnet4", "Kea-subnet", "kea/service/reconfigure", LevelNormal),
	items("dnsmasq/settings", "Range", "range", "DHCP-bereik", "dnsmasq/service/reconfigure", LevelNormal),
	items("unbound/settings", "Forward", "dot", "DNS-doorsturing", "unbound/service/reconfigure", LevelNormal),
	items("syslog/settings", "Destination", "destination", "syslog-bestemming", "syslog/service/reconfigure", LevelNormal),
	items("cron/settings", "Job", "job", "cronjob", "cron/service/reconfigure", LevelNormal),
	[]*rule{
		rl(`kea/dhcpv4/set`, "dhcpv4", `general|lexpire|ha`, "kea/service/reconfigure", LevelNormal,
			func(map[string]string, map[string]any) string { return "Kea-instellingen wijzigen" }),
		rl(`dnsmasq/settings/set`, "dnsmasq", ruleKey, "dnsmasq/service/reconfigure", LevelNormal,
			func(map[string]string, map[string]any) string { return "Dnsmasq-instellingen wijzigen" }),
		rl(`unbound/settings/set`, "unbound", `general|advanced|acls|dnsbl|forwarding`, "unbound/service/reconfigure", LevelNormal,
			func(map[string]string, map[string]any) string { return "Unbound-instellingen wijzigen" }),
	},
)

var svcWord = map[string]string{"start": "starten", "stop": "stoppen", "restart": "herstarten"}

// opsRules zijn M4: VPN, diensten, plugins en staten.
var opsRules = slices.Concat(
	items("wireguard/client", "Client", "client", "WireGuard-peer", "wireguard/service/reconfigure", LevelNormal),
	items("wireguard/server", "Server", "server", "WireGuard-instantie", "wireguard/service/reconfigure", LevelAccess),
	items("openvpn/instances", "", "instance", "OpenVPN-instantie", "openvpn/service/reconfigure", LevelAccess),
	[]*rule{
		rl(`core/service/(?P<cmd>start|stop|restart)/(?P<svc>[a-z0-9_-]{1,40})(/(?P<id>[A-Za-z0-9_.-]{1,64}))?`, "", "", "", LevelNormal,
			func(m map[string]string, _ map[string]any) string {
				name := m["svc"]
				if m["id"] != "" {
					name += " (" + m["id"] + ")"
				}
				return "dienst " + name + " " + svcWord[m["cmd"]]
			}),
		rl(`core/firmware/(?P<cmd>install|remove)/(?P<pkg>os-[a-z0-9_.-]{1,60})`, "", "", "", LevelNormal,
			func(m map[string]string, _ map[string]any) string {
				if m["cmd"] == "install" {
					return "plugin " + m["pkg"] + " installeren"
				}
				return "plugin " + m["pkg"] + " verwijderen"
			}).onEach(),
		rl(`diagnostics/firewall/del_state/(?P<id>[0-9a-f]{1,32})/(?P<creator>[0-9a-f]{1,16})`, "", "", "", LevelNormal,
			func(map[string]string, map[string]any) string { return "verbinding (pf-staat) wissen" }),
	},
)

// secRules zijn fase 40 M5: certificaten, gebruikers en groepen, IPsec, IDS
// en de shaper. Gebruikers root en clusterforge raakt ClusterForge nooit
// (zie protectedCalls).
var secRules = slices.Concat(
	items("trust/cert", "", "cert", "certificaat", "", LevelAccess),
	items("trust/ca", "", "ca", "certificaatautoriteit", "", LevelAccess),
	items("system/user", "", "user", "gebruiker", "", LevelAccess),
	items("system/group", "", "group", "groep", "", LevelAccess),
	items("ipsec/connections", "Connection", "connection", "IPsec-verbinding", "ipsec/service/reconfigure", LevelAccess),
	items("ipsec/connections", "Local", "local", "IPsec: eigen authenticatie", "ipsec/service/reconfigure", LevelAccess),
	items("ipsec/connections", "Remote", "remote", "IPsec: authenticatie van de andere kant", "ipsec/service/reconfigure", LevelAccess),
	items("ipsec/connections", "Child", "child", "IPsec-tunnel (child)", "ipsec/service/reconfigure", LevelAccess),
	[]*rule{
		rl(`ipsec/pre_shared_keys/addItem`, "preSharedKey", `ident|remote_ident|keyType|Key|description`, "ipsec/service/reconfigure", LevelAccess,
			func(map[string]string, map[string]any) string { return "IPsec-sleutel toevoegen" }),
		rl(`ipsec/pre_shared_keys/setItem/`+segUUID, "preSharedKey", `ident|remote_ident|keyType|Key|description`, "ipsec/service/reconfigure", LevelAccess,
			func(map[string]string, map[string]any) string { return "IPsec-sleutel wijzigen" }),
		rl(`ipsec/pre_shared_keys/delItem/`+segUUID, "", "", "ipsec/service/reconfigure", LevelAccess,
			func(map[string]string, map[string]any) string { return "IPsec-sleutel verwijderen" }),
		rl(`ids/settings/set`, "ids", `general`, "ids/service/reconfigure", LevelAccess,
			func(map[string]string, map[string]any) string { return "IDS/IPS-instellingen wijzigen" }),
	},
	items("ids/settings", "Policy", "policy", "IDS-beleid", "ids/service/reconfigure", LevelAccess),
	items("trafficshaper/settings", "Pipe", "pipe", "shaper-pipe", "trafficshaper/service/reconfigure", LevelAccess),
	items("trafficshaper/settings", "Queue", "queue", "shaper-wachtrij", "trafficshaper/service/reconfigure", LevelAccess),
	items("trafficshaper/settings", "Rule", "rule", "shaper-regel", "trafficshaper/service/reconfigure", LevelAccess),
)

var rules = append(append(append(append(append(append(append(append(append([]*rule{
	rl(`firewall/filter/moveRuleBefore/`+segUUID+`/(?P<before>[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`, "", "",
		"firewall/filter/apply", LevelAccess, func(map[string]string, map[string]any) string { return "firewallregel verplaatsen" }),
},
	natRules("filter", "firewallregel")...),
	natRules("d_nat", "port forward")...),
	natRules("source_nat", "uitgaande NAT-regel")...),
	natRules("one_to_one", "1:1-regel")...),
	natRules("npt", "NPT-regel")...),
	netRules...),
	opsRules...),
	secRules...),
	baseRules...)

var baseRules = []*rule{
	// --- Aliassen -------------------------------------------------------
	rl(`firewall/alias/addItem`, "alias", aliasKey, "firewall/alias/reconfigure", LevelNormal,
		func(_ map[string]string, b map[string]any) string {
			return "alias " + field(b, "alias", "name") + " aanmaken"
		}),
	rl(`firewall/alias/setItem/`+segUUID, "alias", aliasKey, "firewall/alias/reconfigure", LevelNormal,
		func(_ map[string]string, b map[string]any) string {
			if n := field(b, "alias", "name"); n != "" {
				return "alias " + n + " wijzigen"
			}
			return "alias wijzigen"
		}),
	rl(`firewall/alias/delItem/`+segUUID, "", "", "firewall/alias/reconfigure", LevelNormal,
		func(map[string]string, map[string]any) string { return "alias verwijderen" }),
	rl(`firewall/alias/toggleItem/`+segUUID+`(/(?P<on>[01]))?`, "", "", "firewall/alias/reconfigure", LevelNormal, toggleTitle("alias")),
}

// Plan is wat de server van een reeks aanroepen maakt.
type Plan struct {
	Titles []string           `json:"titles"`
	Apply  []protocol.OPNCall `json:"apply"`
	Level  string             `json:"level"`
	// Secret zijn de geheime velden (punt-paden, zoals vip.password); ze
	// gaan versleuteld in de taak en nooit in de uitvoer.
	Secret []string `json:"secret,omitempty"`
	// Each: op elke firewall apart in plaats van synchroniseren.
	Each bool `json:"each,omitempty"`
}

// secretFields zijn veldnamen die altijd geheim zijn, in elk onderdeel.
var secretFields = []string{"password", "psk", "secret", "privkey", "private_key", "pre_shared_key", "presharedkey", "key", "prv_payload", "apikeys", "otp_seed"}

// secretPaths geeft de geheime velden die in body staan.
func secretPaths(body map[string]any) []string {
	var out []string
	for root, v := range body {
		inner, ok := v.(map[string]any)
		if !ok {
			continue
		}
		for k := range inner {
			if slices.Contains(secretFields, strings.ToLower(k)) {
				out = append(out, root+"."+k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Title is één zin voor de taak en het logboek.
func (p Plan) Title() string {
	if len(p.Titles) == 1 {
		return capitalize(p.Titles[0])
	}
	return capitalize(p.Titles[0]) + fmt.Sprintf(" (+%d)", len(p.Titles)-1)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// check zoekt voor elke aanroep de regel en bouwt het plan.
func check(calls []protocol.OPNCall) (Plan, error) {
	if len(calls) == 0 {
		return Plan{}, fmt.Errorf("geen aanroepen")
	}
	if len(calls) > 50 {
		return Plan{}, fmt.Errorf("te veel aanroepen in één wijziging (hoogstens 50)")
	}
	p := Plan{Level: LevelNormal}
	var apply []string
	for _, c := range calls {
		x, m, err := match(c)
		if err != nil {
			return Plan{}, err
		}
		p.Titles = append(p.Titles, x.title(m, c.Body))
		if x.apply != "" && !slices.Contains(apply, x.apply) {
			apply = append(apply, x.apply)
		}
		if x.level == LevelAccess {
			p.Level = LevelAccess
		}
		p.Each = p.Each || x.each
		for _, sp := range secretPaths(c.Body) {
			if !slices.Contains(p.Secret, sp) {
				p.Secret = append(p.Secret, sp)
			}
		}
	}
	if p.Each {
		for _, c := range calls {
			if x, _, _ := match(c); !x.each {
				return Plan{}, fmt.Errorf("plugins installeren of verwijderen gaat apart van andere wijzigingen")
			}
		}
	}
	sort.Strings(apply)
	for _, a := range apply {
		p.Apply = append(p.Apply, protocol.OPNCall{Path: a})
	}
	return p, nil
}

func match(c protocol.OPNCall) (*rule, map[string]string, error) {
	if !protocol.ValidOPNsenseAPIPath(c.Path) {
		return nil, nil, fmt.Errorf("ongeldig API-pad %q", c.Path)
	}
	for _, x := range rules {
		sm := x.path.FindStringSubmatch(c.Path)
		if sm == nil {
			continue
		}
		m := map[string]string{}
		for i, n := range x.path.SubexpNames() {
			if n != "" {
				m[n] = sm[i]
			}
		}
		if err := x.checkBody(c); err != nil {
			return nil, nil, err
		}
		return x, m, nil
	}
	return nil, nil, fmt.Errorf("ClusterForge doet %s niet", c.Path)
}

func (x *rule) checkBody(c protocol.OPNCall) error {
	if x.root == "" {
		if len(c.Body) > 0 {
			return fmt.Errorf("%s heeft geen velden", c.Path)
		}
		return nil
	}
	if len(c.Body) != 1 {
		return fmt.Errorf("%s verwacht precies één onderdeel %q", c.Path, x.root)
	}
	inner, ok := c.Body[x.root].(map[string]any)
	if !ok {
		return fmt.Errorf("%s verwacht velden onder %q", c.Path, x.root)
	}
	for k, v := range inner {
		if x.keys == nil || !x.keys.MatchString(k) {
			return fmt.Errorf("veld %s mag niet bij %s", k, c.Path)
		}
		if err := scalar(k, v, true); err != nil {
			return err
		}
	}
	return nil
}

// scalar keurt een veldwaarde: tekst, getal of waar/onwaar, en bij nested
// één niveau dieper (zoals source.network bij port forwards).
func scalar(k string, v any, nested bool) error {
	switch t := v.(type) {
	case string:
		if len(t) > 65536 {
			return fmt.Errorf("veld %s is te lang", k)
		}
	case bool, float64, nil:
	case map[string]any:
		if !nested {
			return fmt.Errorf("veld %s is te diep genest", k)
		}
		for kk, vv := range t {
			if !subKey.MatchString(kk) {
				return fmt.Errorf("veld %s.%s mag niet", k, kk)
			}
			if err := scalar(k+"."+kk, vv, false); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("veld %s moet tekst zijn", k)
	}
	return nil
}

var subKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,40}$`)

// viewerReads are the reads of the OPNsense API for a read-only user: what
// the pages of OPNsense show. The API gives every setting of every plugin,
// with keys and passwords; those, and what a newer OPNsense or a plugin adds,
// are for administrators until they are in this list.
var viewerReads = regexp.MustCompile(`^(` + strings.Join([]string{
	`core/service/search`,
	`core/system/status`,
	`core/firmware/(status|info|running)`,
	`cron/settings/searchJobs`,
	`diagnostics/firewall/(log|query_states|query_pf_top|pf_statistics.*)`,
	`diagnostics/interface/(getArp|getNdp|getRoutes|getInterfaceNames|getInterfaceStatistics|getProtocolStatistics)`,
	`diagnostics/system/system[A-Za-z]+`,
	`diagnostics/traffic/(interface|top/.+)`,
	`dhcpv4/leases/searchLease`,
	`dhcpv6/leases/searchLease`,
	`dnsmasq/leases/search`,
	`dnsmasq/settings/search(Host|Range)`,
	`firewall/alias/searchItem`,
	`firewall/(filter|d_nat|source_nat|one_to_one|npt)/searchRule`,
	`ids/settings/searchPolicy`,
	`interfaces/(vip|vlan)_settings/searchItem`,
	`ipsec/connections/search(Child|Connection)`,
	`ipsec/sessions/search(Phase1|Phase2)`,
	`kea/(leases4|leases6)/search`,
	`kea/dhcpv4/search(Reservation|Subnet)`,
	`openvpn/service/search(Routes|Sessions)`,
	`routes/routes/searchroute`,
	`routes/gateway/status`,
	`routing/settings/searchGateway`,
	`syslog/settings/searchDestinations`,
	`system/group/search`,
	`trafficshaper/settings/search(Pipes|Queues|Rules)`,
	`unbound/settings/search(DomainOverride|Forward|HostOverride)`,
	`wireguard/service/show`,
}, `|`) + `)$`)

// readAllowed: een beheerder leest alles behalve de API-sleutels zelf; een
// kijker alleen wat de pagina's tonen.
func readAllowed(path string, admin bool) bool {
	if strings.HasPrefix(path, "auth/") || strings.Contains(strings.ToLower(path), "apikey") {
		return false
	}
	return admin || viewerReads.MatchString(path)
}

// forViewer leaves the secret fields (secretFields) of the rows of a list
// out for a read-only user, whatever the columns of this version are.
func forViewer(data json.RawMessage) json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var list map[string]any
	if d.Decode(&list) != nil {
		return data
	}
	rows, _ := list["rows"].([]any)
	changed := false
	for _, r := range rows {
		row, _ := r.(map[string]any)
		for k := range row {
			if slices.Contains(secretFields, strings.ToLower(k)) {
				delete(row, k)
				changed = true
			}
		}
	}
	if !changed {
		return data
	}
	out, err := json.Marshal(list)
	if err != nil {
		return json.RawMessage("null")
	}
	return out
}

// IsSearch is true voor een zoekopdracht (search* of get* met POST), zoals
// firewall/alias/searchItem.
func IsSearch(path string) bool {
	parts := strings.Split(path, "/")
	return len(parts) >= 3 && (strings.HasPrefix(parts[2], "search") || strings.HasPrefix(parts[2], "query_"))
}
