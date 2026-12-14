package templates

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Incident 9/12: na een herstart van de Proxmox-host faalde ufw in
// clusterforge-01; INPUT stond op DROP zonder regels en de node ontving
// niets meer. keepalived hoorde zijn peers niet, werd MASTER en nam het VIP,
// terwijl de server daar de database niet bereikte. Elke keepalived.conf van
// een template krijgt daarom een isolatiecheck: een node neemt een VIP alleen
// als hij minstens één peer bereikt (of, als alle peers weg zijn, de
// gateway: dan is hij de laatste overlevende en niet zelf afgesloten). Een
// geïsoleerde node gaat naar FAULT. Heeft de template een eigen VIP voor
// PostgreSQL, dan moet ook dat VIP op 5432 antwoorden; die check is traag
// (30 s), zodat een gewone Patroni-failover het VIP van de app niet laat
// verhuizen.

const (
	// IsolationScript is het script dat keepalived elke paar seconden draait.
	IsolationScript = "/usr/local/lib/clusterforge/cf-vip-isolatie.sh"
	isolationPeers  = "chk_cf_isolatie"
	isolationDB     = "chk_cf_database"
)

// isolationScriptContent: cf-vip-isolatie.sh peers [ip...] of db host:poort.
const isolationScriptContent = `#!/bin/bash
# Beheerd door ClusterForge. keepalived draait dit om te weten of deze node
# een VIP mag houden (incident 9/12: een node achter een kapotte firewall nam
# het VIP terwijl hij niets meer ontving).
#   cf-vip-isolatie.sh peers <ip>...   0 als minstens één peer antwoordt; zijn
#                                      ze allemaal weg, dan telt de gateway
#   cf-vip-isolatie.sh db <host:poort> 0 als de database TCP aanneemt
set -u

# reach: ping, of zonder ping een TCP-verbinding naar poort 22. "Connection
# refused" is ook een antwoord; alleen een time-out telt als onbereikbaar.
reach() {
  if command -v ping >/dev/null 2>&1; then
    ping -n -q -c 1 -W 1 "$1" >/dev/null 2>&1 && return 0
  fi
  timeout 1 bash -c "exec 3<>/dev/tcp/$1/22" >/dev/null 2>&1
  [ $? -ne 124 ]
}

case "${1:-}" in
  peers)
    shift
    [ $# -eq 0 ] && exit 0
    for p in "$@"; do
      reach "$p" && exit 0
    done
    gw=$(ip -4 route show default 2>/dev/null | awk '/default/ {print $3; exit}')
    if [ -n "$gw" ] && reach "$gw"; then
      exit 0
    fi
    logger -t cf-vip-isolatie "geen peer ($*) en geen gateway (${gw:-geen}) bereikbaar: deze node is geïsoleerd en houdt geen VIP" 2>/dev/null
    exit 1
    ;;
  db)
    hp=${2:-}
    [ -z "$hp" ] && exit 0
    host=${hp%:*}
    port=${hp##*:}
    timeout 2 bash -c "exec 3<>/dev/tcp/$host/$port" >/dev/null 2>&1 && exit 0
    logger -t cf-vip-isolatie "database $hp niet bereikbaar: deze node houdt geen VIP" 2>/dev/null
    exit 1
    ;;
esac
exit 0
`

// isolationTarget geeft de peers (zelfde rol) en het adres van de database
// (VIP:5432 bij PostgreSQL met een eigen VIP), of leeg.
func (t *Template) isolationTarget(c Context, data map[string]any) (peers []string, db string) {
	if c.Node != nil {
		for _, n := range c.Nodes {
			if n.Role == c.Node.Role && n.Hostname != c.Node.Hostname {
				if a, err := netip.ParseAddr(n.Address); err == nil {
					peers = append(peers, a.String())
				}
			}
		}
	}
	if d := t.Database; d != nil && d.Engine == "postgresql" && d.VIP != "" {
		if s, err := expandString(d.VIP, data); err == nil {
			if a, err := netip.ParseAddr(strings.TrimSpace(s)); err == nil {
				db = netip.AddrPortFrom(a, 5432).String()
			}
		}
	}
	return peers, db
}

// withIsolationCheck voegt de isolatiecheck toe aan de keepalived.conf van
// de stappen, met het script als stap ervoor.
func withIsolationCheck(steps []Step, peers []string, db string) []Step {
	i := slices.IndexFunc(steps, func(s Step) bool { return s.File != nil && s.File.Path == KeepalivedConf })
	if i < 0 || strings.Contains(steps[i].File.Content, isolationPeers) {
		return steps
	}
	f := *steps[i].File
	f.Content = AddIsolationCheck(f.Content, peers, db)
	steps[i].File = &f
	script := Step{Step: protocol.Step{File: &protocol.FileStep{Path: IsolationScript, Content: isolationScriptContent, Mode: "0755"}}}
	script.Title = title(script.Step)
	return slices.Insert(steps, i, script)
}

// AddIsolationCheck zet de vrrp_scripts vóór de eerste vrrp_instance en
// volgt ze in elke vrrp_instance (een bestaand track_script-blok krijgt ze
// erbij, anders komt er een).
func AddIsolationCheck(content string, peers []string, db string) string {
	lines := strings.Split(content, "\n")
	var b strings.Builder
	b.WriteString("# Isolatiecheck (incident 9/12): geen VIP zonder peer of gateway")
	if db != "" {
		b.WriteString(", of zonder de database")
	}
	b.WriteString(".\n")
	fmt.Fprintf(&b, "vrrp_script %s {\n    script \"%s peers %s\"\n    interval 2\n    timeout 6\n    fall 2\n    rise 2\n}\n",
		isolationPeers, IsolationScript, strings.Join(peers, " "))
	if db != "" {
		fmt.Fprintf(&b, "vrrp_script %s {\n    script \"%s db %s\"\n    interval 2\n    timeout 3\n    fall 15\n    rise 2\n}\n",
			isolationDB, IsolationScript, db)
	}
	b.WriteString("\n")
	names := []string{isolationPeers}
	if db != "" {
		names = append(names, isolationDB)
	}
	var out []string
	inserted := false
	depth, inst, track := 0, -1, false
	for _, line := range lines {
		code, _, _ := strings.Cut(line, "#")
		code, _, _ = strings.Cut(code, "!")
		f := strings.Fields(code)
		opens, closes := strings.Count(code, "{"), strings.Count(code, "}")
		if len(f) > 0 && f[0] == "vrrp_instance" && depth == 0 {
			if !inserted {
				out = append(out, strings.Split(strings.TrimRight(b.String(), "\n"), "\n")...)
				out = append(out, "")
				inserted = true
			}
			inst, track = depth, false
		}
		if inst >= 0 && depth == inst+1 && len(f) > 0 && f[0] == "track_script" && opens > closes {
			out = append(out, line)
			for _, n := range names {
				out = append(out, "        "+n)
			}
			track = true
			depth += opens - closes
			continue
		}
		if inst >= 0 && depth+opens-closes == inst && closes > 0 {
			// Het einde van de vrrp_instance.
			if !track {
				out = append(out, "    track_script {")
				for _, n := range names {
					out = append(out, "        "+n)
				}
				out = append(out, "    }")
			}
			inst = -1
		}
		out = append(out, line)
		depth += opens - closes
	}
	return strings.Join(out, "\n")
}
