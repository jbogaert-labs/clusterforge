package templates

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Incident 13/12 (media-VIP onbereikbaar na failover): na de uitval van I9
// nam media2 het VIP 192.168.10.145 over, maar OPNsense hield in zijn
// ARP-tabel de MAC van media1. Toen media1 terugkwam, stuurde hij (ip_forward
// door Docker) de pakketten voor het VIP door: ping kwam erdoor, TCP strandde
// in zijn FORWARD-policy DROP. Eén gratuitous ARP vanaf media2 loste het op.
//
// Elke keepalived.conf van een template krijgt daarom:
//   - vrrp_garp_master_refresh 60 en _repeat 2 in global_defs: de MASTER
//     herhaalt elke minuut zijn GARP, zodat een verouderde ARP-entry op de
//     router hoogstens een minuut blijft staan;
//   - een notify-script per vrrp_instance (cf-vip-garp.sh) dat na de
//     overname wacht tot de stack gezond is (de vrrp_scripts van die
//     instance antwoorden 0) en dan nog een GARP stuurt met arping;
//   - het pakket iputils-arping.

const (
	// GARPScript is het notify-script van keepalived.
	GARPScript = "/usr/local/lib/clusterforge/cf-vip-garp.sh"
	// GARPList zegt per vrrp_instance welke VIP's op welke interface staan
	// en welke checks "gezond" betekenen.
	GARPList = "/usr/local/lib/clusterforge/cf-vip-garp.list"
	// ArpingPackage geeft arping op Debian en Ubuntu.
	ArpingPackage = "iputils-arping"
	// GARPRefresh en GARPRefreshRepeat: hoe vaak de MASTER zijn GARP
	// herhaalt (seconden) en hoeveel per keer.
	GARPRefresh       = 60
	GARPRefreshRepeat = 2
)

// garpScriptContent: notify-script, plus "nu [instance]" om met de hand
// meteen een GARP te sturen.
const garpScriptContent = `#!/bin/bash
# Beheerd door ClusterForge (incident 13/12: verouderde ARP-entry op de
# router na een VIP-overname). keepalived roept dit op bij elke
# toestandswissel:  cf-vip-garp.sh INSTANCE <naam> <MASTER|BACKUP|FAULT> <prio>
# Word deze node MASTER, dan wacht het op de achtergrond (hoogstens 10 min)
# tot de checks van die instance slagen, en stuurt dan een gratuitous ARP
# voor elk VIP, zodat routers en switches de MAC van deze node leren.
#   cf-vip-garp.sh nu [naam]   meteen een GARP voor de VIP's die hier staan
set -u
LIST=${CF_GARP_LIST:-/usr/local/lib/clusterforge/cf-vip-garp.list}
RUN=${CF_GARP_RUN:-/run/cf-vip-garp}
WAIT=${CF_GARP_WAIT:-600}
STEP=${CF_GARP_STEP:-5}

log() { logger -t cf-vip-garp "$*" 2>/dev/null; echo "$*"; }

names() {
  [ -n "${1:-}" ] && { echo "$1"; return; }
  [ -r "$LIST" ] || return 0
  while read -r kind name _; do
    [ "$kind" = vip ] && echo "$name"
  done < "$LIST" | sort -u
}

# garp <naam>: GARP voor elk VIP van de instance dat hier staat.
garp() {
  local sent=0 kind name rest dev vip
  [ -r "$LIST" ] || return 1
  while read -r kind name rest; do
    [ "$kind" = vip ] && [ "$name" = "$1" ] || continue
    read -r dev vip <<<"$rest"
    ip -o -4 addr show dev "$dev" 2>/dev/null | grep -q "inet $vip/" || continue
    if ! command -v arping >/dev/null 2>&1; then
      log "$1: arping ontbreekt (pakket iputils-arping); geen GARP voor $vip"
      continue
    fi
    arping -q -U -c 2 -I "$dev" "$vip" </dev/null >/dev/null 2>&1
    arping -q -A -c 2 -I "$dev" "$vip" </dev/null >/dev/null 2>&1
    log "$1: gratuitous ARP gestuurd voor $vip op $dev"
    sent=$((sent + 1))
  done < "$LIST"
  [ "$sent" -gt 0 ]
}

# healthy <naam>: alle checks van de instance geven 0.
healthy() {
  local kind name cmd
  [ -r "$LIST" ] || return 0
  while read -r kind name cmd; do
    [ "$kind" = check ] && [ "$name" = "$1" ] || continue
    timeout 60 bash -c "$cmd" </dev/null >/dev/null 2>&1 || return 1
  done < "$LIST"
  return 0
}

case "${1:-}" in
  nu)
    rc=1
    for n in $(names "${2:-}"); do garp "$n" && rc=0; done
    exit $rc
    ;;
  wacht)
    name=${2:-}
    start=$SECONDS
    while [ $((SECONDS - start)) -lt "$WAIT" ]; do
      if healthy "$name"; then
        garp "$name" && log "$name: stack gezond na $((SECONDS - start)) s, extra GARP gestuurd"
        exit 0
      fi
      sleep "$STEP"
    done
    garp "$name" && log "$name: stack na $WAIT s nog niet gezond; toch een GARP gestuurd"
    exit 0
    ;;
  INSTANCE)
    name=${2:-}
    state=${3:-}
    [ -n "$name" ] || exit 0
    mkdir -p "$RUN"
    pidf="$RUN/$name.pid"
    if [ -f "$pidf" ]; then
      kill "$(cat "$pidf")" 2>/dev/null
      rm -f "$pidf"
    fi
    [ "$state" = MASTER ] || exit 0
    setsid "$0" wacht "$name" </dev/null >/dev/null 2>&1 &
    echo $! >"$pidf"
    ;;
esac
exit 0
`

