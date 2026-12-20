package monitor

import (
	"fmt"
	"strings"
	"time"
)

// Zabbix templates report whether an interface of the host answers with
// the internal item zabbix[host,<agent|snmp|ipmi|jmx>,available]: 0
// unknown, 1 available, 2 not available. ClusterForge answers it from the
// agent heartbeat and from the values its proxies read.

func isAvailabilityKey(key string) bool {
	name, p := ParseKey(key)
	return name == "zabbix" && len(p) == 3 && p[0] == "host" && p[2] == "available"
}

func init() {
	addBuiltin("zabbix", "zabbix[host,<agent|snmp>,available]", "agent",
		"Of de host antwoordt zoals Zabbix het meet: 0 onbekend, 1 beschikbaar, 2 niet beschikbaar. agent volgt de ClusterForge-agent, snmp de SNMP-items van de host.",
		"", "unsigned", availability)
}

func availability(r *builtinRun, h *engHost, p []string) (string, error) {
	if len(p) != 3 || p[0] != "host" || p[2] != "available" {
		return "", fmt.Errorf("alleen zabbix[host,<interface>,available] wordt ondersteund")
	}
	switch strings.ToLower(p[1]) {
	case "agent", "active_agent":
		v, err := agentPing(r, h, nil)
		if err != nil {
			return "0", nil
		}
		if v == "1" {
			return "1", nil
		}
		return "2", nil
	case "snmp":
		return r.typeAvailable(h, "snmp"), nil
	}
	return "0", nil
}

// typeAvailable says whether the items of one type on a host got a value
// recently: 1 when any did within three intervals (at least 5 minutes), 2
// when none did, 0 when the host has no such items or the engine is young.
func (r *builtinRun) typeAvailable(h *engHost, typ string) string {
	if r.cfg == nil {
		return "0"
	}
	var keys []string
	var window time.Duration
	for _, it := range r.cfg.items {
		if it.typ != typ || !applies(h, it.templateID, it.hostID) {
			continue
		}
		keys = append(keys, it.key)
		if d := 3 * r.cfg.delay(h, it.delay); d > window {
			window = d
		}
	}
	if len(keys) == 0 {
		return "0"
	}
	window = max(window, 5*time.Minute)
	r.s.eng.mu.Lock()
	defer r.s.eng.mu.Unlock()
	if r.now.Sub(r.s.eng.started) < window {
		return "0"
	}
	hist := r.s.eng.history[h.id]
	for _, k := range keys {
		if s := hist[k]; len(s) > 0 && r.now.Sub(s[0].At) < window {
			return "1"
		}
	}
	return "2"
}
