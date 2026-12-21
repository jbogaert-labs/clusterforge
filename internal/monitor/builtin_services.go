package monitor

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Service discovery on agent hosts: the agent already reports which
// systemd unit listens on which port (facts.listeners). The discovery rule
// turns every service that listens into items, so a new app on a node is
// watched without a template of its own, and a service that stops
// listening raises a problem. Dynamic ports (32768 and up) are left out:
// they change on every start, as with rpc.statd.

// dynamicPortMin is the start of the Linux ephemeral port range.
const dynamicPortMin = 32768

// listenRow is one service on one port.
type listenRow struct {
	unit, proto, addr string
	port              int
}

func serviceListeners(x *protocol.Facts) []listenRow {
	seen := map[string]bool{}
	var out []listenRow
	for _, l := range x.Listeners {
		if l.Unit == "" || l.Port <= 0 || l.Port >= dynamicPortMin {
			continue
		}
		k := l.Unit + "|" + l.Proto + "|" + strconv.Itoa(l.Port)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, listenRow{unit: l.Unit, proto: l.Proto, addr: l.Addr, port: l.Port})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].unit != out[j].unit {
			return out[i].unit < out[j].unit
		}
		if out[i].proto != out[j].proto {
			return out[i].proto < out[j].proto
		}
		return out[i].port < out[j].port
	})
	return out
}

// loopback says whether a listen address is only reachable on the host.
func loopback(addr string) bool {
	return strings.HasPrefix(addr, "127.") || addr == "::1" || addr == "localhost"
}

func init() {
	const g = "agent-data"
	addBuiltin("cf.service.discovery", "cf.service.discovery", g, "Ontdekking van de diensten die op een poort luisteren: {#SERVICE}, {#PROTO}, {#PORT}, {#ADDR}, {#SCOPE} (local of network)", "", "text",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			rows := []map[string]string{}
			for _, l := range serviceListeners(x) {
				scope := "network"
				if loopback(l.addr) {
					scope = "local"
				}
				rows = append(rows, map[string]string{"{#SERVICE}": l.unit, "{#PROTO}": l.proto, "{#PORT}": strconv.Itoa(l.port), "{#ADDR}": l.addr, "{#SCOPE}": scope})
			}
			return lld(rows)
		}))
	addBuiltin("cf.service.listening", "cf.service.listening[<dienst>,<tcp|udp>,<poort>]", g, "1 als de dienst nog op die poort luistert", "", "unsigned",
		factField(func(x *protocol.Facts, p []string, _ time.Time) (string, error) {
			unit, proto := param(p, 0), param(p, 1)
			port, err := strconv.Atoi(param(p, 2))
			if unit == "" || err != nil {
				return "", fmt.Errorf("geef dienst, protocol en poort: cf.service.listening[nginx,tcp,443]")
			}
			for _, l := range x.Listeners {
				if l.Unit == unit && l.Port == port && (proto == "" || l.Proto == proto) {
					return "1", nil
				}
			}
			return "0", nil
		}))
	addBuiltin("cf.services.listening", "cf.services.listening", g, "Aantal diensten dat op een vaste poort luistert", "", "unsigned",
		factField(func(x *protocol.Facts, _ []string, _ time.Time) (string, error) {
			units := map[string]bool{}
			for _, l := range serviceListeners(x) {
				units[l.unit] = true
			}
			return strconv.Itoa(len(units)), nil
		}))
}