// keepalivedInstance is wat de GARP-lijst van een vrrp_instance nodig heeft.
type keepalivedInstance struct {
	Name      string
	Interface string
	// VIPs: adres zonder prefix met de interface waar het op staat.
	VIPs   [][2]string
	Tracks []string
}

// parseKeepalived leest de vrrp_instances en de vrrp_scripts (naam →
// commando) van een keepalived.conf.
func parseKeepalived(content string) ([]keepalivedInstance, map[string]string) {
	var out []keepalivedInstance
	scripts := map[string]string{}
	depth := 0
	inst, script, block := -1, -1, ""
	var cur *keepalivedInstance
	curScript := ""
	for line := range strings.SplitSeq(content, "\n") {
		code, _, _ := strings.Cut(line, "#")
		code, _, _ = strings.Cut(code, "!")
		f := strings.Fields(code)
		opens, closes := strings.Count(code, "{"), strings.Count(code, "}")
		switch {
		case depth == 0 && len(f) >= 2 && f[0] == "vrrp_instance":
			out = append(out, keepalivedInstance{Name: f[1]})
			cur, inst = &out[len(out)-1], depth
		case depth == 0 && len(f) >= 2 && f[0] == "vrrp_script":
			curScript, script = f[1], depth
		case script >= 0 && depth == script+1 && len(f) >= 2 && f[0] == "script":
			if _, rest, ok := strings.Cut(code, "script"); ok {
				scripts[curScript] = strings.Trim(strings.TrimSpace(rest), `"`)
			}
		case cur != nil && depth == inst+1 && len(f) >= 2 && f[0] == "interface":
			cur.Interface = f[1]
		case cur != nil && depth == inst+1 && len(f) >= 1 && (f[0] == "virtual_ipaddress" || f[0] == "track_script") && opens > closes:
			block = f[0]
		case cur != nil && depth == inst+2 && block != "" && len(f) >= 1 && f[0] != "}":
			if block == "track_script" {
				cur.Tracks = append(cur.Tracks, f[0])
				break
			}
			addr, _, _ := strings.Cut(f[0], "/")
			dev := ""
			if i := slices.Index(f, "dev"); i >= 0 && i+1 < len(f) {
				dev = f[i+1]
			}
			cur.VIPs = append(cur.VIPs, [2]string{addr, dev})
		}
		depth += opens - closes
		if cur != nil && depth <= inst+1 {
			block = ""
		}
		if cur != nil && depth <= inst {
			cur, inst = nil, -1
		}
		if script >= 0 && depth <= script {
			script = -1
		}
	}
	for i := range out {
		for j := range out[i].VIPs {
			if out[i].VIPs[j][1] == "" {
				out[i].VIPs[j][1] = out[i].Interface
			}
		}
	}
	return out, scripts
}

// GARPList maakt de inhoud van cf-vip-garp.list uit een keepalived.conf.
func garpList(content string) string {
	insts, scripts := parseKeepalived(content)
	var b strings.Builder
	b.WriteString("# Beheerd door ClusterForge: VIP's en checks per vrrp_instance voor cf-vip-garp.sh.\n")
	b.WriteString("# vip <instance> <interface> <adres>\n# check <instance> <commando>\n")
	for _, in := range insts {
		for _, v := range in.VIPs {
			if v[1] == "" {
				continue
			}
			fmt.Fprintf(&b, "vip %s %s %s\n", in.Name, v[1], v[0])
		}
		for _, t := range in.Tracks {
			if cmd := scripts[t]; cmd != "" {
				fmt.Fprintf(&b, "check %s %s\n", in.Name, cmd)
			}
		}
	}
	return b.String()
}

// AddGARP zet de GARP-refresh in global_defs (of maakt het blok) en een
// notify naar cf-vip-garp.sh in elke vrrp_instance die er nog geen heeft.
func AddGARP(content string) string {
	refresh := []string{
		fmt.Sprintf("    vrrp_garp_master_refresh %d", GARPRefresh),
		fmt.Sprintf("    vrrp_garp_master_refresh_repeat %d", GARPRefreshRepeat),
	}
	lines := strings.Split(content, "\n")
	var out []string
	hasGlobal := false
	depth, inst, notify := 0, -1, false
	for _, line := range lines {
		code, _, _ := strings.Cut(line, "#")
		code, _, _ = strings.Cut(code, "!")
		f := strings.Fields(code)
		opens, closes := strings.Count(code, "{"), strings.Count(code, "}")
		if depth == 0 && len(f) > 0 && f[0] == "global_defs" && opens > closes {
			hasGlobal = true
			out = append(out, line)
			if !strings.Contains(content, "vrrp_garp_master_refresh") {
				out = append(out, "    # Incident 13/12: de MASTER herhaalt elke minuut zijn GARP.")
				out = append(out, refresh...)
			}
			depth += opens - closes
			continue
		}
		if depth == 0 && len(f) > 0 && f[0] == "vrrp_instance" {
			inst, notify = depth, false
		}
		if inst >= 0 && depth == inst+1 && len(f) > 0 && f[0] == "notify" {
			notify = true
		}
		if inst >= 0 && depth+opens-closes == inst && closes > 0 {
			if !notify {
				out = append(out, fmt.Sprintf("    notify \"%s\"", GARPScript))
			}
			inst = -1
		}
		out = append(out, line)
		depth += opens - closes
	}
	if !hasGlobal && !strings.Contains(content, "vrrp_garp_master_refresh") {
		head := append([]string{"global_defs {", "    # Incident 13/12: de MASTER herhaalt elke minuut zijn GARP."}, refresh...)
		head = append(head, "}", "")
		out = append(head, out...)
	}
	return strings.Join(out, "\n")
}

// withGARP voegt aan de stappen van een template met keepalived de
// GARP-refresh, het notify-script met zijn lijst en het pakket arping toe.
func withGARP(steps []Step) []Step {
	i := slices.IndexFunc(steps, func(s Step) bool { return s.File != nil && s.File.Path == KeepalivedConf })
	if i < 0 || strings.Contains(steps[i].File.Content, GARPScript) {
		return steps
	}
	f := *steps[i].File
	f.Content = AddGARP(f.Content)
	steps[i].File = &f
	var add []Step
	isPkg := func(s Step) bool { return s.Package != nil && s.Package.State != "absent" }
	if !slices.ContainsFunc(steps[:i], func(s Step) bool {
		return isPkg(s) && slices.ContainsFunc(s.Package.Names, func(n string) bool { return n == ArpingPackage || n == "arping" })
	}) {
		// Bij voorkeur samen met keepalived; anders een eigen stap.
		if k := slices.IndexFunc(steps[:i], func(s Step) bool { return isPkg(s) && slices.Contains(s.Package.Names, "keepalived") }); k >= 0 {
			p := *steps[k].Package
			p.Names = append(slices.Clone(p.Names), ArpingPackage)
			steps[k].Package = &p
			steps[k].Title = title(steps[k].Step)
		} else {
			add = append(add, Step{Step: protocol.Step{Package: &protocol.PackageStep{Names: []string{ArpingPackage}}}})
		}
	}
	add = append(add,
		Step{Step: protocol.Step{File: &protocol.FileStep{Path: GARPScript, Content: garpScriptContent, Mode: "0755"}}},
		Step{Step: protocol.Step{File: &protocol.FileStep{Path: GARPList, Content: garpList(f.Content), Mode: "0644"}}},
	)
	for j := range add {
		add[j].Title = title(add[j].Step)
	}
	return slices.Insert(steps, i, add...)
}
